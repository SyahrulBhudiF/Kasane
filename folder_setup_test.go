package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/history"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func TestFirstSyncPreviewIsReadOnly(t *testing.T) {
	ctx := context.Background()
	local := t.TempDir()
	for name, content := range map[string]string{"upload.txt": "local only", "conflict.txt": "local version"} {
		if err := os.WriteFile(filepath.Join(local, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(local, "new folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := fixture.New(fixture.Options{PageSize: 1, Capabilities: fixture.FullCapabilities()})
	var download storage.Object
	for name, content := range map[string]string{"download.txt": "remote only", "conflict.txt": "remote version", "private.txt": "excluded"} {
		obj, err := p.Create(ctx, "root", name, storage.KindFile, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		if name == "download.txt" {
			download = obj
		}
	}
	p.FailNext(storage.OpList, storage.ErrRetryable)
	noContent := errors.New("preview must not read content")
	p.FailNext(storage.OpOpen, noContent)
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 760, 580)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("Choose local folder")
	waitDone(t, a.folderDone, "folder picker")
	view.Frame()
	if view.HasText("Choose what not to sync") {
		t.Fatal("file choices appeared before opening them")
	}
	click("Choose files to leave out")
	a.addSkipPaths([]string{filepath.Join(local, "private.txt")})
	view.Frame()
	if !view.HasText("private.txt") || !view.HasText("Remove") {
		t.Fatalf("skip list missing the chosen file: %q", view.Texts())
	}
	click("Preview sync")
	waitDone(t, a.folderDone, "failed preview")
	view.Frame()
	if !view.HasText("Google Drive is temporarily unavailable. Check your connection and try Preview sync again.") {
		t.Fatalf("missing retry state: %q", view.Texts())
	}
	click("Preview sync")
	waitDone(t, a.folderDone, "successful preview")
	view.Frame()
	title, ok := view.Find("Check files before copying")
	if !ok {
		t.Fatal("missing preview title")
	}
	for _, label := range []string{"Choose files to leave out", "Change folder", "Transfer new files", "Cancel"} {
		rect, ok := view.Find(label)
		if !ok || rect.X < title.X || rect.X+rect.W > title.X+512 || rect.Y+rect.H > 580 {
			t.Errorf("button %q outside dialog: %+v", label, rect)
		}
	}
	for _, text := range []string{"Google Drive: Example Drive", "Create 1 folder in Google Drive", "new folder", "Copy 1 file to Google Drive", "Copy 1 file to this computer", "upload.txt", "download.txt", "Different copies of the same file", "Review different copies", "Files that stay as they are", "private.txt · You chose to leave this out"} {
		if !view.HasText(text) {
			t.Errorf("missing %q: %q", text, view.Texts())
		}
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if view.HasText("Check files before copying") || a.folder.path != "" {
		t.Fatal("Escape did not discard the preview draft")
	}
	entries, err := os.ReadDir(local)
	if err != nil || len(entries) != 3 {
		t.Fatalf("preview changed local files: %+v, %v", entries, err)
	}
	if data, err := os.ReadFile(filepath.Join(local, "conflict.txt")); err != nil || string(data) != "local version" {
		t.Fatalf("preview changed local conflict: %q, %v", data, err)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root", PageSize: 10})
	if err != nil || len(page.Objects) != 3 {
		t.Fatalf("preview changed remote files: %+v, %v", page, err)
	}
	if opened, err := p.Open(ctx, storage.ReadRequest{ID: download.ID}); !errors.Is(err, noContent) {
		if opened.Body != nil {
			opened.Body.Close()
		}
		t.Fatalf("preview opened remote content: %v", err)
	}
	profile, err := os.ReadDir(filepath.Dir(a.configPath))
	var persisted []string
	for _, entry := range profile {
		if entry.Name() != "logs" {
			persisted = append(persisted, entry.Name())
		}
	}
	if err != nil || len(persisted) != 1 || persisted[0] != "connection.json" {
		t.Fatalf("preview persisted a selection or journal: %v, %v", persisted, err)
	}
}

type waitingPreviewProvider struct {
	storage.Provider
	started chan struct{}
}

func (p waitingPreviewProvider) List(ctx context.Context, req storage.ListRequest) (storage.ListPage, error) {
	close(p.started)
	<-ctx.Done()
	return storage.ListPage{}, ctx.Err()
}

func TestCancelStopsInFlightPreview(t *testing.T) {
	p := waitingPreviewProvider{Provider: fixture.New(fixture.Options{}), started: make(chan struct{})}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	local := t.TempDir()
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Choose local folder"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.folderDone, "folder picker")
	view.Frame()
	if err := view.Click("Preview sync"); err != nil {
		t.Fatal(err)
	}
	done := a.folderDone
	waitDone(t, p.started, "remote listing")
	if !view.HasText("Reading folder listings…") {
		t.Fatal("listing is not shown as in progress")
	}
	if err := view.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, done, "cancelled preview")
	view.Frame()
	if view.HasText("Check files before copying") || a.folder.busy() || a.folder.plan != nil {
		t.Fatal("cancelled preview remained active")
	}
}

func TestTransferRequiresCurrentReview(t *testing.T) {
	ctx := context.Background()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "upload.txt"), []byte("local payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 760, 580)
	clickAndWait := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		waitDone(t, a.folderDone, label)
		view.Frame()
	}
	clickAndWait("Choose local folder")
	a.folder.include = "*.txt"
	a.folder.initSkipItems()
	a.folder.skipSig.Set(true)
	view.Frame()
	clickAndWait("Preview sync")
	if _, err := p.Create(ctx, "root", "download.txt", storage.KindFile, []byte("late remote payload")); err != nil {
		t.Fatal(err)
	}
	clickAndWait("Transfer new files")
	if !view.HasText("The folders changed after preview. Nothing was transferred. Preview again to review the new changes.") {
		t.Fatalf("missing stale preview state: %q", view.Texts())
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(page.Objects) != 1 || page.Objects[0].Name != "download.txt" {
		t.Fatalf("stale review changed Drive: %+v, %v", page, err)
	}
	if _, err := os.Stat(filepath.Join(local, "download.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale review changed local files: %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(filepath.Dir(a.configPath), "sync")); err != nil || len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatalf("stale review wrote an executor journal: %v, %v", entries, err)
	}
	clickAndWait("Preview sync")
	clickAndWait("Transfer new files")
	if !view.HasText("New files transferred: 2. Conflicts left untouched: 0.") {
		t.Fatalf("missing completed activity: %q", view.Texts())
	}
	for _, text := range []string{"Synced folder", "Review again", local} {
		if !view.HasText(text) {
			t.Fatalf("missing saved folder state %q: %q", text, view.Texts())
		}
	}
	waitAutoSnapshot(t, a)
	opts, err := a.localHistoryOptions(local, "", "")
	if err != nil {
		t.Fatal(err)
	}
	store, err := history.NewStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if metas := store.List(); len(metas) != 1 || metas[0].Kind != history.KindAutomatic {
		t.Fatalf("automatic snapshot = %+v, want one checkpoint", metas)
	}
	_ = store.Close()
	restarted := newApp(appOptions{
		ManualPreview: true, ConfigPath: a.configPath, Store: &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, Connector: &fakeConnector{provider: p}})
	if restarted.synced.path != local || restarted.synced.pairID != a.synced.pairID || restarted.synced.include != "*.txt" {
		t.Fatalf("restarted folder = %+v, want %s/%s with *.txt", restarted.synced, local, a.synced.pairID)
	}
	if data, err := os.ReadFile(filepath.Join(local, "download.txt")); err != nil || string(data) != "late remote payload" {
		t.Fatalf("download = %q, %v", data, err)
	}
	page, err = p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(page.Objects) != 2 || page.Objects[1].Name != "upload.txt" {
		t.Fatalf("expected exactly two objects after sync: %+v, %v", page, err)
	}
	opened, err := p.Open(ctx, storage.ReadRequest{ID: page.Objects[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Body.Close()
	if data, err := io.ReadAll(opened.Body); err != nil || string(data) != "local payload" {
		t.Fatalf("upload = %q, %v", data, err)
	}
	clickAndWait("Review again")
	if !view.HasText("No new files to transfer.") {
		t.Fatalf("journal was not reused: %q", view.Texts())
	}
	clickAndWait("Done")
}

func TestResolveConflictKeepBothPreservesRemoteVersion(t *testing.T) {
	ctx := context.Background()
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "doc.txt"), []byte("local bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	remote, err := p.Create(ctx, "root", "doc.txt", storage.KindFile, []byte("remote bytes"))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	clickAndWait := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		waitDone(t, a.folderDone, label)
		view.Frame()
	}
	clickAndWait("Choose local folder")
	clickAndWait("Preview sync")
	if err := view.Click("Review different copies"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("doc.txt"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("Review different copies") || !view.HasText("Keep both copies") {
		t.Fatalf("missing conflict choices: %q", view.Texts())
	}
	focused := false
	for range 16 {
		if view.Focused("Keep both copies") {
			focused = true
			break
		}
		view.Key(0, ui.KeyTab)
	}
	if !focused {
		t.Fatalf("Keep both copies is not keyboard reachable: %q", view.Texts())
	}
	view.Key(0, ui.KeyEnter)
	waitUntil(t, "resolution activity", func() bool {
		view.Frame()
		return view.HasText("Conflict resolved. New transfers: 2.")
	})
	waitAutoSnapshot(t, a)
	if data, err := os.ReadFile(filepath.Join(local, "doc.txt")); err != nil || string(data) != "local bytes" {
		t.Fatalf("local original = %q, %v", data, err)
	}
	entries, err := os.ReadDir(local)
	if err != nil {
		t.Fatal(err)
	}
	var copyPath string
	for _, entry := range entries {
		if entry.Name() != "doc.txt" {
			copyPath = entry.Name()
		}
	}
	if copyPath == "" {
		t.Fatal("missing local conflict copy")
	}
	if data, err := os.ReadFile(filepath.Join(local, copyPath)); err != nil || string(data) != "remote bytes" {
		t.Fatalf("conflict copy = %q, %v", data, err)
	}
	requireRemoteBytes(t, p, remote.ID, "local bytes")
}

func TestKeepRemoteWorksWithoutConditionalRemoteWrites(t *testing.T) {
	ctx := context.Background()
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "doc.txt"), []byte("local bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := fixture.New(fixture.Options{})
	remote, err := p.Create(ctx, "root", "doc.txt", storage.KindFile, []byte("remote bytes"))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	clickAndWait := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		waitDone(t, a.folderDone, label)
		view.Frame()
	}
	clickAndWait("Choose local folder")
	clickAndWait("Preview sync")
	if err := view.Click("Review different copies"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("doc.txt"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("This storage can’t safely replace a Drive file. Keep Drive copy saves your local copy first; to keep your own copy or both, resolve this file in Drive.") {
		t.Fatalf("missing capability copy: %q", view.Texts())
	}
	before := a.folderDone
	if err := view.Click("Keep my copy"); err != nil {
		t.Fatal(err)
	}
	if a.folderDone != before || a.folder.busy() {
		t.Fatal("disabled Keep my copy started work")
	}
	if err := view.Click("Keep Drive copy"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.folderDone, "keep remote")
	view.Frame()
	waitAutoSnapshot(t, a)
	if data, err := os.ReadFile(filepath.Join(local, "doc.txt")); err != nil || string(data) != "remote bytes" {
		t.Fatalf("local original = %q, %v", data, err)
	}
	entries, err := os.ReadDir(local)
	if err != nil || len(entries) != 2 {
		t.Fatalf("local files = %v, %v", entries, err)
	}
	for _, entry := range entries {
		if entry.Name() == "doc.txt" {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(local, entry.Name())); err != nil || string(data) != "local bytes" {
			t.Fatalf("local conflict copy = %q, %v", data, err)
		}
	}
	requireRemoteBytes(t, p, remote.ID, "remote bytes")
}

func TestReviewManyConflictsSearchAndKeepDriveCopy(t *testing.T) {
	ctx := context.Background()
	local := t.TempDir()
	p := fixture.New(fixture.Options{})
	var target storage.Object
	for i := range 100 {
		name := fmt.Sprintf("file-%03d.txt", i)
		if err := os.WriteFile(filepath.Join(local, name), []byte("local"), 0o600); err != nil {
			t.Fatal(err)
		}
		obj, err := p.Create(ctx, "root", name, storage.KindFile, []byte("remote"))
		if err != nil {
			t.Fatal(err)
		}
		if i == 99 {
			target = obj
		}
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	for _, label := range []string{"Choose local folder", "Preview sync"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		waitDone(t, a.folderDone, label)
		view.Frame()
	}
	if len(a.folder.plan.Conflicts) != 100 {
		t.Fatalf("conflicts = %d", len(a.folder.plan.Conflicts))
	}
	if err := view.Click("Review different copies"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("100 of 100 files") || view.HasText("file-099.txt") {
		t.Fatalf("list does not show a bounded initial viewport: %q", view.Texts())
	}
	if err := view.Click("Search different copies"); err != nil {
		t.Fatal(err)
	}
	view.Type("missing")
	view.Frame()
	if !view.HasText("0 of 100 files") || !view.HasText("No files match. Try another search or filter.") {
		t.Fatalf("search did not report no matches: %q", view.Texts())
	}
	view.Key(ui.Cmd, ui.KeyA)
	view.Type("file-099")
	view.Frame()
	if !view.HasText("1 of 100 files") {
		t.Fatalf("search did not narrow results: %q", view.Texts())
	}
	if err := view.Click("Filter different copies"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("Needs Drive"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("0 of 100 files") {
		t.Fatalf("filter did not hide files with a choice here: %q", view.Texts())
	}
	if err := view.Click("Filter different copies"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("All files"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("1 of 100 files") {
		t.Fatalf("filter did not restore files: %q", view.Texts())
	}
	if err := view.Click("file-099.txt"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	before := a.folderDone
	if err := view.Click("Keep my copy"); err != nil {
		t.Fatal(err)
	}
	if a.folderDone != before || a.folder.busy() {
		t.Fatal("unsafe remote overwrite started")
	}
	if err := view.Click("Keep Drive copy"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.folderDone, "keep Drive copy")
	view.Frame()
	waitAutoSnapshot(t, a)
	view.Frame()
	if !view.HasText("99 of 99 files") {
		t.Fatalf("resolved file stayed in review: %q", view.Texts())
	}
	if data, err := os.ReadFile(filepath.Join(local, "file-099.txt")); err != nil || string(data) != "remote" {
		t.Fatalf("selected file = %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(local, "file-098.txt")); err != nil || string(data) != "local" {
		t.Fatalf("other file changed = %q, %v", data, err)
	}
	entries, err := os.ReadDir(local)
	if err != nil || len(entries) != 101 {
		t.Fatalf("local files = %d, %v", len(entries), err)
	}
	known := make(map[string]bool, 100)
	for i := range 100 {
		known[fmt.Sprintf("file-%03d.txt", i)] = true
	}
	for _, entry := range entries {
		if !known[entry.Name()] {
			if data, err := os.ReadFile(filepath.Join(local, entry.Name())); err != nil || string(data) != "local" {
				t.Fatalf("saved local copy = %q, %v", data, err)
			}
		}
	}
	requireRemoteBytes(t, p, target.ID, "remote")
}

func requireRemoteBytes(t *testing.T, p storage.Provider, id storage.ObjectID, want string) {
	t.Helper()
	result, err := p.Open(context.Background(), storage.ReadRequest{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	defer result.Body.Close()
	data, err := io.ReadAll(result.Body)
	if err != nil || string(data) != want {
		t.Fatalf("remote bytes = %q, %v; want %q", data, err, want)
	}
}

// gatedOpen holds every remote read until released and records how many reads
// started, so a pause can be observed between two running workers and a queued
// item.
type gatedOpen struct {
	storage.Provider
	mu      sync.Mutex
	calls   int
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *gatedOpen) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	g.mu.Lock()
	g.calls++
	g.mu.Unlock()
	g.once.Do(func() { close(g.started) })
	select {
	case <-ctx.Done():
		return storage.ReadResult{}, ctx.Err()
	case <-g.release:
		return g.Provider.Open(ctx, req)
	}
}

func (g *gatedOpen) opened() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

func waitAutoSnapshot(t *testing.T, a *app) {
	t.Helper()
	a.mu.Lock()
	ch := a.snapshotDone
	a.mu.Unlock()
	if ch != nil {
		waitDone(t, ch, "automatic snapshot")
	}
}

func waitUntil(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		if testView != nil {
			testView.Frame()
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestTransferShowsRetryThenCompletes(t *testing.T) {
	ctx := context.Background()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := p.Create(ctx, "root", "retry.txt", storage.KindFile, []byte("retry payload")); err != nil {
		t.Fatal(err)
	}
	p.FailNext(storage.OpOpen, storage.ErrRetryable)
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	local := t.TempDir()
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	clickAndWait := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		waitDone(t, a.folderDone, label)
		view.Frame()
	}
	clickAndWait("Choose local folder")
	clickAndWait("Preview sync")
	if err := view.Click("Transfer new files"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "retryable transfer state", func() bool {
		view.Frame()
		return view.HasText("1 waiting to retry")
	})
	waitDone(t, a.folderDone, "retried transfer")
	view.Frame()
	waitAutoSnapshot(t, a)
	if data, err := os.ReadFile(filepath.Join(local, "retry.txt")); err != nil || string(data) != "retry payload" {
		t.Fatalf("retry.txt = %q, %v", data, err)
	}
	if !view.HasText("New files transferred: 1. Conflicts left untouched: 0.") {
		t.Fatalf("missing completed activity: %q", view.Texts())
	}
}

func TestPausedPassThatFinishesDoesNotBlockNextPreview(t *testing.T) {
	ctx := context.Background()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := p.Create(ctx, "root", "one.txt", storage.KindFile, []byte("one")); err != nil {
		t.Fatal(err)
	}
	gated := &gatedOpen{Provider: p, started: make(chan struct{}), release: make(chan struct{})}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: gated}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	local := t.TempDir()
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	clickAndWait := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		waitDone(t, a.folderDone, label)
		view.Frame()
	}
	clickAndWait("Choose local folder")
	clickAndWait("Preview sync")
	if err := view.Click("Transfer new files"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, gated.started, "download")
	waitUntil(t, "pause control", func() bool {
		view.Frame()
		return view.HasText("Pause")
	})
	if err := view.Click("Pause"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "paused status", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.folder.progress.Paused
	})
	close(gated.release)
	waitDone(t, a.folderDone, "paused pass completion")
	view.Frame()
	waitAutoSnapshot(t, a)
	if !view.HasText("New files transferred: 1. Conflicts left untouched: 0.") {
		t.Fatalf("missing completed activity: %q", view.Texts())
	}
	clickAndWait("Review again")
	if view.HasText("This pair has unfinished transfers.") {
		t.Fatal("a finished paused pass left a stale pending flag")
	}
	if !view.HasText("No new files to transfer.") {
		t.Fatalf("next preview did not reuse the journal: %q", view.Texts())
	}
}

func TestPauseStopsSchedulingAndResumeFinishes(t *testing.T) {
	ctx := context.Background()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	workers := ksync.AutoSyncWorkers()
	for i := 0; i <= workers; i++ {
		name := fmt.Sprintf("file-%02d.txt", i)
		if _, err := p.Create(ctx, "root", name, storage.KindFile, []byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	gated := &gatedOpen{Provider: p, started: make(chan struct{}), release: make(chan struct{})}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: gated}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	local := t.TempDir()
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	clickAndWait := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		waitDone(t, a.folderDone, label)
		view.Frame()
	}
	clickAndWait("Choose local folder")
	clickAndWait("Preview sync")
	if err := view.Click("Transfer new files"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, gated.started, "first download")
	waitUntil(t, "workers running", func() bool {
		return gated.opened() == workers
	})
	waitUntil(t, "pause control", func() bool {
		view.Frame()
		return view.HasText("Pause")
	})
	if err := view.Click("Pause"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "paused status", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.folder.progress.Paused
	})
	close(gated.release)
	waitUntil(t, "running downloads to finish", func() bool {
		entries, _ := os.ReadDir(local)
		return len(entries) == workers
	})
	if got := gated.opened(); got != workers {
		t.Fatalf("downloads started while paused = %d, want %d", got, workers)
	}
	view.Frame()
	if !view.HasText("Resume") {
		t.Fatalf("missing resume control: %q", view.Texts())
	}
	if err := view.Click("Resume"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.folderDone, "resumed transfer")
	view.Frame()
	waitAutoSnapshot(t, a)
	entries, err := os.ReadDir(local)
	if err != nil || len(entries) != workers+1 {
		t.Fatalf("local files = %v, %v; want %d downloads", entries, err, workers+1)
	}
	for i := 0; i <= workers; i++ {
		name := fmt.Sprintf("file-%02d.txt", i)
		if data, err := os.ReadFile(filepath.Join(local, name)); err != nil || string(data) != name {
			t.Fatalf("%s = %q, %v", name, data, err)
		}
	}
}
