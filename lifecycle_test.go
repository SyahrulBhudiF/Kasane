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

	resumed := &gatedOpen{Provider: p, started: make(chan struct{}), release: make(chan struct{})}
	b := newApp(appOptions{
		ManualPreview: true,
		ConfigPath:    a.configPath,
		Store:         &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}},
		Connector:     &fakeConnector{provider: resumed},
	})
	b.start()
	waitDone(t, b.startupDone, "restart")
	if b.pending.Count != 1 {
		t.Fatalf("pending after restart = %+v, want one queued transfer", b.pending)
	}
	// Let the click start the real worker, without racing its startup pass.
	b.manualPreview = false
	t.Cleanup(b.stopAutoSync)
	view = newTestView(b.view, 1000, 650)
	if !view.HasText("Pending transfers") || !view.HasText("Resume transfers") {
		t.Fatalf("pending card missing: %q", view.Texts())
	}
	if err := view.Click("Resume transfers"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, resumed.started, "resumed transfer start")
	view.Frame()
	if b.folder.open {
		t.Fatal("resume opened a modal during a background transfer")
	}
	if err := view.Click("Activity"); err != nil {
		t.Fatalf("navigation blocked during resume: %v", err)
	}
	close(resumed.release)
	waitUntil(t, "background transfer completed", func() bool {
		view.Frame()
		return view.HasText("Finished 1 saved transfer.")
	})
	waitAutoSnapshot(t, b)
	if data, err := os.ReadFile(filepath.Join(local, "remote.txt")); err != nil || string(data) != "payload" {
		t.Fatalf("resumed download = %q, %v", data, err)
	}
	if b.pending.Count != 0 {
		t.Fatalf("pending after resume = %+v", b.pending)
	}
}
