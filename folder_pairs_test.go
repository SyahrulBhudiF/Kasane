package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

type pairFixture struct {
	*fakeConnector
	providers map[string]*fixture.Adapter
}

func (f pairFixture) OpenProvider(_ context.Context, _ drive.OAuthConfig, _ drive.TokenStore, cfg connectionConfig) (storage.Provider, error) {
	id := cfg.RootID
	if cfg.targetRoot != "" {
		id = cfg.targetRoot
	}
	if provider := f.providers[id]; provider != nil {
		return provider, nil
	}
	return nil, storage.ErrNotFound
}

func (f pairFixture) ListFolders(context.Context, drive.OAuthConfig, drive.TokenStore, connectionConfig) ([]storage.Root, error) {
	return f.folders, nil
}

func (f pairFixture) CreateFolder(_ context.Context, _ drive.OAuthConfig, _ drive.TokenStore, _ connectionConfig, name string) (storage.Root, error) {
	return storage.Root{ID: "new", Name: name}, nil
}

func TestFooterWarnsWhenAnotherFolderIsBlocked(t *testing.T) {
	a := testApp(t, &fakeTokenStore{}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "primary", RootName: "Photos",
	})
	a.status = statusConnected
	a.synced.path = t.TempDir()
	a.synced.pairID = a.drivePairID()
	a.auto.phase = autoSyncUpToDate
	pair := &folderPair{root: ksync.RootConfig{RemoteID: "other", ConnectionID: a.connectionID()},
		auto: autoSyncState{phase: autoSyncUnchangedFiles}}
	a.extraPairs = []*folderPair{pair}
	a.screen = screenActivity // Only the footer shows the sync status here.
	view := newTestView(a.view, 1000, 650)
	if !view.HasText("Some files weren’t copied") || view.HasText("Up to date") {
		t.Fatalf("footer hid a blocked folder: %q", view.Texts())
	}
	pair.auto.phase = autoSyncUpToDate
	a.syncUI()
	view.Frame()
	if !view.HasText("Up to date") || view.HasText("Some files weren’t copied") {
		t.Fatalf("footer retained a resolved warning: %q", view.Texts())
	}
}

func TestMultipleFoldersSyncIndependently(t *testing.T) {
	photos, letters, receipts := t.TempDir(), t.TempDir(), t.TempDir()
	p := pairFixture{fakeConnector: &fakeConnector{folders: []storage.Root{
		{ID: "root", Name: "Photos"}, {ID: "letters", Name: "Letters"},
	}}, providers: map[string]*fixture.Adapter{
		"root": fixture.New(fixture.Options{}), "letters": fixture.New(fixture.Options{}), "new": fixture.New(fixture.Options{}),
	}}
	for id, provider := range p.providers {
		if _, err := provider.Create(context.Background(), "root", "from-"+id+".txt", storage.KindFile, []byte("Drive: "+id)); err != nil {
			t.Fatal(err)
		}
	}
	writeJourneyFile(t, photos, "image.jpg", []byte("photo bytes"))
	writeJourneyFile(t, letters, "letter.txt", []byte("letter bytes"))
	writeJourneyFile(t, receipts, "receipt.pdf", []byte("receipt bytes"))
	store := &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}
	a := testApp(t, store, p, &connectionConfig{Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Photos"})
	a.manualPreview = false
	pick := func(path string) {
		a.publish(func() { a.pickFolder = func(*mygo.Window) (string, error) { return path, nil } })
	}
	pick(photos)
	a.start()
	waitDone(t, a.startupDone, "connection")
	stop := func(a *app) {
		t.Helper()
		if a.beginShutdown(nil) {
			waitUntil(t, "workers to checkpoint", func() bool {
				a.mu.Lock()
				defer a.mu.Unlock()
				return a.shutdownFinished
			})
		}
	}
	t.Cleanup(func() { stop(a) })
	view := newTestView(a.view, 1000, 650)
	click := func(label string) {
		t.Helper()
		view.Frame()
		if err := view.Click(label); err != nil {
			t.Fatalf("%v; shows %q", err, view.Texts())
		}
	}
	click("Choose folder")
	waitDone(t, a.folderDone, "first folder")
	click("Start syncing")
	pick(letters)
	click("Add another folder")
	waitUntil(t, "existing Drive folder choices", func() bool {
		view.Frame()
		return view.HasText("Use Letters")
	})
	if view.HasText("Use Photos") {
		t.Fatal("an already paired Drive folder was offered again")
	}
	click("Use Letters")
	pick(receipts)
	click("Add another folder")
	waitUntil(t, "new Drive folder form", func() bool {
		view.Frame()
		return view.HasText("No Kasane folders found in this Google account.") && !view.HasText("Working with Google Drive…")
	})
	click("Create folder and sync")
	waitUntil(t, "three pairs added", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.extraPairs) == 2
	})
	for _, row := range []struct{ id, local, uploaded, data string }{
		{"root", photos, "image.jpg", "photo bytes"}, {"letters", letters, "letter.txt", "letter bytes"}, {"new", receipts, "receipt.pdf", "receipt bytes"},
	} {
		provider := p.providers[row.id]
		remoteName := "from-" + row.id + ".txt"
		waitUntil(t, "round trip for "+row.id, func() bool {
			_, remote := findRemote(t, provider, row.uploaded)
			_, local := os.Stat(filepath.Join(row.local, remoteName))
			return remote && local == nil
		})
		requireRemoteFile(t, provider, row.uploaded, row.data)
		requireLocalBytes(t, row.local, remoteName, []byte("Drive: "+row.id))
		page, err := provider.List(context.Background(), storage.ListRequest{Parent: "root"})
		if err != nil || len(page.Objects) != 2 {
			t.Fatalf("unexpected files in %s: %+v, %v", row.id, page.Objects, err)
		}
	}
	a.publish(func() { a.changeDirection(ksync.UploadOnly, a.extraPairs[0]) })
	waitUntil(t, "saved upload-only direction", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.extraPairs[0].root.Direction == ksync.UploadOnly
	})
	a.publish(func() { a.changeDirection(ksync.DownloadOnly, a.extraPairs[1]) })
	waitUntil(t, "saved download-only direction", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.extraPairs[1].root.Direction == ksync.DownloadOnly
	})
	stop(a)
	writeJourneyFile(t, letters, "after-restart.txt", []byte("new local letter"))
	writeJourneyFile(t, receipts, "stay-local.txt", []byte("do not upload"))
	if _, err := p.providers["letters"].Create(context.Background(), "root", "stay-in-drive.txt", storage.KindFile, []byte("do not download")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.providers["new"].Create(context.Background(), "root", "after-restart.txt", storage.KindFile, []byte("new Drive receipt")); err != nil {
		t.Fatal(err)
	}
	restarted := newApp(appOptions{ConfigPath: a.configPath, Store: store, Connector: p})
	t.Cleanup(func() { stop(restarted) })
	restarted.start()
	waitDone(t, restarted.startupDone, "restart")
	waitUntil(t, "upload after restarting with one-way mode", func() bool {
		_, ok := findRemote(t, p.providers["letters"], "after-restart.txt")
		return ok
	})
	requireRemoteFile(t, p.providers["letters"], "after-restart.txt", "new local letter")
	if _, err := os.Stat(filepath.Join(letters, "stay-in-drive.txt")); !os.IsNotExist(err) {
		t.Fatalf("upload-only pair downloaded a file: %v", err)
	}
	waitUntil(t, "download after restarting with one-way mode", func() bool {
		_, err := os.Stat(filepath.Join(receipts, "after-restart.txt"))
		return err == nil
	})
	requireLocalBytes(t, receipts, "after-restart.txt", []byte("new Drive receipt"))
	if _, ok := findRemote(t, p.providers["new"], "stay-local.txt"); ok {
		t.Fatal("download-only pair uploaded a file")
	}
}
