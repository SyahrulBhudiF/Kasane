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
	folders               []storage.Root
	direction             ksync.Direction
}

func (a *app) primaryRoot() ksync.RootConfig {
	s := a.synced
	return ksync.RootConfig{ID: ksync.RootID(s.pairID), Path: s.path, Direction: s.direction,
		Disabled: s.disabled, Rules: ksync.Rules{Include: ruleLines(s.include), Exclude: ruleLines(s.exclude)}}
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
		if !a.pairConnected(p) || a.folder.pair == p && (a.folder.open || a.folder.busy()) {
			continue
		}
		cfg := a.cfg
		cfg.targetRoot = p.root.RemoteID
		a.startPairSync(&p.auto, p.root, cfg)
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
	if a.shuttingDown || a.folder.busy() || a.status != statusConnected {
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

func (a *app) pickExtraFolder() {
	connector, ok := a.connector.(driveFolderConnector)
	if !ok || !a.matchesDriveFolder() || a.addPair.busy || a.shuttingDown {
		return
	}
	a.addPair = pairDraft{busy: true}
	cfg := a.cfg
	profile := filepath.Dir(a.configPath)
	go func() {
		path, err := a.pickFolder(a.win)
		if err == nil && path != "" {
			path, err = selectedFolder(path, profile)
		}
		a.publish(func() {
			a.addPair.busy = false
			if a.shuttingDown || a.status != statusConnected || a.cfg.RootID != cfg.RootID {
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
			check.Roots = append(check.Roots, ksync.RootConfig{ID: "candidate", Path: path})
			if check.Validate() != nil {
				a.addPair.open, a.addPair.err = true, "Choose a folder that isn’t already synced or inside another synced folder."
				return
			}
			a.addPair = pairDraft{path: path, name: folderDisplayName(path), open: true}
			a.ui.addPairName.Set(a.addPair.name)
			a.listPairFolders(connector)
		})
	}()
}

func (a *app) listPairFolders(connector driveFolderConnector) {
	a.addPair.busy = true
	cfg, oauth := a.cfg, a.connectionOAuth()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		folders, err := connector.ListFolders(ctx, oauth, a.store, cfg)
		a.publish(func() {
			a.addPair.busy = false
			if a.shuttingDown || a.status != statusConnected || a.cfg.RootID != cfg.RootID {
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

func (a *app) remoteAlreadyPaired(id storage.ObjectID) bool {
	if string(id) == a.cfg.RootID {
		return true
	}
	connectionID := a.connectionID()
	for _, p := range a.extraPairs {
		if p.root.ConnectionID == connectionID && p.root.RemoteID == string(id) {
			return true
		}
	}
	return false
}

func (a *app) createPairFolder(name string) {
	connector, ok := a.connector.(driveFolderConnector)
	if !ok || a.addPair.busy || a.addPair.uncertain || !storage.ValidName(name) || !a.matchesDriveFolder() {
		return
	}
	a.addPair.busy = true
	cfg, oauth := a.cfg, a.connectionOAuth()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		root, err := connector.CreateFolder(ctx, oauth, a.store, cfg, name)
		a.publish(func() {
			a.addPair.busy = false
			if a.shuttingDown || a.status != statusConnected || a.cfg.RootID != cfg.RootID {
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
	if a.addPair.path == "" || a.addPair.busy || !a.matchesDriveFolder() || remote.ID == "" || a.remoteAlreadyPaired(remote.ID) {
		return
	}
	path := a.addPair.path
	root := ksync.RootConfig{ID: ksync.RootID(syncPairID(a.cfg.Provider, string(remote.ID), path)), Path: path,
		RemoteID: string(remote.ID), RemoteName: remote.Name, ConnectionID: a.connectionID(), Direction: a.addPair.direction}
	cfg := a.syncConfig(a.primaryRoot())
	cfg.Roots = append(cfg.Roots, root)
	if err := a.saveRoots(cfg); err != nil {
		a.addPair.err = "Couldn’t save this folder pair. No files were transferred."
		return
	}
	a.extraPairs = append(a.extraPairs, &folderPair{root: root})
	a.addPair = pairDraft{}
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
	if a.folder.busy() || a.folder.open || !a.pairConnected(pair) {
		return
	}
	a.folder.picking = true
	done := pair.auto.stop()
	root := pair.root
	profile := filepath.Dir(a.configPath)
	go func() {
		waitAllSync([]<-chan struct{}{done})
		saved, _ := ksync.NewFileStore(filepath.Join(profile, "sync", string(root.ID)+".json")).Load()
		a.publish(func() {
			a.folder.picking = false
			if a.shuttingDown || !a.pairConnected(pair) {
				return
			}
			include, exclude := strings.Join(root.Rules.Include, "\n"), strings.Join(root.Rules.Exclude, "\n")
			a.folder = folderSetup{pair: pair, path: root.Path, open: true, include: include, exclude: exclude,
				includeSig: ui.NewSignal(include), excludeSig: ui.NewSignal(exclude), savedCount: len(saved.Items)}
			a.previewFolder()
		})
	}()
}

func (a *app) pairConnected(pair *folderPair) bool {
	return a.status == statusConnected && pair.root.RemoteID != a.cfg.RootID && pair.root.ConnectionID == a.connectionID()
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
	for i := range cfg.Roots {
		if cfg.Roots[i].ID == root.ID {
			cfg.Roots[i] = root
			return a.saveRoots(cfg)
		}
	}
	cfg.Roots = append(cfg.Roots, root)
	return a.saveRoots(cfg)
}
