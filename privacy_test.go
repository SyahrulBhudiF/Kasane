package main

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

// TestFixtureProfileHasNoCredentialPayloadOrSessionURL runs a real fixture
// transfer through the desktop wiring, then scans every persisted surface
// except History. History intentionally stores selected file bytes so the user
// can restore them; it is local recovery data, not a credential or diagnostic.
func TestFixtureProfileHasNoCredentialPayloadOrSessionURL(t *testing.T) {
	ctx := context.Background()
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "upload-SECRET-NAME.txt"), []byte("SECRET-LOCAL-PAYLOAD"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := p.Create(ctx, "root", "download-SECRET-NAME.txt", storage.KindFile, []byte("SECRET-REMOTE-PAYLOAD")); err != nil {
		t.Fatal(err)
	}
	store := &fakeTokenStore{token: drive.Token{
		AccessToken: "SECRET-ACCESS", RefreshToken: "SECRET-REFRESH", Scope: drive.DriveFileScope,
		Binding: drive.TokenBinding{
			Provider: providerGoogleDrive, ClientID: "client", ClientSecret: "SECRET-CLIENT", RootID: "folder-1",
		},
	}}
	a := testApp(t, store, &fakeConnector{provider: p}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "SECRET-ROOT-NAME",
	})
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
	clickAndWait("Transfer new files")
	waitAutoSnapshot(t, a)

	forbidden := []string{
		"SECRET-ACCESS", "SECRET-REFRESH", "SECRET-CLIENT",
		"SECRET-LOCAL-PAYLOAD", "SECRET-REMOTE-PAYLOAD",
		"https://upload", "session/",
	}
	profile := filepath.Dir(a.configPath)
	if _, err := os.Stat(filepath.Join(profile, "sync", a.synced.pairID+".json")); err != nil {
		t.Fatalf("fixture transfer did not persist a journal: %v", err)
	}
	assertNoForbiddenBytes(t, profile, "history", forbidden)
	assertOwnerOnlyProfile(t, profile, "history")

	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) })
	configureCrashLog()
	assertNoForbiddenBytes(t, cache, "", forbidden)
	assertOwnerOnlyProfile(t, cache, "")

	a.mu.Lock()
	report := a.diagnostics()
	a.mu.Unlock()
	for _, value := range append(forbidden, "SECRET-ROOT-NAME", "folder-1", "upload-SECRET-NAME.txt", "download-SECRET-NAME.txt") {
		if strings.Contains(report, value) {
			t.Fatalf("diagnostics leaked %q:\n%s", value, report)
		}
	}

	// The transferred bytes still reached their real destinations; the scan
	// above must not pass because the transfer silently failed.
	if data, err := os.ReadFile(filepath.Join(local, "download-SECRET-NAME.txt")); err != nil || string(data) != "SECRET-REMOTE-PAYLOAD" {
		t.Fatalf("download = %q, %v", data, err)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root", PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, obj := range page.Objects {
		if obj.Name != "upload-SECRET-NAME.txt" {
			continue
		}
		found = true
		opened, err := p.Open(ctx, storage.ReadRequest{ID: obj.ID})
		if err != nil {
			t.Fatal(err)
		}
		data, readErr := io.ReadAll(opened.Body)
		_ = opened.Body.Close()
		if readErr != nil || string(data) != "SECRET-LOCAL-PAYLOAD" {
			t.Fatalf("upload = %q, %v", data, readErr)
		}
	}
	if !found {
		t.Fatal("fixture transfer did not upload the local file")
	}
}

func assertNoForbiddenBytes(t *testing.T, root, skipDir string, forbidden []string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() && rel == skipDir {
			return fs.SkipDir
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, value := range forbidden {
			if bytes.Contains(data, []byte(value)) {
				t.Errorf("%s contains forbidden value %q", rel, value)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertOwnerOnlyProfile(t *testing.T, root, skipDir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() && rel == skipDir {
			return fs.SkipDir
		}
		if rel == "." {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if info.Mode().Perm() != 0o700 {
				t.Errorf("directory %s mode = %o, want 700", rel, info.Mode().Perm())
			}
			return nil
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("file %s mode = %o, want 600", rel, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSelectedFolderRejectsPrivateAppData(t *testing.T) {
	profile := t.TempDir()
	if _, err := selectedFolder(profile, profile); err == nil {
		t.Fatal("selected the Kasane profile as a sync root")
	}
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	if _, err := selectedFolder(filepath.Join(cache, "kasane"), profile); err == nil {
		t.Fatal("selected the Kasane cache as a sync root")
	}
	local := t.TempDir()
	got, err := selectedFolder(local, profile)
	if err != nil || got != local {
		t.Fatalf("ordinary folder = %q, %v", got, err)
	}
	alias := filepath.Join(t.TempDir(), "profile-alias")
	if err := os.Symlink(profile, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := selectedFolder(alias, profile); err == nil {
		t.Fatal("a symlink alias hid the Kasane profile")
	}
}
