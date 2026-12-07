package sync

import (
	"fmt"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// Resolve revalidates a conflict against the current input and returns a plan
// for the chosen resolution. It never applies effects. If any fact changed,
// it returns ErrStaleConflict and the caller must replan.
//
// For KeepBoth when both sides still have content, the plan downloads the
// remote version to a deterministic conflict path before uploading the local
// version over the original remote path. When one side deleted the path, the
// surviving content is kept; there is no second byte stream to preserve.
func Resolve(input Input, conflict Conflict, resolution Resolution) (Plan, error) {
	if input.Local.State != StateComplete || input.Remote.State != StateComplete {
		return Plan{}, fmt.Errorf("%w: local=%s remote=%s",
			ErrObservationIncomplete, stateName(input.Local.State), stateName(input.Remote.State))
	}
	if resolution.Choice < KeepLocal || resolution.Choice > KeepBoth {
		return Plan{}, fmt.Errorf("%w: %d", ErrInvalidChoice, resolution.Choice)
	}
	// A competing name or an unsupported ancestor can make a conflict unsafe
	// to resolve even when the two original file records have not changed.
	current := false
	for _, c := range BuildPlan(input).Conflicts {
		if c.ID == conflict.ID && c.Path == conflict.Path && c.Kind == conflict.Kind {
			current = true
			break
		}
	}
	if !current {
		return Plan{}, ErrStaleConflict
	}
	facts, err := revalidate(input, conflict)
	if err != nil {
		return Plan{}, err
	}

	var plan Plan
	switch conflict.Kind {
	case ConflictBothCreated, ConflictEditEdit:
		if facts.local == nil || facts.remote == nil {
			return Plan{}, fmt.Errorf("%w: missing local or remote facts", ErrStaleConflict)
		}
		switch resolution.Choice {
		case KeepLocal:
			parent, err := uploadParent(input, conflict.Path)
			if err != nil {
				return Plan{}, err
			}
			plan.upload(conflict.Path, *facts.local, facts.remote, parent, ReasonResolutionKeepLocal)
		case KeepRemote:
			// Preserve the local edit as a copy before the remote version
			// replaces the original path. This works without a conditional
			// remote write, so Drive can offer it.
			copyPath := conflictPath(conflict.Path, facts.local.Hash, localMap(input), remoteMap(input))
			plan.copyLocal(*facts.local, copyPath, ReasonResolutionKeepRemote)
			copyID := itemID(plan.Actions[len(plan.Actions)-1])
			plan.download(conflict.Path, *facts.remote, facts.local, ReasonResolutionKeepRemote)
			plan.Actions[len(plan.Actions)-1].DependsOn = copyID
		case KeepBoth:
			parent, err := uploadParent(input, conflict.Path)
			if err != nil {
				return Plan{}, err
			}
			copyPath := conflictPath(conflict.Path, string(facts.remote.ID), localMap(input), remoteMap(input))
			plan.download(copyPath, *facts.remote, nil, ReasonResolutionKeepBoth)
			copyID := itemID(plan.Actions[len(plan.Actions)-1])
			plan.upload(conflict.Path, *facts.local, facts.remote, parent, ReasonResolutionKeepBoth)
			plan.Actions[len(plan.Actions)-1].DependsOn = copyID
		}
	case ConflictLocalDeletedRemoteChanged:
		if facts.local != nil || facts.remote == nil {
			return Plan{}, fmt.Errorf("%w: missing local deletion or remote facts", ErrStaleConflict)
		}
		switch resolution.Choice {
		case KeepLocal:
			plan.deleteRemote(conflict.Path, *facts.remote, ReasonResolutionKeepLocal)
		case KeepRemote:
			plan.download(conflict.Path, *facts.remote, nil, ReasonResolutionKeepRemote)
		case KeepBoth:
			copyPath := conflictPath(conflict.Path, string(facts.remote.ID), localMap(input), remoteMap(input))
			plan.download(copyPath, *facts.remote, nil, ReasonResolutionKeepBoth)
			copyID := itemID(plan.Actions[len(plan.Actions)-1])
			plan.deleteRemote(conflict.Path, *facts.remote, ReasonResolutionKeepBoth)
			plan.Actions[len(plan.Actions)-1].DependsOn = copyID
		}
	case ConflictLocalChangedRemoteDeleted:
		if facts.local == nil || facts.remote != nil {
			return Plan{}, fmt.Errorf("%w: missing local or remote deletion facts", ErrStaleConflict)
		}
		switch resolution.Choice {
		case KeepLocal:
			parent, err := uploadParent(input, conflict.Path)
			if err != nil {
				return Plan{}, err
			}
			plan.upload(conflict.Path, *facts.local, nil, parent, ReasonResolutionKeepLocal)
		case KeepRemote:
			plan.deleteLocal(conflict.Path, *facts.local, ReasonResolutionKeepRemote)
		case KeepBoth:
			// The remote side has no bytes left to preserve; keep the local
			// content as the new remote object at the original path.
			parent, err := uploadParent(input, conflict.Path)
			if err != nil {
				return Plan{}, err
			}
			plan.upload(conflict.Path, *facts.local, nil, parent, ReasonResolutionKeepBoth)
		}
	case ConflictTypeChange:
		return Plan{}, fmt.Errorf("%w: type changes need manual resolution", ErrUnsupportedConflict)
	case ConflictDuplicateRemote:
		return Plan{}, fmt.Errorf("%w: remove or rename the duplicate remote object first", ErrAmbiguousRemote)
	default:
		return Plan{}, fmt.Errorf("%w: unknown conflict kind", ErrUnsupportedConflict)
	}
	if err := checkResolutionCapabilities(input, plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// A resolution must not start an effect the provider cannot make conditional.
// Drive advertises neither capability, so its conflicts stay untouched until
// the user resolves them in Drive.
func checkResolutionCapabilities(input Input, plan Plan) error {
	for _, action := range plan.Actions {
		switch action.Kind {
		case ActionUpload:
			if !action.Create && !input.Capabilities.ConditionalUpdate {
				return fmt.Errorf("%w: this provider cannot safely replace a remote file", ErrUnsupportedConflict)
			}
		case ActionDeleteRemote:
			if !input.Capabilities.ConditionalDelete {
				return fmt.Errorf("%w: this provider cannot safely delete a remote file", ErrUnsupportedConflict)
			}
		}
	}
	return nil
}

type resolvedFacts struct {
	local   *LocalEntry
	remote  *RemoteEntry
	remotes []RemoteEntry
}

func uploadParent(input Input, rel string) (storage.ObjectID, error) {
	parent := parentFor(input, rel)
	if parent == "" {
		return "", fmt.Errorf("%w: remote parent folder is missing", ErrUnsupportedConflict)
	}
	return parent, nil
}

func revalidate(input Input, conflict Conflict) (resolvedFacts, error) {
	locals := localMap(input)
	remotes := remoteMap(input)
	var facts resolvedFacts

	if conflict.Local != nil {
		current, ok := locals[conflict.Path]
		if !ok || !sameLocal(localVersion(*conflict.Local), localVersion(current)) {
			return facts, fmt.Errorf("%w: local facts changed", ErrStaleConflict)
		}
		facts.local = &current
	} else if _, ok := locals[conflict.Path]; ok {
		return facts, fmt.Errorf("%w: local path reappeared", ErrStaleConflict)
	}

	list := remotes[conflict.Path]
	if conflict.Kind != ConflictDuplicateRemote && len(list) > 1 {
		return facts, fmt.Errorf("%w: remote path is now ambiguous", ErrStaleConflict)
	}
	if conflict.Remote != nil {
		var match *RemoteEntry
		for i := range list {
			if list[i].ID != conflict.Remote.ID {
				continue
			}
			if !sameRemote(remoteVersion(*conflict.Remote), remoteVersion(list[i])) {
				return facts, fmt.Errorf("%w: remote facts changed", ErrStaleConflict)
			}
			match = &list[i]
			break
		}
		if match == nil {
			return facts, fmt.Errorf("%w: remote object disappeared", ErrStaleConflict)
		}
		facts.remote = match
	} else if conflict.Kind != ConflictDuplicateRemote && len(list) > 0 {
		return facts, fmt.Errorf("%w: remote path reappeared", ErrStaleConflict)
	}

	if conflict.Kind == ConflictDuplicateRemote {
		if len(list) != len(conflict.Remotes) {
			return facts, fmt.Errorf("%w: duplicate remote facts changed", ErrStaleConflict)
		}
		for i := range list {
			if list[i].ID != conflict.Remotes[i].ID || list[i].Revision != conflict.Remotes[i].Revision {
				return facts, fmt.Errorf("%w: duplicate remote facts changed", ErrStaleConflict)
			}
		}
		facts.remotes = list
	}

	if conflict.Base != nil {
		currentBase, ok := input.Baseline[conflict.Path]
		if !ok || !sameLocal(conflict.Base.Local, currentBase.Local) || !sameRemote(conflict.Base.Remote, currentBase.Remote) {
			return facts, fmt.Errorf("%w: baseline facts changed", ErrStaleConflict)
		}
	} else if _, ok := input.Baseline[conflict.Path]; ok {
		return facts, fmt.Errorf("%w: a baseline appeared", ErrStaleConflict)
	}
	return facts, nil
}
