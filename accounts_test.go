package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

type multiAccountConnector struct {
	mu            sync.Mutex
	nextSignIn    driveSignIn
	nextOpenRoot  storage.Root
	foldersByRoot map[string][]storage.Root
	providers     map[string]*fixture.Adapter // keyed by accountID + ":" + targetRoot
	authFail      map[string]bool             // keyed by accountID
	disconnects   int
}

func (c *multiAccountConnector) SignIn(_ context.Context, _ drive.OAuthConfig, discover bool) (driveSignIn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	res := c.nextSignIn
	if !discover {
		res.folders = nil
	}
	return res, nil
}

func (c *multiAccountConnector) OpenFolder(_ context.Context, _ drive.OAuthConfig, _ drive.Token, id storage.ObjectID, name, _ string) (storage.Root, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id != "" {
		if c.nextOpenRoot.ID == id {
			return c.nextOpenRoot, nil
		}
		for _, list := range c.foldersByRoot {
			for _, f := range list {
				if f.ID == id {
					return f, nil
				}
			}
		}
		return storage.Root{ID: id, Name: string(id)}, nil
	}
	return storage.Root{ID: storage.ObjectID("created-" + name), Name: name}, nil
}

func (c *multiAccountConnector) OpenProvider(ctx context.Context, _ drive.OAuthConfig, store drive.TokenStore, cfg connectionConfig) (storage.Provider, error) {
	c.mu.Lock()
	fail := c.authFail[cfg.accountID]
	rootID := cfg.RootID
	if cfg.targetRoot != "" {
		rootID = cfg.targetRoot
	}
	key := cfg.accountID + ":" + rootID
	provider := c.providers[key]
	c.mu.Unlock()

	if fail {
		return nil, storage.ErrAuthRequired
	}
	tok, err := store.Load(ctx)
	if err != nil {
		return nil, storage.ErrAuthRequired
	}
	if tok.Binding.AccountID != cfg.accountID {
		return nil, storage.ErrAuthRequired
	}
	if provider == nil {
		return nil, storage.ErrNotFound
	}
	return provider, nil
}

func (c *multiAccountConnector) ListFolders(_ context.Context, _ drive.OAuthConfig, _ drive.TokenStore, cfg connectionConfig) ([]storage.Root, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]storage.Root(nil), c.foldersByRoot[cfg.RootID]...), nil
}

func (c *multiAccountConnector) CreateFolder(_ context.Context, _ drive.OAuthConfig, _ drive.TokenStore, cfg connectionConfig, name string) (storage.Root, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := storage.ObjectID(cfg.RootID + "-" + name)
	root := storage.Root{ID: id, Name: name}
	c.foldersByRoot[cfg.RootID] = append(c.foldersByRoot[cfg.RootID], root)
	return root, nil
}

func (c *multiAccountConnector) Disconnect(ctx context.Context, store drive.TokenStore) error {
	c.mu.Lock()
	c.disconnects++
	c.mu.Unlock()
	return store.Delete(ctx)
}

func TestMultiAccountIndependentSyncConflictsReconnectAndDisconnect(t *testing.T) {
	personalDir := t.TempDir()
	workDir := t.TempDir()
	writeJourneyFile(t, personalDir, "family.jpg", []byte("family-bytes"))
	writeJourneyFile(t, workDir, "q4-plan.txt", []byte("work-bytes"))
	writeJourneyFile(t, workDir, "conflict.txt", []byte("local-work"))

	personalDrive := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	workDrive := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := personalDrive.Create(context.Background(), "root", "drive-personal.txt", storage.KindFile, []byte("from-personal-drive")); err != nil {
		t.Fatal(err)
	}
	if _, err := workDrive.Create(context.Background(), "root", "drive-work.txt", storage.KindFile, []byte("from-work-drive")); err != nil {
		t.Fatal(err)
	}
	if _, err := workDrive.Create(context.Background(), "root", "conflict.txt", storage.KindFile, []byte("remote-work")); err != nil {
		t.Fatal(err)
	}

	storesMu := sync.Mutex{}
	stores := map[string]*fakeTokenStore{
		defaultAccountID: {token: drive.Token{
			AccessToken: "personal-token",
			Binding:     drive.TokenBinding{Provider: providerGoogleDrive, ClientID: "client", RootID: "personal-root"},
		}},
	}
	storeFor := func(id string) drive.TokenStore {
		storesMu.Lock()
		defer storesMu.Unlock()
		if s := stores[id]; s != nil {
			return s
		}
		s := &fakeTokenStore{}
		stores[id] = s
		return s
	}

	conn := &multiAccountConnector{
		foldersByRoot: map[string][]storage.Root{
			"personal-root": {{ID: "personal-root", Name: "Personal Photos"}},
			"work-root":     {{ID: "work-root", Name: "Work Docs"}},
		},
		providers: map[string]*fixture.Adapter{
			":personal-root": personalDrive,
		},
		authFail: map[string]bool{},
	}

	cfgPath := filepath.Join(t.TempDir(), "connection.json")
	if err := saveConnectionConfig(cfgPath, connectionConfig{
		Version:  1,
		Provider: providerGoogleDrive,
		Accounts: []accountConfig{{
			ID:       defaultAccountID,
			Provider: providerGoogleDrive,
			Email:    "personal@example.com",
			ClientID: "client",
			RootID:   "personal-root",
			RootName: "Personal Photos",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	stop := func(a *app) {
		t.Helper()
		if a.beginShutdown(nil) {
			waitUntil(t, "workers to checkpoint", func() bool {
				a.mu.Lock()
				defer a.mu.Unlock()
				return a.shutdownFinished
			})
		}
	}

	a := newApp(appOptions{
		ConfigPath:   cfgPath,
		Store:        storeFor(defaultAccountID),
		AccountStore: storeFor,
		Connector:    conn,
		OAuth:        drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"},
		PickFolder:   func(*mygo.Window) (string, error) { return personalDir, nil },
	})
	t.Cleanup(func() { stop(a) })
	a.start()
	waitDone(t, a.startupDone, "startup")

	view := newTestView(a.view, 1000, 700)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		view.Frame()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v; visible %q", label, err, view.Texts())
		}
	}

	// 1. Pair primary local folder with Account 1 (personal@example.com).
	click("Choose folder")
	waitDone(t, a.folderDone, "choose primary folder")
	click("Start syncing")

	// 2. Add Account 2 (work@example.com) from Settings without interrupting Account 1.
	conn.mu.Lock()
	conn.nextSignIn = driveSignIn{
		token:   drive.Token{AccessToken: "work-token-1"},
		folders: []storage.Root{{ID: "work-root", Name: "Work Docs"}},
		account: drive.AccountInfo{Email: "work@example.com", DisplayName: "Work"},
	}
	conn.mu.Unlock()

	click("Settings")
	click("Add Google Drive account")
	click("Continue with Google")
	waitDone(t, a.connectDone, "add account sign-in")
	view.Frame()
	if !view.HasText("Signed in as work@example.com.") {
		t.Fatalf("expected signed-in email in modal: %q", view.Texts())
	}
	click("Use Work Docs")
	waitDone(t, a.connectDone, "add account folder")
	view.Frame()

	a.mu.Lock()
	if len(a.manager.order) != 2 {
		a.mu.Unlock()
		t.Fatalf("expected 2 accounts, got %d", len(a.manager.order))
	}
	workAccountID := a.manager.order[1]
	a.mu.Unlock()

	// Register Account 2's Drive provider keyed strictly by workAccountID.
	conn.mu.Lock()
	conn.providers[workAccountID+":work-root"] = workDrive
	conn.mu.Unlock()

	// Verify both accounts appear clearly in Settings and Footer.
	if !view.HasText("personal@example.com") || !view.HasText("work@example.com") || !view.HasText("Google Drive · 2 accounts") {
		t.Fatalf("multi-account UI missing account labels: %q", view.Texts())
	}

	// Adding the same Google account again must be rejected.
	conn.mu.Lock()
	conn.nextSignIn = driveSignIn{
		token:   drive.Token{AccessToken: "duplicate-token"},
		account: drive.AccountInfo{Email: "work@example.com"},
	}
	conn.mu.Unlock()
	click("Add Google Drive account")
	click("Continue with Google")
	waitDone(t, a.connectDone, "duplicate account sign-in")
	view.Frame()
	if !view.HasText("already connected") {
		t.Fatalf("duplicate account was not rejected: %q", view.Texts())
	}
	a.mu.Lock()
	if len(a.manager.order) != 2 {
		a.mu.Unlock()
		t.Fatalf("duplicate account was added: %d accounts", len(a.manager.order))
	}
	a.mu.Unlock()
	storesMu.Lock()
	if len(stores) != 2 {
		storesMu.Unlock()
		t.Fatalf("duplicate account created a token store: %d", len(stores))
	}
	storesMu.Unlock()
	click("Cancel")

	// 3. Map workDir strictly to Account 2 via Add another folder modal.
	click("Overview")
	a.publish(func() { a.pickFolder = func(*mygo.Window) (string, error) { return workDir, nil } })
	click("Add another folder")
	waitUntil(t, "add pair modal ready", func() bool {
		view.Frame()
		return view.HasText("Google Drive account")
	})
	a.publish(func() { a.switchPairAccount(workAccountID) })
	waitUntil(t, "work account folders listed", func() bool {
		view.Frame()
		return view.HasText("Use Work Docs")
	})
	click("Use Work Docs")
	waitUntil(t, "work pair added", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.extraPairs) == 1 && a.extraPairs[0].root.AccountID == workAccountID
	})

	// 4. Verify independent sync and ZERO cross-account file transfer.
	waitUntil(t, "personal sync complete", func() bool {
		_, up := findRemote(t, personalDrive, "family.jpg")
		_, down := os.Stat(filepath.Join(personalDir, "drive-personal.txt"))
		return up && down == nil
	})
	waitUntil(t, "work sync complete with conflict detected", func() bool {
		_, up := findRemote(t, workDrive, "q4-plan.txt")
		_, down := os.Stat(filepath.Join(workDir, "drive-work.txt"))
		a.mu.Lock()
		phase := a.extraPairs[0].auto.phase
		a.mu.Unlock()
		return up && down == nil && phase == autoSyncDifferentCopies
	})

	// Cross-account isolation assertions.
	if _, leaked := findRemote(t, personalDrive, "q4-plan.txt"); leaked {
		t.Fatal("work file leaked into personal Google Drive account")
	}
	if _, leaked := findRemote(t, workDrive, "family.jpg"); leaked {
		t.Fatal("personal file leaked into work Google Drive account")
	}
	if _, leaked := os.Stat(filepath.Join(personalDir, "drive-work.txt")); !os.IsNotExist(leaked) {
		t.Fatal("work remote file leaked into personal local folder")
	}
	if _, leaked := os.Stat(filepath.Join(workDir, "drive-personal.txt")); !os.IsNotExist(leaked) {
		t.Fatal("personal remote file leaked into work local folder")
	}

	// Verify SyncManager mappings and clear account display on Overview & Folders.
	a.mu.Lock()
	personalMap := a.manager.mappings[filepath.Clean(personalDir)]
	workMap := a.manager.mappings[filepath.Clean(workDir)]
	a.mu.Unlock()
	if personalMap.accountID != defaultAccountID || workMap.accountID != workAccountID || workMap.remoteFolderID != "work-root" {
		t.Fatalf("mappings mismatch: personal=%+v work=%+v", personalMap, workMap)
	}
	view.Frame()
	if !view.HasText("work@example.com / Work Docs") {
		t.Fatalf("Overview did not show account attribution for Work folder: %q", view.Texts())
	}
	click("Folders")
	view.Frame()
	if !view.HasText("Google Drive accounts") {
		t.Fatalf("Folders screen missing account search input: %q", view.Texts())
	}
	if !view.HasText("personal@example.com / Personal Photos") || !view.HasText("work@example.com / Work Docs") {
		t.Fatalf("default all-accounts view missing folders: %q", view.Texts())
	}
	selectFolderAccount(t, view, "work@example.com")
	view.Frame()
	if !view.HasText("work@example.com / Work Docs") || view.HasText("personal@example.com / Personal Photos") || !view.HasText("Synced folders · 1 of 2 accounts") {
		t.Fatalf("single-account search filter did not work: %q", view.Texts())
	}
	selectFolderAccount(t, view, "personal@example.com")
	view.Frame()
	if !view.HasText("work@example.com / Work Docs") || !view.HasText("personal@example.com / Personal Photos") || !view.HasText("Synced folders · 2 of 2 accounts") {
		t.Fatalf("multi-account search filter did not work: %q", view.Texts())
	}

	// 5. Auth failure on Account 2 isolates to Account 2; Account 1 keeps syncing.
	a.publish(func() { a.markAccountReconnect(workAccountID, "Google Drive needs you to sign in again.") })
	view.Frame()
	writeJourneyFile(t, personalDir, "still-syncing.txt", []byte("personal-ok"))
	a.publish(a.syncNow)
	waitUntil(t, "personal continues syncing while work needs reconnect", func() bool {
		_, ok := findRemote(t, personalDrive, "still-syncing.txt")
		return ok
	})

	// Reconnecting Account 2 with the WRONG email must be rejected.
	click("Settings")
	view.Frame()
	if !view.HasText("work@example.com · Reconnect needed") {
		t.Fatalf("Settings did not show reconnect state for work account: %q", view.Texts())
	}
	conn.mu.Lock()
	conn.nextSignIn = driveSignIn{
		token:   drive.Token{AccessToken: "wrong-account-token"},
		account: drive.AccountInfo{Email: "personal@example.com"},
	}
	conn.mu.Unlock()
	click("Reconnect")
	click("Continue with Google")
	waitDone(t, a.connectDone, "wrong account reconnect")
	view.Frame()
	if !view.HasText("expected work@example.com") {
		t.Fatalf("wrong-account reconnect was not rejected: %q", view.Texts())
	}
	if tok, _ := storeFor(workAccountID).Load(context.Background()); tok.AccessToken != "work-token-1" {
		t.Fatalf("wrong-account reconnect overwrote work token: %+v", tok)
	}

	// Reconnect Account 2 with the RIGHT email -> work folder resumes syncing!
	conn.mu.Lock()
	conn.nextSignIn = driveSignIn{
		token:   drive.Token{AccessToken: "work-token-2"},
		account: drive.AccountInfo{Email: "work@example.com"},
	}
	conn.nextOpenRoot = storage.Root{ID: "work-root", Name: "Work Docs"}
	conn.mu.Unlock()
	click("Continue with Google")
	waitDone(t, a.connectDone, "right account reconnect")
	writeJourneyFile(t, workDir, "after-reconnect.txt", []byte("resumed-work"))
	a.publish(a.syncNow)
	waitUntil(t, "work resumes after reconnect", func() bool {
		_, ok := findRemote(t, workDrive, "after-reconnect.txt")
		return ok
	})
	if tok, _ := storeFor(workAccountID).Load(context.Background()); tok.AccessToken != "work-token-2" || tok.Binding.AccountID != workAccountID {
		t.Fatalf("reconnected work token = %+v", tok)
	}

	// 6. Verify restart loads both accounts independently.
	stop(a)
	restarted := newApp(appOptions{
		ConfigPath:   cfgPath,
		Store:        storeFor(defaultAccountID),
		AccountStore: storeFor,
		Connector:    conn,
		OAuth:        drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"},
	})
	t.Cleanup(func() { stop(restarted) })
	restarted.start()
	waitDone(t, restarted.startupDone, "restart multi-account")
	restarted.mu.Lock()
	if len(restarted.manager.order) != 2 ||
		restarted.accountStatus(restarted.accountByID(defaultAccountID)) != statusConnected ||
		restarted.accountStatus(restarted.accountByID(workAccountID)) != statusConnected {
		restarted.mu.Unlock()
		t.Fatalf("restart did not restore both connected accounts")
	}
	restarted.mu.Unlock()

	// 7. Disconnect Account 2 without affecting Account 1 or local files.
	rView := newTestView(restarted.view, 1000, 700)
	defer rView.Close()
	if err := rView.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	restarted.publish(func() { restarted.requestDisconnectAccount(workAccountID) })
	rView.Frame()
	if !rView.HasText("Disconnect work@example.com?") {
		t.Fatalf("disconnect dialog did not name work account: %q", rView.Texts())
	}
	if err := rView.Click("Disconnect"); err != nil {
		t.Fatal(err)
	}
	waitDone(t, restarted.disconnectDone, "disconnect work account")
	rView.Frame()

	// Account 2 token deleted, Account 1 token intact and still syncing!
	if _, err := storeFor(workAccountID).Load(context.Background()); err == nil {
		t.Fatal("work account token was not deleted on disconnect")
	}
	if tok, err := storeFor(defaultAccountID).Load(context.Background()); err != nil || tok.AccessToken != "personal-token" {
		t.Fatalf("personal account token affected by disconnecting work: %+v, %v", tok, err)
	}
	// The removed account's extra folder mapping must be cleaned up while the
	// primary folder and local files remain.
	restarted.mu.Lock()
	if len(restarted.extraPairs) != 0 {
		restarted.mu.Unlock()
		t.Fatalf("removed account's extra folder pair stayed mapped: %+v", restarted.extraPairs)
	}
	restarted.mu.Unlock()
	syncCfg, err := ksync.LoadConfig(filepath.Join(filepath.Dir(cfgPath), "sync", "config.json"))
	if err != nil || len(syncCfg.Roots) != 1 || syncCfg.Roots[0].Path != personalDir {
		t.Fatalf("sync config after disconnect = %+v, %v", syncCfg, err)
	}
	writeJourneyFile(t, personalDir, "after-work-removed.txt", []byte("still-alive"))
	writeJourneyFile(t, workDir, "must-not-cross-sync.txt", []byte("stay-disconnected"))
	restarted.publish(restarted.syncNow)
	waitUntil(t, "personal still syncs after work removed", func() bool {
		_, ok := findRemote(t, personalDrive, "after-work-removed.txt")
		return ok
	})
	if _, leaked := findRemote(t, personalDrive, "must-not-cross-sync.txt"); leaked {
		t.Fatal("disconnected work folder cross-synced into personal Drive")
	}
	// Diagnostics must not leak account emails or tokens.
	restarted.mu.Lock()
	diag := restarted.diagnostics()
	restarted.mu.Unlock()
	for _, secret := range []string{"personal@example.com", "work@example.com", "personal-token", "work-token-2"} {
		if strings.Contains(diag, secret) {
			t.Fatalf("diagnostics leaked %q:\n%s", secret, diag)
		}
	}
}

func TestRemovingPrimaryAccountDetachesFolderWithoutCrossSync(t *testing.T) {
	personalDir := t.TempDir()
	workDir := t.TempDir()
	writeJourneyFile(t, personalDir, "personal.txt", []byte("personal-bytes"))
	writeJourneyFile(t, workDir, "work.txt", []byte("work-bytes"))
	personalDrive := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	workDrive := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})

	storesMu := sync.Mutex{}
	stores := map[string]*fakeTokenStore{
		defaultAccountID: {token: drive.Token{
			AccessToken: "personal-token",
			Binding:     drive.TokenBinding{Provider: providerGoogleDrive, ClientID: "client", RootID: "personal-root"},
		}},
		"acct-work": {token: drive.Token{
			AccessToken: "work-token",
			Binding: drive.TokenBinding{
				Provider: providerGoogleDrive, AccountID: "acct-work", ClientID: "client", RootID: "work-root",
			},
		}},
	}
	storeFor := func(id string) drive.TokenStore {
		storesMu.Lock()
		defer storesMu.Unlock()
		return stores[id]
	}
	conn := &multiAccountConnector{
		foldersByRoot: map[string][]storage.Root{
			"personal-root": {{ID: "personal-root", Name: "Personal Photos"}},
			"work-root":     {{ID: "work-root", Name: "Work Docs"}},
		},
		providers: map[string]*fixture.Adapter{
			":personal-root":      personalDrive,
			"acct-work:work-root": workDrive,
		},
		authFail: map[string]bool{},
	}
	cfgPath := filepath.Join(t.TempDir(), "connection.json")
	if err := saveConnectionConfig(cfgPath, connectionConfig{
		Version:  1,
		Provider: providerGoogleDrive,
		Accounts: []accountConfig{
			{ID: defaultAccountID, Provider: providerGoogleDrive, Email: "personal@example.com", ClientID: "client", RootID: "personal-root", RootName: "Personal Photos"},
			{ID: "acct-work", Provider: providerGoogleDrive, Email: "work@example.com", ClientID: "client", RootID: "work-root", RootName: "Work Docs", KeyringKey: "oauth-acct-work"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	stop := func(a *app) {
		t.Helper()
		if a.beginShutdown(nil) {
			waitUntil(t, "workers to checkpoint", func() bool {
				a.mu.Lock()
				defer a.mu.Unlock()
				return a.shutdownFinished
			})
		}
	}
	a := newApp(appOptions{
		ConfigPath:   cfgPath,
		Store:        storeFor(defaultAccountID),
		AccountStore: storeFor,
		Connector:    conn,
		OAuth:        drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"},
		PickFolder:   func(*mygo.Window) (string, error) { return personalDir, nil },
	})
	t.Cleanup(func() { stop(a) })
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 700)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		view.Frame()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v; visible %q", label, err, view.Texts())
		}
	}
	click("Choose folder")
	waitDone(t, a.folderDone, "choose primary folder")
	click("Start syncing")

	// Add the work account's folder as an extra pair.
	a.publish(func() { a.pickFolder = func(*mygo.Window) (string, error) { return workDir, nil } })
	click("Add another folder")
	waitUntil(t, "add pair modal", func() bool {
		view.Frame()
		return view.HasText("Google Drive account")
	})
	a.publish(func() { a.switchPairAccount("acct-work") })
	waitUntil(t, "work folders", func() bool {
		view.Frame()
		return view.HasText("Use Work Docs")
	})
	click("Use Work Docs")
	waitUntil(t, "both pairs syncing", func() bool {
		_, personalUp := findRemote(t, personalDrive, "personal.txt")
		_, workUp := findRemote(t, workDrive, "work.txt")
		return personalUp && workUp
	})

	// Disconnect the primary account while the work account remains connected.
	a.publish(func() { a.requestDisconnectAccount(defaultAccountID) })
	view.Frame()
	if !view.HasText("Disconnect personal@example.com?") {
		t.Fatalf("disconnect dialog did not name primary account: %q", view.Texts())
	}
	click("Disconnect")
	waitUntil(t, "primary account removed", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.manager.order) == 1 && a.manager.order[0] == "acct-work"
	})
	waitUntil(t, "sync config saved", func() bool {
		cfg, err := ksync.LoadConfig(filepath.Join(filepath.Dir(cfgPath), "sync", "config.json"))
		return err == nil && len(cfg.Roots) == 2 && cfg.Roots[0].AccountID == defaultAccountID && cfg.Roots[1].AccountID == "acct-work"
	})

	a.mu.Lock()
	if a.status != statusConnected {
		a.mu.Unlock()
		t.Fatalf("new primary status = %v, want connected", a.status)
	}
	if a.synced.path != personalDir || a.synced.accountID != defaultAccountID || a.synced.remoteID != "personal-root" {
		a.mu.Unlock()
		t.Fatalf("orphaned primary folder changed: %+v", a.synced)
	}
	if len(a.extraPairs) != 1 || a.extraPairs[0].root.AccountID != "acct-work" {
		a.mu.Unlock()
		t.Fatalf("work extra pair affected: %+v", a.extraPairs)
	}
	a.mu.Unlock()
	if a.matchesDriveFolder() {
		t.Fatal("orphaned primary folder still matched the new primary account")
	}

	// Work pair keeps syncing under its own account.
	writeJourneyFile(t, workDir, "work-after.txt", []byte("work-after"))
	a.publish(a.syncNow)
	waitUntil(t, "work pair continues syncing", func() bool {
		_, ok := findRemote(t, workDrive, "work-after.txt")
		return ok
	})

	// The orphaned local folder must never cross-sync into the work account.
	writeJourneyFile(t, personalDir, "orphan-after.txt", []byte("orphan-after"))
	writeJourneyFile(t, workDir, "work-marker.txt", []byte("marker"))
	a.publish(a.syncNow)
	waitUntil(t, "work marker uploaded", func() bool {
		_, ok := findRemote(t, workDrive, "work-marker.txt")
		return ok
	})
	if _, leaked := findRemote(t, workDrive, "orphan-after.txt"); leaked {
		t.Fatal("orphaned folder uploaded into the remaining account")
	}
	if _, leaked := findRemote(t, personalDrive, "orphan-after.txt"); leaked {
		t.Fatal("orphaned folder synced after its account was removed")
	}

	// Previewing the orphaned folder must fail clearly without starting work.
	a.publish(func() { a.folder = folderSetup{open: true, path: personalDir} })
	a.publish(a.previewFolder)
	waitUntil(t, "orphan preview error", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return strings.Contains(a.folder.err, "Reconnect")
	})
	a.mu.Lock()
	if a.folder.cancel != nil {
		a.mu.Unlock()
		t.Fatal("orphaned preview started a transfer")
	}
	a.mu.Unlock()
	a.publish(func() { a.folder = folderSetup{} })

	// Editing rules on the orphaned folder keeps its binding and does not
	// silently move it to the new primary account.
	a.publish(func() {
		a.folder = folderSetup{open: true, setup: true, path: personalDir, exclude: "temp", skipSig: ui.NewSignal(true)}
	})
	waitUntil(t, "orphan rules draft", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.folder.open && a.folder.exclude == "temp"
	})
	a.publish(a.startFolderSetup)
	waitUntil(t, "orphan rules saved", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.synced.exclude == "temp" && !a.folder.open
	})
	a.mu.Lock()
	if a.synced.accountID != defaultAccountID || a.synced.remoteID != "personal-root" || a.synced.pairID == "" {
		a.mu.Unlock()
		t.Fatalf("editing rules rebound orphaned folder: %+v", a.synced)
	}
	a.mu.Unlock()

	// Explicitly choosing the folder again for the new primary account rebinds
	// it; keep sync paused so this test does not upload local files.
	a.publish(func() {
		a.paused = true
		a.pickFolder = func(*mygo.Window) (string, error) { return personalDir, nil }
	})
	a.publish(a.chooseLocalFolderAuto)
	waitUntil(t, "rebind setup modal", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.folder.open && a.folder.setup && a.folder.rebind
	})
	a.publish(a.startFolderSetup)
	waitUntil(t, "rebound to work account", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.synced.accountID == "acct-work" && a.synced.remoteID == "work-root" && a.synced.path == personalDir
	})
}

func TestLoadSyncedFolderKeepsNonPrimaryRootAsExtraPair(t *testing.T) {
	workDir := t.TempDir()
	personalAcct := accountConfig{
		ID: defaultAccountID, Provider: providerGoogleDrive, Email: "personal@example.com",
		ClientID: "client", RootID: "personal-root", RootName: "Personal",
	}
	workAcct := accountConfig{
		ID: "acct-work", Provider: providerGoogleDrive, Email: "work@example.com",
		ClientID: "client", RootID: "work-root", RootName: "Work", KeyringKey: "oauth-acct-work",
	}
	cfgPath := filepath.Join(t.TempDir(), "connection.json")
	if err := saveConnectionConfig(cfgPath, connectionConfig{
		Version: 1, Provider: providerGoogleDrive, Accounts: []accountConfig{personalAcct, workAcct},
	}); err != nil {
		t.Fatal(err)
	}
	pairID := syncPairIDForAccount(providerGoogleDrive, "acct-work", "work-root", workDir)
	if err := ksync.SaveConfig(filepath.Join(filepath.Dir(cfgPath), "sync", "config.json"), ksync.Config{
		Version: ksync.ConfigVersion,
		Roots: []ksync.RootConfig{{
			ID: ksync.RootID(pairID), Path: workDir, AccountID: "acct-work",
			RemoteID: "work-root", RemoteName: "Work", ConnectionID: workAcct.connectionID(),
		}},
	}); err != nil {
		t.Fatal(err)
	}
	a := newApp(appOptions{ConfigPath: cfgPath, Store: &fakeTokenStore{}, Connector: &fakeConnector{}})
	if a.synced.path != "" {
		t.Fatalf("non-primary root became primary folder: %+v", a.synced)
	}
	if len(a.extraPairs) != 1 || a.extraPairs[0].root.Path != workDir || a.extraPairs[0].root.AccountID != "acct-work" {
		t.Fatalf("extra pairs = %+v", a.extraPairs)
	}
}

func TestFolderGroupTabsScopeAddFolderToActiveAccount(t *testing.T) {
	personalDir, workDir, newDir := t.TempDir(), t.TempDir(), t.TempDir()
	personalAcct := accountConfig{
		ID: defaultAccountID, Provider: providerGoogleDrive, Email: "personal@example.com",
		ClientID: "client", RootID: "personal-root", RootName: "Personal Photos",
	}
	workAcct := accountConfig{
		ID: "acct-work", Provider: providerGoogleDrive, Email: "work@example.com",
		ClientID: "client", RootID: "work-root", RootName: "Work Docs", KeyringKey: "oauth-acct-work",
	}
	storesMu := sync.Mutex{}
	stores := map[string]*fakeTokenStore{
		defaultAccountID: {token: drive.Token{
			AccessToken: "personal-token",
			Binding:     drive.TokenBinding{Provider: providerGoogleDrive, ClientID: "client", RootID: "personal-root"},
		}},
		"acct-work": {token: drive.Token{
			AccessToken: "work-token",
			Binding: drive.TokenBinding{
				Provider: providerGoogleDrive, AccountID: "acct-work", ClientID: "client", RootID: "work-root",
			},
		}},
	}
	storeFor := func(id string) drive.TokenStore {
		storesMu.Lock()
		defer storesMu.Unlock()
		return stores[id]
	}
	conn := &multiAccountConnector{
		foldersByRoot: map[string][]storage.Root{
			"personal-root": {{ID: "personal-root", Name: "Personal Photos"}},
			"work-root":     {{ID: "work-root", Name: "Work Docs"}},
		},
		providers: map[string]*fixture.Adapter{
			":personal-root":                      fixture.New(fixture.Options{}),
			"acct-work:work-root":                 fixture.New(fixture.Options{}),
			"acct-work:work-root-New Work Folder": fixture.New(fixture.Options{}),
		},
		authFail: map[string]bool{},
	}
	cfgPath := filepath.Join(t.TempDir(), "connection.json")
	if err := saveConnectionConfig(cfgPath, connectionConfig{
		Version: 1, Provider: providerGoogleDrive, Accounts: []accountConfig{personalAcct, workAcct},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ksync.SaveConfig(filepath.Join(filepath.Dir(cfgPath), "sync", "config.json"), ksync.Config{
		Version: ksync.ConfigVersion,
		Roots: []ksync.RootConfig{
			{
				ID:   ksync.RootID(syncPairIDForAccount(providerGoogleDrive, defaultAccountID, "personal-root", personalDir)),
				Path: personalDir, AccountID: defaultAccountID, RemoteID: "personal-root", RemoteName: "Personal Photos",
			},
			{
				ID:   ksync.RootID(syncPairIDForAccount(providerGoogleDrive, "acct-work", "work-root", workDir)),
				Path: workDir, AccountID: "acct-work", RemoteID: "work-root", RemoteName: "Work Docs",
				ConnectionID: workAcct.connectionID(),
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	stop := func(a *app) {
		t.Helper()
		if a.beginShutdown(nil) {
			waitUntil(t, "workers to checkpoint", func() bool {
				a.mu.Lock()
				defer a.mu.Unlock()
				return a.shutdownFinished
			})
		}
	}
	a := newApp(appOptions{
		ConfigPath:   cfgPath,
		Store:        storeFor(defaultAccountID),
		AccountStore: storeFor,
		Connector:    conn,
		OAuth:        drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"},
		PickFolder:   func(*mygo.Window) (string, error) { return newDir, nil },
	})
	t.Cleanup(func() { stop(a) })
	a.start()
	waitDone(t, a.startupDone, "startup")
	view := newTestView(a.view, 1000, 700)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		view.Frame()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v; visible %q", label, err, view.Texts())
		}
	}

	click("Folders")
	view.Frame()
	if !view.HasText("Google Drive accounts") {
		t.Fatalf("missing account search input: %q", view.Texts())
	}
	if !view.HasText("personal@example.com / Personal Photos") || !view.HasText("work@example.com / Work Docs") {
		t.Fatalf("default all-accounts view missing folders: %q", view.Texts())
	}
	selectFolderAccount(t, view, "work@example.com")
	view.Frame()
	if !view.HasText("work@example.com / Work Docs") || view.HasText("personal@example.com / Personal Photos") {
		t.Fatalf("work filter did not filter folders: %q", view.Texts())
	}

	// Add another folder from the active work tab must bind to the work account.
	click("Add another folder")
	waitUntil(t, "add folder modal", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.addPair.open && a.addPair.path == newDir && !a.addPair.busy
	})
	a.mu.Lock()
	if a.addPair.accountID != "acct-work" {
		accountID := a.addPair.accountID
		a.mu.Unlock()
		t.Fatalf("add folder draft used account %q, want active work account", accountID)
	}
	a.mu.Unlock()
	view.Frame()
	if !view.HasText("work@example.com") {
		t.Fatalf("add folder modal did not show active account: %q", view.Texts())
	}

	a.publish(func() { a.createPairFolder("New Work Folder") })
	waitUntil(t, "new work folder pair", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, pair := range a.extraPairs {
			if pair.root.Path == newDir && pair.root.AccountID == "acct-work" {
				return true
			}
		}
		return false
	})
	waitUntil(t, "new folder visible under work filter", func() bool {
		view.Frame()
		return view.HasText("work@example.com / New Work Folder") && !view.HasText("personal@example.com / Personal Photos")
	})
	selectFolderAccount(t, view, "personal@example.com")
	view.Frame()
	if !view.HasText("personal@example.com / Personal Photos") || !view.HasText("work@example.com / New Work Folder") || !view.HasText("Synced folders · 2 of 2 accounts") {
		t.Fatalf("multi-account selection did not show both folders: %q", view.Texts())
	}
}

func TestTenAccountsSyncIndependently(t *testing.T) {
	const count = 10
	dirs := make([]string, count)
	providers := make([]*fixture.Adapter, count)
	foldersByRoot := make(map[string][]storage.Root, count)
	providerMap := make(map[string]*fixture.Adapter, count)
	accounts := make([]accountConfig, count)
	stores := make(map[string]*fakeTokenStore, count)
	roots := make([]ksync.RootConfig, count)
	for i := 0; i < count; i++ {
		dirs[i] = t.TempDir()
		writeJourneyFile(t, dirs[i], fmt.Sprintf("file-%d.txt", i+1), []byte(fmt.Sprintf("payload-%d", i+1)))
		providers[i] = fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
		id := defaultAccountID
		keyring := ""
		if i > 0 {
			id = fmt.Sprintf("acct-%d", i+1)
			keyring = "oauth-" + id
		}
		rootID := fmt.Sprintf("root-%d", i+1)
		accounts[i] = accountConfig{
			ID: id, Provider: providerGoogleDrive, Email: fmt.Sprintf("account%d@example.com", i+1),
			ClientID: "client", RootID: rootID, RootName: fmt.Sprintf("Drive %d", i+1), KeyringKey: keyring,
		}
		foldersByRoot[rootID] = []storage.Root{{ID: storage.ObjectID(rootID), Name: fmt.Sprintf("Drive %d", i+1)}}
		bindingAccount := ""
		if i > 0 {
			bindingAccount = id
		}
		stores[id] = &fakeTokenStore{token: drive.Token{
			AccessToken: fmt.Sprintf("token-%d", i+1),
			Binding: drive.TokenBinding{
				Provider: providerGoogleDrive, AccountID: bindingAccount, ClientID: "client", RootID: rootID,
			},
		}}
		providerMap[bindingAccount+":"+rootID] = providers[i]
		roots[i] = ksync.RootConfig{
			ID:           ksync.RootID(syncPairIDForAccount(providerGoogleDrive, id, rootID, dirs[i])),
			Path:         dirs[i],
			AccountID:    id,
			RemoteID:     rootID,
			RemoteName:   fmt.Sprintf("Drive %d", i+1),
			ConnectionID: accounts[i].connectionID(),
		}
	}
	storesMu := sync.Mutex{}
	storeFor := func(id string) drive.TokenStore {
		storesMu.Lock()
		defer storesMu.Unlock()
		return stores[id]
	}
	conn := &multiAccountConnector{
		foldersByRoot: foldersByRoot,
		providers:     providerMap,
		authFail:      map[string]bool{},
	}
	cfgPath := filepath.Join(t.TempDir(), "connection.json")
	if err := saveConnectionConfig(cfgPath, connectionConfig{
		Version: 1, Provider: providerGoogleDrive, Accounts: accounts,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ksync.SaveConfig(filepath.Join(filepath.Dir(cfgPath), "sync", "config.json"), ksync.Config{
		Version: ksync.ConfigVersion, Roots: roots,
	}); err != nil {
		t.Fatal(err)
	}
	stop := func(a *app) {
		t.Helper()
		if a.beginShutdown(nil) {
			waitUntil(t, "workers to checkpoint", func() bool {
				a.mu.Lock()
				defer a.mu.Unlock()
				return a.shutdownFinished
			})
		}
	}
	a := newApp(appOptions{
		ConfigPath:   cfgPath,
		Store:        storeFor(defaultAccountID),
		AccountStore: storeFor,
		Connector:    conn,
		OAuth:        drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"},
	})
	t.Cleanup(func() { stop(a) })
	a.start()
	waitDone(t, a.startupDone, "startup ten accounts")

	waitUntil(t, "all ten accounts synced independently", func() bool {
		for i := range count {
			if _, ok := findRemote(t, providers[i], fmt.Sprintf("file-%d.txt", i+1)); !ok {
				return false
			}
		}
		return true
	})
	for i := range count {
		page, err := providers[i].List(context.Background(), storage.ListRequest{Parent: "root"})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Objects) != 1 || page.Objects[0].Name != fmt.Sprintf("file-%d.txt", i+1) {
			t.Fatalf("account %d received unexpected files: %+v", i+1, page.Objects)
		}
	}
	a.mu.Lock()
	if len(a.manager.order) != count || len(a.manager.mappings) != count {
		a.mu.Unlock()
		t.Fatalf("manager accounts=%d mappings=%d, want %d", len(a.manager.order), len(a.manager.mappings), count)
	}
	a.mu.Unlock()

	view := newTestView(a.view, 1000, 650)
	defer view.Close()
	if err := view.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("Google Drive accounts") {
		t.Fatalf("ten-account search input missing: %q", view.Texts())
	}
	if !view.HasText("account1@example.com / Drive 1") || !view.HasText("account10@example.com / Drive 10") {
		t.Fatalf("all-account folders missing: %q", view.Texts())
	}
	// Search must keep focus and query across background page updates.
	if err := view.Click("Google Drive accounts"); err != nil {
		t.Fatal(err)
	}
	view.Type("account7")
	waitUntil(t, "account7 search suggestion", func() bool {
		view.Frame()
		for _, text := range view.Texts() {
			if text == "account7@example.com" {
				return true
			}
		}
		return false
	})
	a.publish(a.syncUI)
	view.Frame()
	if err := view.Click("account7@example.com"); err != nil {
		t.Fatalf("search suggestion lost after page update: %v", err)
	}
	view.Frame()
	if !view.HasText("account7@example.com / Drive 7") || view.HasText("account1@example.com / Drive 1") || !view.HasText("Synced folders · 1 of 10 accounts") {
		t.Fatalf("account 7 filter did not filter folders: %q", view.Texts())
	}
}

func TestFolderLibraryTenAccountsManyFoldersVirtualized(t *testing.T) {
	const accountCount = 10
	const foldersPerAccount = 10
	base := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "connection.json")
	accounts := make([]accountConfig, accountCount)
	for i := range accountCount {
		id := defaultAccountID
		keyring := ""
		if i > 0 {
			id = fmt.Sprintf("acct-%d", i+1)
			keyring = "oauth-" + id
		}
		accounts[i] = accountConfig{
			ID: id, Provider: providerGoogleDrive, Email: fmt.Sprintf("account%d@example.com", i+1),
			ClientID: "client", RootID: fmt.Sprintf("root-%d", i+1), RootName: fmt.Sprintf("Drive %d", i+1), KeyringKey: keyring,
		}
	}
	if err := saveConnectionConfig(cfgPath, connectionConfig{
		Version: 1, Provider: providerGoogleDrive, Accounts: accounts,
	}); err != nil {
		t.Fatal(err)
	}
	a := newApp(appOptions{
		ConfigPath: cfgPath,
		Store:      &fakeTokenStore{},
		Connector:  &fakeConnector{},
		OAuth:      drive.OAuthConfig{ClientID: "client", ClientSecret: "desktop-value"},
	})
	for _, acct := range a.manager.list() {
		acct.status = statusConnected
	}
	a.syncPrimaryFieldsLocked()
	for i, acct := range accounts {
		for f := range foldersPerAccount {
			path := filepath.Join(base, fmt.Sprintf("acct%d-folder%d", i+1, f+1))
			pairID := syncPairIDForAccount(providerGoogleDrive, acct.ID, fmt.Sprintf("root-%d", i+1), path)
			if i == 0 && f == 0 {
				a.synced = syncedFolder{
					path: path, pairID: pairID, accountID: acct.ID, remoteID: acct.RootID,
				}
				continue
			}
			a.extraPairs = append(a.extraPairs, &folderPair{root: ksync.RootConfig{
				ID:           ksync.RootID(pairID),
				Path:         path,
				AccountID:    acct.ID,
				RemoteID:     acct.RootID,
				RemoteName:   fmt.Sprintf("Folder %d-%d", i+1, f+1),
				ConnectionID: acct.connectionID(),
			}})
		}
	}
	a.rebuildMappingsLocked()
	view := newTestView(a.view, 1000, 650)
	defer view.Close()
	start := time.Now()
	if err := view.Click("Folders"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Folders frame with 10 accounts x 10 folders took %v", elapsed)
	}
	texts := view.Texts()
	if !view.HasText("Google Drive accounts") {
		t.Fatalf("ten-account search input missing: %q", texts)
	}
	visibleFolders := 0
	for _, text := range texts {
		if strings.HasPrefix(text, "acct") && strings.Contains(text, "-folder") {
			visibleFolders++
		}
	}
	if visibleFolders == 0 || visibleFolders > 60 {
		t.Fatalf("folder grid is not virtualized: %d matching texts for 100 folders", visibleFolders)
	}
	if !view.HasText("acct1-folder1") || !view.HasText("acct2-folder1") {
		t.Fatalf("initial view did not show folders in account order: %q", texts)
	}
	clickStart := time.Now()
	selectFolderAccount(t, view, "account10@example.com")
	view.Frame()
	if elapsed := time.Since(clickStart); elapsed > 2*time.Second {
		t.Fatalf("account search/switch frame took %v", elapsed)
	}
	if !view.HasText("acct10-folder1") || view.HasText("acct1-folder1") || !view.HasText("Synced folders · 1 of 10 accounts") {
		t.Fatalf("account 10 filter did not show only its folders: %q", view.Texts())
	}
	selectFolderAccount(t, view, "account7@example.com")
	view.Frame()
	if !view.HasText("acct7-folder1") || !view.HasText("acct10-folder1") || view.HasText("acct1-folder1") || !view.HasText("Synced folders · 2 of 10 accounts") {
		t.Fatalf("multi-select did not show both selected accounts: %q", view.Texts())
	}
	view.Resize(760, 580)
	view.Frame()
	inputRect, inputOK := view.Find("Google Drive accounts")
	chipA, chipAOK := view.Find("account10@example.com")
	chipB, chipBOK := view.Find("account7@example.com")
	buttonRect, buttonOK := view.Find("Add another folder")
	if !inputOK || !chipAOK || !chipBOK || !buttonOK || buttonRect.X+buttonRect.W > 760 || inputRect.X < 0 || inputRect.Y+inputRect.H > 580 {
		t.Fatalf("narrow account controls overflowed: input=%+v (%v) chipA=%+v (%v) chipB=%+v (%v) button=%+v (%v)", inputRect, inputOK, chipA, chipAOK, chipB, chipBOK, buttonRect, buttonOK)
	}
	if chipA.Y != chipB.Y || inputRect.Y-chipA.Y > 2 || inputRect.Y-chipA.Y < -2 {
		t.Fatalf("narrow account field wrapped onto extra lines: chipA=%+v chipB=%+v input=%+v", chipA, chipB, inputRect)
	}
	if buttonRect.Y <= inputRect.Y || buttonRect.W > 260 || buttonRect.X != 176 {
		t.Fatalf("narrow layout should keep the add button w-fit below the wide field: input=%+v button=%+v", inputRect, buttonRect)
	}
	view.Resize(1000, 650)
	view.Frame()
	inputRect, inputOK = view.Find("Google Drive accounts")
	chipA, chipAOK = view.Find("account10@example.com")
	chipB, chipBOK = view.Find("account7@example.com")
	buttonRect, buttonOK = view.Find("Add another folder")
	if !inputOK || !chipAOK || !chipBOK || !buttonOK {
		t.Fatalf("wide account controls missing: input=%v chipA=%v chipB=%v button=%v", inputOK, chipAOK, chipBOK, buttonOK)
	}
	if chipA.Y != chipB.Y || inputRect.Y-chipA.Y > 2 || inputRect.Y-chipA.Y < -2 {
		t.Fatalf("wide account field wrapped onto extra lines: chipA=%+v chipB=%+v input=%+v", chipA, chipB, inputRect)
	}
	if inputRect.Y-buttonRect.Y < -6 || inputRect.Y-buttonRect.Y > 6 || buttonRect.W > 260 {
		t.Fatalf("wide layout should keep the add button w-fit beside the field: input=%+v button=%+v", inputRect, buttonRect)
	}
}

func selectFolderAccount(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	view.Frame()
	if err := view.Click("Google Drive accounts"); err != nil {
		t.Fatalf("focus account search: %v", err)
	}
	view.Type(label)
	waitUntil(t, "account suggestion "+label, func() bool {
		view.Frame()
		for _, text := range view.Texts() {
			if text == label {
				return true
			}
		}
		return false
	})
	if err := view.Click(label); err != nil {
		t.Fatalf("select account %q: %v", label, err)
	}
	view.Frame()
}
