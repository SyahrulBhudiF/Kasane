package main

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"time"

	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

type autoSyncPhase uint8

const (
	autoSyncIdle autoSyncPhase = iota
	autoSyncStarting
	autoSyncWatching
	autoSyncSyncing
	autoSyncUpToDate
	autoSyncOffline
	autoSyncUnchangedFiles
	autoSyncDifferentCopies
	autoSyncAttention
	autoSyncStorageFull
)

const driveQuotaTitle = "Google Drive storage is full"

func driveQuotaDetail(waiting int) string {
	detail := "Free up space in Drive. Kasane will retry automatically while sync is on."
	if waiting == 1 {
		return "1 transfer is saved. " + detail
	}
	if waiting > 1 {
		return fmt.Sprintf("%d transfers are saved. %s", waiting, detail)
	}
	return detail
}

type autoSyncState struct {
	running     bool
	phase       autoSyncPhase
	detail      string
	progress    ksync.Progress
	lastChecked time.Time
	cancel      context.CancelFunc
	done        chan struct{}
	wake        chan struct{}
}

// autoSyncInterval is the remote poll interval. Tests shorten it.
var autoSyncInterval = 10 * time.Second

// startAutoSyncLocked starts the foreground automatic loop. It is called with
// a.mu held from the UI and startup paths. The loop owns its provider, watcher,
// and journal; closing the app cancels it and waits for the current checkpoint.
func (a *app) startAutoSyncLocked() {
	if a.folder.busy() || a.folder.open {
		return
	}
	acct, ok := a.accountForPrimaryFolder()
	if !ok {
		return
	}
	cfg := acct.cfg.asConnectionConfig(a.synced.remoteID)
	a.startPairSync(&a.auto, a.primaryRoot(), cfg, a.oauthForAccount(acct), a.tokenStoreFor(acct.cfg), acct.cfg.ID)
}

func (a *app) startPairSync(state *autoSyncState, local ksync.RootConfig, cfg connectionConfig, oauth drive.OAuthConfig, store drive.TokenStore, accountID string) {
	if a.manualPreview || a.paused || local.Disabled || a.shuttingDown || !syncStopped(state.done) {
		return
	}
	acct := a.accountByID(accountID)
	if acct != nil && a.accountStatus(acct) != statusConnected {
		return
	}
	if acct == nil && a.status != statusConnected {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	wake := make(chan struct{}, 1)
	*state = autoSyncState{
		running: true, phase: autoSyncStarting, detail: "Checking your folder…", cancel: cancel, done: done, wake: wake,
	}
	go a.runAutoSync(ctx, state, done, wake, local, cfg, oauth, store, filepath.Dir(a.configPath), accountID)
}

func (a *app) runAutoSync(ctx context.Context, state *autoSyncState, done chan struct{}, wake <-chan struct{}, local ksync.RootConfig, cfg connectionConfig, oauth drive.OAuthConfig, store drive.TokenStore, profile, accountID string) {
	defer a.publish(func() {
		if state.done != done {
			return
		}
		state.running = false
		state.cancel = nil
		if state.phase != autoSyncAttention {
			state.phase = autoSyncIdle
		}
	})
	defer close(done)

	set := func(phase autoSyncPhase, detail string) {
		a.publish(func() {
			if state.done != done || ctx.Err() != nil {
				return
			}
			if state.phase == autoSyncStorageFull && phase == autoSyncSyncing {
				return // Keep the warning visible until a retry makes progress.
			}
			state.phase, state.detail = phase, detail
			if phase != autoSyncSyncing {
				state.progress = ksync.Progress{}
			}
			if phase == autoSyncUpToDate {
				state.lastChecked = time.Now()
			}
		})
	}
	progress := func(p ksync.Progress) {
		a.publish(func() {
			if state.done != done || ctx.Err() != nil {
				return
			}
			if state.phase == autoSyncStorageFull {
				if p.Phase != ksync.ProgressTransferring || (p.Done == 0 && p.BytesDone == 0) {
					return
				}
				state.phase = autoSyncSyncing
			}
			state.progress = p
			state.detail = progressDetail(p)
		})
	}
	provider, err := a.connector.OpenProvider(ctx, oauth, store, cfg)
	if err != nil {
		a.autoFailure(ctx, accountID, err, set)
		return
	}
	watcher, err := ksync.NewWatcher(ksync.Options{
		RootID: local.ID, Path: local.Path, Rules: local.Rules, Fingerprint: local.Fingerprint,
		StateDir: filepath.Join(profile, "sync"),
	})
	if err != nil {
		a.autoFailure(ctx, accountID, err, set)
		return
	}
	if err := watcher.Start(ctx); err != nil {
		_ = watcher.Close()
		a.autoFailure(ctx, accountID, err, set)
		return
	}
	defer watcher.Close()
	journal := ksync.NewFileStore(filepath.Join(profile, "sync", string(local.ID)+".json"))
	set(autoSyncWatching, "Watching for new files…")

	ticker := time.NewTicker(autoSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case batch, ok := <-watcher.Batches():
			if !ok {
				return
			}
			if len(batch.Upserts) == 0 && len(batch.Removals) == 0 && !batch.Full {
				continue
			}
		case err := <-watcher.Errors():
			if ctx.Err() != nil {
				return
			}
			_ = err
			set(autoSyncOffline, "Can’t watch the folder right now. Kasane will retry.")
			continue
		case <-ticker.C:
		case <-wake:
		}
		if a.autoPassForAccount(ctx, provider, local, journal, profile, accountID, set, progress) {
			return
		}
	}
}

// autoPass performs one create-only reconciliation. Pending work from a
// previous pass is resumed and revalidated; an unknown outcome remains blocked.
func (a *app) autoPass(ctx context.Context, provider storage.Provider, local ksync.RootConfig, journal ksync.Store, profile string, set func(autoSyncPhase, string), progress func(ksync.Progress)) bool {
	return a.autoPassForAccount(ctx, provider, local, journal, profile, local.AccountID, set, progress)
}

func (a *app) autoPassForAccount(ctx context.Context, provider storage.Provider, local ksync.RootConfig, journal ksync.Store, profile, accountID string, set func(autoSyncPhase, string), progress func(ksync.Progress)) bool {
	progress(ksync.Progress{Phase: ksync.ProgressChecking})
	set(autoSyncSyncing, "Checking your folder…")
	result, err := ksync.SyncNewFilesWithProgress(ctx, local, provider, journal, progress)
	resumed := result.Revalidated
	if errors.Is(err, ksync.ErrPendingTransfers) {
		before := len(result.Transfers.Items)
		result, err = ksync.ResumeTransfers(ctx, local, provider, journal, func(status ksync.ExecutorStatus) {
			progress(ksync.ProgressFromStatus(status))
		}, nil)
		if ctx.Err() != nil {
			return true
		}
		// Confirmations made during ResumeTransfers are already in before-left.
		resumed += max(0, before-len(result.Transfers.Items))
		if err == nil && len(result.Transfers.Items) == result.Transfers.Blocked {
			// Saved work drained. Observe both sides in the same pass so new
			// files or conflicts are not masked as "Up to date" until the next poll.
			if resumed > 0 {
				a.recordPassOutcome(ctx, local, profile, 0, resumed, false)
				resumed = 0
			}
			result, err = ksync.SyncNewFilesWithProgress(ctx, local, provider, journal, progress)
			resumed = result.Revalidated
		}
	}
	if ctx.Err() != nil {
		return true
	}
	quota := errors.Is(err, storage.ErrInsufficientStorage)
	if err != nil && !quota {
		if resumed > 0 {
			a.recordPassOutcome(ctx, local, profile, 0, resumed, false)
		}
		if errors.Is(err, ksync.ErrPendingTransfers) {
			return false
		}
		a.autoFailure(ctx, accountID, err, set)
		return errors.Is(err, storage.ErrAuthRequired) || errors.Is(err, ksync.ErrRootReplaced) ||
			errors.Is(err, ksync.ErrRootUnavailable)
	}
	left := len(result.Transfers.Items)
	transferred := max(0, len(result.Plan.Actions)-(left-result.PreviouslyBlocked))
	newFilesOnly := true
	for _, action := range result.Plan.Actions {
		if !action.Create || action.Kind == ksync.ActionCreateRemoteFolder {
			newFilesOnly = false
			break
		}
	}
	a.recordPassOutcome(ctx, local, profile, transferred, resumed, newFilesOnly)
	switch {
	case quota:
		set(autoSyncStorageFull, driveQuotaDetail(left-result.Transfers.Blocked))
	case result.Plan.Blocked:
		set(autoSyncAttention, "Make sure you can open the folder on this computer and in Google Drive, then try again.")
	case len(result.Plan.Conflicts) > 0:
		set(autoSyncDifferentCopies, "Some files changed on both sides. You can compare the copies when you’re ready. Other files can still sync.")
	case result.Transfers.Blocked > 0:
		set(autoSyncUnchangedFiles, "Those files are unchanged. Your other files can still sync.")
	case hasUnsupportedSkip(result.Plan):
		set(autoSyncUnchangedFiles, "Kasane couldn’t copy every file. Your other files can still sync.")
	default:
		set(autoSyncUpToDate, "All files Kasane can access are up to date.")
	}
	return false
}

func (a *app) recordPassOutcome(ctx context.Context, local ksync.RootConfig, profile string, transferred, resumed int, newFilesOnly bool) {
	a.publish(func() {
		if ctx.Err() != nil {
			return
		}
		if a.synced.pairID == string(local.ID) {
			a.loadPending()
		}
		switch {
		case transferred > 0 && newFilesOnly:
			a.recordActivity(fmt.Sprintf("Synced %d new %s.", transferred, plural(transferred, "file", "files")))
		case transferred > 0:
			a.recordActivity(fmt.Sprintf("Finished %d %s.", transferred, plural(transferred, "transfer", "transfers")))
		case resumed > 0:
			a.recordActivity(fmt.Sprintf("Finished %d saved %s.", resumed, plural(resumed, "transfer", "transfers")))
		}
		if transferred > 0 || resumed > 0 {
			a.snapshotRoot(local, profile)
		}
	})
}

func (a *app) autoFailure(ctx context.Context, accountID string, err error, set func(autoSyncPhase, string)) {
	if ctx.Err() != nil {
		return
	}
	a.logError("sync", err)
	switch {
	case errors.Is(err, storage.ErrAuthRequired):
		a.publish(func() {
			a.markAccountReconnect(accountID, "Google Drive needs you to sign in again.")
		})
		set(autoSyncAttention, "Sign in to Google Drive again to keep syncing.")
	case errors.Is(err, storage.ErrRetryable), errors.Is(err, context.DeadlineExceeded):
		set(autoSyncOffline, "Storage is temporarily unavailable. Your files are safe and Kasane will retry automatically.")
	case errors.Is(err, ksync.ErrRootReplaced), errors.Is(err, ksync.ErrRootUnavailable):
		set(autoSyncAttention, "The folder moved or is unavailable. Choose the folder again.")
	default:
		set(autoSyncAttention, "Kasane couldn’t finish this check. Try again, or open the folder to see your files.")
	}
}

func progressDetail(p ksync.Progress) string {
	switch p.Phase {
	case ksync.ProgressChecking, ksync.ProgressComparing:
		return "Checking for changes…"
	case ksync.ProgressTransferring:
		total := p.Total
		if total == 0 {
			total = p.Done
		}
		detail := fmt.Sprintf("%d of %d transfers", p.Done, total)
		if p.Current != "" {
			detail = "Copying " + path.Base(p.Current) + " · " + detail
			if p.BytesTotal > 0 {
				detail += fmt.Sprintf(" · %s of %s", formatBytes(p.BytesDone), formatBytes(p.BytesTotal))
			}
		}
		if p.Retryable > 0 {
			detail += fmt.Sprintf(" · %d waiting to retry", p.Retryable)
		}
		if p.Blocked > 0 {
			detail += fmt.Sprintf(" · %d need attention", p.Blocked)
		}
		return detail
	default:
		return "Checking your folder…"
	}
}

func syncFraction(p ksync.Progress) float64 {
	if p.Total <= 0 {
		return 0
	}
	fraction := float64(p.Done) / float64(p.Total)
	if p.Phase == ksync.ProgressTransferring && p.BytesTotal > 0 {
		fraction += (float64(p.BytesDone) / float64(p.BytesTotal)) / float64(p.Total)
	}
	if fraction < 0 {
		return 0
	}
	if fraction > 1 {
		return 1
	}
	return fraction
}

// cancelAutoSyncLocked stops the loop and returns a channel that closes when
// its current checkpoint is finished. The caller must hold a.mu.
func (a *app) cancelAutoSyncLocked() <-chan struct{} {
	return a.auto.stop()
}

func (state *autoSyncState) stop() <-chan struct{} {
	done, cancel := state.done, state.cancel
	state.cancel = nil
	state.running = false
	state.phase = autoSyncIdle
	state.detail = ""
	if cancel != nil {
		cancel()
	}
	return done
}

func syncStopped(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return done == nil
	}
}

func (a *app) stopAutoSync() {
	a.mu.Lock()
	done := a.cancelAutoSyncLocked()
	snapshot := a.snapshotDone
	a.mu.Unlock()
	waitAutoSync(done)
	if snapshot != nil {
		select {
		case <-snapshot:
		case <-time.After(10 * time.Second):
		}
	}
}

func waitAutoSync(done <-chan struct{}) {
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

func hasUnsupportedSkip(plan ksync.Plan) bool {
	for _, skip := range plan.Skipped {
		if skip.Reason == ksync.SkipUnsupported {
			return true
		}
	}
	return false
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
