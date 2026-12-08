package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
)

func TestFolderBrowserShowsLocalContentsInBothViews(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Family Photos")
	writeJourneyFile(t, root, "Summer/beach.jpg", []byte("photo"))
	writeJourneyFile(t, root, "notes.txt", []byte("notes"))
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "Outside folder")); err != nil && !os.IsPermission(err) {
		t.Fatal(err)
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Photos in Drive",
	})
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.status = statusConnected
	view := ui.NewTester(a.view, 1000, 650)
	click := func(label string) {
		t.Helper()
		view.Frame()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %s: %v; shows %q", label, err, view.Texts())
		}
	}
	see := func(label string) {
		t.Helper()
		waitUntil(t, label, func() bool { view.Frame(); return view.HasText(label) })
	}
	click("Folders")
	click("Family Photos")
	see("notes.txt")
	if view.HasText("Outside folder") || view.HasText(root) {
		t.Fatalf("browser exposed a link or absolute path: %q", view.Texts())
	}
	click("List view")
	click("Summer")
	see("beach.jpg")
	if view.HasText("notes.txt") {
		t.Fatal("parent items still visible in subfolder")
	}
	click("Grid view")
	see("beach.jpg")
	click("Up one level")
	see("notes.txt")
	writeJourneyFile(t, root, "new-photo.jpg", []byte("new photo"))
	click("Refresh")
	see("new-photo.jpg")
	click("Folder settings")
	see("Change folder")
	click("Done")
	click("All folders")
	see("Synced folders")
}
