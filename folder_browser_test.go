package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func TestFolderBrowserScrollsOnlyFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Photos")
	a := testApp(t, &fakeTokenStore{}, &fakeConnector{}, nil)
	a.screen = screenFolders
	a.browser = folderBrowser{root: root, rel: "."}
	for i := range 1000 {
		name := fmt.Sprintf("File-%04d.txt", i)
		a.browser.entries = append(a.browser.entries, folderEntry{name: name, detail: "TXT file"})
		if i >= 970 {
			writeJourneyFile(t, root, name, []byte("Preview from the end of the list"))
		}
	}
	view := newTestView(a.view, 760, 580)
	view.Frame()
	for _, mode := range []string{"Grid view", "List view"} {
		if err := view.Click(mode); err != nil {
			t.Fatal(err)
		}
		before, ok := view.Find("Search files")
		if !ok || view.HasText("File-0999.txt") {
			t.Fatalf("%s did not start with a fixed toolbar and only nearby files mounted", mode)
		}
		view.Scroll(ui.Point{X: 320, Y: 340}, 0, 100000)
		if after, ok := view.Find("Search files"); !ok || after != before {
			t.Fatalf("%s moved the toolbar from %v to %v", mode, before, after)
		}
		if err := view.Click("File-0999.txt"); err != nil {
			t.Fatalf("%s: last file isn't clickable: %v", mode, err)
		}
		waitUntil(t, "file preview", func() bool { view.Frame(); return view.HasText("File contents") })
		if err := view.Click("More"); err != nil {
			t.Fatalf("%s: preview menu is inaccessible: %v", mode, err)
		}
		// Background sync publishes page updates while the menu is open.
		a.postSyncUI()
		view.Frame()
		if !view.HasText("Edit name") {
			t.Fatalf("%s: preview menu closed on a page update", mode)
		}
		if err := view.Click("Edit name"); err != nil {
			t.Fatal(err)
		}
		if err := view.Click("Cancel"); err != nil {
			t.Fatal(err)
		}
		if err := view.Click("Back to files"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if !view.HasText("File-0999.txt") {
			t.Fatalf("%s lost the scroll position after closing preview", mode)
		}
	}
}

func TestFolderSettingsDirectionMenuSurvivesPageUpdate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Family Photos")
	writeJourneyFile(t, root, "notes.txt", []byte("notes"))
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Photos in Drive",
	})
	a.manualPreview = false
	for _, acct := range a.manager.list() {
		acct.status = statusConnected
	}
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
	waitUntil(t, "files", func() bool { view.Frame(); return view.HasText("notes.txt") })
	click("Folder settings")
	waitUntil(t, "folder settings", func() bool { view.Frame(); return view.HasText("Sync direction") })
	click("Sync direction")
	// Background sync publishes page updates while the select menu is open.
	a.postSyncUI()
	view.Frame()
	if !view.HasText("Computer to Google Drive") {
		t.Fatalf("sync direction menu closed on a page update: %q", view.Texts())
	}
	click("Computer to Google Drive")
	waitUntil(t, "saved upload-only direction", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.synced.direction == ksync.UploadOnly
	})
}

func TestFolderBrowserSubfolderControlsAtMinimumSize(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Photos")
	writeJourneyFile(t, root, "Summer/photo.txt", []byte("photo"))
	a := testApp(t, &fakeTokenStore{}, &fakeConnector{}, nil)
	view := newTestView(a.view, 760, 580)
	a.browseFolder(root, nil)
	waitUntil(t, "folder", func() bool { view.Frame(); return view.HasText("Summer") })
	if err := view.Click("Summer"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "subfolder", func() bool { view.Frame(); return view.HasText("photo.txt") })
	if rect, ok := view.Find("Add file here"); !ok || rect.X+rect.W > 736 {
		t.Fatalf("add button is clipped: %v", rect)
	}
	for _, filter := range []struct{ button, option string }{
		{"Kind", "Images"}, {"Extension", ".txt"}, {"Size", "Under 1 MB"}, {"Modified", "Last 30 days"},
	} {
		if err := view.Click(filter.button); err != nil {
			t.Fatalf("filter control %s is inaccessible: %v", filter.button, err)
		}
		a.postSyncUI()
		view.Frame()
		if err := view.Click(filter.option); err != nil {
			t.Fatalf("filter option %s is inaccessible after a page update: %v", filter.option, err)
		}
	}
	if rect, ok := view.Find("Search files"); !ok || rect.W < 80 {
		t.Fatalf("search field is too narrow: %v", rect)
	}
	if rect, ok := view.Find("Clear"); !ok || rect.X+rect.W > 736 {
		t.Fatalf("clear button is clipped: %v", rect)
	}
	if err := view.Click("Clear"); err != nil {
		t.Fatal(err)
	}
	writeJourneyFile(t, root, "Summer/new.log", []byte("new"))
	if err := view.Click("Refresh"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "refreshed file", func() bool { view.Frame(); return view.HasText("new.log") })
	if err := view.Click("Extension"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click(".log"); err != nil {
		t.Fatalf("extension menu did not use refreshed entries: %v", err)
	}
	if err := view.Click("Clear"); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"Refresh", "Folder settings", "Up one level"} {
		if err := view.Click(label); err != nil {
			t.Fatalf("%s is inaccessible: %v", label, err)
		}
		if label == "Folder settings" {
			if err := view.Click("Done"); err != nil {
				t.Fatal(err)
			}
		}
		view.Frame()
	}
}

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
	// Background work publishes a page update while the menu is open.
	a.postSyncUI()
	view.Frame()
	if !view.HasText("Images") {
		t.Fatal("kind menu closed on a page update")
	}
	view.Key(0, ui.KeyEscape)
	a.postSyncUI()
	view.Frame()
	if view.HasText("Images") {
		t.Fatal("dismissed kind menu reopened on a page update")
	}
	click("Kind")
	click("Images")
	waitUntil(t, "kind filter", func() bool {
		view.Frame()
		return view.HasText("beach.jpg") && !view.HasText("notes.txt")
	})
	click("Clear")
	see("notes.txt")

	click("Extension")
	a.postSyncUI()
	view.Frame()
	if !view.HasText(".txt") {
		t.Fatal("extension menu closed on a page update")
	}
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
		return view.HasText("Open") && view.HasText("File contents")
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

func TestFolderBrowserPreviewRespondsToWindowWidth(t *testing.T) {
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
	waitUntil(t, "files", func() bool { view.Frame(); return view.HasText("notes.txt") })
	click("notes.txt")
	waitUntil(t, "side preview", func() bool {
		view.Frame()
		return view.HasText("File contents") && view.HasText("Close") && view.HasText("beach.jpg")
	})
	view.Resize(760, 580)
	waitUntil(t, "narrow preview", func() bool {
		view.Frame()
		return view.HasText("Back to files") && !view.HasText("beach.jpg")
	})
	if view.HasText("beach.jpg") {
		t.Fatalf("file list stayed beside the narrow preview: %q", view.Texts())
	}
	if rect, ok := view.Find("Back to files"); !ok || rect.X+rect.W > 736 {
		t.Fatalf("preview control is clipped: %v", rect)
	}
	view.Resize(1000, 650)
	waitUntil(t, "side preview after resize", func() bool {
		view.Frame()
		return view.HasText("Close") && view.HasText("beach.jpg")
	})
	click("Close")
	waitUntil(t, "closed preview", func() bool { view.Frame(); return !a.preview.open })
}
