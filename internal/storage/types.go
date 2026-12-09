package storage

import "time"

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
	// MD5 is the provider's content checksum when it exposes one. It is only
	// an optimization for comparing bytes; empty means unavailable.
	MD5 string
}

// Capabilities describes what an adapter can enforce. The zero value is a
// read-only provider: it can list, stat, and read, but every write and delete
// returns ErrUnsupported.
type Capabilities struct {
	// ChangeFeed reports whether the adapter implements ChangeFeed.
	ChangeFeed bool
	// ResumableUpload reports whether the adapter implements ResumableUpload.
	ResumableUpload bool
	// FolderCreate reports whether the adapter implements FolderCreator.
	FolderCreate bool
	// ConditionalUpdate reports whether Write can enforce MustMatchRevision.
	// When false, updates return ErrUnsupported.
	ConditionalUpdate bool
	// ConditionalDelete reports whether Delete can enforce its revision
	// precondition. When false, deletes return ErrUnsupported.
	ConditionalDelete bool
	// UniqueNames reports that sibling names are unique on this provider. A
	// create whose name already exists must fail instead of creating a second
	// object with the same display name. WebDAV resource paths have this
	// property; Drive does not.
	UniqueNames bool
}

// Root is the connection-scoped folder a provider exposes.
type Root struct {
	Connection   ConnectionID
	ID           ObjectID
	Name         string
	Capabilities Capabilities
}
