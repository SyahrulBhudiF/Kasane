package main

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
)

func TestUpdateBannerAndSettings(t *testing.T) {
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.status = statusConnected
	a.update.enabled = true
	a.update.available = &mygo.Update{Version: "0.2.0", Notes: "Fixes and improvements."}
	view := newTestView(a.view, 1000, 650)
	if !view.HasText("Kasane 0.2.0 is available") {
		t.Fatalf("overview did not show the update: %q", view.Texts())
	}
	if err := view.Click("Later"); err != nil {
		t.Fatal(err)
	}
	if !a.update.dismissed {
		t.Fatal("Later did not dismiss the update banner")
	}
	if err := view.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	view.Scroll(ui.Point{X: 500, Y: 400}, 0, 700)
	view.Frame()
	if !view.HasText("Version 0.2.0 is ready to install") || !view.HasText("Install and restart") {
		t.Fatalf("settings did not offer the update: %q", view.Texts())
	}
}
