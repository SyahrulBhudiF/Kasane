package storage

import (
	"errors"
	"fmt"
)

// Op identifies an operation for diagnostics and deterministic fault
// injection in tests.
type Op uint8

const (
	OpRoot Op = iota + 1
	OpList
	OpStat
	OpOpen
	OpWrite
	OpDelete
	OpCurrentCursor
	OpChanges
	OpBeginUpload
	OpUploadChunk
	OpFinishUpload
)

// String returns a stable operation name.
func (o Op) String() string {
	switch o {
	case OpRoot:
		return "root"
	case OpList:
		return "list"
	case OpStat:
		return "stat"
	case OpOpen:
		return "open"
	case OpWrite:
		return "write"
	case OpDelete:
		return "delete"
	case OpCurrentCursor:
		return "current-cursor"
	case OpChanges:
		return "changes"
	case OpBeginUpload:
		return "begin-upload"
	case OpUploadChunk:
		return "upload-chunk"
	case OpFinishUpload:
		return "finish-upload"
	default:
		return fmt.Sprintf("op(%d)", o)
	}
}

// Sentinel errors. Adapters wrap these with context using %w.
var (
	// ErrRetryable is a transient failure, including rate limits. Retry with
	// backoff.
	ErrRetryable = errors.New("storage: retryable failure")
	// ErrInsufficientStorage means the provider rejected a write for lack of space.
	ErrInsufficientStorage = errors.New("storage: insufficient storage quota")
	// ErrAuthRequired means the user must reconnect or grant access.
	ErrAuthRequired = errors.New("storage: authentication required")
	// ErrNotVisible means the object may exist but this connection cannot see
	// it. It is not a confirmed deletion.
	ErrNotVisible = errors.New("storage: object is not visible")
	// ErrNotFound means the provider confirmed that the object does not exist.
	ErrNotFound = errors.New("storage: object not found")
	// ErrStaleRevision means the object changed since the caller observed it.
	ErrStaleRevision = errors.New("storage: stale revision")
	// ErrUnsupported means the adapter cannot perform the operation safely.
	ErrUnsupported = errors.New("storage: unsupported operation")
	// ErrUnknownOutcome means the operation may or may not have happened. The
	// caller must re-observe before retrying.
	ErrUnknownOutcome = errors.New("storage: unknown outcome")
	// ErrCursorExpired means a change cursor is empty, malformed, or no longer
	// retained. Fall back to a complete listing and a fresh CurrentCursor.
	ErrCursorExpired = errors.New("storage: change cursor expired")
	// ErrInvalidRequest means the caller supplied a malformed request.
	ErrInvalidRequest = errors.New("storage: invalid request")
	// ErrNotEmpty means a folder still has children and cannot be deleted.
	ErrNotEmpty = errors.New("storage: folder is not empty")
)
