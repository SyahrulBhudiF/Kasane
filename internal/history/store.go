package history

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Store owns one local root and its snapshot state.
type Store struct {
	mu sync.Mutex

	rootPath    string
	stateDir    string
	blobDir     string
	snapshotDir string
	indexPath   string
	root        *os.Root

	filter    func(rel string, isDir bool) bool
	clock     func() time.Time
	retention Retention
	index     []Meta
	closed    bool
}

// NewStore opens or creates snapshot state for rootPath. StateDir must be
// outside the root so history cannot snapshot itself.
func NewStore(opts Options) (*Store, error) {
	if opts.RootPath == "" || opts.StateDir == "" {
		return nil, errors.New("history: root and state directory are required")
	}
	rootAbs, err := filepath.Abs(opts.RootPath)
	if err != nil {
		return nil, err
	}
	stateAbs, err := filepath.Abs(opts.StateDir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(rootAbs)
	if err != nil {
		return nil, fmt.Errorf("history: root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("history: root is not a directory: %s", rootAbs)
	}
	if rel, err := filepath.Rel(rootAbs, stateAbs); err == nil &&
		rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, ErrStateInsideRoot
	}
	if err := os.MkdirAll(stateAbs, 0o700); err != nil {
		return nil, fmt.Errorf("history: create state: %w", err)
	}
	// Resolve symlinks before the containment check so a state symlink cannot
	// point back inside the snapshot root.
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return nil, fmt.Errorf("history: resolve root: %w", err)
	}
	stateReal, err := filepath.EvalSymlinks(stateAbs)
	if err != nil {
		return nil, fmt.Errorf("history: resolve state: %w", err)
	}
	if rel, err := filepath.Rel(rootReal, stateReal); err == nil &&
		rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, ErrStateInsideRoot
	}
	root, err := os.OpenRoot(rootReal)
	if err != nil {
		return nil, fmt.Errorf("history: open root: %w", err)
	}
	s := &Store{
		rootPath:    rootReal,
		stateDir:    stateReal,
		blobDir:     filepath.Join(stateReal, "blobs"),
		snapshotDir: filepath.Join(stateReal, "snapshots"),
		indexPath:   filepath.Join(stateReal, "index.json"),
		root:        root,
		filter:      opts.Filter,
		clock:       opts.Clock,
	}
	if s.clock == nil {
		s.clock = time.Now
	}
	if opts.Retention == nil {
		s.retention = Retention{KeepAutomatic: 20, KeepManual: true}
	} else {
		s.retention = *opts.Retention
	}
	for _, dir := range []string{s.blobDir, s.snapshotDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			_ = root.Close()
			return nil, fmt.Errorf("history: create state: %w", err)
		}
	}
	cleanTempDir(s.blobDir)
	cleanTempDir(s.snapshotDir)
	if err := s.loadIndex(); err != nil {
		_ = root.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) loadIndex() error {
	manifests := make(map[string]Meta)
	checkedBlobs := make(map[string]struct{})
	entries, err := os.ReadDir(s.snapshotDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("history: read snapshots: %w", err)
	}
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".tmp-") {
			continue
		}
		snap, err := s.readSnapshotFile(filepath.Join(s.snapshotDir, name))
		if err != nil {
			return fmt.Errorf("%w: %s: %v", ErrCorruptSnapshot, name, err)
		}
		if _, exists := manifests[snap.ID]; exists {
			return fmt.Errorf("%w: duplicate snapshot id %s", ErrCorruptSnapshot, snap.ID)
		}
		for _, e := range snap.Entries {
			if e.Kind != EntryFile {
				continue
			}
			if _, ok := checkedBlobs[e.BlobID]; ok {
				continue
			}
			if !s.hasBlob(e.BlobID) {
				return fmt.Errorf("%w: %s references missing blob %s", ErrCorruptSnapshot, snap.ID, e.BlobID)
			}
			checkedBlobs[e.BlobID] = struct{}{}
		}
		manifests[snap.ID] = metaFromSnapshot(snap)
	}

	// An index entry without a manifest is stale; a manifest without an index
	// entry is recovered. This makes a crash between the manifest rename and
	// the index rename harmless.
	s.index = s.index[:0]
	for _, meta := range manifests {
		s.index = append(s.index, meta)
	}
	sortMetas(s.index)
	return s.saveIndex()
}

func (s *Store) saveIndex() error {
	data, err := json.MarshalIndent(struct {
		Version   int    `json:"version"`
		Snapshots []Meta `json:"snapshots"`
	}{Version: StateVersion, Snapshots: s.index}, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(s.indexPath, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return syncDir(s.stateDir)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(name)
	}
	if err := f.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// cleanTempDir removes stale atomic-write temporaries from a state directory.
// The store assumes one writer per root; a concurrent store is not supported.
func cleanTempDir(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, de := range entries {
		if !de.IsDir() && strings.HasPrefix(de.Name(), ".tmp-") {
			_ = os.Remove(filepath.Join(dir, de.Name()))
		}
	}
}

// CreateAuto records an automatic checkpoint.
func (s *Store) CreateAuto(ctx context.Context) (Snapshot, error) {
	return s.create(ctx, KindAutomatic, "")
}

// CreateManual records a named snapshot.
func (s *Store) CreateManual(ctx context.Context, name string) (Snapshot, error) {
	return s.create(ctx, KindManual, name)
}

func (s *Store) create(ctx context.Context, kind SnapshotKind, name string) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Snapshot{}, ErrStoreClosed
	}
	entries, total, err := s.scan(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	id, err := newSnapshotID(s.clock)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{
		Version: StateVersion, ID: id, Kind: kind, Name: strings.TrimSpace(name),
		CreatedAt: s.clock().UTC(), Entries: entries, TotalBytes: total,
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return Snapshot{}, err
	}
	if err := writeFileAtomic(s.snapshotPath(id), append(data, '\n'), 0o600); err != nil {
		return Snapshot{}, fmt.Errorf("history: write manifest: %w", err)
	}
	s.index = append(s.index, metaFromSnapshot(snap))
	sortMetas(s.index)
	// The manifest is visible after rename, even if the following sync
	// fails. Keep it indexed so prune can never miss its blob references.
	if err := syncDir(s.snapshotDir); err != nil {
		return snap, fmt.Errorf("history: sync snapshot directory: %w", err)
	}
	if err := s.saveIndex(); err != nil {
		// The manifest is durable; loadIndex recovers the index on restart.
		return snap, fmt.Errorf("history: write index: %w", err)
	}
	return snap, nil
}

// List returns snapshot metadata newest first.
func (s *Store) List() []Meta {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Meta, len(s.index))
	copy(out, s.index)
	return out
}

// Open returns one immutable manifest.
func (s *Store) Open(id string) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readSnapshotLocked(id)
}

// ReadFile returns one file's bytes from a snapshot. maxBytes bounds the read
// so a comparison cannot load an unbounded blob; a larger file returns
// ErrContentTooLarge. The bytes are checked against the manifest hash.
func (s *Store) ReadFile(ctx context.Context, snapshotID, rel string, maxBytes int64) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snap, err := s.readSnapshotLocked(snapshotID)
	if err != nil {
		return nil, err
	}
	p, err := cleanRel(rel)
	if err != nil {
		return nil, err
	}
	var entry *Entry
	for i := range snap.Entries {
		if snap.Entries[i].Path == p {
			entry = &snap.Entries[i]
			break
		}
	}
	if entry == nil {
		return nil, fmt.Errorf("%w: %s", ErrPathNotFound, p)
	}
	if entry.Kind != EntryFile {
		return nil, fmt.Errorf("%w: %s is not a file", ErrInvalidPath, p)
	}
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	if entry.Size > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrContentTooLarge, entry.Size)
	}
	f, err := s.openBlob(entry.BlobID)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrContentTooLarge, len(data))
	}
	if int64(len(data)) != entry.Size {
		return nil, fmt.Errorf("%w: %s size changed", ErrCorruptSnapshot, p)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != entry.BlobID {
		return nil, fmt.Errorf("%w: %s content changed", ErrCorruptSnapshot, p)
	}
	return data, nil
}

func (s *Store) readSnapshotLocked(id string) (Snapshot, error) {
	if s.closed {
		return Snapshot{}, ErrStoreClosed
	}
	if !validSnapshotID(id) {
		return Snapshot{}, ErrSnapshotNotFound
	}
	snap, err := s.readSnapshotFile(s.snapshotPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, ErrSnapshotNotFound
	}
	return snap, err
}

func (s *Store) readSnapshotFile(path string) (Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return Snapshot{}, err
	}
	if err := validateSnapshot(snap); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

func validateSnapshot(snap Snapshot) error {
	if snap.Version != StateVersion {
		return fmt.Errorf("unsupported version %d", snap.Version)
	}
	if !validSnapshotID(snap.ID) {
		return errors.New("invalid snapshot id")
	}
	if snap.Kind != KindAutomatic && snap.Kind != KindManual {
		return errors.New("invalid snapshot kind")
	}
	if snap.CreatedAt.IsZero() {
		return errors.New("missing creation time")
	}
	seen := make(map[string]struct{}, len(snap.Entries))
	for _, e := range snap.Entries {
		p, err := cleanRel(e.Path)
		if err != nil || p != e.Path {
			return fmt.Errorf("invalid entry path %q", e.Path)
		}
		if _, ok := seen[p]; ok {
			return fmt.Errorf("duplicate entry %q", p)
		}
		seen[p] = struct{}{}
		switch e.Kind {
		case EntryFile:
			if !validateBlobID(e.BlobID) {
				return fmt.Errorf("file %q has invalid blob id", p)
			}
			if e.Size < 0 {
				return fmt.Errorf("file %q has negative size", p)
			}
		case EntryDir:
			if e.BlobID != "" {
				return fmt.Errorf("directory %q has a blob id", p)
			}
		default:
			return fmt.Errorf("entry %q has invalid kind", p)
		}
	}
	return nil
}

// Compare returns the path-level difference between two snapshots.
func (s *Store) Compare(beforeID, afterID string) ([]Diff, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before, err := s.readSnapshotLocked(beforeID)
	if err != nil {
		return nil, err
	}
	after, err := s.readSnapshotLocked(afterID)
	if err != nil {
		return nil, err
	}
	return compareSnapshots(before, after), nil
}

func compareSnapshots(before, after Snapshot) []Diff {
	beforeMap := make(map[string]Entry, len(before.Entries))
	afterMap := make(map[string]Entry, len(after.Entries))
	for _, e := range before.Entries {
		beforeMap[e.Path] = e
	}
	for _, e := range after.Entries {
		afterMap[e.Path] = e
	}
	paths := make([]string, 0, len(beforeMap)+len(afterMap))
	for p := range beforeMap {
		paths = append(paths, p)
	}
	for p := range afterMap {
		if _, ok := beforeMap[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	diffs := make([]Diff, 0, len(paths))
	for _, p := range paths {
		b, bok := beforeMap[p]
		a, aok := afterMap[p]
		switch {
		case bok && !aok:
			bb := b
			diffs = append(diffs, Diff{Path: p, Status: DiffRemoved, Before: &bb})
		case !bok && aok:
			aa := a
			diffs = append(diffs, Diff{Path: p, Status: DiffAdded, After: &aa})
		default:
			bb, aa := b, a
			status := DiffUnchanged
			if b.Kind != a.Kind || b.Mode != a.Mode ||
				(b.Kind == EntryFile && (b.BlobID != a.BlobID || b.Size != a.Size)) {
				status = DiffModified
			}
			diffs = append(diffs, Diff{Path: p, Status: status, Before: &bb, After: &aa})
		}
	}
	return diffs
}

// Prune applies retention, then removes blobs not referenced by a retained
// manifest or protected. Pending restores should protect both their snapshot
// and blob IDs; conflict copies should protect their blob IDs.
func (s *Store) Prune(ctx context.Context, opts PruneOptions) (PruneResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return PruneResult{}, ErrStoreClosed
	}
	if err := ctx.Err(); err != nil {
		return PruneResult{}, err
	}
	keepAuto := s.retention.KeepAutomatic
	if keepAuto < 0 {
		keepAuto = 0
	}
	protectedSnapshots := make(map[string]struct{}, len(opts.ProtectedSnapshots))
	for _, id := range opts.ProtectedSnapshots {
		protectedSnapshots[id] = struct{}{}
	}
	keep := make([]Meta, 0, len(s.index))
	autoKept := 0
	var result PruneResult
	for _, meta := range s.index {
		if _, ok := protectedSnapshots[meta.ID]; ok {
			keep = append(keep, meta)
			continue
		}
		keepIt := false
		switch meta.Kind {
		case KindManual:
			keepIt = s.retention.KeepManual
		case KindAutomatic:
			if autoKept < keepAuto {
				keepIt = true
				autoKept++
			}
		}
		if keepIt {
			keep = append(keep, meta)
			continue
		}
		if err := os.Remove(s.snapshotPath(meta.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return result, fmt.Errorf("history: remove snapshot %s: %w", meta.ID, err)
		}
		result.RemovedSnapshots++
	}
	// Sync even when this pass has no removals: a previous pass may have
	// unlinked manifests but failed before syncing the directory.
	if err := checkDir(s.snapshotDir); err != nil {
		return result, fmt.Errorf("history: snapshot directory unavailable before blob cleanup: %w", err)
	}
	if err := syncDir(s.snapshotDir); err != nil {
		return result, fmt.Errorf("history: sync snapshot directory before blob cleanup: %w", err)
	}
	cleanTempDir(s.snapshotDir)
	cleanTempDir(s.blobDir)
	s.index = keep
	if err := s.saveIndex(); err != nil {
		return result, err
	}
	referenced := make(map[string]struct{})
	for _, meta := range keep {
		snap, err := s.readSnapshotLocked(meta.ID)
		if err != nil {
			return result, err
		}
		for _, e := range snap.Entries {
			if e.Kind == EntryFile {
				referenced[e.BlobID] = struct{}{}
			}
		}
	}
	protectedSet := make(map[string]struct{}, len(opts.ProtectedBlobs))
	for _, id := range opts.ProtectedBlobs {
		if validateBlobID(id) {
			protectedSet[id] = struct{}{}
		}
	}
	removed, freed, err := s.gcBlobs(referenced, protectedSet)
	result.RemovedBlobs += removed
	result.FreedBytes += freed
	return result, err
}

func checkDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	return nil
}

// Close releases the root handle.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.root.Close()
}

func (s *Store) snapshotPath(id string) string {
	return filepath.Join(s.snapshotDir, id+".json")
}

func validSnapshotID(id string) bool {
	return id != "" && !strings.ContainsAny(id, `/\`) && !strings.Contains(id, "..")
}

func metaFromSnapshot(snap Snapshot) Meta {
	return Meta{
		ID: snap.ID, Kind: snap.Kind, Name: snap.Name, CreatedAt: snap.CreatedAt,
		Entries: len(snap.Entries), TotalBytes: snap.TotalBytes,
	}
}

func sortMetas(metas []Meta) {
	sort.Slice(metas, func(i, j int) bool {
		if !metas[i].CreatedAt.Equal(metas[j].CreatedAt) {
			return metas[i].CreatedAt.After(metas[j].CreatedAt)
		}
		return metas[i].ID > metas[j].ID
	})
}

func newSnapshotID(clock func() time.Time) (string, error) {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", err
	}
	return clock().UTC().Format("20060102T150405.000000000") + "-" + hex.EncodeToString(suffix[:]), nil
}
