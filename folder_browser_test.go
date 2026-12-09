package main

import (
	"os"
	"path/filepath"
	"testing"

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
	view := newTestView(a.view, 1000, 650)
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

func TestFolderBrowserSearchAndFilters(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Family Photos")
	writeJourneyFile(t, root, "beach.jpg", []byte("photo"))
	writeJourneyFile(t, root, "notes.txt", []byte("notes"))
	writeJourneyFile(t, root, "clip.mp4", []byte("video"))
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Photos in Drive",
	})
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.status = statusConnected
	view := newTestView(a.view, 1000, 650)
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
	see("beach.jpg")
	see("notes.txt")
	see("clip.mp4")

	click("Search files")
	view.Type("notes")
	waitUntil(t, "search result", func() bool {
		view.Frame()
		return view.HasText("notes.txt") && !view.HasText("beach.jpg")
	})
	click("Clear")
	see("beach.jpg")

	click("Kind")
	click("Images")
	waitUntil(t, "kind filter", func() bool {
		view.Frame()
		return view.HasText("beach.jpg") && !view.HasText("notes.txt")
	})
	click("Clear")
	see("notes.txt")

	click("Extension")
	click(".txt")
	waitUntil(t, "extension filter", func() bool {
		view.Frame()
		return view.HasText("notes.txt") && !view.HasText("beach.jpg")
	})
}

func TestFolderBrowserPreviewUsesSidePanel(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Family Photos")
	writeJourneyFile(t, root, "beach.jpg", []byte("photo"))
	writeJourneyFile(t, root, "notes.txt", []byte("notes"))
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Photos in Drive",
	})
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.status = statusConnected
	view := newTestView(a.view, 1000, 650)
	click := func(label string) {
		t.Helper()
		view.Frame()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %s: %v; shows %q", label, err, view.Texts())
		}
	}
	click("Folders")
	click("Family Photos")
	waitUntil(t, "files", func() bool { view.Frame(); return view.HasText("beach.jpg") })
	click("notes.txt")
	waitUntil(t, "side preview", func() bool {
		view.Frame()
		return view.HasText("Open in default app") && view.HasText("File contents")
	})
	if !view.HasText("beach.jpg") {
		t.Fatalf("side panel replaced the file list: %q", view.Texts())
	}
	if !a.preview.open {
		t.Fatal("preview state is not open")
	}
	click("Close")
	waitUntil(t, "closed preview", func() bool { view.Frame(); return !a.preview.open })
}
