package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

type folderPair struct {
	root ksync.RootConfig
	auto autoSyncState
}

type pairDraft struct {
	open, busy, uncertain bool
	path, name, err       string
	accountID             string
	folders               []storage.Root
	direction             ksync.Direction
}

func (a *app) primaryRoot() ksync.RootConfig {
	s := a.synced
	return ksync.RootConfig{ID: ksync.RootID(s.pairID), Path: s.path, AccountID: s.accountID, RemoteID: s.remoteID,
		Direction: s.direction, Disabled: s.disabled, Rules: ksync.Rules{Include: ruleLines(s.include), Exclude: ruleLines(s.exclude)}}
}

func (a *app) syncConfig(primary ksync.RootConfig) ksync.Config {
	cfg := ksync.Config{Version: ksync.ConfigVersion, Roots: []ksync.RootConfig{primary}}
	for _, p := range a.extraPairs {
		cfg.Roots = append(cfg.Roots, p.root)
	}
	return cfg
}

func (a *app) saveRoots(cfg ksync.Config) error {
	return ksync.SaveConfig(filepath.Join(filepath.Dir(a.configPath), "sync", "config.json"), cfg)
}

func (a *app) connectionID() string {
	if acct := a.primaryAccount(); acct != nil {
		return acct.cfg.connectionID()
	}
	c := &a.driveConn
	if c.id != "" && c.provider == a.cfg.Provider && c.rootID == a.cfg.RootID && c.path == a.cfg.ClientID {
		return c.id
	}
	id := syncPairID(a.cfg.Provider, a.cfg.RootID, a.cfg.ClientID)
	*c = pairIDCache{provider: a.cfg.Provider, rootID: a.cfg.RootID, path: a.cfg.ClientID, id: id}
	return id
}

func (a *app) startAllSyncLocked() {
	if a.folder.picking {
		return
	}
	a.startAutoSyncLocked()
	for _, p := range a.extraPairs {
		acct, ok := a.accountForPair(p)
		if !ok || a.folder.pair == p && (a.folder.open || a.folder.busy()) {
			continue
		}
		cfg := acct.cfg.asConnectionConfig(p.root.RemoteID)
		a.startPairSync(&p.auto, p.root, cfg, a.oauthForAccount(acct), a.tokenStoreFor(acct.cfg), acct.cfg.ID)
	}
}

func (a *app) cancelAllSyncLocked() []<-chan struct{} {
	done := []<-chan struct{}{a.cancelAutoSyncLocked()}
	for _, p := range a.extraPairs {
		done = append(done, p.auto.stop())
	}
	return done
}

func waitAllSync(done []<-chan struct{}) {
	for _, ch := range done {
		if ch != nil {
			<-ch
		}
	}
}

func (a *app) autoStates() []*autoSyncState {
	states := []*autoSyncState{&a.auto}
	for _, p := range a.extraPairs {
		states = append(states, &p.auto)
	}
	return states
}

func (a *app) syncNow() {
	if a.paused || a.shuttingDown {
		return
	}
	a.startAllSyncLocked()
	for _, state := range a.autoStates() {
		if state.running {
			select {
			case state.wake <- struct{}{}:
			default:
			}
		}
	}
}

func (a *app) toggleSyncPaused() {
	if a.shuttingDown || a.folder.busy() || !a.hasConnectedAccount() {
		return
	}
	a.paused = !a.paused
	if a.paused {
		a.cancelAllSyncLocked()
		return
	}
	var done []<-chan struct{}
	for _, state := range a.autoStates() {
		done = append(done, state.done)
	}
	go func() {
		waitAllSync(done)
		a.publish(a.startAllSyncLocked)
	}()
}

func (a *app) preferredExtraAccountID() string {
	if list := a.connectedAccounts(); len(list) > 0 {
		return list[0].cfg.ID
	}
	return ""
}

func (a *app) pickExtraFolder() {
	a.pickExtraFolderFor(a.preferredExtraAccountID())
}

func (a *app) pickExtraFolderFor(accountID string) {
	connector, ok := a.connector.(driveFolderConnector)
	if !ok || a.addPair.busy || a.shuttingDown {
		return
	}
	acct := a.accountByID(accountID)
	if accountID != "" && (acct == nil || a.accountStatus(acct) != statusConnected) {
		return
	}
	if acct == nil {
		if list := a.connectedAccounts(); len(list) > 0 {
			acct = list[0]
		}
	}
	if acct == nil {
		return
	}
	chosenID := acct.cfg.ID
	a.addPair = pairDraft{busy: true, accountID: chosenID}
	profile := filepath.Dir(a.configPath)
	go func() {
		path, err := a.pickFolder(a.win)
		if err == nil && path != "" {
			path, err = selectedFolder(path, profile)
		}
		a.publish(func() {
			a.addPair.busy = false
			if a.shuttingDown {
				return
			}
			if err != nil {
				a.addPair.open, a.addPair.err = true, "Couldn’t use this folder. Choose a different one."
				return
			}
			if path == "" {
				return
			}
			check := a.syncConfig(a.primaryRoot())
			if check.Roots[0].Path == "" {
				check.Roots = check.Roots[1:]
			}
			check.Roots = append(check.Roots, ksync.RootConfig{ID: "candidate", Path: path})
			if check.Validate() != nil {
				a.addPair.open, a.addPair.err = true, "Choose a folder that isn’t already synced or inside another synced folder."
				return
			}
			current := a.accountByID(chosenID)
			if current == nil || a.accountStatus(current) != statusConnected {
				a.addPair = pairDraft{open: true, path: path, name: folderDisplayName(path), accountID: chosenID,
					err: "Reconnect this Google Drive account before adding a folder."}
				return
			}
			a.addPair = pairDraft{path: path, name: folderDisplayName(path), accountID: chosenID, open: true}
			a.ui.addPairName.Set(a.addPair.name)
			a.listPairFolders(connector, current)
		})
	}()
}

func (a *app) switchPairAccount(accountID string) {
	connector, ok := a.connector.(driveFolderConnector)
	if !ok || a.addPair.busy || a.addPair.accountID == accountID {
		return
	}
	acct := a.accountByID(accountID)
	if acct == nil || a.accountStatus(acct) != statusConnected {
		return
	}
	a.addPair.accountID = accountID
	a.addPair.folders = nil
	a.addPair.err = ""
	a.addPair.uncertain = false
	a.listPairFolders(connector, acct)
	a.postSyncUI()
}

func (a *app) listPairFolders(connector driveFolderConnector, acct *driveAccount) {
	if acct == nil {
		return
	}
	a.addPair.busy = true
	acctID := acct.cfg.ID
	cfg, oauth, store := acct.cfg.asConnectionConfig(""), a.oauthForAccount(acct), a.tokenStoreFor(acct.cfg)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		folders, err := connector.ListFolders(ctx, oauth, store, cfg)
		a.publish(func() {
			if a.addPair.accountID != acctID {
				return
			}
			a.addPair.busy = false
			current := a.accountByID(acctID)
			if a.shuttingDown || current == nil || a.accountStatus(current) != statusConnected || current.cfg.RootID != cfg.RootID {
				a.addPair = pairDraft{}
				return
			}
			if err != nil {
				a.addPair.err = "Couldn’t load your Google Drive folders. Close this dialog and try again."
				return
			}
			a.addPair.folders = folders
		})
	}()
}

func (a *app) remoteAlreadyPairedForAccount(accountID string, id storage.ObjectID) bool {
	acct := a.accountByID(accountID)
	if acct == nil {
		acct = a.primaryAccount()
	}
	if acct == nil {
		return false
	}
	if a.synced.path != "" {
		primaryAcctID := a.synced.accountID
		primaryRemoteID := a.synced.remoteID
		if primaryAcctID == "" {
			if primary := a.primaryAccount(); primary != nil {
				primaryAcctID = primary.cfg.ID
				if primaryRemoteID == "" {
					primaryRemoteID = primary.cfg.RootID
				}
			}
		}
		if primaryAcctID == acct.cfg.ID && primaryRemoteID == string(id) {
			return true
		}
	} else if acct == a.primaryAccount() && string(id) == acct.cfg.RootID {
		return true
	}
	connectionID := acct.cfg.connectionID()
	for _, p := range a.extraPairs {
		pairAcctID := p.root.AccountID
		if pairAcctID == "" {
			if primary := a.primaryAccount(); primary != nil {
				pairAcctID = primary.cfg.ID
			}
		}
		if pairAcctID == acct.cfg.ID && p.root.ConnectionID == connectionID && p.root.RemoteID == string(id) {
			return true
		}
	}
	return false
}

func (a *app) remoteAlreadyPaired(id storage.ObjectID) bool {
	return a.remoteAlreadyPairedForAccount(a.addPair.accountID, id)
}

func (a *app) createPairFolder(name string) {
	connector, ok := a.connector.(driveFolderConnector)
	acct := a.accountByID(a.addPair.accountID)
	if acct == nil {
		acct = a.primaryAccount()
	}
	if !ok || acct == nil || a.accountStatus(acct) != statusConnected || a.addPair.busy || a.addPair.uncertain || !storage.ValidName(name) {
		return
	}
	a.addPair.busy = true
	acctID := acct.cfg.ID
	cfg, oauth, store := acct.cfg.asConnectionConfig(""), a.oauthForAccount(acct), a.tokenStoreFor(acct.cfg)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		root, err := connector.CreateFolder(ctx, oauth, store, cfg, name)
		a.publish(func() {
			if a.addPair.accountID != acctID {
				return
			}
			a.addPair.busy = false
			current := a.accountByID(acctID)
			if a.shuttingDown || current == nil || a.accountStatus(current) != statusConnected || current.cfg.RootID != cfg.RootID {
				return
			}
			if err != nil {
				a.addPair.err = "Couldn’t create the Google Drive folder."
				if errors.Is(err, storage.ErrUnknownOutcome) || errors.Is(err, context.DeadlineExceeded) {
					a.addPair.uncertain = true
					a.addPair.err = "Drive may have created the folder. Close and reopen Add folder to check before creating it again."
				}
				return
			}
			a.addPair.folders = append(a.addPair.folders, root)
			a.savePair(root)
		})
	}()
}

func (a *app) savePair(remote storage.Root) {
	acct := a.accountByID(a.addPair.accountID)
	if acct == nil {
		acct = a.primaryAccount()
	}
	if a.addPair.path == "" || a.addPair.busy || acct == nil || a.accountStatus(acct) != statusConnected || remote.ID == "" || a.remoteAlreadyPairedForAccount(acct.cfg.ID, remote.ID) {
		return
	}
	path := a.addPair.path
	pairID := syncPairIDForAccount(acct.cfg.Provider, acct.cfg.ID, string(remote.ID), path)
	root := ksync.RootConfig{
		ID:           ksync.RootID(pairID),
		Path:         path,
		AccountID:    acct.cfg.ID,
		RemoteID:     string(remote.ID),
		RemoteName:   remote.Name,
		ConnectionID: acct.cfg.connectionID(),
		Direction:    a.addPair.direction,
	}
	cfg := a.syncConfig(a.primaryRoot())
	if cfg.Roots[0].Path == "" {
		// No primary folder selected yet: store this as the first extra pair
		// without an invalid empty primary root.
		cfg.Roots = cfg.Roots[1:]
	}
	cfg.Roots = append(cfg.Roots, root)
	if err := a.saveRoots(cfg); err != nil {
		a.addPair.err = "Couldn’t save this folder pair. No files were transferred."
		return
	}
	a.extraPairs = append(a.extraPairs, &folderPair{root: root})
	a.ensureFolderAccountSelected(acct.cfg.ID)
	a.addPair = pairDraft{}
	a.rebuildMappingsLocked()
	a.recordActivity("Added folder: " + folderDisplayName(path))
	a.startAllSyncLocked()
}

func (a *app) changeDirection(direction ksync.Direction, pair *folderPair) {
	if a.folder.busy() || a.folder.open || a.shuttingDown {
		return
	}
	root, state := a.primaryRoot(), &a.auto
	if pair != nil {
		root, state = pair.root, &pair.auto
	}
	if root.Direction == direction || root.ID == "" {
		return
	}
	a.folder.picking = true
	done := state.stop()
	profile := filepath.Dir(a.configPath)
	go func() {
		waitAllSync([]<-chan struct{}{done})
		journal, err := ksync.NewFileStore(filepath.Join(profile, "sync", string(root.ID)+".json")).Load()
		a.publish(func() {
			a.folder.picking = false
			if a.shuttingDown {
				return
			}
			defer a.startAllSyncLocked()
			a.directionErr = ""
			if err != nil || len(journal.Items) != 0 {
				a.directionErr = "Finish or review saved transfers before changing direction."
				return
			}
			root.Direction = direction
			cfg := a.syncConfig(a.primaryRoot())
			for i := range cfg.Roots {
				if cfg.Roots[i].ID == root.ID {
					cfg.Roots[i] = root
				}
			}
			if a.saveRoots(cfg) != nil {
				a.directionErr = "Couldn’t save the sync direction."
				return
			}
			if pair == nil {
				a.synced.direction = direction
			} else {
				pair.root = root
			}
		})
	}()
}

func (a *app) reviewExtraPair(pair *folderPair) {
	if !a.canReviewChanges(pair) || !a.pairConnected(pair) {
		return
	}
	a.folder.picking = true
	done := pair.auto.stop()
	root := pair.root
	go func() {
		if done != nil {
			<-done
		}
		a.publish(func() {
			a.folder.picking = false
			if a.shuttingDown || !a.pairConnected(pair) {
				return
			}
			include, exclude := strings.Join(root.Rules.Include, "\n"), strings.Join(root.Rules.Exclude, "\n")
			a.folder = folderSetup{pair: pair, path: root.Path, open: true, include: include, exclude: exclude,
				skipSig: ui.NewSignal(include != "" || exclude != "")}
			a.previewFolder()
		})
	}()
}

func (a *app) pairConnected(pair *folderPair) bool {
	_, ok := a.accountForPair(pair)
	return ok
}

// setPairSync turns the automatic loop of one pair off or on. It persists the
// choice before stopping or starting the worker; local files and history stay.
func (a *app) setPairSync(pair *folderPair, enabled bool) {
	if a.folder.busy() || a.folder.open || a.shuttingDown {
		return
	}
	root, state := a.primaryRoot(), &a.auto
	if pair != nil {
		root, state = pair.root, &pair.auto
	}
	root.Disabled = !enabled
	if err := a.savePairRoot(root); err != nil {
		a.syncErr = "Couldn’t save the sync setting. No files were changed."
		a.logError("sync-setting", err)
		return
	}
	a.syncErr = ""
	if pair == nil {
		a.synced.disabled = !enabled
	} else {
		pair.root.Disabled = !enabled
	}
	if enabled {
		a.startAllSyncLocked()
		return
	}
	state.stop()
}

func (a *app) savePairRoot(root ksync.RootConfig) error {
	cfg := a.syncConfig(a.primaryRoot())
	if cfg.Roots[0].Path == "" {
		cfg.Roots = cfg.Roots[1:]
	}
	for i := range cfg.Roots {
		if cfg.Roots[i].ID == root.ID {
			cfg.Roots[i] = root
			return a.saveRoots(cfg)
		}
	}
	cfg.Roots = append(cfg.Roots, root)
	return a.saveRoots(cfg)
}
