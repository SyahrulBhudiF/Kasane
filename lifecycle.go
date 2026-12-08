package main

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

// pendingInfo is the durable queue summary shown on Overview and after a
// restart. It is read from the same journal the executor owns.
type pendingInfo struct {
	Count     int
	Blocked   int
	Retryable int
	Paused    bool
	Err       string
}

func (a *app) loadPending() {
	a.pending = pendingInfo{}
	if a.synced.path == "" || a.synced.pairID == "" {
		return
	}
	pairID := syncPairID(a.cfg.Provider, a.cfg.RootID, a.synced.path)
	if pairID != a.synced.pairID {
		// The saved local folder belongs to another provider root. Do not
		// resume a queue against a different root.
		return
	}
	store := ksync.NewFileStore(filepath.Join(filepath.Dir(a.configPath), "sync", pairID+".json"))
	state, err := store.Load()
	if err != nil {
		a.pending.Err = "Could not read pending transfers: " + err.Error()
		return
	}
	for _, item := range state.Items {
		a.pending.Count++
		switch item.State {
		case ksync.ItemBlocked:
			a.pending.Blocked++
		case ksync.ItemRetryable:
			a.pending.Retryable++
		}
	}
	a.pending.Paused = state.Paused
	if a.pending.Count == 0 {
		a.pending = pendingInfo{}
	}
}

func (a *app) pendingCard(t palette) {
	if a.pending.Err != "" {
		statusCard(t, toneDanger, "!", "Pending transfers need attention", a.pending.Err, nil)
		return
	}
	if a.pending.Count == 0 {
		return
	}
	noun := "transfers were"
	if a.pending.Count == 1 {
		noun = "transfer was"
	}
	detail := fmt.Sprintf("%d %s saved before Kasane stopped. Resume rechecks every file before continuing.", a.pending.Count, noun)
	if a.pending.Blocked > 0 {
		if a.pending.Blocked == 1 {
			detail += " 1 needs review and will stay blocked."
		} else {
			detail += fmt.Sprintf(" %d need review and will stay blocked.", a.pending.Blocked)
		}
	}
	if a.pending.Paused {
		detail += " The queue is paused."
	}
	statusCard(t, toneWarning, "!", "Pending transfers", detail, func() {
		ui.PrimaryButton("Resume transfers").Disabled(a.folder.busy() || !a.matchesDriveFolder()).OnClick(func() {
			a.resumePending()
		})
	})
}

func (a *app) resumePending() {
	if !a.matchesDriveFolder() || a.pending.Count == 0 || a.folder.busy() || a.folder.open {
		return
	}
	a.withPrimaryStopped(func() {
		a.loadPending()
		if a.pending.Count == 0 {
			a.startAutoSyncLocked()
			return
		}
		a.folder = folderSetup{open: true, path: a.synced.path, include: a.synced.include, exclude: a.synced.exclude,
			includeSig: ui.NewSignal(a.synced.include), excludeSig: ui.NewSignal(a.synced.exclude)}
		a.runFolder(folderRun{resume: true})
	})
}

// beginShutdown cancels the active pass and waits, off the main thread, for
// the executor to checkpoint before the window is destroyed or the app quits.
// It returns true when the caller must prevent the close/quit and let the
// action run after the wait.
func (a *app) beginShutdown(action func()) bool {
	a.mu.Lock()
	if a.shutdownFinished {
		a.mu.Unlock()
		return false
	}
	historyActive := a.hist.busy || a.hist.restoreBusy || a.hist.diffBusy
	autoActive := false
	for _, state := range a.autoStates() {
		autoActive = autoActive || !syncStopped(state.done)
	}
	if a.folder.cancel == nil && !historyActive && !autoActive && syncStopped(a.snapshotDone) {
		a.shuttingDown = true
		a.shutdownFinished = true
		a.mu.Unlock()
		return false
	}
	if a.shutdownStarted {
		a.mu.Unlock()
		return true
	}
	a.shutdownStarted = true
	a.shuttingDown = true
	if a.folder.cancel != nil {
		a.folder.cancel()
	}
	autoDone := a.cancelAllSyncLocked()
	done := a.folderDone
	histDone := a.hist.done
	snapDone := a.snapshotDone
	a.mu.Unlock()
	go func() {
		waitAllSync(autoDone)
		if snapDone != nil {
			select {
			case <-snapDone:
			case <-time.After(10 * time.Second):
			}
		}
		if done != nil {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
			}
		}
		if histDone != nil {
			select {
			case <-histDone:
			case <-time.After(10 * time.Second):
			}
		}
		a.mu.Lock()
		a.shutdownFinished = true
		a.mu.Unlock()
		if action != nil {
			mygo.RunOnMain(action)
		}
	}()
	return true
}

func (a *app) finishShutdownWait() {
	for {
		a.mu.Lock()
		finished := a.shutdownFinished
		a.mu.Unlock()
		if finished {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
