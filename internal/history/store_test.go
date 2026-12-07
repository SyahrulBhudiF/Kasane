package history

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func newTestStore(t *testing.T, filter func(string, bool) bool) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	state := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	s, err := NewStore(Options{
		RootPath: root,
		StateDir: state,
		Filter:   filter,
		Clock:    clock,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, root
}

func writeTestFile(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, root, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSnapshotRepairsSameSizeCorruptBlob(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "notes.txt", []byte("alpha"))
	snapshot, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.blobPath(snapshot.Entries[0].BlobID), []byte("omega"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAuto(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Preview(ctx, snapshot.ID, []string{"notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := string(readTestFile(t, root, "notes.txt")); got != "alpha" {
		t.Fatalf("restored %q, want alpha", got)
	}
}

func TestSnapshotRejectsUnrepresentableFilename(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires a filesystem that preserves invalid UTF-8 filename bytes")
	}
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "bad\xff.txt", []byte("first"))
	writeTestFile(t, root, "bad�.txt", []byte("second"))
	if _, err := s.CreateAuto(context.Background()); !errors.Is(err, ErrInvalidPath) || len(s.List()) != 0 {
		t.Fatalf("snapshot accepted ambiguous filenames: %v; list = %v", err, s.List())
	}
}

func TestPruneKeepsBlobsWhenManifestDirectoryIsUnavailable(t *testing.T) {
	s, root := newTestStore(t, nil)
	s.retention.KeepAutomatic = 0
	writeTestFile(t, root, "notes.txt", []byte("keep me"))
	snapshot, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The published manifest may still exist even though the expected
	// directory is temporarily inaccessible to this store.
	if err := os.Rename(s.snapshotDir, s.snapshotDir+"-unavailable"); err != nil {
		t.Fatal(err)
	}
	result, err := s.Prune(context.Background(), PruneOptions{})
	if err == nil || result.RemovedBlobs != 0 || !s.hasBlob(snapshot.Entries[0].BlobID) {
		t.Fatalf("prune did not fail closed: %+v, %v", result, err)
	}
}

func TestReadFileBoundsAndVerifies(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "docs/notes.txt", []byte("hello"))
	snap, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.ReadFile(ctx, snap.ID, "docs/notes.txt", 16)
	if err != nil || string(data) != "hello" {
		t.Fatalf("ReadFile = %q, %v", data, err)
	}
	if _, err := s.ReadFile(ctx, snap.ID, "docs/notes.txt", 3); !errors.Is(err, ErrContentTooLarge) {
		t.Fatalf("small limit = %v, want ErrContentTooLarge", err)
	}
	if _, err := s.ReadFile(ctx, snap.ID, "docs", 16); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("directory = %v, want ErrInvalidPath", err)
	}
	if _, err := s.ReadFile(ctx, snap.ID, "missing.txt", 16); !errors.Is(err, ErrPathNotFound) {
		t.Fatalf("missing path = %v, want ErrPathNotFound", err)
	}
	for _, entry := range snap.Entries {
		if entry.Path == "docs/notes.txt" {
			if err := os.WriteFile(s.blobPath(entry.BlobID), []byte("HELLO"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := s.ReadFile(ctx, snap.ID, "docs/notes.txt", 16); !errors.Is(err, ErrCorruptSnapshot) {
		t.Fatalf("corrupt blob = %v, want ErrCorruptSnapshot", err)
	}
}

func TestSnapshotCompareAndBinaryRestore(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "docs/readme.txt", []byte("hello"))
	writeTestFile(t, root, "docs/notes.md", []byte("notes"))
	writeTestFile(t, root, "keep.txt", []byte("keep"))
	binary := []byte{0x00, 0x01, 0x02, 0xff, 0x00, 0x80}
	writeTestFile(t, root, "bin/blob.bin", binary)

	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatalf("CreateAuto: %v", err)
	}
	if a.Kind != KindAutomatic || a.Version != StateVersion {
		t.Fatalf("unexpected snapshot: %+v", a)
	}
	if got := len(a.Entries); got != 6 { // docs, docs/readme, docs/notes, keep, bin, bin/blob
		t.Fatalf("entries = %d, want 6: %+v", got, a.Entries)
	}
	var blobA string
	for _, e := range a.Entries {
		if e.Path == "bin/blob.bin" {
			blobA = e.BlobID
			if !s.hasBlob(e.BlobID) {
				t.Fatalf("blob %s was not stored", e.BlobID)
			}
		}
	}
	if blobA == "" {
		t.Fatal("binary entry missing")
	}

	writeTestFile(t, root, "docs/readme.txt", []byte("hello v2"))
	if err := os.Remove(filepath.Join(root, "bin", "blob.bin")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "docs/new.txt", []byte("new"))
	b, err := s.CreateManual(ctx, "after edits")
	if err != nil {
		t.Fatalf("CreateManual: %v", err)
	}
	if b.Kind != KindManual || b.Name != "after edits" {
		t.Fatalf("unexpected manual snapshot: %+v", b)
	}
	if len(s.List()) != 2 {
		t.Fatalf("List = %+v", s.List())
	}

	diffs, err := s.Compare(a.ID, b.ID)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	status := make(map[string]DiffStatus)
	for _, d := range diffs {
		status[d.Path] = d.Status
	}
	want := map[string]DiffStatus{
		"docs/readme.txt": DiffModified,
		"docs/new.txt":    DiffAdded,
		"bin/blob.bin":    DiffRemoved,
		"docs/notes.md":   DiffUnchanged,
		"keep.txt":        DiffUnchanged,
	}
	for p, st := range want {
		if status[p] != st {
			t.Errorf("%s status = %v, want %v", p, status[p], st)
		}
	}

	// Refuse conflicts before writing anything, then restore with overwrite.
	plan, err := s.Preview(ctx, a.ID, []string{"bin/blob.bin"})
	if err != nil {
		t.Fatalf("Preview binary: %v", err)
	}
	if len(plan.Changes) != 1 || plan.Changes[0].Action != RestoreCreate {
		t.Fatalf("binary plan = %+v", plan)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); err != nil {
		t.Fatalf("Restore binary: %v", err)
	}
	if got := readTestFile(t, root, "bin/blob.bin"); !bytes.Equal(got, binary) {
		t.Fatalf("restored binary = %x, want %x", got, binary)
	}

	plan, err = s.Preview(ctx, a.ID, []string{"docs"})
	if err != nil {
		t.Fatalf("Preview docs: %v", err)
	}
	if plan.Conflicts != 1 || plan.Extras != 1 || plan.Creates != 0 {
		t.Fatalf("docs plan counts = %+v", plan)
	}
	var readmeChange RestoreChange
	for _, ch := range plan.Changes {
		if ch.Path == "docs/readme.txt" {
			readmeChange = ch
		}
	}
	if readmeChange.Action != RestoreConflict || readmeChange.Current == nil ||
		readmeChange.Current.BlobID == readmeChange.Snapshot.BlobID {
		t.Fatalf("readme change = %+v", readmeChange)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); !errors.Is(err, ErrRestoreConflict) {
		t.Fatalf("Restore without overwrite err = %v, want ErrRestoreConflict", err)
	}
	if got := string(readTestFile(t, root, "docs/readme.txt")); got != "hello v2" {
		t.Fatalf("conflicting restore changed content: %q", got)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{Overwrite: true}); err != nil {
		t.Fatalf("Restore docs overwrite: %v", err)
	}
	if got := string(readTestFile(t, root, "docs/readme.txt")); got != "hello" {
		t.Fatalf("restored readme = %q", got)
	}
	if got := string(readTestFile(t, root, "docs/new.txt")); got != "new" {
		t.Fatalf("restore deleted an extra file: %q", got)
	}
	if got := string(readTestFile(t, root, "docs/notes.md")); got != "notes" {
		t.Fatalf("unchanged file changed: %q", got)
	}

	// A new snapshot after restore proves restore is a new local state, not a
	// mutation of the old manifest.
	c, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatalf("CreateAuto after restore: %v", err)
	}
	diffs, err = s.Compare(a.ID, c.ID)
	if err != nil {
		t.Fatalf("Compare after restore: %v", err)
	}
	for _, d := range diffs {
		if d.Status == DiffUnchanged {
			continue
		}
		if d.Path != "docs/new.txt" || d.Status != DiffAdded {
			t.Errorf("unexpected diff after restore: %+v", d)
		}
	}
	if _, err := s.Open(a.ID); err != nil {
		t.Fatalf("old snapshot mutated or unreadable: %v", err)
	}
}

func TestSnapshotRestartAndIndexRecovery(t *testing.T) {
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "a.txt", []byte("alpha"))
	a, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	state := s.stateDir
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAuto(context.Background()); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("closed create err = %v", err)
	}

	reopened, err := NewStore(Options{RootPath: root, StateDir: state})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if len(reopened.List()) != 1 {
		t.Fatalf("list after reopen = %+v", reopened.List())
	}
	snap, err := reopened.Open(a.ID)
	if err != nil {
		t.Fatalf("open after reopen: %v", err)
	}
	for _, e := range snap.Entries {
		if e.Kind == EntryFile && !reopened.hasBlob(e.BlobID) {
			t.Fatalf("manifest references missing blob %s after restart", e.BlobID)
		}
	}

	// A crash between the manifest and index rename leaves a valid manifest.
	if err := os.Remove(filepath.Join(state, "index.json")); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := NewStore(Options{RootPath: root, StateDir: state})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	defer rebuilt.Close()
	if len(rebuilt.List()) != 1 || rebuilt.List()[0].ID != a.ID {
		t.Fatalf("rebuilt list = %+v", rebuilt.List())
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := rebuilt.Preview(context.Background(), a.ID, []string{"a.txt"})
	if err != nil {
		t.Fatalf("preview after rebuild: %v", err)
	}
	if _, err := rebuilt.Restore(context.Background(), plan, RestoreOptions{Overwrite: true}); err != nil {
		t.Fatalf("restore after rebuild: %v", err)
	}
	if got := string(readTestFile(t, root, "a.txt")); got != "alpha" {
		t.Fatalf("restored = %q", got)
	}
}

func TestStateInsideRootAndInvalidPaths(t *testing.T) {
	root := t.TempDir()
	_, err := NewStore(Options{RootPath: root, StateDir: filepath.Join(root, ".history")})
	if !errors.Is(err, ErrStateInsideRoot) {
		t.Fatalf("inside state err = %v", err)
	}
	for _, bad := range []string{"", "/abs", "../x", "a/../../b", "a\\..\\b", "a\x00b"} {
		if _, err := cleanRel(bad); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("cleanRel(%q) err = %v", bad, err)
		}
	}
	for _, good := range []string{"a", "a/b", "a b/c.txt"} {
		if got, err := cleanRel(good); err != nil || got != good {
			t.Errorf("cleanRel(%q) = %q, %v", good, got, err)
		}
	}
}

func TestCorruptManifestIsRejected(t *testing.T) {
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "a.txt", []byte("alpha"))
	a, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	state := s.stateDir
	manifest := s.snapshotPath(a.ID)
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`"path": "a.txt"`), []byte(`"path": "../escape"`), 1)
	if err := os.WriteFile(manifest, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(Options{RootPath: root, StateDir: state}); !errors.Is(err, ErrCorruptSnapshot) {
		t.Fatalf("corrupt manifest err = %v, want ErrCorruptSnapshot", err)
	}
}

func TestRestartRejectsMissingBlob(t *testing.T) {
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "a.txt", []byte("alpha"))
	a, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	state := s.stateDir
	var blob string
	for _, e := range a.Entries {
		if e.Path == "a.txt" {
			blob = e.BlobID
		}
	}
	if err := os.Remove(filepath.Join(s.blobDir, blob[:2], blob)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(Options{RootPath: root, StateDir: state}); !errors.Is(err, ErrCorruptSnapshot) {
		t.Fatalf("missing blob restart = %v, want ErrCorruptSnapshot", err)
	}
}

func TestBackslashNameSkipped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("backslash is a path separator on Windows")
	}
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "ok.txt", []byte("ok"))
	writeTestFile(t, root, `back\slash.txt`, []byte("backslash"))
	a, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range a.Entries {
		if e.Path == `back\slash.txt` {
			t.Fatalf("backslash path entered manifest: %+v", a.Entries)
		}
	}
	state := s.stateDir
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(Options{RootPath: root, StateDir: state})
	if err != nil {
		t.Fatalf("reopen after backslash skip: %v", err)
	}
	defer reopened.Close()
	if _, err := reopened.Open(a.ID); err != nil {
		t.Fatalf("open after backslash skip: %v", err)
	}
}

func TestFilterExcludesPaths(t *testing.T) {
	s, root := newTestStore(t, func(rel string, _ bool) bool { return rel != "skip.txt" })
	writeTestFile(t, root, "keep.txt", []byte("keep"))
	writeTestFile(t, root, "skip.txt", []byte("skip"))
	a, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range a.Entries {
		if e.Path == "skip.txt" {
			t.Fatalf("filtered path in snapshot: %+v", a.Entries)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "skip.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Preview(context.Background(), a.ID, []string{"skip.txt"}); !errors.Is(err, ErrPathNotFound) {
		t.Fatalf("filtered preview err = %v", err)
	}
}
