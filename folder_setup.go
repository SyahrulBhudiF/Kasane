package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

// folderSetup is a draft. Preview is read only; approval uses the durable
// journal for this pair of roots.
type folderSetup struct {
	pair                   *folderPair
	open, picking          bool
	setup                  bool
	rebind                 bool
	path, include, exclude string
	skipSig                *ui.Signal[bool]
	skipItems              *ui.Signal[[]string]
	conflictQuery          *ui.Signal[string]
	conflictFilter         *ui.Signal[string]
	selectedConflict       *ui.Signal[string]
	reviewConflicts        bool
	plan                   *ksync.NewFilePreview
	showFilters            bool
	applying               bool
	resolving              bool
	filterPicking          bool
	progress               ksync.ExecutorStatus
	control                ksync.TransferControl
	total                  int
	err                    string
	cancel                 context.CancelFunc
}

func (s folderSetup) busy() bool { return s.picking || s.filterPicking || s.cancel != nil }

func (s *folderSetup) initSkipItems() {
	if s.skipItems == nil {
		items := ruleLines(s.exclude)
		s.skipItems = ui.NewSignalFunc(items, slices.Equal[[]string])
	}
	if s.skipSig == nil {
		s.skipSig = ui.NewSignal(len(s.skipItems.Get()) > 0 || s.include != "")
	}
}

func (s *folderSetup) syncRules() (string, string) {
	if s.skipSig != nil && !s.skipSig.Get() {
		return "", ""
	}
	include := s.include
	exclude := s.exclude
	if s.skipItems != nil {
		exclude = strings.Join(s.skipItems.Get(), "\n")
	}
	return include, exclude
}

func pickLocalFolder(parent *mygo.Window) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: parent, Title: "Choose a folder for your files", Directory: true, ButtonLabel: "Use this folder",
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func pickSkipItems(parent *mygo.Window, root string, folders bool) ([]string, error) {
	title, button := "Choose files to leave out", "Leave these out"
	if folders {
		title, button = "Choose folders to leave out", "Leave these out"
	}
	return mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: parent, Title: title, DefaultPath: root, Directory: folders,
		Multiple: true, ButtonLabel: button,
	})
}

func (a *app) chooseSkip(folders bool) {
	s := &a.folder
	if !s.open || s.path == "" || s.busy() {
		return
	}
	s.initSkipItems()
	s.filterPicking = true
	root := s.path
	go func() {
		paths, err := a.pickSkip(a.win, root, folders)
		a.publish(func() {
			s.filterPicking = false
			if !s.open || s.path != root {
				return
			}
			if err != nil {
				s.err = "Kasane couldn’t open the picker. Try again."
				a.logError("skip picker", err)
				a.postSyncUI()
				return
			}
			if len(paths) > 0 {
				a.addSkipPaths(paths)
			}
			a.postSyncUI()
		})
	}()
}

func (a *app) addSkipPaths(paths []string) {
	s := &a.folder
	if !s.open || s.path == "" {
		return
	}
	s.initSkipItems()
	items := append([]string(nil), s.skipItems.Get()...)
	seen := make(map[string]bool, len(items))
	for _, rule := range items {
		seen[rule] = true
	}
	added := false
	for _, path := range paths {
		rel, err := filepath.Rel(s.path, path)
		if err != nil {
			continue
		}
		rel, err = ksync.NormalizeRel(filepath.ToSlash(rel))
		if err != nil {
			continue
		}
		rule := ksync.LiteralExclude(rel)
		if seen[rule] {
			continue
		}
		items = append(items, rule)
		seen[rule] = true
		added = true
	}
	if !added {
		s.err = "Choose a file or folder inside this folder."
		return
	}
	sort.Strings(items)
	s.err = ""
	s.skipItems.Set(items)
	if s.skipSig != nil {
		s.skipSig.Set(true)
	}
	s.exclude = strings.Join(items, "\n")
	s.plan = nil
	a.postSyncUI()
}

func (a *app) removeSkipRule(rule string) {
	s := &a.folder
	if s.skipItems == nil {
		return
	}
	items := append([]string(nil), s.skipItems.Get()...)
	for i, item := range items {
		if item == rule {
			items = append(items[:i], items[i+1:]...)
			break
		}
	}
	s.skipItems.Set(items)
	s.exclude = strings.Join(items, "\n")
	s.plan = nil
	a.postSyncUI()
}

func (a *app) chooseLocalFolder() {
	if a.status != statusConnected || a.folder.busy() {
		return
	}
	if !a.manualPreview {
		a.chooseLocalFolderAuto()
		return
	}
	a.folder.picking = true
	done := make(chan struct{})
	a.folderDone = done
	go func() {
		path, err := a.pickFolder(a.win)
		if err == nil && path != "" {
			path, err = selectedFolder(path, filepath.Dir(a.configPath))
		}
		a.publish(func() {
			defer close(done)
			a.folder.picking = false
			if err != nil {
				a.folder.open = true
				a.folder.err = err.Error()
				return
			}
			if path != "" {
				a.folder.open, a.folder.path = true, path
				a.folder.plan, a.folder.err = nil, ""
			}
		})
	}()
}

// chooseLocalFolderAuto is the shipped non-technical path: pick a folder,
// remember it, and start the automatic loop. There is no preview or transfer
// step to understand.
func (a *app) chooseLocalFolderAuto() {
	oldDone := a.cancelAutoSyncLocked()
	a.folder.picking = true
	done := make(chan struct{})
	a.folderDone = done
	profile := filepath.Dir(a.configPath)
	go func() {
		waitAllSync([]<-chan struct{}{oldDone})
		path, err := a.pickFolder(a.win)
		if err == nil && path != "" {
			path, err = selectedFolder(path, profile)
		}
		a.publish(func() {
			defer close(done)
			a.folder.picking = false
			if a.shuttingDown {
				return
			}
			if err != nil {
				a.logError("folder picker", err)
				a.auto.phase, a.auto.detail = autoSyncAttention, "Kasane couldn’t open that folder. Try choosing it again."
				return
			}
			if path == "" {
				a.startAutoSyncLocked()
				return
			}
			include, exclude := "", ""
			acctID, remoteID := "", a.cfg.RootID
			if acct := a.primaryAccount(); acct != nil {
				acctID, remoteID = acct.cfg.ID, acct.cfg.RootID
			}
			if a.synced.pairID == syncPairIDForAccount(a.cfg.Provider, acctID, remoteID, path) {
				include, exclude = a.synced.include, a.synced.exclude
			}
			a.folder = folderSetup{open: true, setup: true, rebind: true, path: path, include: include, exclude: exclude,
				skipSig: ui.NewSignal(include != "" || exclude != "")}
			a.openFolderErr = ""
			a.postSyncUI()
		})
	}()
}

func (a *app) startFolderSetup() {
	s := &a.folder
	if s.path == "" || s.busy() {
		return
	}
	include, exclude := s.syncRules()
	rules := ksync.Rules{Include: ruleLines(include), Exclude: ruleLines(exclude)}
	if err := rules.Validate(); err != nil {
		s.err = "Kasane couldn’t save these choices: " + err.Error()
		return
	}
	if s.pair != nil {
		root := s.pair.root
		root.Rules = rules
		if err := a.savePairRoot(root); err != nil {
			s.err = "Kasane couldn’t save these choices. Try again."
			a.logError("folder setup", err)
			return
		}
		s.pair.root = root
		a.closeFolderSetup()
		return
	}
	pairID := ""
	if a.synced.path == s.path && a.synced.pairID != "" && !s.rebind {
		// Editing rules for the existing primary folder keeps its Google Drive
		// account and remote folder binding unchanged.
		pairID = a.synced.pairID
	} else {
		acct := a.primaryAccount()
		acctID, remoteID := "", a.cfg.RootID
		if acct != nil {
			acctID, remoteID = acct.cfg.ID, acct.cfg.RootID
		}
		pairID = syncPairIDForAccount(a.cfg.Provider, acctID, remoteID, s.path)
		if a.synced.pairID != pairID || a.synced.accountID != acctID || a.synced.remoteID != remoteID {
			a.synced = syncedFolder{path: s.path, pairID: pairID, accountID: acctID, remoteID: remoteID}
		}
	}
	a.synced.include, a.synced.exclude = include, exclude
	if err := a.saveSyncedFolder(s.path, include, exclude, pairID); err != nil {
		s.err = "Kasane couldn’t save this folder. Try another folder."
		a.logError("folder setup", err)
		return
	}
	a.rebuildMappingsLocked()
	a.recordActivity("This folder now syncs automatically.")
	a.closeFolderSetup()
}

func selectedFolder(path, profile string) (string, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errors.New("The folder could not be opened. Choose another folder.")
	}
	path, err = filepath.Abs(path)
	if err != nil || path == filepath.VolumeName(path)+string(filepath.Separator) {
		return "", errors.New("Choose a folder, not an entire drive.")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", errors.New("The selection is not an accessible folder.")
	}
	privateDirs := []string{profile}
	if cache, err := os.UserCacheDir(); err == nil {
		privateDirs = append(privateDirs, filepath.Join(cache, "kasane"))
	}
	for _, private := range privateDirs {
		privateInfo, _ := os.Stat(private)
		if folderContains(private, info) || folderContains(path, privateInfo) {
			return "", errors.New("Choose a different folder. Kasane keeps its settings in a separate place.")
		}
	}
	return path, nil
}

// Walk ancestry by directory identity so a symlink or case alias does not
// hide overlap with private app data.
func folderContains(child string, ancestor os.FileInfo) bool {
	if ancestor == nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(child); err == nil {
		child = resolved
	}
	for {
		if info, err := os.Stat(child); err == nil && os.SameFile(info, ancestor) {
			return true
		}
		parent := filepath.Dir(child)
		if parent == child {
			return false
		}
		child = parent
	}
}

type folderRun struct {
	apply      bool
	conflictID string
	choice     ksync.Choice
}

func (a *app) previewFolder() { a.runFolder(folderRun{}) }

func (a *app) transferFolder() { a.runFolder(folderRun{apply: true}) }

func (a *app) resolveConflict(id string, choice ksync.Choice) {
	a.runFolder(folderRun{apply: true, conflictID: id, choice: choice})
}

func (a *app) runFolder(run folderRun) {
	s := &a.folder
	if a.shuttingDown || s.path == "" || s.busy() {
		return
	}
	var acct *driveAccount
	if s.pair != nil {
		var ok bool
		acct, ok = a.accountForPair(s.pair)
		if !ok {
			s.err = "Reconnect this Google Drive account to sync this folder."
			a.postSyncUI()
			return
		}
	} else if a.synced.path == s.path && a.synced.pairID != "" {
		var ok bool
		acct, ok = a.accountForPrimaryFolder()
		if !ok {
			s.err = "Reconnect this Google Drive account to sync this folder."
			a.postSyncUI()
			return
		}
	} else {
		acct = a.primaryAccount()
		if acct == nil || a.accountStatus(acct) != statusConnected {
			s.err = "Connect Google Drive to sync this folder."
			a.postSyncUI()
			return
		}
	}
	apply, resolve := run.apply, run.conflictID != ""
	approved := s.plan
	if apply {
		if approved == nil {
			return
		}
		if resolve {
			if approved.Blocked {
				return
			}
		} else if approved.Blocked || len(approved.Actions) == 0 {
			return
		}
	}
	acctID := acct.cfg.ID
	oauth, store := a.oauthForAccount(acct), a.tokenStoreFor(acct.cfg)
	profile := filepath.Dir(a.configPath)
	local := a.primaryRoot()
	var cfg connectionConfig
	if s.pair != nil {
		local = s.pair.root
		cfg = acct.cfg.asConnectionConfig(local.RemoteID)
	} else {
		remoteID := acct.cfg.RootID
		cfg = acct.cfg.asConnectionConfig(remoteID)
		expectedID := ksync.RootID(syncPairIDForAccount(acct.cfg.Provider, acct.cfg.ID, remoteID, s.path))
		if local.ID != expectedID || local.AccountID != acct.cfg.ID || local.RemoteID != remoteID {
			local = ksync.RootConfig{ID: expectedID, Path: s.path, AccountID: acct.cfg.ID, RemoteID: remoteID,
				Direction: a.synced.direction, Disabled: a.synced.disabled}
		}
	}
	include, exclude := s.syncRules()
	local.Rules = ksync.Rules{Include: ruleLines(include), Exclude: ruleLines(exclude)}
	journal := ksync.NewFileStore(filepath.Join(profile, "sync", string(local.ID)+".json"))
	if err := local.Rules.Validate(); err != nil {
		s.plan, s.err = nil, "Kasane couldn’t use these choices: "+err.Error()
		return
	}
	if apply {
		// Persist the pairing before any transfer so a crash or quit can
		// associate the durable journal with this local folder on restart.
		config := a.syncConfig(local)
		if s.pair != nil {
			config = a.syncConfig(a.primaryRoot())
			if config.Roots[0].Path == "" {
				config.Roots = config.Roots[1:]
			}
			for i := range config.Roots {
				if config.Roots[i].ID == local.ID {
					config.Roots[i] = local
				}
			}
		}
		if err := a.saveRoots(config); err != nil {
			s.err = "Could not save folder settings, so nothing was transferred: " + err.Error()
			return
		}
		if s.pair != nil {
			s.pair.root = local
		} else {
			a.synced = syncedFolder{path: s.path, include: include, exclude: exclude, pairID: string(local.ID),
				accountID: local.AccountID, remoteID: local.RemoteID, direction: local.Direction, disabled: local.Disabled}
		}
		a.rebuildMappingsLocked()
	}
	if !apply {
		s.plan = nil
		s.showFilters = false
	}
	s.err = ""
	var ctx context.Context
	var cancel context.CancelFunc
	if apply {
		ctx, cancel = context.WithCancel(context.Background())
	} else {
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Minute)
	}
	done := make(chan struct{})
	a.folderDone = done
	s.cancel, s.applying, s.resolving = cancel, apply, resolve
	s.progress, s.total = ksync.ExecutorStatus{}, 0
	s.control = ksync.TransferControl{}
	if apply && !resolve {
		s.total = len(approved.Actions)
	}
	a.postSyncUI()
	go func() {
		defer cancel()
		defer close(done)
		var plan ksync.NewFilePreview
		var result ksync.SyncResult
		path, err := selectedFolder(local.Path, profile)
		if err == nil && path != local.Path {
			err = ksync.ErrRootReplaced
		}
		if err == nil {
			var provider storage.Provider
			provider, err = a.connector.OpenProvider(ctx, oauth, store, cfg)
			if err == nil {
				progress := func(status ksync.ExecutorStatus) {
					a.publish(func() {
						if a.folderDone == done && s.open && s.applying {
							s.progress = status
						}
					})
				}
				control := func(control ksync.TransferControl) {
					a.publish(func() {
						if a.folderDone == done && s.open && s.applying {
							s.control = control
						}
					})
				}
				switch {
				case resolve:
					result, err = ksync.ApplyNewFileResolution(ctx, *approved, run.conflictID, run.choice, provider, journal, progress, control)
				case apply:
					result, err = ksync.ApplyNewFilePreview(ctx, *approved, provider, journal, progress, control)
				default:
					plan, err = ksync.PreviewNewFiles(ctx, local, provider, journal)
				}
			}
		}
		a.publish(func() {
			defer func() {
				if !a.shuttingDown {
					a.loadPending()
				}
			}()
			s.cancel, s.applying, s.resolving, s.control = nil, false, false, ksync.TransferControl{}
			if !s.open {
				a.closeFolderSetup()
				return
			}
			if err != nil {
				s.err = previewError(err)
				a.logError("transfer", err)
				if apply && (errors.Is(err, ksync.ErrStalePreview) || errors.Is(err, ksync.ErrStaleConflict)) {
					s.plan = nil
				}
				if apply && !errors.Is(err, storage.ErrInsufficientStorage) && (result.Transfers.Queued > 0 || result.Transfers.Running > 0 || result.Transfers.Retryable > 0) {
					s.err = previewError(ksync.ErrPendingTransfers)
				}
				if errors.Is(err, storage.ErrAuthRequired) {
					a.markAccountReconnect(acctID, "Google Drive needs you to sign in again.")
				}
				return
			}
			if apply {
				if blocked := result.Transfers.Blocked - result.PreviouslyBlocked; blocked > 0 {
					s.plan = nil
					s.err = fmt.Sprintf("Kasane couldn’t finish %d %s. Preview again to see which files were left untouched.", blocked, plural(blocked, "transfer", "transfers"))
					return
				}
				a.snapshotRoot(local, profile)
				switch {
				case resolve:
					a.recordActivity(fmt.Sprintf("Conflict resolved. New transfers: %d.", len(result.Plan.Actions)))
					if s.plan != nil {
						remaining := s.plan.Conflicts[:0]
						for _, conflict := range s.plan.Conflicts {
							if conflict.ID != run.conflictID {
								remaining = append(remaining, conflict)
							}
						}
						s.plan.Conflicts = remaining
					}
					if s.selectedConflict != nil {
						s.selectedConflict.Set("")
						s.conflictQuery.Set("")
					}
					if s.plan == nil || len(s.plan.Conflicts) == 0 {
						a.closeFolderSetup()
					}
					return
				default:
					a.recordActivity(fmt.Sprintf("New files transferred: %d. Conflicts left untouched: %d.", len(result.Plan.Actions), len(result.Plan.Conflicts)))
				}
				a.closeFolderSetup()
				return
			}
			s.plan = &plan
		})
	}()
}

func (a *app) toggleFolderPause() {
	s := &a.folder
	if !s.applying {
		return
	}
	pause, resume := s.control.Pause, s.control.Resume
	pausing := !s.progress.Paused
	if pausing && pause == nil || !pausing && resume == nil {
		return
	}
	go func() {
		var err error
		if pausing {
			err = pause()
		} else {
			err = resume()
		}
		if err != nil {
			a.publish(func() {
				if s.open && s.applying {
					s.err = "Could not pause or resume this transfer. Stop it and preview again."
				}
			})
		}
	}()
}

func (a *app) closeFolderSetup() {
	s := &a.folder
	s.open = false
	a.postSyncUI()
	if s.cancel != nil {
		s.cancel()
		return
	}
	*s = folderSetup{}
	if !a.manualPreview && !a.shuttingDown {
		done := a.folderDone
		go func() {
			waitAllSync([]<-chan struct{}{done})
			a.publish(a.startAllSyncLocked)
		}()
	}
}

func ruleLines(value string) []string {
	var rules []string
	for line := range strings.SplitSeq(value, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			rules = append(rules, line)
		}
	}
	return rules
}

const driveStorageFull = "Google Drive storage is full. Free up space in Drive; Kasane will retry your saved transfers automatically while sync is on."

func previewError(err error) string {
	switch {
	case errors.Is(err, storage.ErrInsufficientStorage):
		return driveStorageFull
	case errors.Is(err, ksync.ErrStalePreview):
		return "The folders changed after preview. Nothing was transferred. Preview again to review the new changes."
	case errors.Is(err, ksync.ErrStaleConflict):
		return "The conflict changed after you reviewed it. Nothing was written. Preview again to see the current files."
	case errors.Is(err, ksync.ErrUnsupportedConflict):
		return "This storage can’t safely replace or delete that remote file. Choose another action, or resolve the file in storage."
	case errors.Is(err, ksync.ErrAmbiguousRemote):
		return "More than one remote file has this name. Rename or remove the duplicate in storage, then preview again."
	case errors.Is(err, ksync.ErrLocalChanged):
		return "A local file changed during the transfer. Nothing was replaced; preview again."
	case errors.Is(err, ksync.ErrPendingTransfers):
		return "Close this preview so Kasane can finish its saved transfers in the background, then try again. Make sure sync is on for this folder."
	case errors.Is(err, ksync.ErrQueueFull):
		return "Too many files for one transfer. Leave out some folders or files and preview again."
	case errors.Is(err, storage.ErrAuthRequired):
		return "Close the preview and reconnect Google Drive to continue."
	case errors.Is(err, storage.ErrRetryable), errors.Is(err, context.DeadlineExceeded):
		return "Google Drive is temporarily unavailable. Check your connection and try Preview sync again."
	case errors.Is(err, storage.ErrNotVisible), errors.Is(err, storage.ErrNotFound):
		return "The connected Drive folder is no longer accessible. Check your account and folder access."
	case errors.Is(err, ksync.ErrRootReplaced), errors.Is(err, ksync.ErrRootUnavailable), errors.Is(err, os.ErrNotExist):
		return "The local folder is no longer available. Choose it again before previewing."
	default:
		return "Could not preview these folders. Check folder access or choose another local folder."
	}
}
