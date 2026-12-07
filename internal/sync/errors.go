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
)
