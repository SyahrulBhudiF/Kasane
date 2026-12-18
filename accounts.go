package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/syahrulbhudif/kasane/internal/drive"
)

// syncMapping records which Google Drive account and destination folder a local
// directory is paired with.
type syncMapping struct {
	accountID      string
	remoteFolderID string
	pairID         string
	pair           *folderPair
}

// driveAccount holds the runtime state for one connected Google Drive account.
type driveAccount struct {
	cfg            accountConfig
	status         connectionStatus
	err            string
	token          drive.Token
	disconnectBusy bool
	disconnectDone chan struct{}
}

// syncManager owns all configured Google Drive accounts and the mapping from
// local folder paths to their account/remote-folder pairs.
type syncManager struct {
	accounts map[string]*driveAccount
	order    []string
	mappings map[string]syncMapping
}

func newSyncManager() syncManager {
	return syncManager{
		accounts: make(map[string]*driveAccount),
		mappings: make(map[string]syncMapping),
	}
}

func (m *syncManager) add(acct *driveAccount) {
	if m.accounts == nil {
		m.accounts = make(map[string]*driveAccount)
	}
	if _, exists := m.accounts[acct.cfg.ID]; !exists {
		m.order = append(m.order, acct.cfg.ID)
	}
	m.accounts[acct.cfg.ID] = acct
}

func (m *syncManager) remove(id string) {
	delete(m.accounts, id)
	out := m.order[:0]
	for _, existing := range m.order {
		if existing != id {
			out = append(out, existing)
		}
	}
	m.order = out
}

func (m *syncManager) get(id string) *driveAccount {
	if m.accounts == nil {
		return nil
	}
	return m.accounts[id]
}

func (m *syncManager) list() []*driveAccount {
	out := make([]*driveAccount, 0, len(m.order))
	for _, id := range m.order {
		if acct := m.accounts[id]; acct != nil {
			out = append(out, acct)
		}
	}
	return out
}

func newAccountID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("acct-%d", time.Now().UnixNano())
	}
	return "acct-" + hex.EncodeToString(b[:])
}

// memoryTokenStore isolates per-account tokens when tests supply a non-keyring
// TokenStore without an explicit AccountStore factory. Production always uses
// drive.KeyringStore (the OS credential store) with no plaintext fallback.
type memoryTokenStore struct {
	mu    sync.Mutex
	token drive.Token
}

func (s *memoryTokenStore) Load(ctx context.Context) (drive.Token, error) {
	if err := ctx.Err(); err != nil {
		return drive.Token{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token.AccessToken == "" && s.token.RefreshToken == "" {
		return drive.Token{}, drive.ErrNoToken
	}
	return s.token, nil
}

func (s *memoryTokenStore) Save(ctx context.Context, token drive.Token) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
	return nil
}

func (s *memoryTokenStore) Delete(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = drive.Token{}
	return nil
}

func (a *app) initAccounts(cfg connectionConfig) {
	a.manager = newSyncManager()
	for _, acctCfg := range cfg.normalizedAccounts() {
		status := statusReconnect
		if acctCfg.ClientID != "" {
			status = statusChecking
		}
		a.manager.add(&driveAccount{cfg: acctCfg, status: status})
	}
}

func (a *app) accountStatus(acct *driveAccount) connectionStatus {
	if acct == nil {
		return statusDisconnected
	}
	if len(a.manager.order) == 1 && a.primaryAccount() == acct {
		return a.status
	}
	return acct.status
}

func (a *app) primaryAccount() *driveAccount {
	if len(a.manager.order) == 0 {
		return nil
	}
	return a.manager.get(a.manager.order[0])
}

func (a *app) accountByID(id string) *driveAccount {
	if id == "" {
		return nil
	}
	return a.manager.get(id)
}

func (a *app) connectedAccounts() []*driveAccount {
	var out []*driveAccount
	for _, acct := range a.manager.list() {
		if a.accountStatus(acct) == statusConnected {
			out = append(out, acct)
		}
	}
	return out
}

func (a *app) hasConnectedAccount() bool {
	return len(a.connectedAccounts()) > 0
}

func (a *app) hasActiveSyncFolder() bool {
	if a.matchesDriveFolder() {
		return true
	}
	for _, pair := range a.extraPairs {
		if a.pairConnected(pair) {
			return true
		}
	}
	return false
}

func (a *app) tokenStoreFor(cfg accountConfig) drive.TokenStore {
	if a.accountStore != nil {
		return a.accountStore(cfg.ID)
	}
	if cfg.KeyringKey == "" {
		return a.store
	}
	if _, ok := a.store.(*drive.KeyringStore); ok {
		return drive.NewKeyringStore("", cfg.KeyringKey)
	}
	a.storeMu.Lock()
	defer a.storeMu.Unlock()
	if a.extraStores == nil {
		a.extraStores = make(map[string]drive.TokenStore)
	}
	if s := a.extraStores[cfg.ID]; s != nil {
		return s
	}
	s := &memoryTokenStore{}
	a.extraStores[cfg.ID] = s
	return s
}

func (a *app) anyAccountChecking() bool {
	for _, acct := range a.manager.list() {
		if a.accountStatus(acct) == statusChecking {
			return true
		}
	}
	return false
}

var errDuplicateAccount = errors.New("Google account is already connected")

func (a *app) oauthForAccount(acct *driveAccount) drive.OAuthConfig {
	if acct == nil {
		return a.connectionOAuth()
	}
	if acct.cfg.RootID != "" && acct.cfg.ClientID != "" &&
		(a.oauth.ClientID != acct.cfg.ClientID || a.oauth.ClientSecret == "") &&
		acct.token.Binding.ClientSecret != "" {
		return drive.OAuthConfig{ClientID: acct.cfg.ClientID, ClientSecret: acct.token.Binding.ClientSecret}
	}
	return a.oauth
}

func (a *app) syncPrimaryFieldsLocked() {
	primary := a.primaryAccount()
	if primary == nil {
		a.cfg = connectionConfig{Version: 1, Provider: providerGoogleDrive}
		a.token = drive.Token{}
		a.status = statusDisconnected
		a.err = ""
		return
	}
	a.cfg = a.snapshotConnectionConfigLocked()
	a.token = primary.token
	a.status = primary.status
	a.err = primary.err
}

func (a *app) snapshotConnectionConfigLocked() connectionConfig {
	accounts := a.manager.list()
	if len(accounts) == 0 {
		return connectionConfig{Version: 1, Provider: providerGoogleDrive}
	}
	cfgs := make([]accountConfig, len(accounts))
	for i, acct := range accounts {
		cfgs[i] = acct.cfg
	}
	primary := cfgs[0]
	out := connectionConfig{
		Version:  1,
		Provider: primary.Provider,
		ClientID: primary.ClientID,
		RootID:   primary.RootID,
		RootName: primary.RootName,
		DriveID:  primary.DriveID,
	}
	if len(cfgs) > 1 || primary.Email != "" || primary.DisplayName != "" || primary.KeyringKey != "" {
		out.Accounts = cfgs
	}
	return out
}

func (a *app) rebuildMappingsLocked() {
	a.manager.mappings = make(map[string]syncMapping)
	if a.synced.path != "" {
		acctID := a.synced.accountID
		remoteID := a.synced.remoteID
		if acctID == "" {
			if primary := a.primaryAccount(); primary != nil {
				acctID = primary.cfg.ID
				if remoteID == "" {
					remoteID = primary.cfg.RootID
				}
			}
		}
		a.manager.mappings[filepath.Clean(a.synced.path)] = syncMapping{
			accountID:      acctID,
			remoteFolderID: remoteID,
			pairID:         a.synced.pairID,
		}
	}
	for _, pair := range a.extraPairs {
		if pair.root.Path == "" {
			continue
		}
		a.manager.mappings[filepath.Clean(pair.root.Path)] = syncMapping{
			accountID:      pair.root.AccountID,
			remoteFolderID: pair.root.RemoteID,
			pairID:         string(pair.root.ID),
			pair:           pair,
		}
	}
}

// syncPairIDForAccount returns a deterministic journal/history ID scoped to the
// account, remote folder, and local path. Legacy primary pairs keep the exact
// pre-multi-account hash so existing baselines and history survive upgrades.
func syncPairIDForAccount(provider, accountID, remoteID, path string) string {
	if accountID == "" || accountID == defaultAccountID {
		return syncPairID(provider, remoteID, path)
	}
	return syncPairID(provider, accountID+":"+remoteID, path)
}

func (a *app) accountForPrimaryFolder() (*driveAccount, bool) {
	if a.synced.path == "" || a.synced.pairID == "" {
		return nil, false
	}
	if a.synced.accountID != "" {
		acct := a.accountByID(a.synced.accountID)
		if acct == nil || a.accountStatus(acct) != statusConnected {
			return nil, false
		}
		remoteID := a.synced.remoteID
		if remoteID == "" {
			remoteID = acct.cfg.RootID
		}
		if a.synced.pairID != syncPairIDForAccount(acct.cfg.Provider, acct.cfg.ID, remoteID, a.synced.path) {
			return nil, false
		}
		return acct, true
	}
	// Legacy primary folder without explicit AccountID.
	acct := a.primaryAccount()
	if acct == nil || a.accountStatus(acct) != statusConnected {
		return nil, false
	}
	if a.synced.pairID != syncPairID(acct.cfg.Provider, acct.cfg.RootID, a.synced.path) {
		return nil, false
	}
	return acct, true
}

func (a *app) accountForPair(pair *folderPair) (*driveAccount, bool) {
	if pair == nil {
		return a.accountForPrimaryFolder()
	}
	if pair.root.AccountID != "" {
		acct := a.accountByID(pair.root.AccountID)
		if acct == nil || a.accountStatus(acct) != statusConnected {
			return nil, false
		}
		if pair.root.ConnectionID != "" && pair.root.ConnectionID != acct.cfg.connectionID() {
			return nil, false
		}
		// Avoid pairing the exact same root folder twice on the primary account.
		if acct.cfg.ID == defaultAccountID && a.synced.path != "" && a.synced.accountID == "" && pair.root.RemoteID == acct.cfg.RootID {
			return nil, false
		}
		return acct, true
	}
	// Legacy extra pair saved before multi-account support.
	acct := a.primaryAccount()
	if acct == nil || a.accountStatus(acct) != statusConnected {
		return nil, false
	}
	if pair.root.RemoteID == acct.cfg.RootID || pair.root.ConnectionID != acct.cfg.connectionID() {
		return nil, false
	}
	return acct, true
}

func (a *app) accountLabel(accountID string) string {
	if acct := a.accountByID(accountID); acct != nil {
		return a.uniqueAccountLabel(acct)
	}
	if accountID == "" {
		if primary := a.primaryAccount(); primary != nil {
			return a.uniqueAccountLabel(primary)
		}
	}
	return "Disconnected account"
}

func (a *app) uniqueAccountLabel(target *driveAccount) string {
	base := target.cfg.label()
	total, index := 0, 0
	for _, acct := range a.manager.list() {
		if acct.cfg.label() == base {
			total++
			if acct.cfg.ID == target.cfg.ID {
				index = total
			}
		}
	}
	if total <= 1 {
		return base
	}
	return fmt.Sprintf("%s (%d)", base, index)
}

func (a *app) removeFolderAccountSelection(label string) {
	if a.ui == nil || a.ui.folderAccounts == nil {
		return
	}
	selected := a.ui.folderAccounts.Peek()
	out := slices.DeleteFunc(slices.Clone(selected), func(item string) bool { return item == label })
	if len(out) != len(selected) {
		a.ui.folderAccounts.Set(out)
	}
}

func (a *app) replaceFolderAccountSelection(oldLabel, newLabel string) {
	if a.ui == nil || a.ui.folderAccounts == nil || oldLabel == newLabel {
		return
	}
	selected := a.ui.folderAccounts.Peek()
	changed := false
	out := slices.Clone(selected)
	for i, item := range out {
		if item == oldLabel {
			out[i] = newLabel
			changed = true
		}
	}
	if changed {
		a.ui.folderAccounts.Set(out)
	}
}

func (a *app) ensureFolderAccountSelected(accountID string) {
	if a.ui == nil || a.ui.folderAccounts == nil {
		return
	}
	selected := a.ui.folderAccounts.Peek()
	if len(selected) == 0 {
		return
	}
	label := a.accountLabel(accountID)
	if slices.Contains(selected, label) {
		return
	}
	a.ui.folderAccounts.Set(append(slices.Clone(selected), label))
}

func (a *app) showAccountAttribution() bool {
	if len(a.manager.order) > 1 {
		return true
	}
	if primary := a.primaryAccount(); primary != nil && (primary.cfg.Email != "" || primary.cfg.DisplayName != "") {
		return true
	}
	return false
}

func (a *app) folderAccountDetail(accountID, localName, remoteName string) string {
	if !a.showAccountAttribution() {
		return driveFolderLabel(localName, remoteName)
	}
	acctLabel := a.accountLabel(accountID)
	if remoteName == "" || remoteName == localName {
		return acctLabel
	}
	return acctLabel + " / " + remoteName
}

func (a *app) overallStorageStatus() (statusTone, string) {
	accounts := a.manager.list()
	if len(accounts) <= 1 {
		return a.storageTone(), a.storageStatus()
	}
	var connected, reconnect, failed, checking, connecting, disconnecting int
	for _, acct := range accounts {
		switch a.accountStatus(acct) {
		case statusConnected:
			connected++
		case statusReconnect:
			reconnect++
		case statusFailed:
			failed++
		case statusChecking:
			checking++
		case statusConnecting:
			connecting++
		case statusDisconnecting:
			disconnecting++
		}
	}
	switch {
	case disconnecting > 0:
		return toneWarning, "Disconnecting…"
	case connecting > 0:
		return toneWarning, "Connecting…"
	case checking > 0:
		return toneWarning, "Checking…"
	case failed > 0:
		return toneDanger, "Connection problem"
	case reconnect > 0:
		return toneWarning, fmt.Sprintf("%d needs reconnect", reconnect)
	case connected == len(accounts):
		return toneSuccess, fmt.Sprintf("%d connected", connected)
	case connected > 0:
		return toneWarning, fmt.Sprintf("%d of %d connected", connected, len(accounts))
	default:
		return toneNeutral, "Not connected"
	}
}

func (a *app) checkStoredAccounts() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	a.mu.Lock()
	accounts := a.manager.list()
	legacySecret := a.cfg.ClientSecret
	a.mu.Unlock()

	type accountCheck struct {
		id      string
		cfg     accountConfig
		token   drive.Token
		status  connectionStatus
		message string
		saveCfg bool
	}
	results := make([]accountCheck, 0, len(accounts))
	needConfigSave := false

	for _, acct := range accounts {
		cfg := acct.cfg
		res := accountCheck{id: cfg.ID, cfg: cfg, status: statusReconnect}
		if cfg.ClientID == "" {
			results = append(results, res)
			continue
		}
		store := a.tokenStoreFor(cfg)
		token, err := store.Load(ctx)
		switch {
		case err != nil && !errors.Is(err, drive.ErrNoToken):
			a.logError("credential", err)
			res.status = statusFailed
			res.message = "OS keyring: " + err.Error()
		case err == nil && token.AccessToken != "":
			if token.Binding.RootID == "" && cfg.KeyringKey == "" {
				// Migrate a legacy single-account token saved before connection
				// binding. Move any old client secret into the OS keyring.
				secret := legacySecret
				if secret == "" && cfg.ClientID == a.oauth.ClientID {
					secret = a.oauth.ClientSecret
				}
				token.Binding = drive.TokenBinding{
					Provider: providerGoogleDrive, ClientID: cfg.ClientID,
					ClientSecret: secret, RootID: cfg.RootID,
				}
				if saveErr := store.Save(ctx, token); saveErr != nil {
					a.logError("credential", saveErr)
					res.status = statusFailed
					res.message = "OS keyring: " + saveErr.Error()
					break
				}
				res.saveCfg = true
				needConfigSave = true
			}
			expectedAccount := cfg.tokenBindingAccountID()
			if token.Binding.Provider != providerGoogleDrive ||
				token.Binding.AccountID != expectedAccount ||
				token.Binding.ClientID != cfg.ClientID ||
				token.Binding.RootID != cfg.RootID {
				a.logInfo("stored credential does not match this connection")
				break
			}
			res.token = token
			res.status = statusConnected
			a.logInfo("credential loaded from OS keyring")
		}
		results = append(results, res)
	}

	if needConfigSave {
		a.mu.Lock()
		saveCfg := a.snapshotConnectionConfigLocked()
		a.mu.Unlock()
		if saveErr := saveConnectionConfig(a.configPath, saveCfg); saveErr != nil {
			a.logError("settings", saveErr)
			for i := range results {
				if results[i].saveCfg {
					results[i].status = statusFailed
					results[i].message = "Connection settings: " + saveErr.Error()
				}
			}
		}
	}

	a.publish(func() {
		for _, res := range results {
			acct := a.accountByID(res.id)
			if acct == nil {
				continue
			}
			acct.cfg = res.cfg
			acct.status = res.status
			acct.err = res.message
			if res.status == statusConnected {
				acct.token = res.token
			}
		}
		a.syncPrimaryFieldsLocked()
		a.rebuildMappingsLocked()
		if a.hasConnectedAccount() {
			a.startAllSyncLocked()
		}
		close(a.startupDone)
	})
}

func (a *app) markAccountReconnect(accountID, message string) {
	if accountID == "" {
		if primary := a.primaryAccount(); primary != nil {
			accountID = primary.cfg.ID
		}
	}
	if acct := a.accountByID(accountID); acct != nil {
		acct.status = statusReconnect
		acct.err = message
		if acct == a.primaryAccount() {
			a.status = statusReconnect
			a.err = message
		}
		return
	}
	a.status = statusReconnect
	a.err = message
}

func (a *app) cancelAccountSyncLocked(accountID string) []<-chan struct{} {
	var done []<-chan struct{}
	if a.synced.path != "" {
		primaryID := a.synced.accountID
		if primaryID == "" {
			if primary := a.primaryAccount(); primary != nil {
				primaryID = primary.cfg.ID
			}
		}
		if primaryID == accountID {
			done = append(done, a.cancelAutoSyncLocked())
		}
	}
	for _, pair := range a.extraPairs {
		pairAcctID := pair.root.AccountID
		if pairAcctID == "" {
			if primary := a.primaryAccount(); primary != nil {
				pairAcctID = primary.cfg.ID
			}
		}
		if pairAcctID == accountID {
			done = append(done, pair.auto.stop())
		}
	}
	return done
}

func (a *app) startAccountSyncLocked(accountID string) {
	if a.folder.picking {
		return
	}
	if acct, ok := a.accountForPrimaryFolder(); ok && acct.cfg.ID == accountID {
		a.startAutoSyncLocked()
	}
	for _, p := range a.extraPairs {
		acct, ok := a.accountForPair(p)
		if !ok || acct.cfg.ID != accountID || (a.folder.pair == p && (a.folder.open || a.folder.busy())) {
			continue
		}
		cfg := acct.cfg.asConnectionConfig(p.root.RemoteID)
		a.startPairSync(&p.auto, p.root, cfg, a.oauthForAccount(acct), a.tokenStoreFor(acct.cfg), acct.cfg.ID)
	}
}

func (a *app) openAddAccount() {
	if a.anyAccountChecking() || a.connectBusy || a.disconnectBusy {
		return
	}
	if len(a.manager.order) == 1 {
		if primary := a.primaryAccount(); primary != nil {
			primary.status = a.status
		}
	}
	a.connectAdding = true
	a.connectTargetID = ""
	a.connectErr = ""
	a.signIn = nil
	a.connectOpen = true
	a.ui.connectOpen.Set(true)
	a.postSyncUI()
}

func (a *app) openReconnectAccount(accountID string) {
	if a.anyAccountChecking() || a.connectBusy || a.disconnectBusy {
		return
	}
	if len(a.manager.order) == 1 {
		if primary := a.primaryAccount(); primary != nil {
			primary.status = a.status
		}
	}
	a.connectAdding = false
	a.connectTargetID = accountID
	a.connectErr = ""
	a.signIn = nil
	a.connectOpen = true
	a.ui.connectOpen.Set(true)
	a.postSyncUI()
}

func (a *app) requestDisconnectAccount(accountID string) {
	if a.anyAccountChecking() || a.connectBusy || a.disconnectBusy || a.folder.busy() || a.addPair.busy {
		return
	}
	if accountID == "" {
		if primary := a.primaryAccount(); primary != nil {
			accountID = primary.cfg.ID
		}
	}
	a.disconnectTargetID = accountID
	a.confirmDisconnect = true
	a.ui.confirmOpen.Set(true)
	a.postSyncUI()
}

func (a *app) beginDisconnectAccount(accountID string) {
	if a.anyAccountChecking() || a.connectBusy || a.disconnectBusy || a.folder.busy() || a.addPair.busy {
		return
	}
	if accountID == "" {
		accountID = a.disconnectTargetID
	}
	if accountID == "" {
		if primary := a.primaryAccount(); primary != nil {
			accountID = primary.cfg.ID
		}
	}
	target := a.accountByID(accountID)
	if target == nil {
		if accountID != "" {
			return
		}
		// Fallback when disconnecting an un-indexed legacy state.
		a.beginDisconnectLegacy()
		return
	}
	if len(a.manager.order) == 1 {
		target.status = a.status
	}
	a.confirmDisconnect = false
	a.disconnectBusy = true
	target.disconnectBusy = true
	target.status = statusDisconnecting
	target.err = ""
	if target == a.primaryAccount() {
		a.status = statusDisconnecting
		a.err = ""
	}
	a.postSyncUI()

	autoDone := a.cancelAccountSyncLocked(accountID)
	done := make(chan struct{})
	a.disconnectDone = done
	target.disconnectDone = done

	store := a.tokenStoreFor(target.cfg)
	label := target.cfg.label()
	remaining := make([]accountConfig, 0, max(0, len(a.manager.order)-1))
	for _, acct := range a.manager.list() {
		if acct.cfg.ID != accountID {
			remaining = append(remaining, acct.cfg)
		}
	}
	nextCfg := connectionConfig{Version: 1, Provider: providerGoogleDrive}
	if len(remaining) > 0 {
		nextCfg.Accounts = remaining
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	go func() {
		defer cancel()
		waitAllSync(autoDone)
		cleanupErr := a.connector.Disconnect(ctx, store)
		var saveErr error
		if cleanupErr == nil || errors.Is(cleanupErr, drive.ErrRevoke) {
			saveErr = saveConnectionConfig(a.configPath, nextCfg)
		}
		a.publish(func() {
			a.disconnectBusy = false
			a.disconnectTargetID = ""
			target.disconnectBusy = false
			if cleanupErr != nil && !errors.Is(cleanupErr, drive.ErrRevoke) || saveErr != nil {
				combined := errors.Join(cleanupErr, saveErr)
				a.logError("disconnect", combined)
				target.status = statusFailed
				target.err = "Could not finish disconnecting: " + combined.Error()
				if target == a.primaryAccount() {
					a.status = statusFailed
					a.err = target.err
				}
				return
			}
			a.removeAccountExtraPairs(accountID)
			removedLabel := a.accountLabel(accountID)
			a.manager.remove(accountID)
			a.removeFolderAccountSelection(removedLabel)
			a.storeMu.Lock()
			delete(a.extraStores, accountID)
			a.storeMu.Unlock()
			a.syncPrimaryFieldsLocked()
			a.rebuildMappingsLocked()
			a.loadPending()
			if err := a.persistSyncConfig(); err != nil {
				a.logError("sync config", err)
				a.syncErr = "Couldn’t save folder settings after disconnecting this account."
			}
			if len(a.manager.order) == 0 {
				// The selected folder and its local history stay available after
				// disconnecting. Clear recent activity for the last connection.
				a.activities = nil
				a.saveActivities()
				a.connectOpen = false
				a.err = ""
				if cleanupErr != nil {
					a.err = "Disconnected in Kasane. Revoke access in your Google Account to finish."
				}
			} else {
				a.recordActivity("Disconnected Google Drive: " + label)
				if cleanupErr != nil {
					a.err = "Disconnected " + label + " in Kasane. Revoke access in your Google Account to finish."
				}
			}
		})
		close(done)
	}()
}

func (a *app) persistSyncConfig() error {
	cfg := a.syncConfig(a.primaryRoot())
	if len(cfg.Roots) > 0 && cfg.Roots[0].Path == "" {
		cfg.Roots = cfg.Roots[1:]
	}
	return a.saveRoots(cfg)
}

// removeAccountExtraPairs drops extra folder pairs owned by accountID before
// the account is removed. Legacy pairs without an explicit AccountID belong to
// the current primary account. Local files and history are left untouched.
func (a *app) removeAccountExtraPairs(accountID string) {
	if len(a.extraPairs) == 0 {
		return
	}
	primaryID := ""
	if primary := a.primaryAccount(); primary != nil {
		primaryID = primary.cfg.ID
	}
	kept := a.extraPairs[:0]
	for _, pair := range a.extraPairs {
		owner := pair.root.AccountID
		if owner == "" {
			owner = primaryID
		}
		if owner == accountID {
			if a.historyPair == pair {
				a.historyPair = nil
			}
			if a.browser.pair == pair {
				a.browser.pair = nil
			}
			continue
		}
		kept = append(kept, pair)
	}
	a.extraPairs = kept
}

func (a *app) beginDisconnectLegacy() {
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

func sameAccountEmail(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}
