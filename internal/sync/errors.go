package sync

import "errors"

// Sentinel errors. Callers classify with errors.Is.
var (
	// ErrInvalidPath means a relative path is empty, absolute, or escapes the
	// root with a parent segment.
	ErrInvalidPath = errors.New("sync: invalid path")
	// ErrInvalidRules means a rule is empty, absolute, escaping, or not a
	// valid glob.
	ErrInvalidRules = errors.New("sync: invalid rules")
	// ErrInvalidConfig means the persisted configuration is malformed or
	// inconsistent.
	ErrInvalidConfig = errors.New("sync: invalid config")
	// ErrRootUnavailable means the selected root is missing, is not a
	// directory, or cannot be opened.
	ErrRootUnavailable = errors.New("sync: root unavailable")
	// ErrRootReplaced means the path still exists but is a different directory
	// from the one selected. The user must re-select it.
	ErrRootReplaced = errors.New("sync: root replaced")
	// ErrInvalidStateDir means the state directory is the root itself, which
	// would exclude every file.
	ErrInvalidStateDir = errors.New("sync: invalid state directory")
	// ErrAlreadyStarted means Start was called twice.
	ErrAlreadyStarted = errors.New("sync: watcher already started")
	// ErrNotStarted means an operation needs a running watcher.
	ErrNotStarted = errors.New("sync: watcher not started")
	// ErrClosed means the watcher has been closed.
	ErrClosed = errors.New("sync: watcher closed")
	// ErrStaleConflict means the facts a resolution was based on have changed.
	ErrStaleConflict = errors.New("sync: conflict facts changed")
	// ErrStalePreview means the approved plan differs from a fresh observation.
	ErrStalePreview = errors.New("sync: preview changed")
	// ErrObservationIncomplete means planning or resolution needs a complete
	// local and remote observation.
	ErrObservationIncomplete = errors.New("sync: observation incomplete")
	// ErrUnsupportedConflict means the conflict needs manual resolution.
	ErrUnsupportedConflict = errors.New("sync: conflict cannot be resolved automatically")
	// ErrAmbiguousRemote means more than one remote object has the same path.
	ErrAmbiguousRemote = errors.New("sync: remote path is ambiguous")
	// ErrInvalidChoice means a conflict resolution choice is unknown.
	ErrInvalidChoice = errors.New("sync: invalid conflict choice")
	// ErrStateMismatch means a durable state file belongs to another root or
	// schema.
	ErrStateMismatch = errors.New("sync: executor state mismatch")
	// ErrPendingTransfers means a new-file pass cannot safely replay existing work.
	ErrPendingTransfers = errors.New("sync: existing transfers need revalidation")
	// ErrQueueFull means the durable queue is at its configured limit.
	ErrQueueFull = errors.New("sync: executor queue is full")
	// ErrPathBusy means an operation for the same path is already running.
	ErrPathBusy = errors.New("sync: path has a running operation")
	// ErrDestructiveDisabled means deletes are disabled until recovery is in
	// place.
	ErrDestructiveDisabled = errors.New("sync: destructive operation disabled")
	// ErrLocalChanged means a local file changed after it was planned.
	ErrLocalChanged = errors.New("sync: local file changed")
	// ErrIntegrity means downloaded content failed size or hash verification.
	ErrIntegrity = errors.New("sync: downloaded content failed verification")
)
