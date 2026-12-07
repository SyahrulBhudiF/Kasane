package sync

import (
	"context"
	"os"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// SyncResult reports the decisions and final queue state of a create-only pass.
// A blocked plan or item is reported as data, not a successful transfer.
type SyncResult struct {
	Plan      Plan
	Transfers ExecutorStatus
}

// SyncNewFiles makes one full observation of a selected local/remote pair and
// runs only new-file transfers. The caller must serialize passes and dedicate
// a store outside the synced tree to this specific root pairing. Pending work
// from a previous pass is left intact until it can be revalidated for replay.
func SyncNewFiles(ctx context.Context, local RootConfig, provider storage.Provider, store Store) (result SyncResult, _ error) {
	if err := (Config{Version: ConfigVersion, Roots: []RootConfig{local}}).Validate(); err != nil {
		return result, err
	}
	matcher, err := CompileRules(local.Rules)
	if err != nil {
		return result, err
	}
	e, err := NewExecutor(ExecutorOptions{RootID: local.ID, RootPath: local.Path, Provider: provider, Store: store})
	if err != nil {
		return result, err
	}
	defer func() {
		_ = e.Close(context.Background())
		result.Transfers = e.Status()
	}()
	if len(e.state.Items) != 0 {
		return result, ErrPendingTransfers
	}
	if e.state.Paused {
		return result, nil
	}
	selected, err := e.root.Stat(".")
	if err != nil {
		return result, err
	}
	if fingerprint := rootFingerprint(selected); local.Fingerprint != "" && fingerprint != "" && fingerprint != local.Fingerprint {
		return result, ErrRootReplaced
	}
	observed, err := scanTree(ctx, e.root, matcher, "", ".")
	if err != nil {
		return result, err
	}
	if observed.partial {
		result.Plan = blockedPlan("local inventory is partial")
		return result, nil
	}
	if err := e.Start(ctx); err != nil {
		return result, err
	}
	remote, err := listRemote(ctx, provider, e.remote.ID, matcher)
	if err != nil {
		return result, err
	}
	current, err := os.Stat(local.Path)
	if err != nil {
		return result, err
	}
	if !os.SameFile(selected, current) {
		return result, ErrRootReplaced
	}
	input := Input{
		Local:    LocalState{State: StateComplete, Problems: observed.problems},
		Remote:   remote,
		Baseline: e.Baseline(),
	}
	for rel, entry := range observed.entries {
		input.Local.Entries = append(input.Local.Entries, LocalEntry{
			Path: rel, Kind: entry.Kind, Size: entry.Size, FileID: entry.FileID, ModTime: entry.ModTime,
		})
	}
	for _, entry := range remote.Entries {
		if !matcher.Includes(entry.Path, entry.Kind) {
			input.Local.Removals = append(input.Local.Removals, LocalRemoval{Path: entry.Path, Reason: RemovedExcluded})
		}
	}
	plan := BuildPlan(input)
	creates := plan.Actions[:0]
	for _, action := range plan.Actions {
		if action.Create && (action.Kind == ActionUpload || action.Kind == ActionDownload) {
			creates = append(creates, action)
		} else {
			plan.skip(action.Path, SkipUnsupported, "this sync pass only creates new files")
		}
	}
	plan.Actions = creates
	sortPlan(&plan)
	result.Plan = plan
	if err := e.Submit(plan, input); err != nil {
		return result, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		// Progress events may come in for each chunk; copy the full status
		// only at the end, not once per event.
		e.mu.Lock()
		fatal, active := e.fatal, false
		for _, item := range e.state.Items {
			if item.State != ItemBlocked {
				active = true
				break
			}
		}
		e.mu.Unlock()
		if fatal != nil || !active {
			return result, fatal
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-e.Updates():
		}
	}
}
