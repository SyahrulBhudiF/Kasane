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

import "strings"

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
