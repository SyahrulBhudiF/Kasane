package storage

import (
	"fmt"
	"io"
	"time"
)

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
