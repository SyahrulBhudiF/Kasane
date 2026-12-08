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
)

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
	if !a.matchesDriveFolder() || a.folder.busy() || a.folder.open {
		return
	}
	a.startPairSync(&a.auto, a.primaryRoot(), a.cfg)
}

func (a *app) startPairSync(state *autoSyncState, local ksync.RootConfig, cfg connectionConfig) {
	if a.manualPreview || a.paused || local.Disabled || a.shuttingDown || a.status != statusConnected || !syncStopped(state.done) {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	wake := make(chan struct{}, 1)
	*state = autoSyncState{
		running: true, phase: autoSyncStarting, detail: "Checking your folder…", cancel: cancel, done: done, wake: wake,
	}
	go a.runAutoSync(ctx, state, done, wake, local, cfg, a.connectionOAuth(), a.store, filepath.Dir(a.configPath))
}

func (a *app) runAutoSync(ctx context.Context, state *autoSyncState, done chan struct{}, wake <-chan struct{}, local ksync.RootConfig, cfg connectionConfig, oauth drive.OAuthConfig, store drive.TokenStore, profile string) {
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
			state.progress = p
			state.detail = progressDetail(p)
		})
	}
	provider, err := a.connector.OpenProvider(ctx, oauth, store, cfg)
	if err != nil {
		a.autoFailure(ctx, err, set)
		return
	}
	watcher, err := ksync.NewWatcher(ksync.Options{
		RootID: local.ID, Path: local.Path, Rules: local.Rules, Fingerprint: local.Fingerprint,
		StateDir: filepath.Join(profile, "sync"),
	})
	if err != nil {
		a.autoFailure(ctx, err, set)
		return
	}
	if err := watcher.Start(ctx); err != nil {
		_ = watcher.Close()
		a.autoFailure(ctx, err, set)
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
		if a.autoPass(ctx, provider, local, journal, profile, set, progress) {
			return
		}
	}
}

// autoPass performs one create-only reconciliation. Pending work from a
// previous pass is resumed and revalidated; an unknown outcome remains blocked.
func (a *app) autoPass(ctx context.Context, provider storage.Provider, local ksync.RootConfig, journal ksync.Store, profile string, set func(autoSyncPhase, string), progress func(ksync.Progress)) bool {
	progress(ksync.Progress{Phase: ksync.ProgressChecking})
	set(autoSyncSyncing, "Checking your folder…")
	var before int
	result, err := ksync.SyncNewFilesWithProgress(ctx, local, provider, journal, progress)
	if errors.Is(err, ksync.ErrPendingTransfers) {
		before = len(result.Transfers.Items)
		result, err = ksync.ResumeTransfers(ctx, local, provider, journal, func(status ksync.ExecutorStatus) {
			progress(ksync.ProgressFromStatus(status))
		}, nil)
	}
	if ctx.Err() != nil {
		return true
	}
	if err != nil {
		a.autoFailure(ctx, err, set)
		return errors.Is(err, storage.ErrAuthRequired) || errors.Is(err, ksync.ErrRootReplaced) ||
			errors.Is(err, ksync.ErrRootUnavailable)
	}
	left := len(result.Transfers.Items)
	transferred := max(0, len(result.Plan.Actions)-(left-result.PreviouslyBlocked))
	resumed := max(0, before-left) + result.Revalidated
	a.publish(func() {
		if ctx.Err() != nil {
			return
		}
		if a.synced.pairID == string(local.ID) {
			a.loadPending()
		}
		if transferred > 0 {
			a.recordActivity(fmt.Sprintf("Synced %d new %s.", transferred, plural(transferred, "file", "files")))
		} else if resumed > 0 {
			a.recordActivity(fmt.Sprintf("Finished %d saved %s.", resumed, plural(resumed, "transfer", "transfers")))
		}
		if transferred > 0 || resumed > 0 {
			a.snapshotRoot(local, profile)
		}
	})
	switch {
	case result.Plan.Blocked:
		set(autoSyncAttention, "Make sure you can open the folder on this computer and in Google Drive, then try again.")
	case len(result.Plan.Conflicts) > 0:
		set(autoSyncDifferentCopies, "Some files changed on both sides. You can compare the copies when you’re ready. Other files can still sync.")
	case result.Transfers.Blocked > 0:
		set(autoSyncUnchangedFiles, "Those files are unchanged. Your other files can still sync.")
	case hasUnsupportedSkip(result.Plan):
		set(autoSyncUnchangedFiles, "Kasane couldn’t copy every file. Your other files can still sync.")
	default:
		set(autoSyncUpToDate, "Everything in this folder is up to date.")
	}
	return false
}

func (a *app) autoFailure(ctx context.Context, err error, set func(autoSyncPhase, string)) {
	if ctx.Err() != nil {
		return
	}
	a.logError("sync", err)
	switch {
	case errors.Is(err, storage.ErrAuthRequired):
		a.publish(func() {
			a.status = statusReconnect
			a.err = "Google Drive needs you to sign in again."
		})
		set(autoSyncAttention, "Sign in to Google Drive again to keep syncing.")
	case errors.Is(err, storage.ErrRetryable), errors.Is(err, context.DeadlineExceeded):
		set(autoSyncOffline, "No internet right now. Your changes are saved and Kasane will retry automatically.")
	case errors.Is(err, ksync.ErrRootReplaced), errors.Is(err, ksync.ErrRootUnavailable):
		set(autoSyncAttention, "The folder moved or is unavailable. Choose the folder again.")
	default:
		set(autoSyncAttention, "Kasane couldn’t finish this check. Try again, or open the folder to see your files.")
	}
}

func progressDetail(p ksync.Progress) string {
	switch p.Phase {
	case ksync.ProgressChecking:
		if p.Total > 0 {
			return fmt.Sprintf("Checking %d %s…", p.Total, plural(p.Total, "file", "files"))
		}
		return "Checking your folder…"
	case ksync.ProgressComparing:
		if p.Current != "" {
			return fmt.Sprintf("Confirming %d of %d files · %s", p.Done, p.Total, path.Base(p.Current))
		}
		return fmt.Sprintf("Confirming %d of %d files…", p.Done, p.Total)
	case ksync.ProgressTransferring:
		total := p.Total
		if total == 0 {
			total = p.Done
		}
		detail := fmt.Sprintf("%d of %d files", p.Done, total)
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
