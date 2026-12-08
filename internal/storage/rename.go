package storage

import "context"

// RenameRequest changes an object's display name without replacing its
// content. Expected is optional; an adapter that can check it returns
// ErrStaleRevision when the object changed since the caller observed it.
type RenameRequest struct {
	ID       ObjectID
	Name     string
	Expected Revision
}

// Renamer is the optional interface for providers that can rename an existing
// object by ID. It is separate from Provider so a provider that cannot rename
// keeps the ordinary create-only contract.
type Renamer interface {
	Rename(ctx context.Context, req RenameRequest) (Object, error)
}
