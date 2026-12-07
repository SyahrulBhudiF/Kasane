package history

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Preview computes exactly which paths a restore of paths (or the whole
// snapshot when paths is empty) would create, skip, conflict with, or leave
// alone. It never writes.
func (s *Store) Preview(ctx context.Context, snapshotID string, paths []string) (RestorePlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return RestorePlan{}, ErrStoreClosed
	}
	snap, err := s.readSnapshotLocked(snapshotID)
	if err != nil {
		return RestorePlan{}, err
	}
	selected, folders, err := selectEntries(snap, paths, s.filter)
	if err != nil {
		return RestorePlan{}, err
	}
	plan := RestorePlan{SnapshotID: snapshotID}
	for _, p := range paths {
		if c, err := cleanRel(p); err == nil {
			plan.Paths = append(plan.Paths, c)
		}
	}
	if len(paths) == 0 {
		plan.Paths = []string{"."}
	}
	selectedPaths := make(map[string]struct{}, len(selected))
	for _, entry := range selected {
		selectedPaths[entry.Path] = struct{}{}
		cur, err := s.currentEntry(entry.Path)
		if err != nil {
			return RestorePlan{}, err
		}
		change := RestoreChange{Path: entry.Path, Snapshot: &entry, Current: cur}
		switch entry.Kind {
		case EntryDir:
			switch {
			case cur == nil:
				change.Action = RestoreMkdir
				change.Reason = "missing directory"
			case cur.Kind == EntryDir:
				change.Action = RestoreSkip
				change.Reason = "directory exists"
			default:
				change.Action = RestoreConflict
				change.Reason = "a file replaced the directory"
			}
		case EntryFile:
			switch {
			case cur == nil:
				change.Action = RestoreCreate
				change.Reason = "missing file"
			case cur.Kind != EntryFile:
				change.Action = RestoreConflict
				change.Reason = "the path is no longer a file"
			case cur.BlobID == entry.BlobID && cur.Mode.Perm() == entry.Mode.Perm():
				change.Action = RestoreSkip
				change.Reason = "content and mode already match"
			case cur.BlobID == entry.BlobID:
				change.Action = RestoreConflict
				change.Reason = "file mode differs from the snapshot"
			default:
				change.Action = RestoreConflict
				change.Reason = "current content differs from the snapshot"
			}
		default:
			return RestorePlan{}, fmt.Errorf("%w: invalid entry kind", ErrCorruptSnapshot)
		}
		plan.Changes = append(plan.Changes, change)
	}

	// Files added after the snapshot are shown but never deleted by restore.
	extras := make(map[string]Entry)
	for _, folder := range folders {
		if err := s.walkCurrent(ctx, folder, func(cur Entry) error {
			if _, ok := selectedPaths[cur.Path]; ok {
				return nil
			}
			if _, ok := extras[cur.Path]; !ok {
				extras[cur.Path] = cur
			}
			return nil
		}); err != nil {
			return RestorePlan{}, err
		}
	}
	for _, cur := range extras {
		c := cur
		plan.Changes = append(plan.Changes, RestoreChange{
			Path: c.Path, Action: RestoreExtra, Reason: "not in snapshot; left unchanged",
			Current: &c,
		})
	}
	sort.Slice(plan.Changes, func(i, j int) bool {
		if plan.Changes[i].Path != plan.Changes[j].Path {
			return plan.Changes[i].Path < plan.Changes[j].Path
		}
		return plan.Changes[i].Action < plan.Changes[j].Action
	})
	for _, ch := range plan.Changes {
		switch ch.Action {
		case RestoreConflict:
			plan.Conflicts++
		case RestoreCreate, RestoreMkdir:
			plan.Creates++
		case RestoreExtra:
			plan.Extras++
		}
	}
	return plan, nil
}

func selectEntries(snap Snapshot, paths []string, filter func(string, bool) bool) ([]Entry, []string, error) {
	allowed := func(entry Entry) bool {
		return filter == nil || filter(entry.Path, entry.Kind == EntryDir)
	}
	if len(paths) == 0 {
		out := make([]Entry, 0, len(snap.Entries))
		for _, entry := range snap.Entries {
			if allowed(entry) {
				out = append(out, entry)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
		return out, []string{"."}, nil
	}
	selected := make(map[string]Entry)
	folderSet := make(map[string]struct{})
	for _, raw := range paths {
		p, err := cleanRel(raw)
		if err != nil {
			return nil, nil, err
		}
		found, folder := false, false
		for _, e := range snap.Entries {
			if !allowed(e) {
				continue
			}
			if e.Path == p && e.Kind == EntryDir {
				folder = true
			}
			if strings.HasPrefix(e.Path, p+"/") {
				folder = true
			}
			if under(e.Path, p) {
				selected[e.Path] = e
				found = true
			}
		}
		if !found {
			return nil, nil, fmt.Errorf("%w: %s", ErrPathNotFound, p)
		}
		if folder {
			folderSet[p] = struct{}{}
		}
	}
	out := make([]Entry, 0, len(selected))
	for _, e := range selected {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	folders := make([]string, 0, len(folderSet))
	for p := range folderSet {
		folders = append(folders, p)
	}
	sort.Strings(folders)
	return out, folders, nil
}

// Restore applies a preview. It refuses conflicts unless Overwrite is set and
// revalidates every current path before replacing it. It never deletes files
// that are absent from the snapshot.
func (s *Store) Restore(ctx context.Context, plan RestorePlan, opts RestoreOptions) (RestoreResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return RestoreResult{}, ErrStoreClosed
	}
	snap, err := s.readSnapshotLocked(plan.SnapshotID)
	if err != nil {
		return RestoreResult{}, err
	}
	result := RestoreResult{SnapshotID: plan.SnapshotID}
	if err := validateRestorePlan(plan, snap); err != nil {
		return result, err
	}
	for _, ch := range plan.Changes {
		if ch.Snapshot != nil && s.filter != nil && !s.filter(ch.Path, ch.Snapshot.Kind == EntryDir) {
			return result, fmt.Errorf("%w: %s is excluded", ErrRestoreConflict, ch.Path)
		}
	}
	conflicts := 0
	for _, ch := range plan.Changes {
		if ch.Action == RestoreConflict {
			conflicts++
		}
	}
	if conflicts > 0 && !opts.Overwrite {
		return result, fmt.Errorf("%w: %d path(s) differ", ErrRestoreConflict, conflicts)
	}
	// A type conflict cannot be resolved by writing bytes; require manual
	// handling before any other file is touched.
	for _, ch := range plan.Changes {
		if ch.Action != RestoreConflict || !opts.Overwrite {
			continue
		}
		if ch.Snapshot == nil || ch.Snapshot.Kind != EntryFile ||
			ch.Current == nil || ch.Current.Kind != EntryFile {
			return result, fmt.Errorf("%w: %s requires manual resolution", ErrRestoreConflict, ch.Path)
		}
	}
	// Fail before writing anything if a needed blob disappeared.
	for _, ch := range plan.Changes {
		if ch.Snapshot != nil && ch.Snapshot.Kind == EntryFile &&
			(ch.Action == RestoreCreate || (ch.Action == RestoreConflict && opts.Overwrite)) {
			if !s.hasBlob(ch.Snapshot.BlobID) {
				return result, fmt.Errorf("%w: %s", ErrBlobMissing, ch.Path)
			}
		}
	}
	for _, ch := range plan.Changes {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		switch ch.Action {
		case RestoreExtra:
			result.Extras = append(result.Extras, ch.Path)
			continue
		case RestoreSkip:
			result.Skipped = append(result.Skipped, ch.Path)
			continue
		case RestoreMkdir:
			cur, err := s.currentEntry(ch.Path)
			if err != nil {
				return result, err
			}
			switch {
			case cur == nil:
				perm := ch.Snapshot.Mode.Perm()
				if perm == 0 {
					perm = 0o700
				}
				if err := s.ensureParents(ch.Path); err != nil {
					return result, err
				}
				if err := s.root.Mkdir(ch.Path, perm); err != nil {
					return result, fmt.Errorf("history: create directory %s: %w", ch.Path, err)
				}
				if err := s.root.Chmod(ch.Path, perm); err != nil {
					return result, fmt.Errorf("history: set mode on %s: %w", ch.Path, err)
				}
				result.Written = append(result.Written, ch.Path)
			case cur.Kind == EntryDir:
				result.Skipped = append(result.Skipped, ch.Path)
			default:
				return result, fmt.Errorf("%w: %s is no longer a directory", ErrRestoreConflict, ch.Path)
			}
		case RestoreCreate:
			cur, err := s.currentEntry(ch.Path)
			if err != nil {
				return result, err
			}
			if cur != nil {
				return result, fmt.Errorf("%w: %s appeared after preview", ErrRestoreConflict, ch.Path)
			}
			if err := s.writeBlobToPath(ch.Path, *ch.Snapshot, nil); err != nil {
				return result, err
			}
			result.Written = append(result.Written, ch.Path)
		case RestoreConflict:
			if !opts.Overwrite {
				return result, fmt.Errorf("%w: %s", ErrRestoreConflict, ch.Path)
			}
			cur, err := s.currentEntry(ch.Path)
			if err != nil {
				return result, err
			}
			if ch.Current == nil || cur == nil || cur.Kind != ch.Current.Kind ||
				cur.BlobID != ch.Current.BlobID {
				return result, fmt.Errorf("%w: %s changed after preview", ErrRestoreConflict, ch.Path)
			}
			if cur.Kind != EntryFile {
				return result, fmt.Errorf("%w: %s is not a file", ErrRestoreConflict, ch.Path)
			}
			expected := *ch.Current
			if err := s.writeBlobToPath(ch.Path, *ch.Snapshot, &expected); err != nil {
				return result, err
			}
			result.Written = append(result.Written, ch.Path)
		default:
			return result, fmt.Errorf("history: unknown restore action %d", ch.Action)
		}
	}
	return result, nil
}

func validateRestorePlan(plan RestorePlan, snap Snapshot) error {
	manifest := make(map[string]Entry, len(snap.Entries))
	for _, e := range snap.Entries {
		manifest[e.Path] = e
	}
	for _, ch := range plan.Changes {
		switch ch.Action {
		case RestoreExtra:
			if ch.Snapshot != nil || ch.Current == nil {
				return fmt.Errorf("%w: malformed extra entry %s", ErrCorruptSnapshot, ch.Path)
			}
			continue
		case RestoreCreate, RestoreConflict, RestoreSkip, RestoreMkdir:
		default:
			return fmt.Errorf("%w: unknown restore action for %s", ErrCorruptSnapshot, ch.Path)
		}
		if ch.Snapshot == nil || ch.Snapshot.Path != ch.Path {
			return fmt.Errorf("%w: missing snapshot entry for %s", ErrCorruptSnapshot, ch.Path)
		}
		e, ok := manifest[ch.Path]
		if !ok || e.Kind != ch.Snapshot.Kind || e.BlobID != ch.Snapshot.BlobID || e.Size != ch.Snapshot.Size {
			return fmt.Errorf("%w: plan entry %s does not match manifest", ErrCorruptSnapshot, ch.Path)
		}
		if ch.Action == RestoreCreate && e.Kind != EntryFile {
			return fmt.Errorf("%w: create entry %s is not a file", ErrCorruptSnapshot, ch.Path)
		}
		if ch.Action == RestoreMkdir && e.Kind != EntryDir {
			return fmt.Errorf("%w: mkdir entry %s is not a directory", ErrCorruptSnapshot, ch.Path)
		}
	}
	return nil
}

// ensureParents creates missing parent directories one component at a time and
// refuses to traverse a symlink or a non-directory. os.Root prevents escaping
// the root, but a symlink inside the root must not redirect a restore.
func (s *Store) ensureParents(rel string) error {
	parent := path.Dir(rel)
	if parent == "." {
		return nil
	}
	cur := ""
	for _, part := range strings.Split(parent, "/") {
		cur = path.Join(cur, part)
		info, err := s.root.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			if err := s.root.Mkdir(cur, 0o700); err != nil {
				// A concurrent creator may have won; accept only a real dir.
				if info, statErr := s.root.Lstat(cur); statErr == nil &&
					info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
					continue
				}
				return fmt.Errorf("history: create parent %s: %w", cur, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("history: stat parent %s: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: parent %s is a symlink", ErrRestoreConflict, cur)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: parent %s is not a directory", ErrRestoreConflict, cur)
		}
	}
	return nil
}

func (s *Store) writeBlobToPath(rel string, entry Entry, expected *Entry) error {
	if entry.Kind != EntryFile {
		return fmt.Errorf("history: restore %s is not a file", rel)
	}
	src, err := s.openBlob(entry.BlobID)
	if err != nil {
		return err
	}
	defer src.Close()

	if err := s.ensureParents(rel); err != nil {
		return err
	}
	parent := path.Dir(rel)
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := path.Join(parent, ".kasane-restore-"+hex.EncodeToString(suffix[:]))
	f, err := s.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("history: stage %s: %w", rel, err)
	}
	cleanup := func() {
		_ = f.Close()
		_ = s.root.Remove(tmp)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), src)
	if err != nil {
		cleanup()
		return fmt.Errorf("history: stage %s: %w", rel, err)
	}
	if n != entry.Size || hex.EncodeToString(h.Sum(nil)) != entry.BlobID {
		cleanup()
		return fmt.Errorf("%w: %s content changed", ErrCorruptSnapshot, rel)
	}
	if err := f.Chmod(entry.Mode.Perm()); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = s.root.Remove(tmp)
		return err
	}

	// Recheck immediately before replacing the destination. The caller should
	// pause the watcher while a restore runs; this narrows the race.
	if expected == nil {
		cur, err := s.currentEntry(rel)
		if err != nil {
			_ = s.root.Remove(tmp)
			return err
		}
		if cur != nil {
			_ = s.root.Remove(tmp)
			return fmt.Errorf("%w: %s appeared during restore", ErrRestoreConflict, rel)
		}
	} else {
		cur, err := s.currentEntry(rel)
		if err != nil {
			_ = s.root.Remove(tmp)
			return err
		}
		if cur == nil || cur.Kind != expected.Kind || cur.BlobID != expected.BlobID {
			_ = s.root.Remove(tmp)
			return fmt.Errorf("%w: %s changed during restore", ErrRestoreConflict, rel)
		}
	}
	if err := s.root.Rename(tmp, rel); err != nil {
		_ = s.root.Remove(tmp)
		return fmt.Errorf("history: replace %s: %w", rel, err)
	}
	dirPath := s.rootPath
	if parent != "." {
		dirPath = filepath.Join(s.rootPath, filepath.FromSlash(parent))
	}
	syncDir(dirPath)
	_ = s.root.Chtimes(rel, time.Time{}, entry.ModTime)
	return nil
}

// BlobIDs returns the content hashes a pending restore plan needs. Pass them
// to Prune while a preview awaits confirmation.
func (p RestorePlan) BlobIDs() []string {
	seen := make(map[string]struct{})
	for _, ch := range p.Changes {
		if ch.Snapshot != nil && ch.Snapshot.Kind == EntryFile &&
			(ch.Action == RestoreCreate || ch.Action == RestoreConflict) {
			seen[ch.Snapshot.BlobID] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
