package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func TestOverviewShowsTransferProgress(t *testing.T) {
	local := t.TempDir()
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}},
		&fakeConnector{provider: fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})},
		&connectionConfig{Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive"})
	a.manualPreview = false
	a.status = statusConnected
	a.synced = syncedFolder{path: local, pairID: syncPairID(providerGoogleDrive, "root", local)}
	a.auto.phase = autoSyncSyncing
	a.auto.running = true
	a.auto.progress = ksync.Progress{
		Phase: ksync.ProgressTransferring, Done: 1, Total: 3,
		Current: "photos/a.jpg", BytesDone: 5, BytesTotal: 10,
	}
	a.auto.detail = progressDetail(a.auto.progress)
	view := newTestView(a.view, 1000, 650)
	for _, text := range []string{"Transferring", "Copying a.jpg", "1 of 3 transfers"} {
		if !view.HasText(text) {
			t.Fatalf("missing %q in %q", text, view.Texts())
		}
	}
}

func TestAutoSyncUploadsAndDownloadsWithoutPreview(t *testing.T) {
	ctx := context.Background()
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "photo.jpg"), []byte("local photo"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := p.Create(ctx, "root", "from-drive.jpg", storage.KindFile, []byte("remote photo")); err != nil {
		t.Fatal(err)
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.manualPreview = false
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Choose folder"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.folderDone, "folder picker")
	view.Frame()
	if err := view.Click("Start syncing"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "initial automatic sync", func() bool {
		view.Frame()
		_, remotePhoto := findRemote(t, p, "photo.jpg")
		_, localRemote := os.Stat(filepath.Join(local, "from-drive.jpg"))
		return remotePhoto && localRemote == nil
	})
	t.Cleanup(a.stopAutoSync)
	if view.HasText("Preview sync") || view.HasText("Transfer new files") || view.HasText(local) {
		t.Fatalf("automatic flow exposed a technical path or preview control: %q", view.Texts())
	}
	waitUntil(t, "up-to-date status", func() bool {
		view.Frame()
		return view.HasText("Up to date") && containsText(view.Texts(), "Last checked ")
	})
	if err := view.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText(filepath.Base(local)) || !view.HasText("Google Drive / Example Drive") || view.HasText(local) {
		t.Fatalf("folder library should show names without exposing the local path: %q", view.Texts())
	}
	if err := view.Click("Activity"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("Synced 2 new files.") {
		t.Fatalf("activity page did not show the completed transfers: %q", view.Texts())
	}
	if data, err := os.ReadFile(filepath.Join(local, "from-drive.jpg")); err != nil || string(data) != "remote photo" {
		t.Fatalf("downloaded photo = %q, %v", data, err)
	}
	requireRemoteFile(t, p, "photo.jpg", "local photo")

	if err := os.WriteFile(filepath.Join(local, "new-photo.jpg"), []byte("new local photo"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "automatic upload of a new file", func() bool {
		_, ok := findRemote(t, p, "new-photo.jpg")
		return ok
	})
	requireRemoteFile(t, p, "new-photo.jpg", "new local photo")
}

func TestOverviewReportsStorageQuotaWithSavedTransfer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "draft.txt"), []byte("draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	p.FailNext(storage.OpWrite, storage.ErrInsufficientStorage)
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.manualPreview = false
	a.status = statusConnected
	a.synced = syncedFolder{path: local, pairID: syncPairID(providerGoogleDrive, "root", local)}
	profile := filepath.Dir(a.configPath)
	root := ksync.RootConfig{ID: ksync.RootID(a.synced.pairID), Path: local}
	store := ksync.NewFileStore(filepath.Join(profile, "sync", a.synced.pairID+".json"))
	a.autoPass(ctx, p, root, store, profile, func(phase autoSyncPhase, detail string) {
		a.auto.phase, a.auto.detail = phase, detail
	}, func(ksync.Progress) {})
	view := newTestView(a.view, 1000, 650)
	defer view.Close()
	for i, state := range []string{"after rejection", "after restart"} {
		if !view.HasText("Google Drive storage is full") || !view.HasText("1 transfer is saved") ||
			!view.HasText("Open folder") || !view.HasText("Manage Drive storage") || !view.HasText("retry automatically") ||
			view.HasText("Pending transfers") || view.HasText("Resume transfers") || view.HasText("is up to date") {
			t.Fatalf("%s: expected one quota warning with Open folder and Manage Drive storage: %q", state, view.Texts())
		}
		if err := view.Click("Manage Drive storage"); err != nil {
			t.Fatal(err)
		}
		if urls := view.OpenedURLs(); len(urls) != i+1 || urls[i] != "https://drive.google.com/drive/quota" {
			t.Fatalf("%s: opened %v, want the Drive storage page", state, urls)
		}
		a.auto = autoSyncState{}
		a.loadPending()
		a.postSyncUI()
		view.Frame()
	}
	state, err := store.Load()
	if err != nil || len(state.Items) != 1 || state.Items[0].State != ksync.ItemRetryable {
		t.Fatalf("quota did not save the upload: %+v, %v", state, err)
	}
}

func TestAutoPassObservesNewFilesAndConflictsAfterResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "saved.txt"), []byte("saved"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	p.FailNext(storage.OpWrite, storage.ErrInsufficientStorage)

	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	t.Cleanup(a.stopAutoSync)
	a.manualPreview = false
	a.status = statusConnected
	a.synced = syncedFolder{path: local, pairID: syncPairID(providerGoogleDrive, "root", local)}
	profile := filepath.Dir(a.configPath)
	root := ksync.RootConfig{ID: ksync.RootID(a.synced.pairID), Path: local}
	store := ksync.NewFileStore(filepath.Join(profile, "sync", a.synced.pairID+".json"))

	// Pass 1 saves saved.txt under quota cooldown.
	a.autoPass(ctx, p, root, store, profile, func(phase autoSyncPhase, detail string) {
		a.auto.phase, a.auto.detail = phase, detail
	}, func(ksync.Progress) {})

	// Expire cooldown, add a new file and a conflict before Pass 2.
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	state.QuotaRetryAt = time.Now().Add(-time.Second)
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "extra.txt"), []byte("extra"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "conflict.txt"), []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, "root", "conflict.txt", storage.KindFile, []byte("remote")); err != nil {
		t.Fatal(err)
	}

	var phases []autoSyncPhase
	a.autoPass(ctx, p, root, store, profile, func(phase autoSyncPhase, detail string) {
		phases = append(phases, phase)
		a.auto.phase, a.auto.detail = phase, detail
	}, func(ksync.Progress) {})

	if a.auto.phase != autoSyncDifferentCopies {
		t.Fatalf("phase after resume with conflict = %v (all phases %v), want autoSyncDifferentCopies", a.auto.phase, phases)
	}
	requireRemoteFile(t, p, "saved.txt", "saved")
	requireRemoteFile(t, p, "extra.txt", "extra")
}

type blockingQuotaProvider struct {
	*fixture.Adapter
	inWrite chan struct{}
	release chan struct{}
}

func (p *blockingQuotaProvider) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	select {
	case p.inWrite <- struct{}{}:
	default:
	}
	select {
	case <-p.release:
	case <-ctx.Done():
		return storage.Object{}, ctx.Err()
	}
	return storage.Object{}, storage.ErrInsufficientStorage
}

func TestQuotaWarningStaysVisibleDuringZeroProgressRetry(t *testing.T) {
	prev := autoSyncInterval
	autoSyncInterval = time.Hour
	t.Cleanup(func() { autoSyncInterval = prev })

	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "draft.txt"), []byte("draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &blockingQuotaProvider{
		Adapter: fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()}),
		inWrite: make(chan struct{}, 4),
		release: make(chan struct{}, 4),
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.manualPreview = false
	a.status = statusConnected
	a.synced = syncedFolder{path: local, pairID: syncPairID(providerGoogleDrive, "root", local)}
	profile := filepath.Dir(a.configPath)
	store := ksync.NewFileStore(filepath.Join(profile, "sync", a.synced.pairID+".json"))
	view := newTestView(a.view, 1000, 650)
	defer view.Close()

	// Allow the initial write to fail with quota exceeded.
	p.release <- struct{}{}
	a.mu.Lock()
	a.startAutoSyncLocked()
	a.mu.Unlock()
	t.Cleanup(a.stopAutoSync)

	deadline := time.Now().Add(5 * time.Second)
	for {
		a.mu.Lock()
		phase := a.auto.phase
		a.mu.Unlock()
		if phase == autoSyncStorageFull {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("did not enter autoSyncStorageFull, got %v", phase)
		}
		view.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	// Drain initial inWrite signal and expire cooldown so the next pass retries Write.
	select {
	case <-p.inWrite:
	default:
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	state.QuotaRetryAt = time.Now().Add(-time.Second)
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	a.auto.wake <- struct{}{}
	select {
	case <-p.inWrite:
	case <-time.After(5 * time.Second):
		t.Fatal("retry did not reach Write")
	}
	// While retry is in flight at Done=0/BytesDone=0, the quota warning must not flicker.
	view.Frame()
	a.mu.Lock()
	phase := a.auto.phase
	a.mu.Unlock()
	if phase != autoSyncStorageFull {
		t.Fatalf("phase flickered to %v during zero-progress retry", phase)
	}
	p.release <- struct{}{}
}

func TestAutoSyncRestartsFromSavedFolder(t *testing.T) {
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "restart.jpg"), []byte("restart photo"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.manualPreview = false
	a.synced = syncedFolder{path: local, pairID: syncPairID(providerGoogleDrive, "root", local)}
	if err := a.saveSyncedFolder(local, "", "", a.synced.pairID); err != nil {
		t.Fatal(err)
	}
	a.start()
	waitDone(t, a.startupDone, "connection")
	t.Cleanup(a.stopAutoSync)
	waitUntil(t, "automatic sync after restart", func() bool {
		_, ok := findRemote(t, p, "restart.jpg")
		return ok
	})
	requireRemoteFile(t, p, "restart.jpg", "restart photo")
}

func TestAutoSyncFolderSetupCanSkipFiles(t *testing.T) {
	local := t.TempDir()
	for name, content := range map[string]string{"keep.txt": "keep", "skip.tmp": "skip"} {
		if err := os.WriteFile(filepath.Join(local, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.manualPreview = false
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.pickSkip = func(*mygo.Window, string, bool) ([]string, error) {
		return []string{filepath.Join(local, "skip.tmp")}, nil
	}
	a.start()
	waitDone(t, a.startupDone, "connection")
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Choose folder"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.folderDone, "folder picker")
	view.Frame()
	if err := view.Click("Don’t sync some files or folders"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("Leave out files"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "skip file chosen", func() bool {
		view.Frame()
		return view.HasText("skip.tmp") && view.HasText("Remove")
	})
	if err := view.Click("Start syncing"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.stopAutoSync)
	waitUntil(t, "keep uploaded", func() bool {
		view.Frame()
		_, ok := findRemote(t, p, "keep.txt")
		return ok
	})
	if _, ok := findRemote(t, p, "skip.tmp"); ok {
		t.Fatal("excluded file was uploaded")
	}
	if a.synced.exclude != ksync.LiteralExclude("skip.tmp") {
		t.Fatalf("saved exclude = %q, want a literal skip.tmp rule", a.synced.exclude)
	}
}

func findRemote(t *testing.T, p storage.Provider, name string) (storage.Object, bool) {
	t.Helper()
	page, err := p.List(context.Background(), storage.ListRequest{Parent: "root", PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range page.Objects {
		if obj.Name == name {
			return obj, true
		}
	}
	return storage.Object{}, false
}

func requireRemoteFile(t *testing.T, p storage.Provider, name, want string) {
	t.Helper()
	obj, ok := findRemote(t, p, name)
	if !ok {
		t.Fatalf("remote file %q is missing", name)
	}
	result, err := p.Open(context.Background(), storage.ReadRequest{ID: obj.ID})
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(result.Body)
	_ = result.Body.Close()
	if err != nil || string(data) != want {
		t.Fatalf("remote %s = %q, %v; want %q", name, data, err, want)
	}
}
