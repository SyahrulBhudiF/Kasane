package main

import (
	"context"
	"errors"
	"fmt"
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
	autoSyncAttention
)

type autoSyncState struct {
	running     bool
	phase       autoSyncPhase
	detail      string
	lastChecked time.Time
	cancel      context.CancelFunc
	done        chan struct{}
}

// startAutoSyncLocked starts the foreground automatic loop. It is called with
// a.mu held from the UI and startup paths. The loop owns its provider, watcher,
// and journal; closing the app cancels it and waits for the current checkpoint.
func (a *app) startAutoSyncLocked() {
	if a.manualPreview || a.status != statusConnected || a.synced.path == "" || a.auto.running {
		return
	}
	if a.synced.pairID != "" && a.synced.pairID != syncPairID(a.cfg.Provider, a.cfg.RootID, a.synced.path) {
		// A saved local folder belongs to another provider root. Never sync it
		// against the newly connected root.
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.auto = autoSyncState{
		running: true, phase: autoSyncStarting, detail: "Checking your folder…", cancel: cancel, done: done,
	}
	path := a.synced.path
	include, exclude := a.synced.include, a.synced.exclude
	pairID := a.synced.pairID
	cfg, oauth, store := a.cfg, a.connectionOAuth(), a.store
	profile := filepath.Dir(a.configPath)
	go a.runAutoSync(ctx, done, path, include, exclude, pairID, cfg, oauth, store, profile)
}

func (a *app) runAutoSync(ctx context.Context, done chan struct{}, path, include, exclude, pairID string, cfg connectionConfig, oauth drive.OAuthConfig, store drive.TokenStore, profile string) {
	defer close(done)
	defer a.publish(func() {
		if a.auto.done != done {
			return
		}
		a.auto.running = false
		a.auto.cancel = nil
		if a.auto.phase != autoSyncAttention {
			a.auto.phase = autoSyncIdle
		}
	})

	local := ksync.RootConfig{
		ID: ksync.RootID(pairID), Path: path,
		Rules: ksync.Rules{Include: ruleLines(include), Exclude: ruleLines(exclude)},
	}
	provider, err := a.connector.OpenProvider(ctx, oauth, store, cfg)
	if err != nil {
		a.autoFailure(ctx, err)
		return
	}
	watcher, err := ksync.NewWatcher(ksync.Options{
		RootID: local.ID, Path: path, Rules: local.Rules,
		StateDir: filepath.Join(profile, "sync"),
	})
	if err != nil {
		a.autoFailure(ctx, err)
		return
	}
	if err := watcher.Start(ctx); err != nil {
		_ = watcher.Close()
		a.autoFailure(ctx, err)
		return
	}
	defer watcher.Close()
	journal := ksync.NewFileStore(filepath.Join(profile, "sync", pairID+".json"))
	a.setAutoSync(autoSyncWatching, "Watching for new files…")

	ticker := time.NewTicker(10 * time.Second)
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
			if a.autoPass(ctx, provider, local, journal, path, include, exclude) {
				return
			}
		case err := <-watcher.Errors():
			if ctx.Err() != nil {
				return
			}
			_ = err
			a.setAutoSync(autoSyncOffline, "Can’t watch the folder right now. Kasane will retry.")
		case <-ticker.C:
			if a.autoPass(ctx, provider, local, journal, path, include, exclude) {
				return
			}
		}
	}
}

// autoPass performs one create-only reconciliation. Pending work from a
// previous pass is resumed and revalidated; an unknown outcome remains blocked.
func (a *app) autoPass(ctx context.Context, provider storage.Provider, local ksync.RootConfig, journal ksync.Store, path, include, exclude string) bool {
	a.setAutoSync(autoSyncSyncing, "Syncing new files…")
	a.mu.Lock()
	before := a.pending.Count
	a.mu.Unlock()
	result, err := ksync.SyncNewFiles(ctx, local, provider, journal)
	if errors.Is(err, ksync.ErrPendingTransfers) {
		result, err = ksync.ResumeTransfers(ctx, local, provider, journal, nil, nil)
	}
	if ctx.Err() != nil {
		return true
	}
	if err != nil {
		a.autoFailure(ctx, err)
		return errors.Is(err, storage.ErrAuthRequired) || errors.Is(err, ksync.ErrRootReplaced) ||
			errors.Is(err, ksync.ErrRootUnavailable)
	}
	uploads, downloads := 0, 0
	for _, action := range result.Plan.Actions {
		if action.Kind == ksync.ActionUpload {
			uploads++
		} else {
			downloads++
		}
	}
	transferred := max(0, uploads+downloads-len(result.Transfers.Items))
	a.publish(func() {
		a.loadPending()
	})
	a.mu.Lock()
	after := a.pending.Count
	blocked := a.pending.Blocked
	a.mu.Unlock()
	resumed := 0
	if transferred == 0 && before > after {
		resumed = before - after
	}
	a.publish(func() {
		if transferred > 0 {
			a.recordActivity(fmt.Sprintf("Synced %d new %s.", transferred, plural(transferred, "file", "files")))
		} else if resumed > 0 {
			a.recordActivity(fmt.Sprintf("Finished %d saved %s.", resumed, plural(resumed, "transfer", "transfers")))
		}
	})
	if transferred > 0 || resumed > 0 {
		a.publish(func() { a.snapshotAuto(path, include, exclude) })
	}
	switch {
	case result.Plan.Blocked:
		a.setAutoSync(autoSyncAttention, "Kasane couldn’t finish checking both folders. Choose Review changes for details.")
	case len(result.Plan.Conflicts) > 0:
		a.setAutoSync(autoSyncAttention, "Some files changed in both places. Choose Review changes to decide what to keep.")
	case result.Transfers.Blocked > 0 || blocked > 0:
		a.setAutoSync(autoSyncAttention, "Some files need your review before Kasane can continue.")
	case hasUnsupportedSkip(result.Plan):
		a.setAutoSync(autoSyncAttention, "Some changes can’t be uploaded automatically. Save them with a new name, or choose Review changes.")
	default:
		a.setAutoSync(autoSyncUpToDate, "Everything in this folder is up to date.")
	}
	return false
}

func (a *app) autoFailure(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	switch {
	case errors.Is(err, storage.ErrAuthRequired):
		a.publish(func() {
			a.status = statusReconnect
			a.err = "Google Drive needs you to sign in again."
		})
		a.setAutoSync(autoSyncAttention, "Sign in to Google Drive again to keep syncing.")
	case errors.Is(err, storage.ErrRetryable), errors.Is(err, context.DeadlineExceeded):
		a.setAutoSync(autoSyncOffline, "No internet right now. Kasane will retry automatically.")
	case errors.Is(err, ksync.ErrRootReplaced), errors.Is(err, ksync.ErrRootUnavailable):
		a.setAutoSync(autoSyncAttention, "The folder moved or is unavailable. Choose the folder again.")
	default:
		a.setAutoSync(autoSyncAttention, "Some files couldn’t sync. Choose Review changes to see what needs attention.")
	}
}

func (a *app) setAutoSync(phase autoSyncPhase, detail string) {
	a.publish(func() {
		if !a.auto.running {
			return
		}
		a.auto.phase, a.auto.detail = phase, detail
		if phase == autoSyncUpToDate {
			a.auto.lastChecked = time.Now()
		}
	})
}

// cancelAutoSyncLocked stops the loop and returns a channel that closes when
// its current checkpoint is finished. The caller must hold a.mu.
func (a *app) cancelAutoSyncLocked() <-chan struct{} {
	done := a.auto.done
	cancel := a.auto.cancel
	a.auto.cancel = nil
	a.auto.running = false
	a.auto.phase = autoSyncIdle
	a.auto.detail = ""
	if cancel != nil {
		cancel()
	}
	return done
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
