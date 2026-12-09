// Package fixture provides a deterministic in-memory storage adapter for
// tests. It implements the storage.Provider contract plus optional change-feed
// and resumable-upload capabilities, with controls for paging, revisions,
// removals, interruptions, and capability differences.
package fixture

import (
	"bytes"
	"fmt"
	"sync"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// Options configures a fixture adapter. The zero Capabilities is a read-only
// adapter; use FullCapabilities for the complete contract.
type Options struct {
	Connection   storage.ConnectionID
	RootName     string
	PageSize     int
	Capabilities storage.Capabilities
	Clock        func() time.Time
}

// FullCapabilities returns every optional capability.
func FullCapabilities() storage.Capabilities {
	return storage.Capabilities{
		ChangeFeed:        true,
		ResumableUpload:   true,
		FolderCreate:      true,
		ConditionalUpdate: true,
		ConditionalDelete: true,
	}
}

// MinimalCapabilities returns a read-only adapter: listing, stat, and read
// work; every write and delete returns storage.ErrUnsupported.
func MinimalCapabilities() storage.Capabilities {
	return storage.Capabilities{}
}

// Adapter is a deterministic storage.Provider for tests.
type Adapter struct {
	mu sync.Mutex

	connection  storage.ConnectionID
	rootName    string
	pageSize    int
	clock       func() time.Time
	initialCaps storage.Capabilities
	caps        storage.Capabilities
	root        storage.Root

	objects map[storage.ObjectID]record
	hidden  map[storage.ObjectID]record
	order   []storage.ObjectID

	changes  []storage.Change
	cursor   uint64
	expireAt uint64
	nextID   uint64
	nextRev  uint64

	faults    map[storage.Op][]error
	readFault *readFault

	uploads    map[string]*upload
	nextUpload uint64
}

type record struct {
	object  storage.Object
	content []byte
}

type readFault struct {
	after int
	err   error
}

type upload struct {
	req     storage.UploadRequest
	content bytes.Buffer
	offset  int64
}

// New returns an empty adapter with one root folder.
func New(opts Options) *Adapter {
	if opts.Connection == "" {
		opts.Connection = "fixture-connection"
	}
	if opts.RootName == "" {
		opts.RootName = "Fixture Drive"
	}
	if opts.PageSize <= 0 {
		opts.PageSize = 2
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	a := &Adapter{
		connection:  opts.Connection,
		rootName:    opts.RootName,
		pageSize:    opts.PageSize,
		clock:       opts.Clock,
		initialCaps: opts.Capabilities,
	}
	a.resetLocked()
	return a
}

// Reset clears all objects, changes, faults, and sessions, and restores the
// capabilities the adapter was created with.
func (a *Adapter) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.resetLocked()
}

func (a *Adapter) resetLocked() {
	a.caps = a.initialCaps
	a.objects = make(map[storage.ObjectID]record)
	a.hidden = make(map[storage.ObjectID]record)
	a.order = nil
	a.changes = nil
	a.cursor = 0
	a.expireAt = 0
	a.nextID = 0
	a.nextRev = 0
	a.nextUpload = 0
	a.faults = make(map[storage.Op][]error)
	a.readFault = nil
	a.uploads = make(map[string]*upload)

	root := storage.Object{
		ID:       "root",
		Name:     a.rootName,
		Kind:     storage.KindFolder,
		Revision: "root-0",
		ModTime:  a.clock(),
	}
	a.root = storage.Root{
		Connection: a.connection,
		ID:         root.ID,
		Name:       root.Name,
	}
	a.objects[root.ID] = record{object: root}
	a.order = append(a.order, root.ID)
}

// SetCapabilities changes what the adapter advertises and enforces. Reset
// restores the capabilities passed to New.
func (a *Adapter) SetCapabilities(c storage.Capabilities) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.caps = c
}

func (a *Adapter) folderLocked(id storage.ObjectID) (storage.Object, error) {
	rec, ok := a.objects[id]
	if !ok {
		if _, hidden := a.hidden[id]; hidden {
			return storage.Object{}, storage.ErrNotVisible
		}
		return storage.Object{}, storage.ErrNotFound
	}
	if rec.object.Kind != storage.KindFolder {
		return storage.Object{}, fmt.Errorf("%w: parent is not a folder", storage.ErrInvalidRequest)
	}
	return rec.object, nil
}

func (a *Adapter) removeOrderLocked(id storage.ObjectID) {
	for i, oid := range a.order {
		if oid == id {
			a.order = append(a.order[:i], a.order[i+1:]...)
			return
		}
	}
}

func (a *Adapter) takeFaultLocked(op storage.Op) error {
	errs := a.faults[op]
	if len(errs) == 0 {
		return nil
	}
	err := errs[0]
	a.faults[op] = errs[1:]
	return err
}

func (a *Adapter) modTime(hint time.Time) time.Time {
	if !hint.IsZero() {
		return hint
	}
	return a.clock()
}
