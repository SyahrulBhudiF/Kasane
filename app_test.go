package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

type fakeTokenStore struct {
	mu        sync.Mutex
	token     drive.Token
	loadErr   error
	saveErr   error
	deleteErr error
	saves     int
	deletes   int
}

func (s *fakeTokenStore) Load(ctx context.Context) (drive.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return drive.Token{}, s.loadErr
	}
	if s.token.AccessToken == "" {
		return drive.Token{}, drive.ErrNoToken
	}
	return s.token, nil
}

func (s *fakeTokenStore) Save(ctx context.Context, token drive.Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.token = token
	s.saves++
	return nil
}

func (s *fakeTokenStore) Delete(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.token = drive.Token{}
	s.deletes++
	return nil
}

type fakeConnector struct {
	mu              sync.Mutex
	folders         []storage.Root
	provider        storage.Provider
	connectErr      error
	disconnectErr   error
	connectCalls    int
	disconnectCalls int
	lastID          storage.ObjectID
	lastName        string
	lastClientID    string
	discover        bool
	started         chan struct{}
	block           bool
}

func (c *fakeConnector) SignIn(ctx context.Context, oauth drive.OAuthConfig, discover bool) (driveSignIn, error) {
	c.mu.Lock()
	c.connectCalls++
	c.discover = discover
	c.lastClientID = oauth.ClientID
	started := c.started
	block := c.block
	c.mu.Unlock()
	if started != nil {
		select {
		case <-started:
		default:
			close(started)
		}
	}
	if block {
		<-ctx.Done()
	}
	return driveSignIn{token: drive.Token{AccessToken: "new-token"}, folders: c.folders}, c.connectErr
}

func (c *fakeConnector) OpenFolder(_ context.Context, _ drive.OAuthConfig, _ drive.Token, id storage.ObjectID, name, _ string) (storage.Root, error) {
	c.lastID, c.lastName = id, name
	if id == "" {
		return storage.Root{ID: "new-folder", Name: name}, nil
	}
	for _, folder := range c.folders {
		if folder.ID == id {
			return folder, nil
		}
	}
	return storage.Root{ID: id, Name: "Kasane"}, nil
}

func (c *fakeConnector) OpenProvider(_ context.Context, _ drive.OAuthConfig, _ drive.TokenStore, _ connectionConfig) (storage.Provider, error) {
	return c.provider, nil
}

func (c *fakeConnector) Disconnect(ctx context.Context, store drive.TokenStore) error {
	c.mu.Lock()
	c.disconnectCalls++
	err := c.disconnectErr
	c.mu.Unlock()
	if deleteErr := store.Delete(ctx); deleteErr != nil {
		return deleteErr
	}
	return err
}

var testView *ui.Tester

func newTestView(view func(), w, h float32) *ui.Tester {
	testView = ui.NewTester(view, w, h)
	return testView
}

func clickWithScroll(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	if rect, ok := view.Find(label); ok && (rect.Y < 40 || rect.Y+rect.H > 590) {
		view.Scroll(ui.Point{X: 500, Y: 300}, 0, rect.Y-260)
		view.Frame()
	}
	if err := view.Click(label); err != nil {
		view.Scroll(ui.Point{X: 500, Y: 300}, 0, 200)
		view.Frame()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
}

func waitDone(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	if ch == nil {
		t.Fatalf("%s channel is nil", what)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		select {
		case <-ch:
			return
		default:
		}
		if testView != nil {
			testView.Frame()
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func testApp(t testing.TB, store drive.TokenStore, conn connector, cfg *connectionConfig) *app {
	t.Helper()
	path := t.TempDir() + "/connection.json"
	if cfg != nil {
		if err := saveConnectionConfig(path, *cfg); err != nil {
			t.Fatal(err)
		}
	}
	return newApp(appOptions{ConfigPath: path, Store: store, Connector: conn, ManualPreview: true,
		OAuth: drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"}})
}

func TestOverviewWithoutStorage(t *testing.T) {
	a := testApp(t, &fakeTokenStore{}, &fakeConnector{}, nil)
	view := newTestView(a.view, 1000, 650)
	for _, label := range []string{"Welcome to Kasane", "Not connected", "Connect Google Drive"} {
		if !view.HasText(label) {
			t.Errorf("empty overview is missing %q; shows %q", label, view.Texts())
		}
	}
}

func TestActivitySurvivesRelaunch(t *testing.T) {
	a := testApp(t, &fakeTokenStore{}, &fakeConnector{}, nil)
	for i := 1; i <= 21; i++ {
		a.recordActivity("Finished batch " + strconv.Itoa(i) + ".")
	}
	reopened := newApp(appOptions{ConfigPath: a.configPath, Store: &fakeTokenStore{}, Connector: &fakeConnector{}})
	view := newTestView(reopened.view, 1000, 650)
	if err := view.Click("Activity"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("Finished batch 21.") || view.HasText("Finished batch 1.") || len(reopened.activities) != 20 {
		t.Fatalf("expected the latest 20 entries after relaunch, got %d; visible: %q", len(reopened.activities), view.Texts())
	}
}

func TestDisconnectKeepsLocalHistoryFolder(t *testing.T) {
	root := t.TempDir()
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.synced = syncedFolder{path: root, pairID: "pair"}
	a.status = statusConnected
	a.beginDisconnect()
	waitDone(t, a.disconnectDone, "disconnect")
	if a.status != statusDisconnected {
		t.Fatalf("status = %d, want disconnected", a.status)
	}
	if a.synced.path != root || a.synced.pairID != "pair" {
		t.Fatalf("disconnect removed the local folder: %+v", a.synced)
	}
}

func TestConnectFlow(t *testing.T) {
	store := &fakeTokenStore{}
	conn := &fakeConnector{folders: []storage.Root{
		{ID: "folder-1", Name: "Kasane"}, {ID: "folder-2", Name: "Kasane"},
	}}
	a := testApp(t, store, conn, nil)
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Connect Google Drive"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("Connect Google Drive") || !view.HasText("Continue with Google") {
		t.Fatalf("connect modal missing; shows %q", view.Texts())
	}
	if _, ok := view.AccessNamed("Google OAuth client ID"); ok {
		t.Fatal("sign-in still asks for an OAuth client ID")
	}
	if !view.HasText("Kasane doesn’t request access to your whole Drive. It saves your token in the OS keyring only after you connect a folder.") {
		t.Fatalf("first-run copy does not state the access and credential boundary: %q", view.Texts())
	}
	if err := view.Click("Continue with Google"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.connectDone, "sign-in")
	view.Frame()
	if cfg, err := loadConnectionConfig(a.configPath); err != nil || cfg.RootID != "" || store.saves != 0 {
		t.Fatalf("sign-in alone saved the connection: root=%q saves=%d error=%v", cfg.RootID, store.saves, err)
	}
	if err := view.Click("Use Kasane (ID: folder-2)"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.connectDone, "connect selected folder")
	view.Frame()
	if !view.HasText("Connected") || !view.HasText("Choose local folder") {
		t.Fatalf("connected overview missing; shows %q", view.Texts())
	}
	if view.HasText("Disconnect Google Drive") {
		t.Fatalf("onboarding still shows an account management action: %q", view.Texts())
	}
	if conn.connectCalls != 1 || !conn.discover || conn.lastID != "folder-2" || conn.lastName != "" {
		t.Fatalf("did not connect the selected folder by ID: sign-ins=%d discover=%v id=%q name=%q",
			conn.connectCalls, conn.discover, conn.lastID, conn.lastName)
	}
	cfg, err := loadConnectionConfig(a.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RootID != "folder-2" || cfg.RootName != "Kasane" || cfg.ClientID != "client" || cfg.ClientSecret != "" {
		t.Fatalf("saved config = %+v", cfg)
	}
	if token, err := store.Load(context.Background()); err != nil || token.AccessToken != "new-token" {
		t.Fatalf("expected validated connection token in credential store: %v", err)
	}
	if token, _ := store.Load(context.Background()); token.Binding.RootID != "folder-2" ||
		token.Binding.ClientID != "client" || token.Binding.ClientSecret != "desktop-value" {
		t.Fatalf("stored token is not bound to the selected connection: %+v", token.Binding)
	}
}

func TestCreateFolderAfterSignIn(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		label := "Create folder and connect"
		if cancel {
			label = "Cancel"
		}
		t.Run(label, func(t *testing.T) {
			store := &fakeTokenStore{}
			conn := &fakeConnector{}
			a := testApp(t, store, conn, nil)
			view := newTestView(a.view, 1000, 650)
			for _, button := range []string{"Connect Google Drive", "Continue with Google"} {
				if err := view.Click(button); err != nil {
					t.Fatal(err)
				}
			}
			waitDone(t, a.connectDone, "sign-in")
			view.Frame()
			if !view.HasText("No Kasane folders found in this Google account.") {
				t.Fatalf("missing empty state: %v", view.Texts())
			}
			if !cancel {
				if err := view.Click("New folder name"); err != nil {
					t.Fatal(err)
				}
				view.Key(ui.Ctrl, ui.KeyA)
				view.Type("Project archive")
			}
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			if cancel {
				if view.HasText("Choose a Google Drive folder") || a.signIn != nil || store.saves != 0 || conn.lastName != "" {
					t.Fatal("cancel did not clear the chooser without creating or saving")
				}
				return
			}
			waitDone(t, a.connectDone, "create folder")
			cfg, err := loadConnectionConfig(a.configPath)
			if err != nil || cfg.RootID != "new-folder" || cfg.RootName != "Project archive" || conn.lastName != "Project archive" || conn.lastID != "" || store.saves != 1 {
				t.Fatalf("create did not use the entered name: root=%q name=%q id=%q saves=%d error=%v",
					cfg.RootID, conn.lastName, conn.lastID, store.saves, err)
			}
		})
	}
}

func TestConnectErrorStaysOpen(t *testing.T) {
	conn := &fakeConnector{connectErr: errors.New("drive: authentication required")}
	a := testApp(t, &fakeTokenStore{}, conn, nil)
	view := newTestView(a.view, 1000, 650)
	view.Click("Connect Google Drive")
	view.Click("Continue with Google")
	waitDone(t, a.connectDone, "connect error")
	view.Frame()
	if !view.HasText("drive: authentication required") {
		t.Fatalf("connect error missing; shows %q", view.Texts())
	}
	if !a.connectOpen {
		t.Fatal("connect modal closed after an error")
	}
	cfg, err := loadConnectionConfig(a.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RootID != "" {
		t.Fatalf("failed connection saved a root: %+v", cfg)
	}
}

func TestStartupConnected(t *testing.T) {
	store := &fakeTokenStore{token: drive.Token{AccessToken: "access"}}
	a := testApp(t, store, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Kasane",
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 650)
	if !view.HasText("Connected") || !view.HasText("Choose local folder") {
		t.Fatalf("startup connected missing; shows %q", view.Texts())
	}
}

func TestStartupReconnect(t *testing.T) {
	store := &fakeTokenStore{}
	conn := &fakeConnector{}
	a := testApp(t, store, conn, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Kasane",
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 650)
	if !view.HasText("Reconnect Google Drive") {
		t.Fatalf("reconnect state missing; shows %q", view.Texts())
	}
	if err := view.Click("Reconnect"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("Sign in to restore access to your saved folder: Kasane") {
		t.Fatalf("saved folder is not named: %v", view.Texts())
	}
	if err := view.Click("Continue with Google"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.connectDone, "reconnect")
	if conn.lastID != "folder-1" || conn.discover || conn.lastClientID != "client" {
		t.Fatalf("reconnect did not use saved folder and client: %q %v %q", conn.lastID, conn.discover, conn.lastClientID)
	}
}

func TestStartupKeyringFailure(t *testing.T) {
	store := &fakeTokenStore{loadErr: errors.New("dbus unavailable")}
	a := testApp(t, store, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Kasane",
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 650)
	if !view.HasText("Couldn’t open your saved connection") || !view.HasText("OS keyring: dbus unavailable") {
		t.Fatalf("keyring failure missing; shows %q", view.Texts())
	}
}

func TestStartupRejectsTokenForAnotherConnection(t *testing.T) {
	store := &fakeTokenStore{token: drive.Token{
		AccessToken: "access",
		Binding:     drive.TokenBinding{Provider: providerGoogleDrive, ClientID: "client", RootID: "other-folder"},
	}}
	a := testApp(t, store, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Kasane",
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 650)
	if !view.HasText("Reconnect Google Drive") {
		t.Fatalf("a token for another root was accepted; shows %q", view.Texts())
	}
	if a.token.AccessToken != "" {
		t.Fatal("mismatched token was kept for use")
	}
}

func TestStartupRejectsTokenForAnotherClient(t *testing.T) {
	store := &fakeTokenStore{token: drive.Token{
		AccessToken: "access",
		Binding:     drive.TokenBinding{Provider: providerGoogleDrive, ClientID: "other-client", RootID: "folder-1"},
	}}
	a := testApp(t, store, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Kasane",
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 650)
	if !view.HasText("Reconnect Google Drive") || a.token.AccessToken != "" {
		t.Fatalf("a token for another client was accepted; shows %q", view.Texts())
	}
}

func TestStartupMigratesLegacyClientSecret(t *testing.T) {
	path := t.TempDir() + "/connection.json"
	raw := `{"version":1,"provider":"google-drive","clientId":"legacy-client","clientSecret":"legacy-secret","rootId":"folder-1","rootName":"Kasane"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &fakeTokenStore{token: drive.Token{AccessToken: "access"}}
	a := newApp(appOptions{
		ManualPreview: true,
		ConfigPath:    path, Store: store, Connector: &fakeConnector{},
		OAuth: drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"},
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	if a.status != statusConnected {
		t.Fatalf("legacy connection did not migrate: %s %s", statusName(a.status), a.err)
	}
	token, err := store.Load(context.Background())
	if err != nil || token.Binding.ClientSecret != "legacy-secret" || token.Binding.RootID != "folder-1" {
		t.Fatalf("legacy secret was not moved into the keyring: %+v, %v", token.Binding, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "legacy-secret") || strings.Contains(string(data), "clientSecret") {
		t.Fatalf("settings still contain a client secret: %s", data)
	}
}

func TestDiagnosticsRedacted(t *testing.T) {
	store := &fakeTokenStore{token: drive.Token{
		AccessToken: "SECRET-ACCESS", RefreshToken: "SECRET-REFRESH",
		Binding: drive.TokenBinding{Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1"},
	}}
	a := testApp(t, store, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Private Project",
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	a.mu.Lock()
	report := a.diagnostics()
	a.mu.Unlock()
	for _, forbidden := range []string{"SECRET-ACCESS", "SECRET-REFRESH", "desktop-value", "Private Project", "folder-1"} {
		if strings.Contains(report, forbidden) {
			t.Fatalf("diagnostics leaked %q:\n%s", forbidden, report)
		}
	}
	if !strings.Contains(report, "status: connected") || !strings.Contains(report, "credential: os-keyring") {
		t.Fatalf("diagnostics missing status or credential source:\n%s", report)
	}
	a.mu.Lock()
	a.err = "SECRET-ACCESS at https://upload.example/session"
	report = a.diagnostics()
	a.mu.Unlock()
	if strings.Contains(report, "SECRET-ACCESS") || strings.Contains(report, "upload.example") {
		t.Fatalf("diagnostics leaked a raw error:\n%s", report)
	}
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	view.Scroll(ui.Point{X: 500, Y: 400}, 0, 900)
	view.Frame()
	if err := view.Click("Copy diagnostics"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("Download log") {
		t.Fatalf("settings is missing the log download action: %q", view.Texts())
	}
	if !strings.Contains(view.Clipboard(), "Kasane diagnostics") || strings.Contains(view.Clipboard(), "SECRET-ACCESS") {
		t.Fatalf("copied diagnostics = %q", view.Clipboard())
	}
}

func TestDisconnectPreservesLocalDataAndHistory(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "local", "notes.txt")
	historyFile := filepath.Join(dir, "history", "manifest.json")
	for _, path := range []string{local, historyFile} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "connection.json")
	if err := saveConnectionConfig(configPath, connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Kasane",
	}); err != nil {
		t.Fatal(err)
	}
	store := &fakeTokenStore{token: drive.Token{AccessToken: "access"}}
	a := newApp(appOptions{
		ManualPreview: true,
		ConfigPath:    configPath, Store: store, Connector: &fakeConnector{},
		OAuth: drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"},
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	a.recordActivity("Finished 3 transfers.")
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Disconnect Google Drive"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Disconnect"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.disconnectDone, "disconnect")
	view.Frame()
	if !view.HasText("Not connected") {
		t.Fatalf("disconnect did not finish: %q", view.Texts())
	}
	reopened := newApp(appOptions{ConfigPath: configPath, Store: store, Connector: &fakeConnector{}})
	if len(reopened.activities) != 0 {
		t.Fatal("relaunch restored activity from a disconnected account")
	}
	for _, path := range []string{local, historyFile} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "keep" {
			t.Fatalf("disconnect touched %s: %q, %v", path, data, err)
		}
	}
}

func TestDisconnectFlow(t *testing.T) {
	store := &fakeTokenStore{token: drive.Token{AccessToken: "access"}}
	conn := &fakeConnector{}
	a := testApp(t, store, conn, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Kasane",
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Disconnect Google Drive"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("Disconnect Google Drive?") {
		t.Fatalf("disconnect confirmation missing; shows %q", view.Texts())
	}
	if !view.HasText("Kasane will revoke its saved token and stop using this folder. Files stay in Google Drive, and local files and history stay on this device.") {
		t.Fatalf("disconnect confirmation does not state what stays local: %q", view.Texts())
	}
	if err := view.Click("Disconnect"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.disconnectDone, "disconnect")
	view.Frame()
	if !view.HasText("No storage connected") {
		t.Fatalf("disconnect did not clear storage; shows %q", view.Texts())
	}
	conn.mu.Lock()
	calls := conn.disconnectCalls
	conn.mu.Unlock()
	if calls != 1 {
		t.Fatalf("disconnect calls = %d", calls)
	}
	cfg, err := loadConnectionConfig(a.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RootID != "" {
		t.Fatalf("disconnect kept root: %+v", cfg)
	}
	if store.deletes != 1 {
		t.Fatalf("token deletes = %d", store.deletes)
	}
}

func TestCancelConnect(t *testing.T) {
	conn := &fakeConnector{started: make(chan struct{}), block: true}
	store := &fakeTokenStore{}
	a := testApp(t, store, conn, nil)
	view := newTestView(a.view, 1000, 650)
	view.Click("Connect Google Drive")
	view.Click("Continue with Google")
	waitDone(t, conn.started, "connect start")
	view.Frame()
	if err := view.Click("Cancel connection"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.connectDone, "cancel")
	view.Frame()
	if a.connectBusy {
		t.Fatal("connect still busy after cancel")
	}
	if !view.HasText("Welcome to Kasane") {
		t.Fatalf("cancel did not restore overview; shows %q", view.Texts())
	}
	if cfg, err := loadConnectionConfig(a.configPath); err != nil || cfg.RootID != "" || store.saves != 0 {
		t.Fatalf("late success persisted after cancel: root=%q saves=%d error=%v", cfg.RootID, store.saves, err)
	}
}

func TestDisconnectKeyringFailureKeepsConnectionForRetry(t *testing.T) {
	store := &fakeTokenStore{token: drive.Token{AccessToken: "access"}, deleteErr: errors.New("keyring unavailable")}
	a := testApp(t, store, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "folder-1", RootName: "Kasane",
	})
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Disconnect Google Drive"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Disconnect"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, a.disconnectDone, "disconnect failure")
	view.Frame()
	cfg, err := loadConnectionConfig(a.configPath)
	if err != nil || cfg.RootID != "folder-1" || !view.HasText("Couldn’t open your saved connection") {
		t.Fatalf("failed disconnect did not preserve connection: root=%q error=%v view=%v", cfg.RootID, err, view.Texts())
	}
	if _, ok := view.AccessNamed("Disconnect Google Drive"); !ok {
		t.Fatal("failed credential removal cannot be retried")
	}
}

func TestGoogleSignInNotConfigured(t *testing.T) {
	a := testApp(t, &fakeTokenStore{}, &fakeConnector{}, nil)
	a.oauth = drive.OAuthConfig{}
	view := newTestView(a.view, 1000, 650)
	if err := view.Click("Connect Google Drive"); err != nil {
		t.Fatal(err)
	}
	if info, ok := view.AccessNamed("Continue with Google"); !ok || !info.Disabled || !view.HasText("Google sign-in isn’t configured in this build.") {
		t.Fatalf("missing disabled sign-in state: %+v %v %v", info, ok, view.Texts())
	}
}
