package sync

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// SyncResult reports the decisions and final queue state of a create-only pass.
// A blocked plan or item is reported as data, not a successful transfer.
type SyncResult struct {
	Plan              Plan
	Transfers         ExecutorStatus
	PreviouslyBlocked int
	Revalidated       int
}

// TransferControl pauses or resumes scheduling. Running transfers finish to a
// checkpoint; queued work stays in the durable journal.
type TransferControl struct {
	Pause  func() error
	Resume func() error
}

// AutoSyncWorkers scales concurrent transfers with the machine.
// Three quarters of the logical CPUs leaves headroom for the UI and other
// applications, capped at eight to stay within common sync-client limits.
func AutoSyncWorkers() int {
	workers := runtime.NumCPU() * 3 / 4
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}
	return workers
}

// SyncNewFiles makes one full observation of a selected local/remote pair and
// runs only new-file transfers. The caller must serialize passes and dedicate
// a store outside the synced tree to this specific root pairing. Pending work
// from a previous pass is left intact until it can be revalidated for replay.
func SyncNewFiles(ctx context.Context, local RootConfig, provider storage.Provider, store Store) (SyncResult, error) {
	return SyncNewFilesWithProgress(ctx, local, provider, store, nil)
}

// SyncNewFilesWithProgress is SyncNewFiles with progress events for the scan,
// content comparison, and transfer phases. The callback runs on the pass
// goroutine and may be called frequently.
func SyncNewFilesWithProgress(ctx context.Context, local RootConfig, provider storage.Provider, store Store, report func(Progress)) (SyncResult, error) {
	return applyPass(ctx, local, provider, store, applyOptions{
		decide: func(input Input, pending []Item) (Plan, error) {
			return newFilePlan(input, local.Direction, pending), nil
		},
		revalidate: true,
		report:     report,
		progress: func(status ExecutorStatus) {
			if report != nil {
				report(ProgressFromStatus(status))
			}
		},
	})
}

// ApplyNewFilePreview runs only the create-only plan the user reviewed. A
// changed observation aborts before starting the executor or saving its queue.
// If provided, progress receives periodic snapshots on the caller's goroutine
// and control receives pause/resume handles once the queue is durable.
func ApplyNewFilePreview(ctx context.Context, preview NewFilePreview, provider storage.Provider, store Store, progress func(ExecutorStatus), control func(TransferControl)) (SyncResult, error) {
	if preview.Plan.Blocked || preview.info == nil {
		return SyncResult{}, ErrObservationIncomplete
	}
	return applyPass(ctx, preview.local, provider, store, applyOptions{
		expected: preview.info,
		decide: func(input Input, pending []Item) (Plan, error) {
			plan := newFilePlan(input, preview.local.Direction, pending)
			if input.Remote.RootID != preview.remote || len(pending) != preview.BlockedTransfers || !reflect.DeepEqual(plan, preview.Plan) {
				return Plan{}, ErrStalePreview
			}
			return plan, nil
		},
		progress: progress,
		control:  control,
	})
}

// ApplyNewFileResolution re-observes the pair, finds the same conflict, and
// applies only the chosen resolution. Any changed fact returns ErrStaleConflict
// before the queue is written.
func ApplyNewFileResolution(ctx context.Context, preview NewFilePreview, conflictID string, choice Choice, provider storage.Provider, store Store, progress func(ExecutorStatus), control func(TransferControl)) (SyncResult, error) {
	if preview.info == nil {
		return SyncResult{}, ErrObservationIncomplete
	}
	return applyPass(ctx, preview.local, provider, store, applyOptions{
		expected: preview.info,
		decide: func(input Input, pending []Item) (Plan, error) {
			if input.Remote.RootID != preview.remote {
				return Plan{}, ErrStaleConflict
			}
			for _, conflict := range BuildPlan(input).Conflicts {
				if conflict.ID == conflictID {
					plan, err := Resolve(input, conflict, Resolution{Choice: choice})
					reserved := pendingPaths(input, pending)
					if reserved(conflict.Path) {
						return Plan{}, ErrStaleConflict
					}
					for _, action := range plan.Actions {
						if reserved(action.Path) || action.Local != nil && reserved(action.Local.Path) || action.Remote != nil && reserved(action.Remote.Path) {
							return Plan{}, ErrStaleConflict
						}
						if !preview.local.Direction.Allows(action.Kind) {
							return Plan{}, storage.ErrUnsupported
						}
					}
					return plan, err
				}
			}
			return Plan{}, ErrStaleConflict
		},
		progress: progress,
		control:  control,
	})
}

// ResumeTransfers starts a durable queue left by an interrupted pass. The
// executor revalidates every action at its effect boundary; a recovered
// unknown outcome remains blocked rather than being replayed blindly.
func ResumeTransfers(ctx context.Context, local RootConfig, provider storage.Provider, store Store, progress func(ExecutorStatus), control func(TransferControl)) (result SyncResult, _ error) {
	e, err := NewExecutor(ExecutorOptions{RootID: local.ID, RootPath: local.Path, Provider: provider, Store: store, Workers: AutoSyncWorkers()})
	if err != nil {
		return result, err
	}
	defer func() {
		_ = e.Close(context.Background())
		result.Transfers = e.Status()
	}()
	if e.state.QuotaRetryAt.After(e.clock()) {
		return result, storage.ErrInsufficientStorage
	}
	revalidated, err := e.RevalidateBlocked(ctx)
	if err != nil {
		return result, err
	}
	result.Revalidated = revalidated
	if len(e.state.Items) == 0 {
		return result, nil
	}
	for _, item := range e.state.Items {
		if item.State != ItemBlocked && !local.Direction.Allows(item.Action.Kind) {
			return result, fmt.Errorf("%w: saved transfers use another sync direction", ErrPendingTransfers)
		}
	}
	if e.state.Paused {
		if err := e.Resume(); err != nil {
			return result, err
		}
	}
	e.savedCreates = make(map[storage.ObjectID]*func() (map[string][]storage.Object, error))
	if err := e.Start(ctx); err != nil {
		return result, err
	}
	err = waitQueue(ctx, e, progress, control, &result)
	return result, err
}

type applyOptions struct {
	expected   os.FileInfo
	decide     func(Input, []Item) (Plan, error)
	revalidate bool
	report     func(Progress)
	workers    int
	progress   func(ExecutorStatus)
	control    func(TransferControl)
}

func applyPass(ctx context.Context, local RootConfig, provider storage.Provider, store Store, opts applyOptions) (result SyncResult, _ error) {
	workers := opts.workers
	if workers <= 0 {
		workers = AutoSyncWorkers()
	}
	e, err := NewExecutor(ExecutorOptions{RootID: local.ID, RootPath: local.Path, Provider: provider, Store: store, Workers: workers})
	if err != nil {
		return result, err
	}
	defer func() {
		// A one-shot pass owns no durable worker. If it ended paused with
		// nothing left, the flag must not make the next preview look blocked.
		e.mu.Lock()
		paused, empty := e.state.Paused, len(e.state.Items) == 0
		e.mu.Unlock()
		if paused && empty {
			_ = e.Resume()
		}
		_ = e.Close(context.Background())
		result.Transfers = e.Status()
	}()
	if e.state.QuotaRetryAt.After(e.clock()) {
		return result, storage.ErrInsufficientStorage
	}
	if opts.revalidate {
		revalidated, err := e.RevalidateBlocked(ctx)
		if err != nil {
			return result, err
		}
		result.Revalidated = revalidated
	}
	for _, item := range e.state.Items {
		if item.State != ItemBlocked {
			return result, ErrPendingTransfers
		}
	}
	result.PreviouslyBlocked = len(e.state.Items)
	if e.state.Paused {
		if err := e.Resume(); err != nil {
			return result, err
		}
	}
	if opts.expected != nil {
		info, err := e.root.Stat(".")
		if err != nil || !os.SameFile(info, opts.expected) {
			return result, ErrRootReplaced
		}
	}
	input, err := observeNewFiles(ctx, e.root, local, provider, e.Baseline(), opts.report)
	if err != nil {
		return result, err
	}
	plan, err := opts.decide(input, e.state.Items)
	if err != nil {
		return result, err
	}
	result.Plan = plan
	if plan.Blocked {
		return result, nil
	}
	if err := e.Start(ctx); err != nil {
		return result, err
	}
	if e.remote.ID != input.Remote.RootID {
		return result, storage.ErrNotVisible
	}
	if err := e.Submit(plan, input); err != nil {
		return result, err
	}
	err = waitQueue(ctx, e, opts.progress, opts.control, &result)
	return result, err
}

func waitQueue(ctx context.Context, e *Executor, progress func(ExecutorStatus), control func(TransferControl), result *SyncResult) error {
	if control != nil {
		control(TransferControl{Pause: e.Pause, Resume: e.Resume})
	}
	var tick <-chan time.Time
	if progress != nil {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
		progress(e.Status())
		defer func() { progress(e.Status()) }()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Progress events may come in for each chunk. Don't copy the full
		// status for every event.
		e.mu.Lock()
		fatal, active := e.fatal, false
		quotaStopped := e.state.QuotaRetryAt.After(e.clock()) && len(e.running) == 0
		for _, item := range e.state.Items {
			if item.State != ItemBlocked {
				active = true
				break
			}
		}
		e.mu.Unlock()
		if fatal == nil && quotaStopped {
			return storage.ErrInsufficientStorage
		}
		if fatal != nil || !active {
			return fatal
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick:
			progress(e.Status())
		case <-e.Updates():
		}
	}
}
