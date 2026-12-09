package sync

import (
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// LocalEntry is the planner's normalized local file record. Hash is optional;
// when both sides provide one, equal content is recognized even when metadata
// differs.
type LocalEntry struct {
	Path    string
	Kind    EntryKind
	Size    int64
	ModTime time.Time
	FileID  string
	Hash    string
	// MetadataOnly marks a file whose bytes match the baseline while its stat
	// metadata changed. The planner refreshes the baseline instead of
	// treating the file as edited.
	MetadataOnly bool
}

// RemoteEntry is the planner's normalized remote file record. ID and Revision
// are opaque provider tokens.
type RemoteEntry struct {
	Path     string
	ID       storage.ObjectID
	Parent   storage.ObjectID
	Name     string
	Kind     EntryKind
	Revision storage.Revision
	Size     int64
	ModTime  time.Time
	Hash     string
	// MD5 is the provider's content checksum when available. It avoids
	// downloading an unchanged remote file just to compare metadata.
	MD5 string
	// MetadataOnly marks a remote object whose revision changed while its
	// bytes still match the local copy. The planner refreshes the baseline
	// instead of downloading the same content again.
	MetadataOnly bool
}

// LocalRemoval is a local inventory removal. Only RemovedDeleted is a
// confirmed local deletion; excluded and unavailable removals must not become
// remote deletions.
type LocalRemoval struct {
	Path   string
	Reason RemovalReason
}

// RemoteRemoval is a provider-confirmed removal. Only RemovalDeleted is a
// confirmed remote deletion.
type RemoteRemoval struct {
	Path   string
	Reason storage.RemovalReason
}

// RemoteProblem marks a remote path the provider could not expose safely.
type RemoteProblem struct {
	Path   string
	Detail string
}

// LocalState is one normalized local observation. Entries and Removals should
// be disjoint; the current entry wins if both are present.
type LocalState struct {
	State    State
	Entries  []LocalEntry
	Removals []LocalRemoval
	Problems []Problem
}

// RemoteState is one normalized remote observation. Entries and Removals
// should be disjoint; the current entry wins if both are present. RootID is
// the provider's root folder ID and is used for creates at the top level.
type RemoteState struct {
	State    State
	RootID   storage.ObjectID
	Entries  []RemoteEntry
	Removals []RemoteRemoval
	Problems []RemoteProblem
}

// Input is the data the planner compares. An empty Baseline means these paths
// have no common ancestor yet. Capabilities gate conflict resolutions that
// would need a provider-enforced remote replacement or deletion.
type Input struct {
	Local        LocalState
	Remote       RemoteState
	Baseline     Baseline
	Capabilities storage.Capabilities
}

// LocalVersion is the part of a local entry that decides whether it changed.
type LocalVersion struct {
	Kind    EntryKind
	Size    int64
	ModTime time.Time
	FileID  string
	Hash    string
}

// RemoteVersion is the part of a remote entry that decides whether it changed.
type RemoteVersion struct {
	ID       storage.ObjectID
	Kind     EntryKind
	Revision storage.Revision
	Size     int64
	ModTime  time.Time
	Hash     string
}

// BaselineEntry is the last common state for one path.
type BaselineEntry struct {
	Path   string
	Local  LocalVersion
	Remote RemoteVersion
}

// Baseline maps a path to its last common state.
type Baseline map[string]BaselineEntry

// ActionKind is one effect the executor can apply.
type ActionKind uint8

const (
	// ActionUpload writes a local file to the remote path.
	ActionUpload ActionKind = iota + 1
	// ActionDownload writes a remote file to the local path.
	ActionDownload
	// ActionDeleteRemote deletes a remote object after a confirmed local
	// deletion.
	ActionDeleteRemote
	// ActionDeleteLocal deletes a local file after a confirmed remote
	// deletion.
	ActionDeleteLocal
	// ActionCopyLocal copies a local file to another local path and keeps the
	// source. It preserves the local version before a conflict resolution
	// replaces it.
	ActionCopyLocal
	// ActionCreateRemoteFolder creates one local directory on the provider.
	ActionCreateRemoteFolder
)

// ActionReason explains why the planner emitted an action.
type ActionReason uint8

const (
	ReasonLocalCreated ActionReason = iota + 1
	ReasonLocalChanged
	ReasonRemoteCreated
	ReasonRemoteChanged
	ReasonLocalDeleted
	ReasonRemoteDeleted
	ReasonResolutionKeepLocal
	ReasonResolutionKeepRemote
	ReasonResolutionKeepBoth
)

// Action is one upload, download, or deletion candidate. ExpectedRemote is the
// remote revision an update/delete must still match. ExpectedLocal is the local
// version the executor must re-check before reading or replacing a local file.
type Action struct {
	Kind           ActionKind
	Path           string
	Parent         storage.ObjectID
	Name           string
	Local          *LocalEntry
	Remote         *RemoteEntry
	ExpectedRemote storage.Revision
	ExpectedLocal  *LocalVersion
	// DependsOn names another action in the same plan that must commit
	// before this one starts. Keep Both uses it to order the conflict copy
	// ahead of the overwrite.
	DependsOn string
	Create    bool
	Reason    ActionReason
}

// ConflictKind is the kind of disagreement the planner found.
type ConflictKind uint8

const (
	// ConflictBothCreated means both sides created the path with different
	// content and there is no common base.
	ConflictBothCreated ConflictKind = iota + 1
	// ConflictEditEdit means both sides changed the same path.
	ConflictEditEdit
	// ConflictLocalDeletedRemoteChanged means the local side deleted a path
	// that the remote side changed.
	ConflictLocalDeletedRemoteChanged
	// ConflictLocalChangedRemoteDeleted means the local side changed a path
	// that the remote side deleted.
	ConflictLocalChangedRemoteDeleted
	// ConflictTypeChange means one side is a file and the other a directory.
	ConflictTypeChange
	// ConflictDuplicateRemote means multiple remote objects share a path.
	ConflictDuplicateRemote
)

// Conflict is a path where automatic planning would lose or guess data.
// Resolve revalidates these facts before emitting a write.
type Conflict struct {
	ID      string
	Kind    ConflictKind
	Path    string
	Local   *LocalEntry
	Remote  *RemoteEntry
	Base    *BaselineEntry
	Remotes []RemoteEntry
	Detail  string
}

// SkipReason explains why the planner deliberately left a path alone. The
// executor updates the baseline for SkipUnchanged and SkipEqualContent, drops
// it for SkipExcluded and SkipBothDeleted, and keeps it for the other reasons.
type SkipReason uint8

const (
	SkipUnchanged SkipReason = iota + 1
	SkipEqualContent
	SkipExcluded
	SkipLocalUnavailable
	SkipRemoteNotVisible
	SkipRemoteUnknown
	SkipBothDeleted
	SkipUnsupported
	SkipLocalUnknown
	SkipSavedTransfer
	SkipMetadataOnly
)

// Skip is one path the planner did not act on.
type Skip struct {
	Path   string
	Reason SkipReason
	Detail string
}

// Plan is the deterministic result of comparing local, remote, and baseline.
// A blocked plan has no actions: a partial or unavailable observation must be
// completed before any transfer. Actions are in execution order; Resolve
// places a conflict-copy download before the overwrite or delete that depends
// on it.
type Plan struct {
	Actions     []Action
	Conflicts   []Conflict
	Skipped     []Skip
	Blocked     bool
	BlockReason string
}

// Choice is a user's conflict resolution.
type Choice uint8

const (
	KeepLocal Choice = iota + 1
	KeepRemote
	KeepBoth
)

// Resolution selects a conflict choice.
type Resolution struct {
	Choice Choice
}
