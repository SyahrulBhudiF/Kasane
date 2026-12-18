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
	ConfigPath string
	Store      drive.TokenStore
	Connector  connector
	OAuth      drive.OAuthConfig
	PickFolder func(*mygo.Window) (string, error)
	PickSkip   func(*mygo.Window, string, bool) ([]string, error)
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

	connectOpen       bool
	connectBusy       bool
	disconnectBusy    bool
	confirmDisconnect bool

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
			if cfg.Provider == providerGoogleDrive && cfg.RootID != "" {
				if cfg.ClientID != "" {
					a.status = statusChecking
				} else {
					a.status = statusReconnect
				}
			} else {
				a.status = statusDisconnected
			}
		}
	} else {
		a.status = statusFailed
	}
	if a.configPath != "" {
		a.loadSyncedFolder()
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
	a.synced = syncedFolder{
		path:      root.Path,
		include:   strings.Join(root.Rules.Include, "\n"),
		exclude:   strings.Join(root.Rules.Exclude, "\n"),
		pairID:    string(root.ID),
		direction: root.Direction,
		disabled:  root.Disabled,
	}
	for _, root := range cfg.Roots[1:] {
		if root.RemoteID == "" || root.ConnectionID == "" || string(root.ID) != syncPairID(providerGoogleDrive, root.RemoteID, root.Path) {
			continue
		}
		a.extraPairs = append(a.extraPairs, &folderPair{root: root})
	}
}

func (a *app) start() {
	a.startupOnce.Do(func() {
		a.mu.Lock()
		checking := a.status == statusChecking
		a.mu.Unlock()
		if !checking {
			close(a.startupDone)
			return
		}
		go a.checkStoredToken()
	})
}

func (a *app) checkStoredToken() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	token, err := a.store.Load(ctx)
	cfg := a.cfg
	status := statusReconnect
	message := ""
	switch {
	case err != nil && !errors.Is(err, drive.ErrNoToken):
		a.logError("credential", err)
		status = statusFailed
		message = "OS keyring: " + err.Error()
	case err == nil && token.AccessToken != "":
		if token.Binding.RootID == "" {
			// Migrate a token saved before connection binding. The old client
			// secret moves from settings into the OS keyring.
			secret := cfg.ClientSecret
			if secret == "" && cfg.ClientID == a.oauth.ClientID {
				secret = a.oauth.ClientSecret
			}
			token.Binding = drive.TokenBinding{
				Provider: providerGoogleDrive, ClientID: cfg.ClientID,
				ClientSecret: secret, RootID: cfg.RootID,
			}
			if saveErr := a.store.Save(ctx, token); saveErr != nil {
				a.logError("credential", saveErr)
				status = statusFailed
				message = "OS keyring: " + saveErr.Error()
				break
			}
			cfg.ClientSecret = ""
			if saveErr := saveConnectionConfig(a.configPath, cfg); saveErr != nil {
				a.logError("settings", saveErr)
				status = statusFailed
				message = "Connection settings: " + saveErr.Error()
				break
			}
		}
		if token.Binding.Provider != providerGoogleDrive ||
			token.Binding.ClientID != cfg.ClientID || token.Binding.RootID != cfg.RootID {
			a.logInfo("stored credential does not match this connection")
			break
		}
		status = statusConnected
		a.logInfo("credential loaded from OS keyring")
	}
	a.publish(func() {
		a.cfg = cfg
		if status == statusConnected {
			a.token = token
		}
		a.status, a.err = status, message
		if status == statusConnected {
			a.startAllSyncLocked()
		}
		close(a.startupDone)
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
	c := a.uiCtx.Load()
	if c == nil {
		// Before the first view, only the app state changes; the view
		// reads it as it is made and syncs the signals afterwards.
		a.mu.Lock()
		fn()
		a.mu.Unlock()
		return
	}
	c.Post(func() {
		a.mu.Lock()
		fn()
		a.mu.Unlock()
		a.syncUI()
		a.refreshTrayIfAvailable()
	})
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
	if a.status == statusChecking || a.connectBusy || a.disconnectBusy {
		return
	}
	oauth := a.connectionOAuth()
	if oauth.ClientID == "" || oauth.ClientSecret == "" {
		return
	}
	a.connectOpen = true
	a.connectBusy = true
	previousStatus, previousErr := a.status, a.err
	a.status = statusConnecting
	a.err = ""
	a.postSyncUI()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	a.connectCancel = cancel
	done := make(chan struct{})
	a.connectDone = done
	previous := a.cfg
	session := a.signIn
	usesBuildClient := oauth.ClientID == a.oauth.ClientID && oauth.ClientSecret == a.oauth.ClientSecret
	if previous.RootID != "" {
		id = storage.ObjectID(previous.RootID)
	}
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
		if err == nil && (id != "" || name != "") {
			root, err = a.connector.OpenFolder(ctx, oauth, session.token, id, name, previous.DriveID)
		}
		if errors.Is(err, storage.ErrUnknownOutcome) && name != "" {
			err = fmt.Errorf("Drive may have created the folder. Sign in again to check the folder list before retrying: %w", err)
		} else if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		cfg := previous
		if err == nil && root.ID != "" {
			cfg.Provider, cfg.ClientID = providerGoogleDrive, oauth.ClientID
			if usesBuildClient {
				cfg.ClientSecret = ""
			}
			cfg.RootID, cfg.RootName = string(root.ID), root.Name
			session.token.Binding = drive.TokenBinding{
				Provider: providerGoogleDrive, ClientID: oauth.ClientID,
				ClientSecret: oauth.ClientSecret, RootID: string(root.ID),
			}
			// Once persistence begins, finish it even if the user cancels.
			// Keep the old credentials if saving the settings fails.
			err = saveConnectionConfig(a.configPath, cfg)
			if err == nil {
				if saveErr := a.store.Save(context.WithoutCancel(ctx), session.token); saveErr != nil {
					err = fmt.Errorf("save connection token: %w", saveErr)
					if rollbackErr := saveConnectionConfig(a.configPath, previous); rollbackErr != nil {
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
				a.status, a.err = previousStatus, previousErr
				a.closeConnect()
				return
			}
			if err != nil {
				a.logError("connect", err)
				if previous.RootID == "" && !errors.Is(err, storage.ErrAuthRequired) && !errors.Is(err, storage.ErrUnknownOutcome) {
					a.signIn = session
					if id == "" && root.ID != "" {
						// Creation succeeded; retry by ID, not by creating another folder.
						a.signIn.folders = append(a.signIn.folders, root)
					}
				} else {
					a.signIn = nil
				}
				a.status = statusFailed
				a.err = err.Error()
				return
			}
			if root.ID == "" {
				a.signIn = session
				a.status = previousStatus
				return
			}
			a.cfg = cfg
			a.token = session.token
			if previous.RootID != "" && previous.RootID != cfg.RootID {
				a.synced = syncedFolder{}
			}
			a.recordActivity("Connected Google Drive: " + root.Name)
			a.status = statusConnected
			a.err = ""
			if previous.RootID == "" && a.synced.path == "" {
				a.navigate(screenOverview)
			}
			a.startAllSyncLocked()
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
	if a.connectBusy || a.disconnectBusy || a.folder.busy() || a.addPair.busy {
		return
	}
	a.confirmDisconnect = false
	a.disconnectBusy = true
	a.status = statusDisconnecting
	a.err = ""
	a.postSyncUI()
	autoDone := a.cancelAllSyncLocked()
	done := make(chan struct{})
	a.disconnectDone = done
	cfg := connectionConfig{Provider: providerGoogleDrive}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	go func() {
		defer cancel()
		waitAllSync(autoDone)
		cleanupErr := a.connector.Disconnect(ctx, a.store)
		var saveErr error
		if cleanupErr == nil || errors.Is(cleanupErr, drive.ErrRevoke) {
			saveErr = saveConnectionConfig(a.configPath, cfg)
		}
		a.publish(func() {
			a.disconnectBusy = false
			if cleanupErr != nil && !errors.Is(cleanupErr, drive.ErrRevoke) || saveErr != nil {
				a.logError("disconnect", errors.Join(cleanupErr, saveErr))
				a.status = statusFailed
				a.err = "Could not finish disconnecting: " + errors.Join(cleanupErr, saveErr).Error()
				return
			}
			a.cfg = cfg
			a.token = drive.Token{}
			// The selected folder and its local history stay available after
			// disconnecting. Clear recent activity for the old connection.
			a.activities = nil
			a.saveActivities()
			a.status = statusDisconnected
			a.connectOpen = false
			a.err = ""
			if cleanupErr != nil {
				a.err = "Disconnected in Kasane. Revoke access in your Google Account to finish."
			}
		})
		close(done)
	}()
}

func (a *app) openConnect() {
	if a.status == statusChecking || a.connectBusy || a.disconnectBusy {
		return
	}
	a.connectOpen = true
	a.ui.connectOpen.Set(true)
}

func (a *app) closeConnect() {
	if a.connectBusy {
		a.cancelConnect()
		return
	}
	a.connectOpen = false
	a.signIn = nil
	a.folderName = "Kasane"
	a.ui.connectOpen.Set(false)
}
