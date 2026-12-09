package main

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

// offlineProvider fails every remote operation until online is set. The app's
// automatic loop must keep the local batch and retry without a restart.
type offlineProvider struct {
	storage.Provider
	online atomic.Bool
}

func (p *offlineProvider) fail() error {
	if !p.online.Load() {
		return storage.ErrRetryable
	}
	return nil
}

func (p *offlineProvider) List(ctx context.Context, req storage.ListRequest) (storage.ListPage, error) {
	if err := p.fail(); err != nil {
		return storage.ListPage{}, err
	}
	return p.Provider.List(ctx, req)
}

func (p *offlineProvider) Stat(ctx context.Context, id storage.ObjectID) (storage.Object, error) {
	if err := p.fail(); err != nil {
		return storage.Object{}, err
	}
	return p.Provider.Stat(ctx, id)
}

func (p *offlineProvider) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	if err := p.fail(); err != nil {
		return storage.ReadResult{}, err
	}
	return p.Provider.Open(ctx, req)
}

func (p *offlineProvider) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	if err := p.fail(); err != nil {
		return storage.Object{}, err
	}
	return p.Provider.Write(ctx, req)
}

func (p *offlineProvider) Delete(ctx context.Context, req storage.DeleteRequest) error {
	if err := p.fail(); err != nil {
		return err
	}
	return p.Provider.Delete(ctx, req)
}

func TestAutoSyncRetriesBothDirectionsAfterOffline(t *testing.T) {
	oldInterval := autoSyncInterval
	autoSyncInterval = 40 * time.Millisecond
	t.Cleanup(func() { autoSyncInterval = oldInterval })

	local := t.TempDir()
	remote := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	provider := &offlineProvider{Provider: remote}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: provider}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.manualPreview = false
	a.pickFolder = func(*mygo.Window) (string, error) { return local, nil }
	a.start()
	waitDone(t, a.startupDone, "connection")
	t.Cleanup(func() {
		if a.beginShutdown(nil) {
			waitUntil(t, "app shutdown", func() bool {
				a.mu.Lock()
				defer a.mu.Unlock()
				return a.shutdownFinished
			})
		}
	})
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Choose folder"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.folderDone, "folder picker")
	view.Frame()
	if err := view.Click("Start syncing"); err != nil {
		t.Fatal(err)
	}

	phase := func() autoSyncPhase {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.auto.phase
	}
	waitUntil(t, "offline status while the provider is down", func() bool {
		return phase() == autoSyncOffline
	})

	// Changes made while offline must survive in the local inventory and the
	// next remote listing, not require a restart.
	writeJourneyFile(t, local, "made-offline.txt", []byte("local offline"))
	if _, err := remote.Create(context.Background(), "root", "from-drive-offline.txt", storage.KindFile, []byte("remote offline")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * autoSyncInterval)
	provider.online.Store(true)
	waitUntil(t, "offline upload after recovery", func() bool {
		_, ok := findRemote(t, remote, "made-offline.txt")
		return ok
	})
	waitUntil(t, "offline download after recovery", func() bool {
		_, err := os.Stat(filepath.Join(local, "from-drive-offline.txt"))
		return err == nil
	})
	requireRemoteFile(t, remote, "made-offline.txt", "local offline")
	requireLocalBytes(t, local, "from-drive-offline.txt", []byte("remote offline"))

	// A connection that drops after the first successful pass must recover the
	// same way.
	provider.online.Store(false)
	writeJourneyFile(t, local, "second-offline.txt", []byte("second local"))
	if _, err := remote.Create(context.Background(), "root", "second-drive.txt", storage.KindFile, []byte("second remote")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "offline status after a drop", func() bool {
		return phase() == autoSyncOffline
	})
	provider.online.Store(true)
	waitUntil(t, "second upload after recovery", func() bool {
		_, ok := findRemote(t, remote, "second-offline.txt")
		return ok
	})
	waitUntil(t, "second download after recovery", func() bool {
		_, err := os.Stat(filepath.Join(local, "second-drive.txt"))
		return err == nil
	})
}
