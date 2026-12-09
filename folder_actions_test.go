package main

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func TestFolderBrowserAddsDroppedFiles(t *testing.T) {
	root := t.TempDir()
	sourceDir := t.TempDir()
	source := filepath.Join(sourceDir, "dropped.txt")
	if err := os.WriteFile(source, []byte("dropped bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.status = statusDisconnected
	view := newTestView(a.view, 1000, 650)
	a.browseFolder(root, nil)
	waitUntil(t, "folder contents", func() bool {
		view.Frame()
		return view.HasText("Drop files here, or click to browse")
	})
	if !view.DropFiles(ui.Point{X: 500, Y: 400}, source) {
		t.Fatal("the folder drop zone did not take the file")
	}
	waitUntil(t, "dropped file", func() bool {
		data, err := os.ReadFile(filepath.Join(root, "dropped.txt"))
		return err == nil && string(data) == "dropped bytes"
	})
	if !view.DropFiles(ui.Point{X: 500, Y: 400}, source) {
		t.Fatal("the folder drop zone did not take the duplicate file")
	}
	waitUntil(t, "unique duplicate", func() bool {
		_, err := os.Stat(filepath.Join(root, "dropped (2).txt"))
		return err == nil
	})
}

func TestFilePreviewSavesText(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(path, []byte("old text"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.status = statusConnected
	newTestView(a.view, 1000, 650)
	a.browseFolder(root, nil)
	a.openFilePreview("notes.txt")
	waitUntil(t, "text preview", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.preview.open && !a.preview.loading
	})
	a.mu.Lock()
	kind, content := a.preview.kind, a.preview.content
	a.preview.draftSig.Set("new text")
	a.saveFilePreview()
	a.mu.Unlock()
	if kind != previewText || content != "old text" {
		t.Fatalf("preview = kind %d, content %q", kind, content)
	}
	waitUntil(t, "saved text", func() bool {
		data, err := os.ReadFile(path)
		return err == nil && string(data) == "new text"
	})
}

func TestTurnOffSyncPersists(t *testing.T) {
	root := t.TempDir()
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.manualPreview = true
	a.status = statusConnected
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	if err := a.saveSyncedFolder(root, "", "", a.synced.pairID); err != nil {
		t.Fatal(err)
	}
	a.setPairSync(nil, false)
	if !a.synced.disabled || a.syncErr != "" {
		t.Fatalf("sync was not turned off: disabled=%v err=%q", a.synced.disabled, a.syncErr)
	}
	cfg, err := ksync.LoadConfig(filepath.Join(filepath.Dir(a.configPath), "sync", "config.json"))
	if err != nil || len(cfg.Roots) != 1 || !cfg.Roots[0].Disabled {
		t.Fatalf("saved config = %+v, %v", cfg, err)
	}
	a.setPairSync(nil, true)
	if a.synced.disabled {
		t.Fatal("sync was not turned back on")
	}
}

func TestPreferencesPersistTheme(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := savePreferences(path, preferences{Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	if got := loadPreferences(path).Theme; got != "dark" {
		t.Fatalf("theme = %q, want dark", got)
	}
	if normalizeTheme("unexpected") != "system" {
		t.Fatal("an unknown theme did not fall back to system")
	}
}

func TestAppearanceSwitchRepaintsWorkspace(t *testing.T) {
	a := testApp(t, &fakeTokenStore{}, &fakeConnector{}, nil)
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	check := func(choice string, want color.RGBA) {
		t.Helper()
		if got := view.Image().RGBAAt(8, 400); got != want {
			t.Fatalf("%s sidebar pixel = %v, want %v", choice, got, want)
		}
	}
	light, dark := color.RGBA{0xef, 0xec, 0xe8, 255}, color.RGBA{0x1f, 0x1c, 0x1a, 255}
	for _, choice := range []string{"Dark", "Light", "System"} {
		if err := view.Click(choice); err != nil {
			t.Fatal(err)
		}
		switch choice {
		case "Dark":
			view.SetDark(false)
			check(choice, dark)
		case "Light":
			view.SetDark(true)
			check(choice, light)
		case "System":
			view.SetDark(true)
			check(choice, dark)
			view.SetDark(false)
			check(choice, light)
		}
	}
}

func TestFilePreviewRenames(t *testing.T) {
	root := t.TempDir()
	oldPath := filepath.Join(root, "notes.txt")
	otherPath := filepath.Join(root, "other.txt")
	for _, path := range []string{oldPath, otherPath} {
		if err := os.WriteFile(path, []byte("text"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.status = statusDisconnected
	newTestView(a.view, 1000, 650)
	a.browseFolder(root, nil)
	a.openFilePreview("notes.txt")
	waitUntil(t, "preview before rename", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.preview.open && !a.preview.loading
	})
	a.mu.Lock()
	a.beginRenamePreview()
	a.preview.nameSig.Set("renamed.txt")
	a.renameFilePreview()
	a.mu.Unlock()
	if _, err := os.Stat(filepath.Join(root, "renamed.txt")); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old name still exists: %v", err)
	}
	a.mu.Lock()
	if a.preview.name != "renamed.txt" || a.preview.path != filepath.Join(root, "renamed.txt") {
		t.Fatalf("preview after rename = %q, %q", a.preview.name, a.preview.path)
	}
	a.beginRenamePreview()
	a.preview.nameSig.Set("other.txt")
	a.renameFilePreview()
	if a.preview.err == "" {
		t.Fatal("renaming onto an existing file was accepted")
	}
	a.mu.Unlock()
	if _, err := os.Stat(filepath.Join(root, "renamed.txt")); err != nil {
		t.Fatalf("failed rename removed the file: %v", err)
	}
}

func TestFilePreviewRenamesRemoteFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := remote.Create(context.Background(), "root", "notes.txt", storage.KindFile, []byte("text")); err != nil {
		t.Fatal(err)
	}
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{provider: remote}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.synced = syncedFolder{path: root, pairID: syncPairID(providerGoogleDrive, "root", root)}
	a.status = statusConnected
	newTestView(a.view, 1000, 650)
	a.browseFolder(root, nil)
	a.openFilePreview("notes.txt")
	waitUntil(t, "remote preview", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.preview.open && !a.preview.loading
	})
	a.mu.Lock()
	a.beginRenamePreview()
	a.preview.nameSig.Set("renamed.txt")
	a.renameFilePreview()
	a.mu.Unlock()
	waitUntil(t, "remote rename", func() bool {
		_, err := os.Stat(filepath.Join(root, "renamed.txt"))
		return err == nil
	})
	waitUntil(t, "Drive rename", func() bool {
		page, err := remote.List(context.Background(), storage.ListRequest{Parent: "root", PageSize: 100})
		if err != nil {
			return false
		}
		var renamed, old bool
		for _, obj := range page.Objects {
			renamed = renamed || obj.Name == "renamed.txt"
			old = old || obj.Name == "notes.txt"
		}
		return renamed && !old
	})
}
