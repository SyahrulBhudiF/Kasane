// Package storage defines the provider boundary for Kasane's sync engine.
//
// A connection selects one root and one adapter. The adapter is chosen when
// the connection opens; callers use only the interfaces in this package and
// must not import provider SDKs or branch on provider names.
//
// # Identity
//
// An ObjectID is stable for the life of the object and is never derived from
// its path. Name is display metadata, not identity: two siblings may share a
// name. Parent links form the tree. Callers that need a path build it from the
// root down and must not join an ObjectID into a local path.
//
// A Revision is an opaque token for the content and metadata of one object.
// Adapters compare it exactly and never parse it.
//
// # Listing
//
// List returns direct children of Parent. A page is complete only when Next is
// empty. On an error, the caller must discard the page and any earlier pages
// from the same enumeration; a partial listing is never a complete one.
//
// # Writes and deletes
//
// Every write and delete carries a precondition. An adapter that cannot
// enforce the precondition returns ErrUnsupported instead of performing a
// blind overwrite or delete. A create (MustNotExist) must never replace an
// existing object; creating a second object with the same name is allowed
// because Name is not identity. An update (MustMatchRevision) changes only the
// object whose revision matches Expected. A delete removes a file or an empty
// folder and returns ErrNotEmpty for a folder with children.
//
// # Changes
//
// A provider that advertises Capabilities.ChangeFeed implements ChangeFeed.
// Cursors are opaque and replayable: calling Changes again with an older
// cursor returns the same changes, as long as the provider retains them.
// For the first sync, call CurrentCursor before the full listing, list to
// completion, then replay Changes from that cursor to catch anything that
// changed during enumeration. Callers persist a returned cursor only after
// recording the changes durably. A cursor that is no longer retained returns
// ErrCursorExpired; the caller must fall back to a complete listing and a
// fresh CurrentCursor.
//
// # Removal reasons
//
// A removal change reports why the object is no longer visible. Only
// RemovalDeleted confirms that the object no longer exists. RemovalUnknown,
// RemovalUnshared, and RemovalMovedOut mean the object may still exist and must
// not be treated as a confirmed deletion.
//
// # Errors
//
// Adapters return the sentinel errors below, wrapped with context using %w so
// callers can classify failures with errors.Is. ErrRetryable covers transient
// failures including rate limits. ErrUnknownOutcome means the operation may or
// may not have happened; the caller must re-observe before retrying.
//
// Implementations must be safe for concurrent use by multiple goroutines.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// ConnectionID identifies one configured account or server connection.
type ConnectionID string

// ObjectID is a provider-assigned, stable identifier for one object. It is
// never derived from a path.
type ObjectID string

// Revision is an opaque token for one version of an object's content and
// metadata. Adapters compare revisions exactly and never parse them.
type Revision string

// Cursor is an opaque position in a listing or change feed.
type Cursor string

// ObjectKind is the kind of object a provider exposes.
type ObjectKind uint8

const (
	// KindFile is a regular file whose bytes can be read and written.
	KindFile ObjectKind = iota + 1
	// KindFolder is a container. Its direct children are listed with List.
	KindFolder
)

// Object is one provider object's metadata.
type Object struct {
	ID       ObjectID
	Parent   ObjectID
	Name     string
	Kind     ObjectKind
	Revision Revision
	Size     int64
	ModTime  time.Time
}

// Capabilities describes what an adapter can enforce. The zero value is a
// read-only provider: it can list, stat, and read, but every write and delete
// returns ErrUnsupported.
type Capabilities struct {
	// ChangeFeed reports whether the adapter implements ChangeFeed.
	ChangeFeed bool
	// ResumableUpload reports whether the adapter implements ResumableUpload.
	ResumableUpload bool
	// ConditionalUpdate reports whether Write can enforce MustMatchRevision.
	// When false, updates return ErrUnsupported.
	ConditionalUpdate bool
	// ConditionalDelete reports whether Delete can enforce its revision
	// precondition. When false, deletes return ErrUnsupported.
	ConditionalDelete bool
}

// Root is the connection-scoped folder a provider exposes.
type Root struct {
	Connection   ConnectionID
	ID           ObjectID
	Name         string
	Capabilities Capabilities
}

// Provider is the required storage contract.
//
// Implementations must be safe for concurrent use. They must never replace or
// delete an object unless the request's precondition can be enforced exactly.
type Provider interface {
	// Root returns the connection and root this adapter serves.
	Root(ctx context.Context) (Root, error)
	// List returns one page of direct children of req.Parent.
	List(ctx context.Context, req ListRequest) (ListPage, error)
	// Stat returns the current metadata for id.
	Stat(ctx context.Context, id ObjectID) (Object, error)
	// Open returns the current revision of a file and its content stream. The
	// caller must close Body.
	Open(ctx context.Context, req ReadRequest) (ReadResult, error)
	// Write creates or updates one file. It either applies the whole write or
	// returns an error without changing the destination.
	Write(ctx context.Context, req WriteRequest) (Object, error)
	// Delete removes a file or an empty folder.
	Delete(ctx context.Context, req DeleteRequest) error
}

// ChangeFeed is the optional interface for providers that advertise
// Capabilities.ChangeFeed.
type ChangeFeed interface {
	// CurrentCursor returns a cursor for the provider's current state. Call it
	// before a full listing, then replay Changes from that cursor after the
	// listing to catch anything that changed during enumeration.
	CurrentCursor(ctx context.Context) (Cursor, error)
	// Changes returns changes after cursor. An empty cursor is invalid; a
	// cursor that is no longer retained returns ErrCursorExpired.
	Changes(ctx context.Context, cursor Cursor, pageSize int) (ChangePage, error)
}

// ResumableUpload is the optional interface for providers that advertise
// Capabilities.ResumableUpload. The caller sends chunks in order and commits
// the session with FinishUpload. A session token is opaque; whether it
// survives a process restart is provider-specific, so callers must be able to
// restart the write from scratch when it does not.
type ResumableUpload interface {
	// BeginUpload validates the destination and starts a session.
	BeginUpload(ctx context.Context, req UploadRequest) (UploadSession, error)
	// UploadChunk appends chunk at session.Offset and returns the updated
	// session. A mismatched offset returns ErrInvalidRequest.
	UploadChunk(ctx context.Context, session UploadSession, chunk []byte) (UploadSession, error)
	// FinishUpload commits a complete session and returns the new object.
	FinishUpload(ctx context.Context, session UploadSession) (Object, error)
}

// ListRequest asks for one page of direct children.
type ListRequest struct {
	Parent   ObjectID
	Cursor   Cursor
	PageSize int
}

// Validate reports whether the request is well formed.
func (r ListRequest) Validate() error {
	if r.Parent == "" {
		return fmt.Errorf("%w: list needs a parent", ErrInvalidRequest)
	}
	if r.PageSize < 0 {
		return fmt.Errorf("%w: negative page size", ErrInvalidRequest)
	}
	return nil
}

// ListPage is one page of a listing. Next is empty only when the listing is
// complete; any error means the caller must discard the page and every earlier
// page from the same enumeration.
type ListPage struct {
	Objects []Object
	Next    Cursor
}

// ReadRequest asks for a file's current content.
type ReadRequest struct {
	ID ObjectID
}

// Validate reports whether the request is well formed.
func (r ReadRequest) Validate() error {
	if r.ID == "" {
		return fmt.Errorf("%w: read needs an object ID", ErrInvalidRequest)
	}
	return nil
}

// ReadResult carries the revision that was actually opened and its content.
// The caller must close Body.
type ReadResult struct {
	Object Object
	Body   io.ReadCloser
}

// Precondition is the safety check a write must enforce.
type Precondition uint8

const (
	// MustNotExist creates a new object. The adapter must not replace an
	// existing object, even when a sibling already uses the same name.
	MustNotExist Precondition = iota + 1
	// MustMatchRevision updates the object only when its current revision
	// equals Expected.
	MustMatchRevision
)

// UploadRequest describes a write without its content.
type UploadRequest struct {
	Parent       ObjectID
	Name         string
	ID           ObjectID
	Precondition Precondition
	Expected     Revision
	// Size is the expected content length in bytes, or -1 when unknown. The
	// zero value means an empty file; set -1 explicitly when the length is not
	// known.
	Size    int64
	ModTime time.Time
}

// Validate reports whether the request is well formed. Size may be -1 when the
// caller does not know it in advance; any other negative size is invalid.
func (r UploadRequest) Validate() error {
	if r.Parent == "" {
		return fmt.Errorf("%w: write needs a parent", ErrInvalidRequest)
	}
	if r.Size < -1 {
		return fmt.Errorf("%w: invalid size %d", ErrInvalidRequest, r.Size)
	}
	switch r.Precondition {
	case MustNotExist:
		if r.ID != "" {
			return fmt.Errorf("%w: create must not set an object ID", ErrInvalidRequest)
		}
		if r.Expected != "" {
			return fmt.Errorf("%w: create must not set an expected revision", ErrInvalidRequest)
		}
		if !ValidName(r.Name) {
			return fmt.Errorf("%w: invalid name %q", ErrInvalidRequest, r.Name)
		}
	case MustMatchRevision:
		if r.ID == "" {
			return fmt.Errorf("%w: update needs an object ID", ErrInvalidRequest)
		}
		if r.Expected == "" {
			return fmt.Errorf("%w: update needs an expected revision", ErrInvalidRequest)
		}
		if r.Name != "" && !ValidName(r.Name) {
			return fmt.Errorf("%w: invalid name %q", ErrInvalidRequest, r.Name)
		}
	default:
		return fmt.Errorf("%w: unknown precondition", ErrInvalidRequest)
	}
	return nil
}

// WriteRequest describes a whole-file write.
type WriteRequest struct {
	UploadRequest
	Content io.Reader
}

// Validate reports whether the request is well formed.
func (r WriteRequest) Validate() error {
	if err := r.UploadRequest.Validate(); err != nil {
		return err
	}
	if r.Content == nil {
		return fmt.Errorf("%w: write needs content", ErrInvalidRequest)
	}
	return nil
}

// DeleteRequest removes one file or empty folder. Expected is required so a
// stale caller cannot delete a newer revision.
type DeleteRequest struct {
	ID       ObjectID
	Expected Revision
}

// Validate reports whether the request is well formed.
func (r DeleteRequest) Validate() error {
	if r.ID == "" {
		return fmt.Errorf("%w: delete needs an object ID", ErrInvalidRequest)
	}
	if r.Expected == "" {
		return fmt.Errorf("%w: delete needs an expected revision", ErrInvalidRequest)
	}
	return nil
}

// UploadSession identifies an in-progress resumable upload. Offset is the
// number of bytes the provider has accepted so far.
type UploadSession struct {
	Token  string
	Offset int64
}

// Validate reports whether the session is well formed.
func (s UploadSession) Validate() error {
	if s.Token == "" {
		return fmt.Errorf("%w: upload session needs a token", ErrInvalidRequest)
	}
	if s.Offset < 0 {
		return fmt.Errorf("%w: negative upload offset", ErrInvalidRequest)
	}
	return nil
}

// ChangeKind is the kind of change a change feed reports.
type ChangeKind uint8

const (
	// ChangeUpsert reports an object that was created or updated. Object holds
	// its current state.
	ChangeUpsert ChangeKind = iota + 1
	// ChangeRemoved reports an object that is no longer visible. ID and Reason
	// are set.
	ChangeRemoved
)

// RemovalReason explains why an object left a listing or change feed.
type RemovalReason uint8

const (
	// RemovalUnknown means the provider cannot distinguish deletion from loss
	// of visibility. Treat the object as possibly still present.
	RemovalUnknown RemovalReason = iota
	// RemovalDeleted means the provider confirms the object no longer exists.
	RemovalDeleted
	// RemovalUnshared means the object may still exist but is outside this
	// connection's visibility.
	RemovalUnshared
	// RemovalMovedOut means the object moved outside the selected root.
	RemovalMovedOut
)

// Confirmed reports whether the provider confirmed that the object no longer
// exists. Only RemovalDeleted is a confirmed deletion.
func (r RemovalReason) Confirmed() bool { return r == RemovalDeleted }

// Change is one upsert or removal.
type Change struct {
	Kind   ChangeKind
	Object Object
	ID     ObjectID
	Reason RemovalReason
}

// ChangePage is one page of a change feed. Next is the cursor to pass to the
// next call; when there are no more changes it equals the input cursor.
type ChangePage struct {
	Changes []Change
	Next    Cursor
}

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

// ValidName reports whether name is a single path element. Names are display
// metadata, not paths: separators and NUL bytes are rejected so a name can
// never escape the selected root.
func ValidName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	return !strings.ContainsRune(name, 0)
}
