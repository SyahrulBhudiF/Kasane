package sync

import (
	"io/fs"
	"time"
)

// RootID identifies one selected root. It is stable across restarts and is
// stored in the configuration.
type RootID string

// EntryKind is the kind of local entry.
type EntryKind uint8

const (
	// EntryFile is a regular file.
	EntryFile EntryKind = iota + 1
	// EntryDir is a directory.
	EntryDir
)

// Entry is one local file or directory. RelPath is slash-separated and relative
// to the root; it never contains a parent segment. FileID is a best-effort
// platform identity and may be empty where the platform does not expose one.
type Entry struct {
	RelPath string
	Kind    EntryKind
	Size    int64
	ModTime time.Time
	Mode    fs.FileMode
	FileID  string
}

// State describes how much confidence a Batch carries.
type State uint8

const (
	// StateComplete means the batch's information is complete for what it
	// covers.
	StateComplete State = iota + 1
	// StatePartial means some directories were unreadable or some events were
	// missed. Do not infer deletion from a path's absence.
	StatePartial
	// StateUnavailable means the root cannot be observed. Keep the previous
	// inventory and do not delete anything.
	StateUnavailable
)

// RemovalReason explains why an entry left the local inventory.
type RemovalReason uint8

const (
	// RemovedDeleted means the local entry is confirmed gone. Only this reason
	// may become a remote deletion.
	RemovedDeleted RemovalReason = iota + 1
	// RemovedExcluded means a rule stopped including the path. Stop tracking
	// it, but do not delete the remote copy.
	RemovedExcluded
	// RemovedUnavailable means the path could not be observed, for example
	// because its parent is unreadable. Keep it and retry later.
	RemovedUnavailable
)

// Removal is one entry leaving the inventory, with the reason it left.
type Removal struct {
	RelPath string
	Reason  RemovalReason
}

// ProblemKind is the kind of path or root problem a scan found.
type ProblemKind uint8

const (
	// ProblemUnreadable means a directory or entry could not be read.
	ProblemUnreadable ProblemKind = iota + 1
	// ProblemSymlink means a symbolic link was skipped.
	ProblemSymlink
	// ProblemUnsupported means a special file (device, socket, FIFO) was
	// skipped.
	ProblemUnsupported
	// ProblemCaseCollision means two paths differ only by case. Syncing both
	// would collide on a case-insensitive filesystem.
	ProblemCaseCollision
	// ProblemNormalizationCollision means two paths are canonically equivalent
	// Unicode. A normalization-insensitive filesystem could map both onto one
	// local path.
	ProblemNormalizationCollision
	// ProblemRootUnavailable means the root is missing or replaced.
	ProblemRootUnavailable
)

// Problem is one non-fatal observation that makes a batch partial or tells the
// caller that a path is deliberately unsupported.
type Problem struct {
	RelPath string
	Kind    ProblemKind
	Detail  string
}

// Batch is one inventory update.
//
// When Full is true and State is StateComplete, Entries is a complete snapshot
// and the caller may replace its baseline. Otherwise the caller applies Upserts
// and Removals to its previous inventory.
//
// StateUnavailable carries no changes; keep the previous inventory. StatePartial
// means some paths could not be observed, so absence is not evidence of
// deletion. Only RemovedDeleted is a confirmed local deletion.
type Batch struct {
	RootID   RootID
	Sequence uint64
	Full     bool
	State    State
	Entries  []Entry
	Upserts  []Entry
	Removals []Removal
	Problems []Problem
	At       time.Time
}
