package sync

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"os"
	"path"
	"slices"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// metadataHashMaxBytes bounds the read used to confirm that a file whose stat
// metadata changed still has the baseline bytes.
var metadataHashMaxBytes int64 = 64 << 20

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

// PreviewNewFiles observes a pair without writing a journal or scheduling any
// transfers. It reads content only when a stat change needs confirmation that
// the bytes are unchanged. Reading an existing journal avoids treating already
// transferred files as new conflicts.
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
	input, err := observeNewFiles(ctx, root, local, provider, state.Baseline, nil)
	if err != nil {
		return NewFilePreview{}, err
	}
	local.Fingerprint = rootFingerprint(info)
	return NewFilePreview{Plan: newFilePlan(input, local.Direction, state.Items), Capabilities: input.Capabilities,
		BlockedTransfers: len(state.Items), local: local, info: info, remote: input.Remote.RootID}, nil
}

func observeNewFiles(ctx context.Context, root *os.Root, local RootConfig, provider storage.Provider, baseline Baseline, report func(Progress)) (Input, error) {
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
	if report != nil {
		report(Progress{Phase: ProgressChecking, Done: len(observed.entries), Total: len(observed.entries)})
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
	remoteByPath := make(map[string]RemoteEntry, len(remote.Entries))
	remoteDuplicates := make(map[string]bool, 0)
	for _, entry := range remote.Entries {
		if entry.Kind != EntryFile {
			continue
		}
		if _, seen := remoteByPath[entry.Path]; seen {
			remoteDuplicates[entry.Path] = true
			continue
		}
		remoteByPath[entry.Path] = entry
	}
	totalChecks := len(input.Local.Entries) + len(input.Remote.Entries)
	doneChecks := 0
	var nextReport time.Time
	reportCheck := func(rel string) {
		doneChecks++
		if report == nil {
			return
		}
		if now := time.Now(); doneChecks == totalChecks || !now.Before(nextReport) {
			report(Progress{Phase: ProgressComparing, Done: doneChecks, Total: totalChecks, Current: rel})
			nextReport = now.Add(250 * time.Millisecond)
		}
	}
	for i := range input.Local.Entries {
		entry := &input.Local.Entries[i]
		reportCheck(entry.Path)
		base, ok := baseline[entry.Path]
		if !ok || entry.Kind != EntryFile || entry.Size > metadataHashMaxBytes {
			continue
		}
		if sameLocal(localVersion(*entry), base.Local) {
			continue
		}
		want := base.Local.Hash
		if want == "" {
			want = base.Remote.Hash
		}
		if want == "" {
			// Older journals may have lost their content hashes. When the
			// remote object has the same size, compare the actual bytes once
			// instead of treating the file as edited.
			remoteEntry, found := remoteByPath[entry.Path]
			if !found || remoteDuplicates[entry.Path] || remoteEntry.Size != entry.Size {
				continue
			}
			if remoteEntry.MD5 != "" {
				localMD5, localSize, err := md5File(root, entry.Path)
				if err == nil && localSize == entry.Size && localMD5 == remoteEntry.MD5 {
					entry.MetadataOnly = true
				}
				continue
			}
			localHash, localSize, err := hashFile(root, entry.Path)
			if err != nil || localSize != entry.Size {
				continue
			}
			remoteHash, remoteSize, err := hashRemoteObject(ctx, provider, remoteEntry.ID, remoteEntry.Revision)
			if err != nil || remoteSize != localSize || remoteHash != localHash {
				continue
			}
			entry.Hash = localHash
			entry.MetadataOnly = true
			continue
		}
		hash, size, err := hashFile(root, entry.Path)
		if err != nil || size != entry.Size || hash != want {
			continue
		}
		entry.Hash = hash
		entry.MetadataOnly = true
	}
	localIndex := make(map[string]int, len(input.Local.Entries))
	for i := range input.Local.Entries {
		localIndex[input.Local.Entries[i].Path] = i
	}
	for i := range input.Remote.Entries {
		entry := &input.Remote.Entries[i]
		reportCheck(entry.Path)
		base, ok := baseline[entry.Path]
		if entry.Kind != EntryFile || remoteDuplicates[entry.Path] {
			continue
		}
		index, found := localIndex[entry.Path]
		if !found {
			continue
		}
		local := &input.Local.Entries[index]
		if local.Kind != EntryFile || local.Size != entry.Size {
			continue
		}
		if !ok {
			if entry.MD5 == "" && entry.Size > metadataHashMaxBytes {
				continue
			}
			hash, size, err := hashFile(root, local.Path)
			if err != nil || size != local.Size {
				continue
			}
			match, err := matchesRemoteFile(ctx, root, provider, local.Path, hash, size, storage.Object{
				ID: entry.ID, Kind: storage.KindFile, Size: entry.Size, MD5: entry.MD5, Revision: entry.Revision,
			})
			if err != nil {
				return Input{}, err
			}
			if match {
				local.Hash, entry.Hash = hash, hash
			}
			continue
		}
		if sameRemote(remoteVersion(*entry), base.Remote) {
			continue
		}
		if entry.MD5 != "" {
			checksum, size, err := md5File(root, local.Path)
			if err == nil && size == entry.Size && checksum == entry.MD5 {
				if !local.MetadataOnly && !sameLocal(localVersion(*local), base.Local) {
					hash, size, err := hashFile(root, local.Path)
					if err != nil || size != entry.Size {
						continue
					}
					local.Hash, entry.Hash = hash, hash
				}
				entry.MetadataOnly = true
			}
			continue
		}
		if entry.Size > metadataHashMaxBytes {
			continue
		}
		localHash := local.Hash
		if localHash == "" {
			hash, size, err := hashFile(root, local.Path)
			if err != nil || size != entry.Size {
				continue
			}
			localHash = hash
			local.Hash = hash
		}
		remoteHash, remoteSize, err := hashRemoteObject(ctx, provider, entry.ID, entry.Revision)
		if err != nil || remoteSize != entry.Size || remoteHash != localHash {
			continue
		}
		entry.Hash = remoteHash
		entry.MetadataOnly = true
	}
	for _, entry := range remote.Entries {
		if !matcher.Includes(entry.Path, entry.Kind) {
			input.Local.Removals = append(input.Local.Removals, LocalRemoval{Path: entry.Path, Reason: RemovedExcluded})
		}
	}
	return input, nil
}

func md5File(root *os.Root, rel string) (string, int64, error) {
	f, err := root.Open(rel)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := md5.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func newFilePlan(input Input, direction Direction, pending []Item) Plan {
	plan := BuildPlan(input)
	if plan.Blocked {
		return plan
	}
	reserved := pendingPaths(input, pending)
	if input.Capabilities.FolderCreate && direction.Allows(ActionCreateRemoteFolder) {
		locals, remotes := localMap(input), remoteMap(input)
		folders := remoteFolderIDs(remotes)
		planned := make(map[string]string)
		skipped := plan.Skipped[:0]
		for _, skip := range plan.Skipped {
			local, exists := locals[skip.Path]
			parentPath := path.Dir(skip.Path)
			parent := parentForMaps(input.Remote.RootID, folders, skip.Path)
			dependency := planned[parentPath]
			if !exists || reserved(skip.Path) || (parent == "" && dependency == "") {
				skipped = append(skipped, skip)
				continue
			}
			switch {
			case local.Kind == EntryDir && len(remotes[skip.Path]) == 0 && skip.Reason == SkipUnchanged && skip.Detail == "directory is structural":
				version := localVersion(local)
				action := Action{Kind: ActionCreateRemoteFolder, Path: skip.Path, Name: path.Base(skip.Path), Parent: parent,
					Local: &local, ExpectedLocal: &version, DependsOn: dependency, Create: true, Reason: ReasonLocalCreated}
				plan.Actions = append(plan.Actions, action)
				planned[skip.Path] = itemID(action)
			case local.Kind == EntryFile && dependency != "" && skip.Reason == SkipUnsupported && skip.Detail == "remote parent folder is missing":
				plan.upload(skip.Path, local, nil, "", ReasonLocalCreated)
				plan.Actions[len(plan.Actions)-1].DependsOn = dependency
			default:
				skipped = append(skipped, skip)
			}
		}
		plan.Skipped = skipped
	}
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
		case action.Kind == ActionDownload && action.Reason == ReasonRemoteChanged:
			// The local copy still matches the baseline, and the executor
			// rechecks that precondition before replacing it.
			creates = append(creates, action)
		case !action.Create || (action.Kind != ActionUpload && action.Kind != ActionDownload && action.Kind != ActionCreateRemoteFolder):
			detail := "this file changed on this computer"
			if action.Kind == ActionDeleteLocal || action.Kind == ActionDeleteRemote {
				detail = "deleting files automatically is off"
			}
			plan.skip(action.Path, SkipUnsupported, detail)
		case action.Kind == ActionUpload && action.Parent == "" && action.DependsOn == "":
			plan.skip(action.Path, SkipUnsupported, "the Drive parent folder is missing")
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
