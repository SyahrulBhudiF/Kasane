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
	Count        int
	Blocked      int
	Retryable    int
	Paused       bool
	Err          string
	QuotaRetryAt time.Time
}

func (a *app) loadPending() {
	a.pending = pendingInfo{}
	if a.synced.path == "" || a.synced.pairID == "" {
		return
	}
	acct := a.accountByID(a.synced.accountID)
	if acct == nil {
		if a.synced.accountID != "" {
			// The folder is bound to an account that is no longer configured.
			return
		}
		acct = a.primaryAccount()
	}
	provider, acctID, remoteID := a.cfg.Provider, a.synced.accountID, a.synced.remoteID
	if acct != nil {
		provider = acct.cfg.Provider
		if acctID == "" {
			acctID = acct.cfg.ID
		}
		if remoteID == "" {
			remoteID = acct.cfg.RootID
		}
	} else if remoteID == "" {
		remoteID = a.cfg.RootID
	}
	pairID := syncPairIDForAccount(provider, acctID, remoteID, a.synced.path)
	if pairID != a.synced.pairID {
		// The saved local folder belongs to another provider root or account.
		// Do not resume a queue against a different root or account.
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
	a.pending.QuotaRetryAt = state.QuotaRetryAt
	if a.pending.Count == 0 {
		a.pending = pendingInfo{}
	}
}

func (a *app) pendingCard(t palette) {
	if a.pending.Err != "" {
		statusCard(t, toneDanger, "!", "Couldn’t read pending transfers", a.pending.Err, nil)
		return
	}
	if a.pending.Count == a.pending.Blocked || a.auto.phase == autoSyncSyncing || a.showDriveQuota() {
		return
	}
	ready := a.pending.Count - a.pending.Blocked
	detail := fmt.Sprintf("%d saved %s can continue in the background.", ready, plural(ready, "transfer", "transfers"))
	if a.pending.Blocked > 0 {
		detail += fmt.Sprintf(" %d other %s will stay as they are.", a.pending.Blocked, plural(a.pending.Blocked, "file", "files"))
	}
	statusCard(t, toneWarning, "!", "Pending transfers", detail, func() {
		ui.PrimaryButton("Resume transfers").Disabled(a.paused || a.synced.disabled || a.folder.busy() || a.folder.open ||
			!a.matchesDriveFolder()).OnClick(func() {
			a.resumePending()
		})
	})
}

func (a *app) resumePending() {
	if !a.matchesDriveFolder() || a.pending.Count == a.pending.Blocked || a.paused || a.synced.disabled || a.folder.busy() || a.folder.open {
		return
	}
	a.startAutoSyncLocked()
	if a.auto.running {
		select {
		case a.auto.wake <- struct{}{}:
		default:
		}
	}
	a.postSyncUI()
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
