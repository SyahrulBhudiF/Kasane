package sync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

func TestStateRelativeAcrossWindowsVolumes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("different-volume paths are a Windows behavior")
	}
	rel, err := stateRelative(`D:\project`, `C:\Users\user\AppData\Roaming\kasane\sync`)
	if err != nil {
		t.Fatalf("stateRelative across volumes: %v", err)
	}
	if rel != "" {
		t.Fatalf("stateRelative across volumes = %q, want outside the root", rel)
	}
}

func newTestWatcher(t *testing.T, root string, opts Options) *Watcher {
	t.Helper()
	if opts.RootID == "" {
		id, err := NewRootID()
		if err != nil {
			t.Fatal(err)
		}
		opts.RootID = id
	}
	opts.Path = root
	if opts.Debounce == 0 {
		opts.Debounce = 10 * time.Millisecond
	}
	if opts.RepairDelay == 0 {
		opts.RepairDelay = 20 * time.Millisecond
	}
	if opts.HealthInterval == 0 {
		opts.HealthInterval = 50 * time.Millisecond
	}
	if opts.QueueSize == 0 {
		opts.QueueSize = 64
	}
	if opts.MaxPending == 0 {
		opts.MaxPending = 128
	}
	w, err := NewWatcher(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// tempDir retries removal because fsnotify's Windows backend may release its
// directory handle shortly after Watcher.Close returns.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "kasane-watcher-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deadline := time.Now().Add(2 * time.Second)
		for {
			err := os.RemoveAll(dir)
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				if runtime.GOOS == "windows" {
					// fsnotify may retain the directory handle until process
					// exit; the behavior assertions already ran.
					t.Logf("leaving watcher temp dir: %v", err)
					return
				}
				t.Errorf("remove watcher temp dir: %v", err)
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	})
	return dir
}

func startTestWatcher(t *testing.T, w *Watcher) {
	t.Helper()
	if err := w.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func nextBatch(t *testing.T, w *Watcher, timeout time.Duration) Batch {
	t.Helper()
	select {
	case batch, ok := <-w.Batches():
		if !ok {
			t.Fatal("batch channel closed")
		}
		return batch
	case <-time.After(timeout):
		t.Fatal("timed out waiting for a batch")
		return Batch{}
	}
}

type observed struct {
	upserts     map[string]Entry
	removals    map[string]RemovalReason
	full        map[string]Entry
	problems    []Problem
	unavailable bool
}

func (o *observed) add(batch Batch) {
	if o.upserts == nil {
		o.upserts = make(map[string]Entry)
		o.removals = make(map[string]RemovalReason)
		o.full = make(map[string]Entry)
	}
	for _, entry := range batch.Entries {
		o.full[entry.RelPath] = entry
		o.upserts[entry.RelPath] = entry
	}
	for _, entry := range batch.Upserts {
		o.upserts[entry.RelPath] = entry
	}
	for _, removal := range batch.Removals {
		o.removals[removal.RelPath] = removal.Reason
	}
	o.problems = append(o.problems, batch.Problems...)
	if batch.State == StateUnavailable {
		o.unavailable = true
	}
}

func waitObserved(t *testing.T, w *Watcher, timeout time.Duration, ready func(observed) bool) observed {
	t.Helper()
	var o observed
	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timed out; observed %+v", o)
		}
		select {
		case batch, ok := <-w.Batches():
			if !ok {
				t.Fatal("batch channel closed")
			}
			o.add(batch)
			if ready(o) {
				return o
			}
		case <-time.After(remaining):
			t.Fatalf("timed out; observed %+v", o)
		}
	}
}

func writePath(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func batchHasProblem(batch Batch, rel string, kind ProblemKind) bool {
	for _, problem := range batch.Problems {
		if problem.RelPath == rel && problem.Kind == kind {
			return true
		}
	}
	return false
}

func TestWatcherInitialSnapshot(t *testing.T) {
	dir := tempDir(t)
	writePath(t, dir, "a.txt", "a")
	writePath(t, dir, "dir/b.txt", "bb")
	writePath(t, dir, ".env", "env")
	writePath(t, dir, "日本語.txt", "jp")

	w := newTestWatcher(t, dir, Options{})
	startTestWatcher(t, w)
	first := nextBatch(t, w, 3*time.Second)
	if !first.Full || first.State != StateComplete {
		t.Fatalf("initial batch = %+v, want full complete", first)
	}
	entries := make(map[string]Entry)
	for _, entry := range first.Entries {
		entries[entry.RelPath] = entry
	}
	for _, rel := range []string{"a.txt", "dir", "dir/b.txt", ".env", "日本語.txt"} {
		if _, ok := entries[rel]; !ok {
			t.Errorf("initial snapshot missing %q", rel)
		}
	}
	if info := w.Info(); info.ID == "" || info.Path == "" {
		t.Errorf("root info = %+v", info)
	}
}

func TestWatcherDetectsChanges(t *testing.T) {
	dir := tempDir(t)
	w := newTestWatcher(t, dir, Options{})
	startTestWatcher(t, w)
	first := nextBatch(t, w, 3*time.Second)
	if !first.Full || len(first.Entries) != 0 {
		t.Fatalf("initial batch = %+v, want empty full snapshot", first)
	}

	writePath(t, dir, "a.txt", "one")
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		entry, ok := o.upserts["a.txt"]
		return ok && entry.Size == 3
	})

	writePath(t, dir, "a.txt", "two!")
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		entry, ok := o.upserts["a.txt"]
		return ok && entry.Size == 4
	})

	writePath(t, dir, "b.txt", "old")
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		entry, ok := o.upserts["b.txt"]
		return ok && entry.Size == 3
	})

	writePath(t, dir, "b.txt.tmp", "new-content")
	if err := os.Rename(filepath.Join(dir, "b.txt.tmp"), filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal(err)
	}
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		entry, ok := o.upserts["b.txt"]
		return ok && entry.Size == 11
	})

	if err := os.Rename(filepath.Join(dir, "b.txt"), filepath.Join(dir, "c.txt")); err != nil {
		t.Fatal(err)
	}
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		entry, ok := o.upserts["c.txt"]
		return ok && entry.Size == 11 && o.removals["b.txt"] == RemovedDeleted
	})

	if err := os.Remove(filepath.Join(dir, "c.txt")); err != nil {
		t.Fatal(err)
	}
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		return o.removals["c.txt"] == RemovedDeleted
	})
}

func TestWatcherExcludedPath(t *testing.T) {
	dir := tempDir(t)
	writePath(t, dir, "keep/file.txt", "keep")
	writePath(t, dir, "ignored/file.txt", "ignore")

	w := newTestWatcher(t, dir, Options{Rules: Rules{Exclude: []string{"ignored/**"}}})
	startTestWatcher(t, w)
	first := nextBatch(t, w, 3*time.Second)
	if !first.Full {
		t.Fatalf("initial batch = %+v, want full", first)
	}
	entries := make(map[string]Entry)
	for _, entry := range first.Entries {
		entries[entry.RelPath] = entry
	}
	if _, ok := entries["keep/file.txt"]; !ok {
		t.Error("included file missing")
	}
	if _, ok := entries["ignored/file.txt"]; ok {
		t.Error("excluded file was scanned")
	}

	writePath(t, dir, "ignored/file.txt", "changed")
	if err := w.Rescan(); err != nil {
		t.Fatal(err)
	}
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		_, full := o.full["keep/file.txt"]
		_, ignored := o.full["ignored/file.txt"]
		return full && !ignored
	})

	if err := w.SetRules(Rules{Exclude: []string{"ignored/**", "keep/**"}}); err != nil {
		t.Fatal(err)
	}
	o := waitObserved(t, w, 5*time.Second, func(o observed) bool {
		return o.removals["keep/file.txt"] == RemovedExcluded
	})
	if o.removals["keep/file.txt"] == RemovedDeleted {
		t.Fatal("exclusion must not become a confirmed deletion")
	}
}

func TestWatcherRootUnavailableAndRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows denies renaming an open watched root")
	}
	dir := tempDir(t)
	writePath(t, dir, "file.txt", "data")
	moved := dir + "-moved"
	defer func() {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			_ = os.Rename(moved, dir)
		}
	}()

	w := newTestWatcher(t, dir, Options{})
	startTestWatcher(t, w)
	first := nextBatch(t, w, 3*time.Second)
	if !first.Full {
		t.Fatalf("initial batch = %+v, want full", first)
	}

	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	o := waitObserved(t, w, 5*time.Second, func(o observed) bool { return o.unavailable })
	if _, ok := o.removals["file.txt"]; ok {
		t.Error("unavailable root must not produce removals")
	}

	if err := os.Rename(moved, dir); err != nil {
		t.Fatal(err)
	}
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		entry, ok := o.full["file.txt"]
		return ok && entry.Size == 4
	})
}

func TestWatcherRepairAfterOverflow(t *testing.T) {
	dir := tempDir(t)
	w := newTestWatcher(t, dir, Options{})
	startTestWatcher(t, w)
	nextBatch(t, w, 3*time.Second)

	writePath(t, dir, "a.txt", "data")
	w.handleWatchError(fsnotify.ErrEventOverflow)
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		entry, ok := o.full["a.txt"]
		return ok && entry.Size == 4
	})
}

func TestWatcherIncludeRulesApplyToEvents(t *testing.T) {
	dir := tempDir(t)
	writePath(t, dir, "docs/a.txt", "a")
	writePath(t, dir, "other/b.txt", "b")

	w := newTestWatcher(t, dir, Options{Rules: Rules{Include: []string{"docs/**"}}})
	startTestWatcher(t, w)
	first := nextBatch(t, w, 3*time.Second)
	if !first.Full {
		t.Fatalf("initial batch = %+v, want full", first)
	}
	for _, entry := range first.Entries {
		if entry.RelPath == "other/b.txt" {
			t.Fatal("initial scan included a file outside the include rules")
		}
	}

	writePath(t, dir, "other/b.txt", "changed")
	time.Sleep(100 * time.Millisecond)
	if err := w.Rescan(); err != nil {
		t.Fatal(err)
	}
	o := waitObserved(t, w, 5*time.Second, func(o observed) bool {
		return len(o.full) > 0
	})
	if _, ok := o.removals["other/b.txt"]; ok {
		t.Error("a non-included file entered the inventory and was removed")
	}
	if _, ok := o.full["other/b.txt"]; ok {
		t.Error("a non-included file appeared in the snapshot")
	}
}

func TestWatcherBurstConverges(t *testing.T) {
	dir := tempDir(t)
	w := newTestWatcher(t, dir, Options{MaxPending: 2})
	startTestWatcher(t, w)
	nextBatch(t, w, 3*time.Second)

	const count = 20
	for i := 0; i < count; i++ {
		writePath(t, dir, fmt.Sprintf("f%02d.txt", i), "x")
	}
	if err := w.Rescan(); err != nil {
		t.Fatal(err)
	}
	waitObserved(t, w, 5*time.Second, func(o observed) bool {
		return len(o.full) >= count
	})
}

func TestWatcherInitialPartial(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod semantics differ on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read a 000 directory")
	}
	dir := tempDir(t)
	writePath(t, dir, "locked/secret.txt", "secret")
	if err := os.Chmod(filepath.Join(dir, "locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "locked"), 0o755) })

	w := newTestWatcher(t, dir, Options{})
	startTestWatcher(t, w)
	batch := nextBatch(t, w, 3*time.Second)
	if batch.Full {
		t.Errorf("partial scan claimed to be a full snapshot: %+v", batch)
	}
	if batch.State != StatePartial {
		t.Errorf("state = %v, want StatePartial", batch.State)
	}
	if !batchHasProblem(batch, "locked", ProblemUnreadable) {
		t.Errorf("missing unreadable problem: %+v", batch.Problems)
	}
}

func TestWatcherLifecycle(t *testing.T) {
	dir := tempDir(t)
	w := newTestWatcher(t, dir, Options{})
	if err := w.Rescan(); !errors.Is(err, ErrNotStarted) {
		t.Fatalf("Rescan before Start = %v, want ErrNotStarted", err)
	}
	startTestWatcher(t, w)
	if err := w.Start(context.Background()); !errors.Is(err, ErrAlreadyStarted) {
		t.Fatalf("second Start = %v, want ErrAlreadyStarted", err)
	}
	if err := w.SetRules(Rules{Exclude: []string{"cache"}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Start(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Start after Close = %v, want ErrClosed", err)
	}
	if err := w.Rescan(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Rescan after Close = %v, want ErrClosed", err)
	}
	if err := w.SetRules(Rules{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("SetRules after Close = %v, want ErrClosed", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
}

func TestWatcherRestartFromConfig(t *testing.T) {
	dir := tempDir(t)
	writePath(t, dir, "keep.txt", "keep")
	rules := Rules{Exclude: []string{"cache/**"}}
	id, err := NewRootID()
	if err != nil {
		t.Fatal(err)
	}
	w := newTestWatcher(t, dir, Options{RootID: id, Rules: rules})
	startTestWatcher(t, w)
	first := nextBatch(t, w, 3*time.Second)
	if !first.Full {
		t.Fatalf("initial batch = %+v, want full", first)
	}
	info := w.Info()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(tempDir(t), "config.json")
	cfg := Config{
		Version: ConfigVersion,
		Roots: []RootConfig{{
			ID:          info.ID,
			Path:        dir,
			Fingerprint: info.Fingerprint,
			Rules:       rules,
		}},
	}
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	root := loaded.Roots[0]
	w2 := newTestWatcher(t, dir, Options{
		RootID:      root.ID,
		Fingerprint: root.Fingerprint,
		Rules:       root.Rules,
	})
	startTestWatcher(t, w2)
	second := nextBatch(t, w2, 3*time.Second)
	if !second.Full {
		t.Fatalf("restart batch = %+v, want full", second)
	}
	found := false
	for _, entry := range second.Entries {
		if entry.RelPath == "keep.txt" {
			found = true
		}
	}
	if !found {
		t.Error("restart snapshot lost keep.txt")
	}
}
