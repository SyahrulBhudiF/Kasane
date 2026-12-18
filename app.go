package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

// Release builds can set both values with Go's linker -X flags.
var googleClientID, googleClientSecret string

type appOptions struct {
	ConfigPath   string
	Store        drive.TokenStore
	AccountStore func(accountID string) drive.TokenStore
	Connector    connector
	OAuth        drive.OAuthConfig
	PickFolder   func(*mygo.Window) (string, error)
	PickSkip     func(*mygo.Window, string, bool) ([]string, error)
	// ManualPreview keeps the review/transfer workflow used by tests and the
	// advanced view. The shipped app starts automatic sync after folder choice.
	ManualPreview bool
}

const activityLimit = 20

type activity struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

type syncedFolder struct {
	path, include, exclude, pairID string
	accountID, remoteID            string
	direction                      ksync.Direction
	disabled                       bool
}

// pairIDCache keeps the hash of a connection or folder pair between frames.
// The hash is stable until the provider, remote root, or local path changes.
type pairIDCache struct {
	provider, rootID, path, id string
}

type app struct {
	mu        sync.Mutex
	historyMu sync.Mutex
	win       *mygo.Window

	configPath    string
	drivePair     pairIDCache
	driveConn     pairIDCache
	ui            *uiSignals
	uiCtx         atomic.Pointer[ui.Context]
	store         drive.TokenStore
	accountStore  func(accountID string) drive.TokenStore
	storeMu       sync.Mutex
	extraStores   map[string]drive.TokenStore
	manager       syncManager
	connector     connector
	pickFolder    func(*mygo.Window) (string, error)
	pickSkip      func(*mygo.Window, string, bool) ([]string, error)
	manualPreview bool
	folder        folderSetup
	synced        syncedFolder
	auto          autoSyncState
	activities    []activity
	activityErr   string
	screen        appScreen
	browser       folderBrowser
	openFolderErr string
	directionErr  string
	extraPairs    []*folderPair
	addPair       pairDraft
	historyPair   *folderPair
	paused        bool
	tray          *mygo.Tray
	trayState     trayStatus
	hist          historyView
	pending       pendingInfo
	update        updateState
	theme         string
	themeErr      string
	preview       filePreview
	thumbs        map[string]*ui.Bitmap
	thumbBusy     map[string]bool
	thumbTried    map[string]bool
	syncErr       string
	events        *eventLog
	logErr        string
	logNotice     string

	shuttingDown     bool
	shutdownStarted  bool
	shutdownFinished bool

	status connectionStatus
	err    string
	cfg    connectionConfig

	oauth      drive.OAuthConfig
	signIn     *driveSignIn
	folderName string
	token      drive.Token

	connectOpen        bool
	connectBusy        bool
	connectAdding      bool
	connectTargetID    string
	connectErr         string
	disconnectBusy     bool
	disconnectTargetID string
	confirmDisconnect  bool

	connectCancel context.CancelFunc

	startupOnce    sync.Once
	startupDone    chan struct{}
	connectDone    chan struct{}
	disconnectDone chan struct{}
	folderDone     chan struct{}
	snapshotDone   chan struct{}
}

func newApp(opts appOptions) *app {
	a := &app{
		configPath:    opts.ConfigPath,
		ui:            newUISignals(),
		store:         opts.Store,
		accountStore:  opts.AccountStore,
		manager:       newSyncManager(),
		connector:     opts.Connector,
		pickFolder:    opts.PickFolder,
		pickSkip:      opts.PickSkip,
		manualPreview: opts.ManualPreview,
		oauth:         opts.OAuth,
		folderName:    "Kasane",
		thumbs:        make(map[string]*ui.Bitmap),
		thumbBusy:     make(map[string]bool),
		thumbTried:    make(map[string]bool),
		startupDone:   make(chan struct{}),
	}
	if a.store == nil {
		a.store = drive.NewKeyringStore("", "")
	}
	if a.connector == nil {
		a.connector = newDriveConnector()
	}
	if a.pickFolder == nil {
		a.pickFolder = pickLocalFolder
	}
	if a.pickSkip == nil {
		a.pickSkip = pickSkipItems
	}
	if a.oauth.ClientID == "" {
		a.oauth = drive.OAuthConfig{ClientID: googleClientID, ClientSecret: googleClientSecret}
		if a.oauth.ClientID == "" {
			a.oauth.ClientID = strings.TrimSpace(os.Getenv("KASANE_GOOGLE_CLIENT_ID"))
			a.oauth.ClientSecret = strings.TrimSpace(os.Getenv("KASANE_GOOGLE_CLIENT_SECRET"))
		}
	}
	if a.configPath == "" {
		path, err := defaultConfigPath()
		if err != nil {
			a.status = statusFailed
			a.err = err.Error()
		} else {
			a.configPath = path
		}
	}
	if a.configPath != "" {
		cfg, err := loadConnectionConfig(a.configPath)
		if err != nil {
			a.status = statusFailed
			a.err = "Connection settings: " + err.Error()
		} else {
			a.cfg = cfg
			a.initAccounts(cfg)
			if primary := a.primaryAccount(); primary != nil {
				a.status = primary.status
			} else {
				a.status = statusDisconnected
			}
		}
	} else {
		a.status = statusFailed
	}
	if a.configPath != "" {
		a.loadSyncedFolder()
		a.rebuildMappingsLocked()
		a.loadPending()
		a.theme = loadPreferences(preferencesPath(a.configPath)).Theme
		a.events = newEventLog(filepath.Join(filepath.Dir(a.configPath), "logs", "kasane.log"))
		a.loadActivities()
	}
	a.theme = normalizeTheme(a.theme)
	a.update.enabled = mygo.Updater.Enabled()
	a.logInfo("updates enabled=" + fmt.Sprint(a.update.enabled))
	return a
}

// loadSyncedFolder restores the last selected local folder so History and the
// saved-folder card survive a restart. It is local metadata; no provider call.
func (a *app) loadSyncedFolder() {
	path := filepath.Join(filepath.Dir(a.configPath), "sync", "config.json")
	cfg, err := ksync.LoadConfig(path)
	if err != nil || len(cfg.Roots) == 0 {
		return
	}
	root := cfg.Roots[0]
	primaryID := ""
	if primary := a.primaryAccount(); primary != nil {
		primaryID = primary.cfg.ID
	}
	// The first root is the primary local folder unless it belongs to a
	// different, still-configured account (for example a folder added before a
	// primary folder was chosen). An orphaned root whose account was removed
	// stays the primary local selection so History remains reachable.
	start := 0
	firstIsExtra := root.AccountID != "" && primaryID != "" && root.AccountID != primaryID && a.accountByID(root.AccountID) != nil
	if !firstIsExtra {
		a.synced = syncedFolder{
			path:      root.Path,
			include:   strings.Join(root.Rules.Include, "\n"),
			exclude:   strings.Join(root.Rules.Exclude, "\n"),
			pairID:    string(root.ID),
			accountID: root.AccountID,
			remoteID:  root.RemoteID,
			direction: root.Direction,
			disabled:  root.Disabled,
		}
		start = 1
	}
	for _, root := range cfg.Roots[start:] {
		expectedID := syncPairIDForAccount(providerGoogleDrive, root.AccountID, root.RemoteID, root.Path)
		if root.RemoteID == "" || root.ConnectionID == "" || string(root.ID) != expectedID {
			continue
		}
		a.extraPairs = append(a.extraPairs, &folderPair{root: root})
	}
}

func (a *app) start() {
	a.startupOnce.Do(func() {
		a.mu.Lock()
		checking := false
		for _, acct := range a.manager.list() {
			if acct.status == statusChecking {
				checking = true
				break
			}
		}
		a.mu.Unlock()
		if !checking {
			close(a.startupDone)
			return
		}
		go a.checkStoredAccounts()
	})
}

func (a *app) recordActivity(text string) {
	a.activities = append(a.activities, activity{At: time.Now(), Text: safeLogText(text)})
	a.activities = a.activities[max(0, len(a.activities)-activityLimit):]
	a.saveActivities()
	a.logInfo(text)
}

func (a *app) activityPath() string {
	return filepath.Join(filepath.Dir(a.configPath), "activity.json")
}

func (a *app) loadActivities() {
	data, err := os.ReadFile(a.activityPath())
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var entries []activity
	if err == nil {
		err = json.Unmarshal(data, &entries)
	}
	if err != nil {
		a.activityErr = "Couldn’t load saved activity."
		a.logError("load activity", err)
		return
	}
	a.activities = entries[max(0, len(entries)-activityLimit):]
}

func (a *app) saveActivities() {
	if a.configPath == "" {
		return
	}
	data, err := json.Marshal(a.activities)
	if err == nil {
		err = writeFileAtomic(a.activityPath(), append(data, '\n'), 0o600)
	}
	if err != nil {
		a.activityErr = "Couldn’t save recent activity on this device."
		a.logError("save activity", err)
		return
	}
	a.activityErr = ""
}

func (a *app) publish(fn func()) {
	post := func(c *ui.Context) {
		c.Post(func() {
			a.mu.Lock()
			fn()
			a.mu.Unlock()
			a.syncUI()
			a.refreshTrayIfAvailable()
		})
	}
	if c := a.uiCtx.Load(); c != nil {
		post(c)
		return
	}
	a.mu.Lock()
	if c := a.uiCtx.Load(); c != nil {
		a.mu.Unlock()
		post(c)
		return
	}
	// Before the first view, only the app state changes; the view reads it
	// as it is made and syncs the signals afterwards.
	fn()
	a.mu.Unlock()
}

// postSyncUI publishes state after the current handler or frame, so a signal
// never rebuilds a region while the frame that changed it is still building.
func (a *app) postSyncUI() {
	if c := a.uiCtx.Load(); c != nil {
		c.Post(a.syncUI)
		return
	}
	a.syncUI()
}

func (a *app) connectionOAuth() drive.OAuthConfig {
	if a.cfg.RootID != "" && a.cfg.ClientID != "" &&
		(a.oauth.ClientID != a.cfg.ClientID || a.oauth.ClientSecret == "") &&
		a.token.Binding.ClientSecret != "" {
		// Preserve the grant for a folder connected with a legacy BYO client.
		return drive.OAuthConfig{ClientID: a.cfg.ClientID, ClientSecret: a.token.Binding.ClientSecret}
	}
	return a.oauth
}

func (a *app) beginConnect(id storage.ObjectID, name string) {
	if a.anyAccountChecking() || a.connectBusy || a.disconnectBusy {
		return
	}
	adding := a.connectAdding
	var target *driveAccount
	if !adding {
		if a.connectTargetID != "" {
			target = a.accountByID(a.connectTargetID)
		} else {
			target = a.primaryAccount()
		}
	}
	oauth := a.oauth
	if target != nil {
		oauth = a.oauthForAccount(target)
	} else {
		oauth = a.connectionOAuth()
	}
	if oauth.ClientID == "" || oauth.ClientSecret == "" {
		return
	}
	a.connectOpen = true
	a.connectBusy = true
	a.connectErr = ""

	previousStatus, previousErr := a.status, a.err
	var targetPrevStatus connectionStatus
	var targetPrevErr string
	if target != nil {
		targetPrevStatus, targetPrevErr = target.status, target.err
		target.status, target.err = statusConnecting, ""
		if target == a.primaryAccount() {
			a.status, a.err = statusConnecting, ""
		}
	} else if !adding {
		a.status, a.err = statusConnecting, ""
	}
	a.postSyncUI()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	a.connectCancel = cancel
	done := make(chan struct{})
	a.connectDone = done

	previousSnapshot := a.snapshotConnectionConfigLocked()
	var targetCfg accountConfig
	if target != nil {
		targetCfg = target.cfg
		if targetCfg.RootID != "" {
			id = storage.ObjectID(targetCfg.RootID)
		}
	}
	session := a.signIn
	usesBuildClient := oauth.ClientID == a.oauth.ClientID && oauth.ClientSecret == a.oauth.ClientSecret
	isFirstAccount := len(a.manager.order) == 0 && !adding

	go func() {
		defer cancel()
		var root storage.Root
		var err error
		if session == nil {
			var signedIn driveSignIn
			signedIn, err = a.connector.SignIn(ctx, oauth, id == "")
			if err == nil {
				session = &signedIn
			}
		}
		if err == nil && target == nil && session != nil && session.account.Email != "" {
			a.mu.Lock()
			for _, acct := range a.manager.list() {
				if sameAccountEmail(acct.cfg.Email, session.account.Email) {
					err = fmt.Errorf("%w: %s", errDuplicateAccount, session.account.Email)
					break
				}
			}
			a.mu.Unlock()
		}
		if err == nil && target != nil && targetCfg.Email != "" && session.account.Email != "" &&
			!sameAccountEmail(targetCfg.Email, session.account.Email) {
			err = fmt.Errorf("signed in as %s, expected %s; sign in with the right Google account", session.account.Email, targetCfg.Email)
		}
		if err == nil && (id != "" || name != "") {
			root, err = a.connector.OpenFolder(ctx, oauth, session.token, id, name, targetCfg.DriveID)
		}
		if errors.Is(err, storage.ErrUnknownOutcome) && name != "" {
			err = fmt.Errorf("Drive may have created the folder. Sign in again to check the folder list before retrying: %w", err)
		} else if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}

		var savedAcct accountConfig
		var nextSnapshot connectionConfig
		if err == nil && root.ID != "" {
			if target != nil {
				savedAcct = targetCfg
			} else if isFirstAccount {
				savedAcct = accountConfig{ID: defaultAccountID, Provider: providerGoogleDrive}
			} else {
				acctID := newAccountID()
				savedAcct = accountConfig{
					ID:         acctID,
					Provider:   providerGoogleDrive,
					KeyringKey: "oauth-" + acctID,
				}
			}
			savedAcct.Provider = providerGoogleDrive
			savedAcct.ClientID = oauth.ClientID
			savedAcct.RootID, savedAcct.RootName = string(root.ID), root.Name
			if session.account.Email != "" {
				savedAcct.Email = session.account.Email
			}
			if session.account.DisplayName != "" {
				savedAcct.DisplayName = session.account.DisplayName
			}
			session.token.Binding = drive.TokenBinding{
				Provider:     providerGoogleDrive,
				AccountID:    savedAcct.tokenBindingAccountID(),
				ClientID:     oauth.ClientID,
				ClientSecret: oauth.ClientSecret,
				RootID:       string(root.ID),
			}

			a.mu.Lock()
			existing := a.manager.list()
			accounts := make([]accountConfig, 0, len(existing)+1)
			replaced := false
			for _, acct := range existing {
				if acct.cfg.ID == savedAcct.ID {
					accounts = append(accounts, savedAcct)
					replaced = true
				} else {
					accounts = append(accounts, acct.cfg)
				}
			}
			if !replaced {
				accounts = append(accounts, savedAcct)
			}
			a.mu.Unlock()

			nextSnapshot = connectionConfig{
				Version:  1,
				Provider: accounts[0].Provider,
				ClientID: accounts[0].ClientID,
				RootID:   accounts[0].RootID,
				RootName: accounts[0].RootName,
				DriveID:  accounts[0].DriveID,
			}
			if len(accounts) > 1 || accounts[0].Email != "" || accounts[0].DisplayName != "" || accounts[0].KeyringKey != "" {
				nextSnapshot.Accounts = accounts
			}
			if usesBuildClient {
				nextSnapshot.ClientSecret = ""
			}
			store := a.tokenStoreFor(savedAcct)
			// Once persistence begins, finish it even if the user cancels.
			// Keep the old credentials if saving the settings fails.
			err = saveConnectionConfig(a.configPath, nextSnapshot)
			if err == nil {
				if saveErr := store.Save(context.WithoutCancel(ctx), session.token); saveErr != nil {
					err = fmt.Errorf("save connection token: %w", saveErr)
					if rollbackErr := saveConnectionConfig(a.configPath, previousSnapshot); rollbackErr != nil {
						err = errors.Join(err, fmt.Errorf("restore connection settings: %w", rollbackErr))
					}
				}
			}
		}

		a.publish(func() {
			defer close(done)
			a.connectBusy = false
			a.connectCancel = nil
			if errors.Is(err, context.Canceled) {
				if target != nil {
					target.status, target.err = targetPrevStatus, targetPrevErr
					if target == a.primaryAccount() {
						a.status, a.err = previousStatus, previousErr
					}
				} else if !adding {
					a.status, a.err = previousStatus, previousErr
				}
				a.closeConnect()
				return
			}
			if err != nil {
				a.logError("connect", err)
				if !errors.Is(err, errDuplicateAccount) && (isFirstAccount || adding) && !errors.Is(err, storage.ErrAuthRequired) && !errors.Is(err, storage.ErrUnknownOutcome) {
					a.signIn = session
					if id == "" && root.ID != "" && a.signIn != nil {
						// Creation succeeded; retry by ID, not by creating another folder.
						a.signIn.folders = append(a.signIn.folders, root)
					}
				} else {
					a.signIn = nil
				}
				a.connectErr = err.Error()
				if target != nil {
					target.status, target.err = statusFailed, err.Error()
					if target == a.primaryAccount() {
						a.status, a.err = statusFailed, err.Error()
					}
				} else if !adding {
					a.status = statusFailed
					a.err = err.Error()
				}
				return
			}
			if root.ID == "" {
				a.signIn = session
				if target != nil {
					target.status = targetPrevStatus
					if target == a.primaryAccount() {
						a.status = previousStatus
					}
				} else if !adding {
					a.status = previousStatus
				}
				return
			}

			if acct := a.accountByID(savedAcct.ID); acct != nil {
				prevRoot := acct.cfg.RootID
				oldLabel := a.accountLabel(acct.cfg.ID)
				acct.cfg = savedAcct
				acct.token = session.token
				acct.status = statusConnected
				acct.err = ""
				a.replaceFolderAccountSelection(oldLabel, a.accountLabel(acct.cfg.ID))
				if acct == a.primaryAccount() && prevRoot != "" && prevRoot != savedAcct.RootID {
					a.synced = syncedFolder{}
				}
			} else {
				a.manager.add(&driveAccount{
					cfg:    savedAcct,
					token:  session.token,
					status: statusConnected,
				})
			}
			a.syncPrimaryFieldsLocked()
			a.rebuildMappingsLocked()
			activityLabel := root.Name
			if savedAcct.Email != "" {
				activityLabel = savedAcct.Email + " (" + root.Name + ")"
			}
			a.recordActivity("Connected Google Drive: " + activityLabel)
			a.connectErr = ""
			if isFirstAccount && a.synced.path == "" {
				a.navigate(screenOverview)
			}
			if target != nil {
				a.startAccountSyncLocked(savedAcct.ID)
			} else if isFirstAccount {
				a.startAllSyncLocked()
			}
			a.closeConnect()
		})
	}()
}

func (a *app) cancelConnect() {
	if a.connectCancel != nil {
		a.connectCancel()
	}
}

func (a *app) beginDisconnect() {
	a.beginDisconnectAccount(a.disconnectTargetID)
}

func (a *app) openConnect() {
	if a.anyAccountChecking() || a.connectBusy || a.disconnectBusy {
		return
	}
	a.connectAdding = false
	a.connectTargetID = ""
	a.connectErr = ""
	a.connectOpen = true
	a.ui.connectOpen.Set(true)
}

func (a *app) closeConnect() {
	if a.connectBusy {
		a.cancelConnect()
		return
	}
	a.connectOpen = false
	a.connectAdding = false
	a.connectTargetID = ""
	a.connectErr = ""
	a.signIn = nil
	a.folderName = "Kasane"
	a.ui.connectOpen.Set(false)
}
