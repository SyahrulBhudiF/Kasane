package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

// TestReleaseJourney is the fixture-side release scenario: connect, choose a
// root with exclusions, transfer both directions, restart, resolve an
// edit/edit conflict, take a named snapshot, restore a deleted file, and prove
// the restore does not replay stale writes. The live Drive and packaged
// macOS/Windows gates remain separate evidence in issue #13.
func TestReleaseJourney(t *testing.T) {
	ctx := context.Background()
	local := t.TempDir()
	writeJourneyFile(t, local, "notes/local.txt", []byte("local utf8"))
	writeJourneyFile(t, local, "nested/data.bin", []byte{0, 1, 2, 0xff})
	writeJourneyFile(t, local, "excluded/local.txt", []byte("excluded local"))

	p := fixture.New(fixture.Options{PageSize: 1, Capabilities: fixture.FullCapabilities()})
	notes, err := p.Create(ctx, "root", "notes", storage.KindFolder, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, "root", "nested", storage.KindFolder, nil); err != nil {
		t.Fatal(err)
	}
	excluded, err := p.Create(ctx, "root", "excluded", storage.KindFolder, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, excluded.ID, "remote-secret.txt", storage.KindFile, []byte("excluded remote")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, "root", "from-drive.bin", storage.KindFile, []byte{0xfe, 0, 9}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, "root", "untouched.txt", storage.KindFile, []byte("remote untouched")); err != nil {
		t.Fatal(err)
	}

	store := &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}
	a := testApp(t, store, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	view.Resize(1000, 1200)
	clickAndWait := func(target *app, label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		waitDone(t, target.folderDone, label)
		view.Frame()
	}
	clickAndWait(a, "Choose local folder")
	if err := view.Click("Choose files to leave out"); err != nil {
		t.Fatal(err)
	}
	a.addSkipPaths([]string{filepath.Join(local, "excluded")})
	view.Frame()
	clickAndWait(a, "Preview sync")
	if !view.HasText("Copy 2 files to Google Drive") || !view.HasText("Copy 2 files to this computer") {
		t.Fatalf("first preview = %q", view.Texts())
	}
	clickAndWait(a, "Transfer new files")
	waitAutoSnapshot(t, a)
	t.Log("fixture journey: connected, excluded, transferred 2 uploads and 2 downloads")

	requireLocalBytes(t, local, "notes/local.txt", []byte("local utf8"))
	requireLocalBytes(t, local, "nested/data.bin", []byte{0, 1, 2, 0xff})
	requireLocalBytes(t, local, "from-drive.bin", []byte{0xfe, 0, 9})
	requireLocalBytes(t, local, "untouched.txt", []byte("remote untouched"))
	if _, err := os.Stat(filepath.Join(local, "excluded", "remote-secret.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("excluded remote file appeared locally: %v", err)
	}
	notesPage, err := p.List(ctx, storage.ListRequest{Parent: notes.ID, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	var uploaded storage.Object
	for _, obj := range notesPage.Objects {
		if obj.Name == "local.txt" {
			uploaded = obj
		}
	}
	if uploaded.ID == "" {
		t.Fatal("local file did not upload")
	}
	requireJourneyRemoteBytes(t, p, uploaded.ID, []byte("local utf8"))
	excludedPage, err := p.List(ctx, storage.ListRequest{Parent: excluded.ID, PageSize: 10})
	if err != nil || len(excludedPage.Objects) != 1 || excludedPage.Objects[0].Name != "remote-secret.txt" {
		t.Fatalf("excluded remote folder changed: %+v, %v", excludedPage, err)
	}

	// Restart from the same profile. The saved folder and journal must be
	// reused, and a repeat preview must not create duplicate objects.
	restarted := newApp(appOptions{
		ManualPreview: true, ConfigPath: a.configPath, Store: store, Connector: &fakeConnector{provider: p}})
	restarted.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	restarted.start()
	waitDone(t, restarted.startupDone, "restarted connection")
	if restarted.synced.path != local || restarted.synced.pairID != a.synced.pairID || restarted.synced.exclude != "literal:excluded" {
		t.Fatalf("restarted folder = %+v, want %s/%s", restarted.synced, local, a.synced.pairID)
	}
	view = newTestView(restarted.view, 1000, 650)
	view.Resize(1000, 1200)
	clickAndWait(restarted, "Review again")
	if !view.HasText("No new files to transfer.") || view.HasText("Different copies of the same file") {
		t.Fatalf("repeat preview = %q", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	t.Log("fixture journey: restart reused the saved folder, rules, and journal")

	// Edit the same file on both sides against the last common revision.
	writeJourneyFile(t, local, "notes/local.txt", []byte("local edit"))
	notesPage, err = p.List(ctx, storage.ListRequest{Parent: notes.ID, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range notesPage.Objects {
		if obj.Name == "local.txt" {
			uploaded = obj
		}
	}
	if _, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: notes.ID, ID: uploaded.ID, Expected: uploaded.Revision,
			Precondition: storage.MustMatchRevision, Size: int64(len("remote edit")),
		},
		Content: strings.NewReader("remote edit"),
	}); err != nil {
		t.Fatal(err)
	}
	clickAndWait(restarted, "Review again")
	if !view.HasText("Different copies of the same file") || !view.HasText("Review different copies") {
		t.Fatalf("conflict was not offered: %q", view.Texts())
	}
	if err := view.Click("Review different copies"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("notes/local.txt"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("Keep both copies"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "conflict resolution", func() bool {
		view.Frame()
		return view.HasText("Conflict resolved. New transfers: 2.")
	})
	waitAutoSnapshot(t, restarted)
	requireLocalBytes(t, local, "notes/local.txt", []byte("local edit"))
	requireJourneyRemoteBytes(t, p, uploaded.ID, []byte("local edit"))
	entries, err := os.ReadDir(filepath.Join(local, "notes"))
	if err != nil {
		t.Fatal(err)
	}
	var copyName string
	for _, entry := range entries {
		if entry.Name() != "local.txt" {
			copyName = entry.Name()
		}
	}
	if copyName == "" {
		t.Fatal("keep both did not preserve the remote version")
	}
	requireLocalBytes(t, local, filepath.Join("notes", copyName), []byte("remote edit"))
	t.Log("fixture journey: edit/edit conflict kept both copies")

	// Delete a downloaded file, take a named snapshot, compare it with the
	// previous automatic snapshot, and restore the deleted file through History.
	if err := os.Remove(filepath.Join(local, "from-drive.bin")); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("History"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, restarted.hist.done, "history")
	view.Frame()
	if err := view.Click("Snapshot name"); err != nil {
		t.Fatal(err)
	}
	view.Type("release checkpoint")
	if err := view.Click("Snapshot now"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, restarted.hist.done, "manual snapshot")
	view.Frame()
	if !view.HasText("release checkpoint") {
		t.Fatalf("named snapshot missing: %q", view.Texts())
	}
	if err := view.Click("Compare with previous"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, restarted.hist.done, "compare")
	view.Frame()
	if !containsText(view.Texts(), "1 removed") {
		t.Fatalf("comparison did not report the deleted file: %q", view.Texts())
	}
	clickWithScroll(t, view, "Diff")
	waitDone(t, restarted.hist.done, "diff")
	view.Frame()
	clickWithScroll(t, view, "Restore file")
	waitDone(t, restarted.hist.done, "restore preview")
	view.Frame()
	if !view.HasText("Restore from-drive.bin") {
		t.Fatalf("restore preview missing: %q", view.Texts())
	}
	if err := view.Click("Restore"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, restarted.hist.done, "restore")
	view.Frame()
	requireLocalBytes(t, local, "from-drive.bin", []byte{0xfe, 0, 9})

	// The restored bytes match the remote, so a reconnect/preview must not
	// upload the file again or replay the old deletion.
	if err := view.Click("Overview"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	clickAndWait(restarted, "Review again")
	if !view.HasText("No new files to transfer.") || view.HasText("Different copies of the same file") {
		t.Fatalf("post-restore preview = %q", view.Texts())
	}
	t.Log("fixture journey: restored the deleted file and replayed no stale write")
}

func writeJourneyFile(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireLocalBytes(t *testing.T, root, rel string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("local %s = %q, %v; want %q", rel, got, err, want)
	}
}

func requireJourneyRemoteBytes(t *testing.T, p storage.Provider, id storage.ObjectID, want []byte) {
	t.Helper()
	result, err := p.Open(context.Background(), storage.ReadRequest{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(result.Body)
	_ = result.Body.Close()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("remote %s = %q, %v; want %q", id, got, err, want)
	}
}

func containsText(texts []string, want string) bool {
	for _, text := range texts {
		if strings.Contains(text, want) {
			return true
		}
	}
	return false
}
