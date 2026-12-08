package sync

import (
	"context"
	"os"
	"path"
	"slices"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// NewFilePreview holds the displayed plan and the root identities it was
// observed against. ApplyNewFilePreview rechecks both roots and the plan.
type NewFilePreview struct {
	Plan
	Capabilities     storage.Capabilities
	BlockedTransfers int
	local            RootConfig
	info             os.FileInfo
	remote           storage.ObjectID
}

// PreviewNewFiles observes a pair without reading file contents, writing a
// journal, or scheduling any transfers. Reading an existing journal avoids
// treating already transferred files as new conflicts.
func PreviewNewFiles(ctx context.Context, local RootConfig, provider storage.Provider, store Store) (NewFilePreview, error) {
	state, err := store.Load()
	if err != nil {
		return NewFilePreview{}, err
	}
	if state.RootID != "" && state.RootID != local.ID {
		return NewFilePreview{}, ErrStateMismatch
	}
	for _, item := range state.Items {
		if item.State != ItemBlocked {
			return NewFilePreview{}, ErrPendingTransfers
		}
	}
	root, err := os.OpenRoot(local.Path)
	if err != nil {
		return NewFilePreview{}, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return NewFilePreview{}, err
	}
	input, err := observeNewFiles(ctx, root, local, provider, state.Baseline)
	if err != nil {
		return NewFilePreview{}, err
	}
	local.Fingerprint = rootFingerprint(info)
	return NewFilePreview{Plan: newFilePlan(input, local.Direction, state.Items), Capabilities: input.Capabilities,
		BlockedTransfers: len(state.Items), local: local, info: info, remote: input.Remote.RootID}, nil
}

func observeNewFiles(ctx context.Context, root *os.Root, local RootConfig, provider storage.Provider, baseline Baseline) (Input, error) {
	if err := (Config{Version: ConfigVersion, Roots: []RootConfig{local}}).Validate(); err != nil {
		return Input{}, err
	}
	matcher, err := CompileRules(local.Rules)
	if err != nil {
		return Input{}, err
	}
	selected, err := root.Stat(".")
	if err != nil {
		return Input{}, err
	}
	if fingerprint := rootFingerprint(selected); local.Fingerprint != "" && fingerprint != "" && fingerprint != local.Fingerprint {
		return Input{}, ErrRootReplaced
	}
	observed, err := scanTree(ctx, root, matcher, "", ".")
	if err != nil {
		return Input{}, err
	}
	if observed.partial {
		return Input{Local: LocalState{State: StatePartial, Problems: observed.problems}}, nil
	}
	remoteRoot, err := provider.Root(ctx)
	if err != nil {
		return Input{}, err
	}
	remote, err := listRemote(ctx, provider, remoteRoot.ID, matcher)
	if err != nil {
		return Input{}, err
	}
	current, err := os.Stat(local.Path)
	if err != nil {
		return Input{}, err
	}
	if !os.SameFile(selected, current) {
		return Input{}, ErrRootReplaced
	}
	input := Input{Local: LocalState{State: StateComplete, Problems: observed.problems}, Remote: remote, Baseline: baseline, Capabilities: remoteRoot.Capabilities}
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
	return input, nil
}

func newFilePlan(input Input, direction Direction, pending []Item) Plan {
	plan := BuildPlan(input)
	if plan.Blocked {
		return plan
	}
	reserved := pendingPaths(input, pending)
	plan.Conflicts = slices.DeleteFunc(plan.Conflicts, func(c Conflict) bool { return reserved(c.Path) })
	plan.Skipped = slices.DeleteFunc(plan.Skipped, func(s Skip) bool { return reserved(s.Path) })
	for _, item := range pending {
		plan.skip(item.Action.Path, SkipSavedTransfer, "a saved transfer is blocked")
	}
	creates := plan.Actions[:0]
	for _, action := range plan.Actions {
		switch {
		case reserved(action.Path):
		case !direction.Allows(action.Kind):
			// Leave the baseline intact so switching direction can pick this up.
		case !action.Create || (action.Kind != ActionUpload && action.Kind != ActionDownload):
			plan.skip(action.Path, SkipUnsupported, "this sync pass only creates new files")
		case action.Kind == ActionUpload && action.Parent == "":
			plan.skip(action.Path, SkipUnsupported, "create the parent folder in storage before uploading")
		default:
			creates = append(creates, action)
		}
	}
	plan.Actions = creates
	sortPlan(&plan)
	return plan
}

// Keep blocked effects and their sources reserved without holding up siblings.
// A remote move can change the path to an existing object or upload parent.
func pendingPaths(input Input, items []Item) func(string) bool {
	if len(items) == 0 {
		return func(string) bool { return false }
	}
	remotePaths := make(map[storage.ObjectID]string, len(input.Remote.Entries))
	for _, entry := range input.Remote.Entries {
		remotePaths[entry.ID] = entry.Path
	}
	reserved, ancestors := map[string]bool{}, map[string]bool{}
	add := func(rel string) {
		if rel == "" {
			return
		}
		key := portablePathKey(rel)
		reserved[key] = true
		for parent := path.Dir(key); parent != "." && parent != "/"; parent = path.Dir(parent) {
			ancestors[parent] = true
		}
	}
	for _, item := range items {
		action := item.Action
		add(action.Path)
		if action.Local != nil {
			add(action.Local.Path)
		}
		if action.Remote != nil {
			add(action.Remote.Path)
			add(remotePaths[action.Remote.ID])
		}
		if parent := remotePaths[action.Parent]; action.Kind == ActionUpload && parent != "" {
			add(path.Join(parent, action.Name))
		}
	}
	return func(rel string) bool {
		key := portablePathKey(rel)
		if ancestors[key] {
			return true
		}
		for ; key != "." && key != "" && key != "/"; key = path.Dir(key) {
			if reserved[key] {
				return true
			}
		}
		return false
	}
}
