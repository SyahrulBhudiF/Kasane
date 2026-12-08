package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

func TestQuitCheckpointsAndResumeCompletes(t *testing.T) {
	ctx := context.Background()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := p.Create(ctx, "root", "remote.txt", storage.KindFile, []byte("payload")); err != nil {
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
	view := ui.NewTester(a.view, 1000, 650)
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
	waitDone(t, gated.started, "transfer start")
	if !a.beginShutdown(nil) {
		t.Fatal("active transfer did not request a checkpoint")
	}
	waitDone(t, a.folderDone, "checkpoint")
	a.finishShutdownWait()
	journal := filepath.Join(filepath.Dir(a.configPath), "sync", syncPairID(providerGoogleDrive, "root", local)+".json")
	if _, err := os.Stat(journal); err != nil {
		t.Fatalf("checkpoint journal missing: %v", err)
	}

	b := newApp(appOptions{
		ManualPreview: true,
		ConfigPath:    a.configPath,
		Store:         &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}},
		Connector:     &fakeConnector{provider: p},
	})
	b.start()
	waitDone(t, b.startupDone, "restart")
	if b.pending.Count != 1 {
		t.Fatalf("pending after restart = %+v, want one queued transfer", b.pending)
	}
	view = ui.NewTester(b.view, 1000, 650)
	if !view.HasText("Pending transfers") || !view.HasText("Resume transfers") {
		t.Fatalf("pending card missing: %q", view.Texts())
	}
	if err := view.Click("Resume transfers"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, b.folderDone, "resume")
	view.Frame()
	waitAutoSnapshot(t, b)
	if data, err := os.ReadFile(filepath.Join(local, "remote.txt")); err != nil || string(data) != "payload" {
		t.Fatalf("resumed download = %q, %v", data, err)
	}
	if b.pending.Count != 0 {
		t.Fatalf("pending after resume = %+v", b.pending)
	}
}
