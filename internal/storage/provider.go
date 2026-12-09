package storage

import "context"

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

// FolderCreator creates folders with a provider-reserved ID. Reusing an ID
// must never create a second object, including after an uncertain response.
type FolderCreator interface {
	ReserveFolderID(ctx context.Context) (ObjectID, error)
	CreateFolder(ctx context.Context, parent, id ObjectID, name string) (Object, error)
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
