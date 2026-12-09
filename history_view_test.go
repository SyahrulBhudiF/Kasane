package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/history"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

func writeHistoryFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func historyTestApp(t *testing.T, root string, seed func(*app)) (*app, *ui.Tester) {
	t.Helper()
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: fixture.New(fixture.Options{})}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.synced = syncedFolder{path: root}
	if seed != nil {
		seed(a)
	}
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	view.Resize(1000, 1200)
	if err := view.Click("History"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "history")
	view.Frame()
	return a, view
}

func seedHistory(t *testing.T, a *app, mutate func()) {
	t.Helper()
	ctx := context.Background()
	opts, err := a.localHistoryOptions(a.synced.path, "", "")
	if err != nil {
		t.Fatal(err)
	}
	store, err := history.NewStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAuto(ctx); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	mutate()
	if _, err := store.CreateManual(ctx, "after edits"); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryCompareAndDeletedFileRestore(t *testing.T) {
	root := t.TempDir()
	writeHistoryFile(t, root, "notes.txt", "one")
	writeHistoryFile(t, root, "docs/readme.md", "hello")
	a, view := historyTestApp(t, root, func(a *app) {
		seedHistory(t, a, func() {
			writeHistoryFile(t, root, "notes.txt", "two")
			if err := os.Remove(filepath.Join(root, "docs", "readme.md")); err != nil {
				t.Fatal(err)
			}
			writeHistoryFile(t, root, "new.txt", "new")
		})
	})
	if !view.HasText("after edits") || !view.HasText("Automatic") {
		t.Fatalf("missing snapshots: %q", view.Texts())
	}
	if err := view.Click("Compare with previous"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "compare")
	view.Frame()
	if !view.HasText("1 added · 1 modified · 1 removed") {
		t.Fatalf("missing comparison counts: %q", view.Texts())
	}
	clickWithScroll(t, view, "Diff")
	waitDone(t, a.hist.done, "diff")
	view.Frame()
	if !view.HasText("-hello") {
		t.Fatalf("missing removed-file diff: %q", view.Texts())
	}
	clickWithScroll(t, view, "Restore file")
	waitDone(t, a.hist.done, "restore preview")
	view.Frame()
	if !view.HasText("Restore docs/readme.md") || !view.HasText("1 to create · 0 to replace · 0 left unchanged") {
		t.Fatalf("missing restore preview: %q", view.Texts())
	}
	if err := view.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "readme.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled restore wrote a file: %v", err)
	}
	clickWithScroll(t, view, "Restore file")
	waitDone(t, a.hist.done, "restore preview")
	view.Frame()
	if err := view.Click("Restore"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "restore")
	view.Frame()
	if data, err := os.ReadFile(filepath.Join(root, "docs", "readme.md")); err != nil || string(data) != "hello" {
		t.Fatalf("restored file = %q, %v", data, err)
	}
	if len(a.hist.snapshots) < 4 {
		t.Fatalf("restore did not record safety and follow-up snapshots: %+v", a.hist.snapshots)
	}
	a.mu.Lock()
	last := ""
	if len(a.activities) != 0 {
		last = a.activities[len(a.activities)-1].text
	}
	a.mu.Unlock()
	if !strings.Contains(last, "Restored 1 paths from docs/readme.md.") {
		t.Fatalf("missing restore activity: %q", last)
	}
	if err := view.Click("Snapshot name"); err != nil {
		t.Fatal(err)
	}
	view.Type("before release")
	if err := view.Click("Snapshot now"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "manual snapshot")
	view.Frame()
	if !view.HasText("before release") {
		t.Fatalf("missing named snapshot: %q", view.Texts())
	}
}

func TestRestoreFilterMatch(t *testing.T) {
	cases := []struct {
		action history.RestoreAction
		filter string
		want   bool
	}{
		{history.RestoreConflict, "Changes", true},
		{history.RestoreCreate, "Changes", true},
		{history.RestoreSkip, "Changes", false},
		{history.RestoreExtra, "Changes", false},
		{history.RestoreConflict, "Replace", true},
		{history.RestoreCreate, "Replace", false},
		{history.RestoreMkdir, "Create", true},
		{history.RestoreConflict, "Create", false},
		{history.RestoreSkip, "Unchanged", true},
		{history.RestoreExtra, "Unchanged", true},
		{history.RestoreConflict, "All", true},
	}
	for _, tc := range cases {
		if got := restoreFilterMatch(tc.action, tc.filter); got != tc.want {
			t.Errorf("restoreFilterMatch(%v, %q) = %v, want %v", tc.action, tc.filter, got, tc.want)
		}
	}
}

func TestRestorePreviewSearchAndVirtualization(t *testing.T) {
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	changes := make([]history.RestoreChange, 1000)
	for i := range changes {
		changes[i] = history.RestoreChange{
			Path:   fmt.Sprintf("folder/file-%04d.txt", i),
			Action: history.RestoreConflict,
			Reason: "current content differs from the snapshot",
		}
	}
	a.hist.restore = &history.RestorePlan{Changes: changes, Conflicts: len(changes)}
	a.hist.restoreLabel = "the whole snapshot"
	a.hist.restoreOpen = true
	a.ui.restoreOpen.Set(true)
	view := newTestView(a.view, 1000, 800)
	view.Frame()
	if !view.HasText("0 to create · 1000 to replace · 0 left unchanged") || !view.HasText("1000 paths") {
		t.Fatalf("missing restore summary: %q", view.Texts())
	}
	if view.HasText("folder/file-0999.txt") {
		t.Fatal("restore list built a row outside the viewport")
	}
	if err := view.Click("Search files"); err != nil {
		t.Fatal(err)
	}
	view.Type("file-0999")
	view.Frame()
	if !view.HasText("folder/file-0999.txt") || !view.HasText("Showing 1 of 1000 paths") {
		t.Fatalf("search did not narrow the restore list: %q", view.Texts())
	}
	a.hist.restoreQuery.Set("")
	view.Frame()
	if err := view.Click("Filter"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Unchanged"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("No files match this search.") || !view.HasText("Showing 0 of 1000 paths") {
		t.Fatalf("action filter did not narrow the restore list: %q", view.Texts())
	}
}

func TestHistoryBinaryCompareAndWholeSnapshotRestore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.bin"), []byte{0, 1, 2}, 0o600); err != nil {
		t.Fatal(err)
	}
	writeHistoryFile(t, root, "docs/a.txt", "a")
	writeHistoryFile(t, root, "docs/b.txt", "b")
	a, view := historyTestApp(t, root, func(a *app) {
		seedHistory(t, a, func() {
			if err := os.WriteFile(filepath.Join(root, "a.bin"), []byte{3, 4, 5}, 0o600); err != nil {
				t.Fatal(err)
			}
			writeHistoryFile(t, root, "docs/a.txt", "a2")
			if err := os.Remove(filepath.Join(root, "docs", "b.txt")); err != nil {
				t.Fatal(err)
			}
			writeHistoryFile(t, root, "docs/extra.txt", "extra")
		})
	})
	if err := view.Click("Compare with previous"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "compare")
	view.Frame()
	if !view.HasText("1 added · 2 modified · 1 removed") {
		t.Fatalf("missing comparison counts: %q", view.Texts())
	}
	clickWithScroll(t, view, "Diff")
	waitDone(t, a.hist.done, "binary diff")
	view.Frame()
	if !view.HasText("Binary content") {
		t.Fatalf("missing binary comparison note: %q", view.Texts())
	}
	oldest := a.hist.snapshots[len(a.hist.snapshots)-1]
	restoreLabel := "Restore " + snapshotShortLabel(oldest)
	if err := view.Click(restoreLabel); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "whole snapshot preview")
	view.Frame()
	if !view.HasText("Restore the whole snapshot") || !view.HasText("1 to create · 2 to replace · 1 left unchanged") {
		t.Fatalf("missing whole snapshot preview: %q", view.Texts())
	}
	if err := view.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "a.bin")); err != nil || string(data) != string([]byte{3, 4, 5}) {
		t.Fatalf("cancelled restore changed a.bin: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled restore created docs/b.txt: %v", err)
	}
	if err := view.Click(restoreLabel); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "whole snapshot preview")
	view.Frame()
	if err := view.Click("Restore and replace 2"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "whole snapshot restore")
	view.Frame()
	if data, err := os.ReadFile(filepath.Join(root, "a.bin")); err != nil || string(data) != string([]byte{0, 1, 2}) {
		t.Fatalf("restored a.bin = %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "docs", "a.txt")); err != nil || string(data) != "a" {
		t.Fatalf("restored docs/a.txt = %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "docs", "b.txt")); err != nil || string(data) != "b" {
		t.Fatalf("restored docs/b.txt = %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "docs", "extra.txt")); err != nil || string(data) != "extra" {
		t.Fatalf("restore removed an extra file: %q, %v", data, err)
	}
}

func TestHistoryRestoresDeletedFolder(t *testing.T) {
	root := t.TempDir()
	writeHistoryFile(t, root, "old/keep.txt", "old")
	writeHistoryFile(t, root, "docs/keep.txt", "keep")
	a, view := historyTestApp(t, root, func(a *app) {
		seedHistory(t, a, func() {
			if err := os.RemoveAll(filepath.Join(root, "old")); err != nil {
				t.Fatal(err)
			}
		})
	})
	if err := view.Click("Compare with previous"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "compare")
	view.Frame()
	if err := view.Click("Restore folder"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "folder preview")
	view.Frame()
	if !view.HasText("Restore old") || !view.HasText("2 to create") {
		t.Fatalf("missing folder preview: %q", view.Texts())
	}
	if err := view.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled folder restore wrote old/: %v", err)
	}
	if err := view.Click("Restore folder"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "folder preview")
	view.Frame()
	if err := view.Click("Restore"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.hist.done, "folder restore")
	view.Frame()
	if data, err := os.ReadFile(filepath.Join(root, "old", "keep.txt")); err != nil || string(data) != "old" {
		t.Fatalf("restored folder file = %q, %v", data, err)
	}
}

func TestHistoryKeyboardNavigation(t *testing.T) {
	root := t.TempDir()
	writeHistoryFile(t, root, "notes.txt", "one")
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: fixture.New(fixture.Options{})}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.synced = syncedFolder{path: root}
	seedHistory(t, a, func() {})
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	view.Resize(1000, 1200)
	found := false
	for range 8 {
		if view.Focused("History") {
			found = true
			break
		}
		view.Key(0, ui.KeyTab)
	}
	if !found {
		t.Fatal("History is not keyboard reachable")
	}
	view.Key(0, ui.KeyEnter)
	waitDone(t, a.hist.done, "keyboard history")
	view.Frame()
	if !view.HasText("Snapshots") {
		t.Fatalf("keyboard activation did not open history: %q", view.Texts())
	}
}
