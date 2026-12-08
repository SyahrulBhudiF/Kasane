package sync

import (
	pathpkg "path"
	"sort"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func BuildPlan(input Input) Plan {
	if input.Local.State != StateComplete {
		return blockedPlan("local inventory is " + stateName(input.Local.State))
	}
	if input.Remote.State != StateComplete {
		return blockedPlan("remote inventory is " + stateName(input.Remote.State))
	}

	locals := localMap(input)
	remotes := remoteMap(input)
	folders := remoteFolderIDs(remotes)
	localRemovals := make(map[string]RemovalReason, len(input.Local.Removals))
	for _, removal := range input.Local.Removals {
		localRemovals[removal.Path] = removal.Reason
	}
	remoteRemovals := make(map[string]storage.RemovalReason, len(input.Remote.Removals))
	for _, removal := range input.Remote.Removals {
		remoteRemovals[removal.Path] = removal.Reason
	}
	localProblems := make(map[string]ProblemKind, len(input.Local.Problems))
	for _, problem := range input.Local.Problems {
		localProblems[problem.RelPath] = problem.Kind
	}
	remoteProblems := make(map[string]string, len(input.Remote.Problems))
	for _, problem := range input.Remote.Problems {
		remoteProblems[problem.Path] = problem.Detail
	}

	paths := make(map[string]struct{}, len(locals)+len(remotes)+len(input.Baseline))
	for p := range locals {
		paths[p] = struct{}{}
	}
	for p := range remotes {
		paths[p] = struct{}{}
	}
	for p := range input.Baseline {
		paths[p] = struct{}{}
	}
	for p := range localRemovals {
		paths[p] = struct{}{}
	}
	for p := range remoteRemovals {
		paths[p] = struct{}{}
	}
	for p := range localProblems {
		paths[p] = struct{}{}
	}
	for p := range remoteProblems {
		paths[p] = struct{}{}
	}
	ordered := make([]string, 0, len(paths))
	for p := range paths {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	keys := make(map[string]string, len(paths))
	keyFor := func(p string) string {
		if key, ok := keys[p]; ok {
			return key
		}
		key := portablePathKey(p)
		keys[p] = key
		return key
	}
	valid := make(map[string]bool, len(paths))
	validFor := func(p string) bool {
		if ok, seen := valid[p]; seen {
			return ok
		}
		ok := validTransferPath(p)
		valid[p] = ok
		return ok
	}
	aliases := make(map[string]string, len(paths))
	for _, p := range ordered {
		// Only current observations introduce spellings. A historical spelling
		// must not keep a path blocked after the offending name is gone.
		_, local := locals[p]
		_, localProblem := localProblems[p]
		_, remoteProblem := remoteProblems[p]
		if !local && !localProblem && len(remotes[p]) == 0 && !remoteProblem {
			continue
		}
		if !validFor(p) {
			continue
		}
		for prefix := p; prefix != "."; prefix = pathpkg.Dir(prefix) {
			key := keyFor(prefix)
			if prev, seen := aliases[key]; !seen {
				aliases[key] = prefix
			} else if prev != prefix {
				aliases[key] = "" // More than one spelling; neither is authoritative.
			}
		}
	}

	var plan Plan
	blockedSubtrees := make(map[string]bool)
	for _, p := range ordered {
		// Parents sort before descendants. Preserve exact duplicate conflicts at
		// the parent itself, but don't transfer anything through that parent.
		problem := ""
		if !validFor(p) {
			problem = "path is not portable"
		} else {
			for prefix := p; prefix != "."; prefix = pathpkg.Dir(prefix) {
				if spelling, seen := aliases[keyFor(prefix)]; seen && spelling != prefix {
					problem = "path has a case or Unicode alias"
					break
				}
				if prefix != p && blockedSubtrees[prefix] {
					problem = "parent path is ambiguous or unsupported"
					break
				}
			}
		}
		for _, remote := range remotes[p] {
			if remote.Name != "" && remote.Name != pathpkg.Base(p) {
				problem = "provider name is not a literal path component"
				break
			}
		}
		if problem != "" {
			blockedSubtrees[p] = true
			plan.skip(p, SkipUnsupported, problem)
			continue
		}

		facts := pathFacts{path: p}
		facts.parent = parentForMaps(input.Remote.RootID, folders, p)
		if entry, ok := locals[p]; ok {
			facts.local = &entry
		}
		if list, ok := remotes[p]; ok {
			facts.remotes = list
			if len(list) == 1 {
				facts.remote = &facts.remotes[0]
			}
		}
		if base, ok := input.Baseline[p]; ok {
			facts.base = &base
		}
		if reason, ok := localRemovals[p]; ok {
			facts.localRemoval = &reason
		}
		if reason, ok := remoteRemovals[p]; ok {
			facts.remoteRemoval = &reason
		}
		if kind, ok := localProblems[p]; ok {
			facts.localProblem = &kind
		}
		if detail, ok := remoteProblems[p]; ok {
			facts.remoteProblem = &detail
		}
		if facts.localProblem != nil || facts.remoteProblem != nil || len(facts.remotes) > 1 ||
			(facts.local != nil && facts.local.Kind != EntryDir) || (facts.remote != nil && facts.remote.Kind != EntryDir) {
			blockedSubtrees[p] = true
		}
		planPath(&plan, facts)
	}
	sortPlan(&plan)
	return plan
}

type pathFacts struct {
	path          string
	parent        storage.ObjectID
	local         *LocalEntry
	remote        *RemoteEntry
	remotes       []RemoteEntry
	base          *BaselineEntry
	localRemoval  *RemovalReason
	remoteRemoval *storage.RemovalReason
	localProblem  *ProblemKind
	remoteProblem *string
}

func planPath(plan *Plan, f pathFacts) {
	if f.localProblem != nil {
		plan.skip(f.path, SkipUnsupported, "local path is unsupported")
		return
	}
	if f.remoteProblem != nil {
		plan.skip(f.path, SkipUnsupported, *f.remoteProblem)
		return
	}
	if f.localRemoval != nil && *f.localRemoval == RemovedExcluded {
		plan.skip(f.path, SkipExcluded, "a local rule excludes this path")
		return
	}
	if f.localRemoval != nil && *f.localRemoval == RemovedUnavailable {
		plan.skip(f.path, SkipLocalUnavailable, "the local path could not be observed")
		return
	}
	if f.remoteRemoval != nil && *f.remoteRemoval != storage.RemovalDeleted {
		plan.skip(f.path, SkipRemoteNotVisible, "the remote path is no longer visible")
		return
	}
	if len(f.remotes) > 1 {
		plan.conflict(f, ConflictDuplicateRemote, "multiple remote objects share this path")
		return
	}
	if f.base == nil {
		planFirst(plan, f)
		return
	}
	planBaseline(plan, f)
}

func planFirst(plan *Plan, f pathFacts) {
	hasLocal := f.local != nil
	hasRemote := f.remote != nil
	switch {
	case hasLocal && hasRemote:
		if f.local.Kind != f.remote.Kind {
			plan.conflict(f, ConflictTypeChange, "local and remote kinds differ")
			return
		}
		if f.local.Kind == EntryDir {
			plan.skip(f.path, SkipUnchanged, "directory is structural")
			return
		}
		if equalContent(*f.local, *f.remote) {
			plan.skip(f.path, SkipEqualContent, "both sides have equal content")
			return
		}
		plan.conflict(f, ConflictBothCreated, "both sides created different content")
	case hasLocal:
		if f.local.Kind == EntryDir {
			plan.skip(f.path, SkipUnchanged, "directory is structural")
			return
		}
		if f.parent == "" {
			plan.skip(f.path, SkipUnsupported, "remote parent folder is missing")
			return
		}
		plan.upload(f.path, *f.local, nil, f.parent, ReasonLocalCreated)
	case hasRemote:
		if f.remote.Kind == EntryDir {
			plan.skip(f.path, SkipUnchanged, "directory is structural")
			return
		}
		plan.download(f.path, *f.remote, nil, ReasonRemoteCreated)
	default:
		if f.localRemoval != nil && *f.localRemoval == RemovedDeleted &&
			f.remoteRemoval != nil && *f.remoteRemoval == storage.RemovalDeleted {
			plan.skip(f.path, SkipBothDeleted, "both sides deleted the path")
			return
		}
		plan.skip(f.path, SkipRemoteUnknown, "no entry on either side")
	}
}

func planBaseline(plan *Plan, f pathFacts) {
	base := f.base
	hasLocal := f.local != nil
	hasRemote := f.remote != nil
	switch {
	case hasLocal && hasRemote:
		if f.local.Kind != f.remote.Kind {
			plan.conflict(f, ConflictTypeChange, "local and remote kinds differ")
			return
		}
		if f.local.Kind == EntryDir {
			plan.skip(f.path, SkipUnchanged, "directory is structural")
			return
		}
		localChanged := !sameLocal(localVersion(*f.local), base.Local)
		if f.local.MetadataOnly {
			localChanged = false
		}
		remoteChanged := !sameRemote(remoteVersion(*f.remote), base.Remote)
		if f.remote.MetadataOnly {
			remoteChanged = false
		}
		switch {
		case !localChanged && !remoteChanged:
			if f.local.MetadataOnly || f.remote.MetadataOnly {
				plan.skip(f.path, SkipMetadataOnly, "content matches; only file metadata changed")
			} else {
				plan.skip(f.path, SkipUnchanged, "both sides match the baseline")
			}
		case localChanged && !remoteChanged:
			if equalContent(*f.local, *f.remote) {
				plan.skip(f.path, SkipEqualContent, "both sides have equal content")
				return
			}
			parent := f.parent
			if f.remote.Parent != "" {
				parent = f.remote.Parent
			}
			if parent == "" {
				plan.skip(f.path, SkipUnsupported, "remote parent folder is missing")
				return
			}
			plan.upload(f.path, *f.local, f.remote, parent, ReasonLocalChanged)
		case !localChanged && remoteChanged:
			plan.download(f.path, *f.remote, f.local, ReasonRemoteChanged)
		case equalContent(*f.local, *f.remote):
			plan.skip(f.path, SkipEqualContent, "both sides changed to equal content")
		default:
			plan.conflict(f, ConflictEditEdit, "both sides changed differently")
		}
	case hasLocal:
		if f.local.Kind == EntryDir {
			plan.skip(f.path, SkipUnchanged, "directory is structural")
			return
		}
		if f.remoteRemoval == nil || *f.remoteRemoval != storage.RemovalDeleted {
			plan.skip(f.path, SkipRemoteUnknown, "remote absence is not a confirmed deletion")
			return
		}
		if !sameLocal(localVersion(*f.local), base.Local) {
			plan.conflict(f, ConflictLocalChangedRemoteDeleted, "local changed and the remote path was deleted")
			return
		}
		plan.deleteLocal(f.path, *f.local, ReasonRemoteDeleted)
	case hasRemote:
		if f.localRemoval == nil || *f.localRemoval != RemovedDeleted {
			plan.skip(f.path, SkipLocalUnknown, "local absence is not a confirmed deletion")
			return
		}
		if f.remote.Kind == EntryDir {
			plan.skip(f.path, SkipUnchanged, "directory is structural")
			return
		}
		if !sameRemote(remoteVersion(*f.remote), base.Remote) {
			plan.conflict(f, ConflictLocalDeletedRemoteChanged, "local deleted and the remote path changed")
			return
		}
		plan.deleteRemote(f.path, *f.remote, ReasonLocalDeleted)
	default:
		if f.localRemoval != nil && *f.localRemoval == RemovedDeleted &&
			f.remoteRemoval != nil && *f.remoteRemoval == storage.RemovalDeleted {
			plan.skip(f.path, SkipBothDeleted, "both sides deleted the path")
			return
		}
		if f.localRemoval == nil || *f.localRemoval != RemovedDeleted {
			plan.skip(f.path, SkipLocalUnknown, "local absence is not a confirmed deletion")
			return
		}
		plan.skip(f.path, SkipRemoteUnknown, "remote absence is not a confirmed deletion")
	}
}

func (p *Plan) upload(path string, local LocalEntry, remote *RemoteEntry, parent storage.ObjectID, reason ActionReason) {
	l := local
	version := localVersion(l)
	action := Action{
		Kind:          ActionUpload,
		Path:          path,
		Parent:        parent,
		Name:          pathpkg.Base(path),
		Local:         &l,
		ExpectedLocal: &version,
		Reason:        reason,
	}
	if remote == nil {
		action.Create = true
	} else {
		r := *remote
		if r.Parent != "" {
			action.Parent = r.Parent
		}
		if r.Name != "" {
			action.Name = r.Name
		}
		action.Remote = &r
		action.ExpectedRemote = r.Revision
	}
	p.Actions = append(p.Actions, action)
}

func (p *Plan) download(path string, remote RemoteEntry, local *LocalEntry, reason ActionReason) {
	r := remote
	action := Action{
		Kind:           ActionDownload,
		Path:           path,
		Remote:         &r,
		ExpectedRemote: r.Revision,
		Reason:         reason,
	}
	if local == nil {
		action.Create = true
	} else {
		l := *local
		version := localVersion(l)
		action.Local = &l
		action.ExpectedLocal = &version
	}
	p.Actions = append(p.Actions, action)
}

// copyLocal keeps the file at local.Path and writes a copy to dest.
func (p *Plan) copyLocal(local LocalEntry, dest string, reason ActionReason) {
	l := local
	version := localVersion(l)
	p.Actions = append(p.Actions, Action{
		Kind:          ActionCopyLocal,
		Path:          dest,
		Local:         &l,
		ExpectedLocal: &version,
		Create:        true,
		Reason:        reason,
	})
}

func (p *Plan) deleteRemote(path string, remote RemoteEntry, reason ActionReason) {
	r := remote
	p.Actions = append(p.Actions, Action{
		Kind:           ActionDeleteRemote,
		Path:           path,
		Remote:         &r,
		ExpectedRemote: r.Revision,
		Reason:         reason,
	})
}

func (p *Plan) deleteLocal(path string, local LocalEntry, reason ActionReason) {
	l := local
	version := localVersion(l)
	p.Actions = append(p.Actions, Action{
		Kind:          ActionDeleteLocal,
		Path:          path,
		Local:         &l,
		ExpectedLocal: &version,
		Reason:        reason,
	})
}

func (p *Plan) conflict(f pathFacts, kind ConflictKind, detail string) {
	c := Conflict{Kind: kind, Path: f.path, Detail: detail}
	if f.local != nil {
		local := *f.local
		c.Local = &local
	}
	if f.remote != nil {
		remote := *f.remote
		c.Remote = &remote
	}
	if f.base != nil {
		base := *f.base
		c.Base = &base
	}
	if len(f.remotes) > 1 {
		c.Remotes = append([]RemoteEntry(nil), f.remotes...)
	}
	c.ID = conflictID(c)
	p.Conflicts = append(p.Conflicts, c)
}

func (p *Plan) skip(path string, reason SkipReason, detail string) {
	p.Skipped = append(p.Skipped, Skip{Path: path, Reason: reason, Detail: detail})
}

func blockedPlan(reason string) Plan {
	return Plan{Blocked: true, BlockReason: reason}
}

func stateName(state State) string {
	switch state {
	case StateComplete:
		return "complete"
	case StatePartial:
		return "partial"
	case StateUnavailable:
		return "unavailable"
	default:
		return "unknown"
	}
}
