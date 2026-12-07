package history

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPreviewAndRestoreHonorCurrentFilter(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "secret.txt", []byte("secret"))
	writeTestFile(t, root, "keep.txt", []byte("keep"))
	snap, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	oldPlan, err := s.Preview(ctx, snap.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "secret.txt")); err != nil {
		t.Fatal(err)
	}
	s.filter = func(rel string, isDir bool) bool { return rel != "secret.txt" }
	if _, err := s.Preview(ctx, snap.ID, []string{"secret.txt"}); !errors.Is(err, ErrPathNotFound) {
		t.Fatalf("excluded preview = %v, want ErrPathNotFound", err)
	}
	plan, err := s.Preview(ctx, snap.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range plan.Changes {
		if change.Path == "secret.txt" {
			t.Fatal("excluded path appeared in the filtered restore plan")
		}
	}
	if _, err := s.Restore(ctx, oldPlan, RestoreOptions{Overwrite: true}); !errors.Is(err, ErrRestoreConflict) {
		t.Fatalf("stale filtered restore = %v, want ErrRestoreConflict", err)
	}
	if _, err := os.Stat(filepath.Join(root, "secret.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("excluded path was written: %v", err)
	}
}

func TestFolderRestorePreviewAndExtras(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "folder/a.txt", []byte("a1"))
	writeTestFile(t, root, "folder/sub/b.txt", []byte("b1"))
	if err := os.MkdirAll(filepath.Join(root, "folder", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "folder/a.txt", []byte("a2"))
	if err := os.Remove(filepath.Join(root, "folder", "sub", "b.txt")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "folder/new.txt", []byte("new"))
	if err := os.Remove(filepath.Join(root, "folder", "empty")); err != nil {
		t.Fatal(err)
	}

	plan, err := s.Preview(ctx, a.ID, []string{"folder"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Conflicts != 1 || plan.Creates != 2 || plan.Extras != 1 {
		t.Fatalf("plan counts = %+v", plan)
	}
	actions := make(map[string]RestoreAction)
	for _, ch := range plan.Changes {
		actions[ch.Path] = ch.Action
	}
	want := map[string]RestoreAction{
		"folder":           RestoreSkip,
		"folder/a.txt":     RestoreConflict,
		"folder/new.txt":   RestoreExtra,
		"folder/sub":       RestoreSkip,
		"folder/sub/b.txt": RestoreCreate,
		"folder/empty":     RestoreMkdir,
	}
	for p, action := range want {
		if actions[p] != action {
			t.Errorf("%s action = %v, want %v", p, actions[p], action)
		}
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); !errors.Is(err, ErrRestoreConflict) {
		t.Fatalf("restore without overwrite = %v", err)
	}
	if got := string(readTestFile(t, root, "folder/a.txt")); got != "a2" {
		t.Fatalf("conflicting restore wrote content: %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "folder", "sub", "b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("conflicting restore created b.txt: %v", err)
	}

	result, err := s.Restore(ctx, plan, RestoreOptions{Overwrite: true})
	if err != nil {
		t.Fatalf("restore overwrite: %v", err)
	}
	if got := string(readTestFile(t, root, "folder/a.txt")); got != "a1" {
		t.Fatalf("a.txt = %q", got)
	}
	if got := string(readTestFile(t, root, "folder/sub/b.txt")); got != "b1" {
		t.Fatalf("b.txt = %q", got)
	}
	if got := string(readTestFile(t, root, "folder/new.txt")); got != "new" {
		t.Fatalf("extra file changed: %q", got)
	}
	if info, err := os.Stat(filepath.Join(root, "folder", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty directory not restored: %v", err)
	}
	if len(result.Written) != 3 { // a.txt, b.txt, empty
		t.Fatalf("written = %+v", result.Written)
	}
	if len(result.Extras) != 1 || result.Extras[0] != "folder/new.txt" {
		t.Fatalf("extras = %+v", result.Extras)
	}
}

func TestRestoreFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose POSIX file modes")
	}
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "mode.txt", []byte("same"))
	if err := os.Chmod(filepath.Join(root, "mode.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "mode.txt"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Preview(ctx, a.ID, []string{"mode.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Conflicts != 1 {
		t.Fatalf("mode preview = %+v", plan)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); !errors.Is(err, ErrRestoreConflict) {
		t.Fatalf("mode restore without overwrite = %v", err)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{Overwrite: true}); err != nil {
		t.Fatalf("mode restore: %v", err)
	}
	info, err := os.Stat(filepath.Join(root, "mode.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %o, want 644", info.Mode().Perm())
	}
}

func TestTypeConflictWritesNothing(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "a.txt", []byte("a"))
	writeTestFile(t, root, "b.txt", []byte("b"))
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "a.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Preview(ctx, a.ID, []string{"a.txt", "b.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Conflicts != 1 || plan.Creates != 1 {
		t.Fatalf("plan = %+v", plan)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{Overwrite: true}); !errors.Is(err, ErrRestoreConflict) {
		t.Fatalf("type conflict restore = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("type conflict wrote another file: %v", err)
	}
}

func TestRestoreStaleCreate(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "a.txt", []byte("snapshot"))
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Preview(ctx, a.ID, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "a.txt", []byte("newer"))
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); !errors.Is(err, ErrRestoreConflict) {
		t.Fatalf("stale create = %v", err)
	}
	if got := string(readTestFile(t, root, "a.txt")); got != "newer" {
		t.Fatalf("stale create overwrote: %q", got)
	}
}

func TestPreviewInvalidPath(t *testing.T) {
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "a.txt", []byte("a"))
	a, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Preview(context.Background(), a.ID, []string{"../escape"}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("invalid preview = %v", err)
	}
}

func TestMalformedRestorePlanRejected(t *testing.T) {
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "a.txt", []byte("a"))
	a, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	plan := RestorePlan{SnapshotID: a.ID, Changes: []RestoreChange{{
		Path: "a.txt", Action: RestoreCreate,
	}}}
	if _, err := s.Restore(context.Background(), plan, RestoreOptions{}); !errors.Is(err, ErrCorruptSnapshot) {
		t.Fatalf("malformed plan = %v, want ErrCorruptSnapshot", err)
	}
}

func TestSnapshotIDTraversalRejected(t *testing.T) {
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "a.txt", []byte("a"))
	if _, err := s.Open("../../etc/passwd"); !errors.Is(err, ErrSnapshotNotFound) {
		t.Fatalf("traversal open = %v", err)
	}
	if _, err := s.Preview(context.Background(), "../../etc/passwd", []string{"a.txt"}); !errors.Is(err, ErrSnapshotNotFound) {
		t.Fatalf("traversal preview = %v", err)
	}
}

func TestRestoreStalePreviewAndMissingBlob(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "a.txt", []byte("one"))
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "a.txt", []byte("two"))
	plan, err := s.Preview(ctx, a.ID, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Conflicts != 1 {
		t.Fatalf("plan = %+v", plan)
	}
	writeTestFile(t, root, "a.txt", []byte("three"))
	if _, err := s.Restore(ctx, plan, RestoreOptions{Overwrite: true}); !errors.Is(err, ErrRestoreConflict) {
		t.Fatalf("stale restore = %v, want ErrRestoreConflict", err)
	}
	if got := string(readTestFile(t, root, "a.txt")); got != "three" {
		t.Fatalf("stale restore wrote %q", got)
	}

	// A missing blob fails before any destination is written.
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	var entry Entry
	snap, err := s.Open(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range snap.Entries {
		if e.Path == "a.txt" {
			entry = e
		}
	}
	if err := os.Remove(filepath.Join(s.blobDir, entry.BlobID[:2], entry.BlobID)); err != nil {
		t.Fatal(err)
	}
	plan, err = s.Preview(ctx, a.ID, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); !errors.Is(err, ErrBlobMissing) {
		t.Fatalf("missing blob restore = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing blob restore created destination: %v", err)
	}
}

func TestRetentionProtectsReferencedAndPendingBlobs(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "a.txt", []byte("alpha"))
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatal("snapshot IDs collided")
	}
	s.retention = Retention{KeepAutomatic: 1, KeepManual: true}
	res, err := s.Prune(ctx, PruneOptions{})
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if res.RemovedSnapshots != 1 {
		t.Fatalf("removed snapshots = %d, want 1", res.RemovedSnapshots)
	}
	if len(s.List()) != 1 || s.List()[0].ID != b.ID {
		t.Fatalf("kept = %+v", s.List())
	}
	if _, err := s.Open(a.ID); !errors.Is(err, ErrSnapshotNotFound) {
		t.Fatalf("removed snapshot open = %v", err)
	}
	var entry Entry
	snap, err := s.Open(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range snap.Entries {
		if e.Path == "a.txt" {
			entry = e
		}
	}
	if !s.hasBlob(entry.BlobID) {
		t.Fatal("blob referenced by retained snapshot was collected")
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Preview(ctx, b.ID, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{Overwrite: true}); err != nil {
		t.Fatalf("restore after prune: %v", err)
	}
	if got := string(readTestFile(t, root, "a.txt")); got != "alpha" {
		t.Fatalf("restored = %q", got)
	}

	// Manual snapshots survive automatic pruning.
	writeTestFile(t, root, "manual.txt", []byte("manual"))
	m, err := s.CreateManual(ctx, "keep me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prune(ctx, PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, meta := range s.List() {
		if meta.ID == m.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("manual snapshot pruned: %+v", s.List())
	}

	// A protected blob survives even when no manifest references it, then is
	// collected when the pending work is gone.
	writeTestFile(t, root, "pending.txt", []byte("pending conflict"))
	p, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var pendingBlob string
	psnap, err := s.Open(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range psnap.Entries {
		if e.Path == "pending.txt" {
			pendingBlob = e.BlobID
		}
	}
	s.retention = Retention{KeepAutomatic: 0, KeepManual: false}
	if _, err = s.Prune(ctx, PruneOptions{ProtectedBlobs: []string{pendingBlob}}); err != nil {
		t.Fatalf("protected prune: %v", err)
	}
	if !s.hasBlob(pendingBlob) {
		t.Fatal("protected blob was collected")
	}
	if len(s.List()) != 0 {
		t.Fatalf("snapshots remain: %+v", s.List())
	}
	res, err = s.Prune(ctx, PruneOptions{})
	if err != nil {
		t.Fatalf("final prune: %v", err)
	}
	if s.hasBlob(pendingBlob) {
		t.Fatal("unprotected blob survived")
	}
	if res.RemovedBlobs == 0 {
		t.Fatalf("expected a removed blob, got %+v", res)
	}
}

func TestWholeSnapshotPreviewLeavesExtras(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "a.txt", []byte("a"))
	writeTestFile(t, root, "docs/b.txt", []byte("b"))
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, "new.txt", []byte("new"))
	writeTestFile(t, root, "docs/new.txt", []byte("new"))
	plan, err := s.Preview(ctx, a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Extras != 2 || plan.Conflicts != 0 || plan.Creates != 0 {
		t.Fatalf("whole preview = %+v", plan)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); err != nil {
		t.Fatalf("whole restore: %v", err)
	}
	for _, rel := range []string{"new.txt", "docs/new.txt"} {
		if got := string(readTestFile(t, root, rel)); got != "new" {
			t.Fatalf("%s = %q", rel, got)
		}
	}
}

func TestPreviewBlobIDsProtectPendingRestore(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "a.txt", []byte("alpha"))
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Preview(ctx, a.ID, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	ids := plan.BlobIDs()
	if len(ids) != 1 {
		t.Fatalf("blob ids = %v", ids)
	}
	s.retention = Retention{KeepAutomatic: 0, KeepManual: false}
	if _, err := s.Prune(ctx, PruneOptions{
		ProtectedBlobs: ids, ProtectedSnapshots: []string{plan.SnapshotID},
	}); err != nil {
		t.Fatalf("prune with pending plan: %v", err)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); err != nil {
		t.Fatalf("restore pending plan: %v", err)
	}
	if got := string(readTestFile(t, root, "a.txt")); got != "alpha" {
		t.Fatalf("restored = %q", got)
	}
}

func TestRestoreRejectsSymlinkParent(t *testing.T) {
	s, root := newTestStore(t, nil)
	ctx := context.Background()
	writeTestFile(t, root, "dir/file.txt", []byte("safe"))
	a, err := s.CreateAuto(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(root, "dir")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	plan, err := s.Preview(ctx, a.ID, []string{"dir/file.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(ctx, plan, RestoreOptions{}); !errors.Is(err, ErrRestoreConflict) {
		t.Fatalf("symlink parent restore = %v, want ErrRestoreConflict", err)
	}
	if _, err := os.Stat(filepath.Join(root, "other", "file.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore wrote through symlink: %v", err)
	}
}

func TestStateSymlinkInsideRootRejected(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, ".state")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "state-link")
	if err := os.Symlink(inside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := NewStore(Options{RootPath: root, StateDir: link}); !errors.Is(err, ErrStateInsideRoot) {
		t.Fatalf("state symlink err = %v", err)
	}
}

func TestEmptyFileAndTotalBytes(t *testing.T) {
	s, root := newTestStore(t, nil)
	writeTestFile(t, root, "empty", nil)
	writeTestFile(t, root, "data", []byte("12345"))
	snap, err := s.CreateAuto(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.TotalBytes != 5 {
		t.Fatalf("total bytes = %d", snap.TotalBytes)
	}
	var empty Entry
	for _, e := range snap.Entries {
		if e.Path == "empty" {
			empty = e
		}
	}
	if empty.Size != 0 || empty.BlobID == "" {
		t.Fatalf("empty entry = %+v", empty)
	}
	if !s.hasBlob(empty.BlobID) {
		t.Fatal("empty blob missing")
	}
	if err := os.Remove(filepath.Join(root, "empty")); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Preview(context.Background(), snap.ID, []string{"empty"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(context.Background(), plan, RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "empty")); err != nil || !bytes.Equal(data, nil) {
		t.Fatalf("empty restore = %q, %v", data, err)
	}
}
