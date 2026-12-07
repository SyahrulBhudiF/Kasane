// Package fixture provides a deterministic in-memory storage adapter for
// tests. It implements the storage.Provider contract plus optional change-feed
// and resumable-upload capabilities, with controls for paging, revisions,
// removals, interruptions, and capability differences.
package fixture

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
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

// FailNext makes the next call to op return err. A nil err is ignored.
func (a *Adapter) FailNext(op storage.Op, err error) {
	if err == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.faults[op] = append(a.faults[op], err)
}

// InterruptRead makes the next Open return a body that fails after after
// bytes. A nil err defaults to storage.ErrRetryable.
func (a *Adapter) InterruptRead(after int, err error) {
	if after < 0 {
		after = 0
	}
	if err == nil {
		err = storage.ErrRetryable
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.readFault = &readFault{after: after, err: err}
}

// ExpireBefore makes cursors older than cursor return ErrCursorExpired. The
// current cursor remains valid.
func (a *Adapter) ExpireBefore(cursor storage.Cursor) error {
	n, err := strconv.ParseUint(string(cursor), 10, 64)
	if err != nil {
		return fmt.Errorf("%w: invalid cursor %q", storage.ErrInvalidRequest, cursor)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if n > a.cursor {
		return fmt.Errorf("%w: cursor %q is ahead of the feed", storage.ErrInvalidRequest, cursor)
	}
	a.expireAt = n + 1
	return nil
}

// Root implements storage.Provider.
func (a *Adapter) Root(ctx context.Context) (storage.Root, error) {
	if err := ctx.Err(); err != nil {
		return storage.Root{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.takeFaultLocked(storage.OpRoot); err != nil {
		return storage.Root{}, err
	}
	root := a.root
	root.Capabilities = a.caps
	return root, nil
}

// List implements storage.Provider.
func (a *Adapter) List(ctx context.Context, req storage.ListRequest) (storage.ListPage, error) {
	if err := ctx.Err(); err != nil {
		return storage.ListPage{}, err
	}
	if err := req.Validate(); err != nil {
		return storage.ListPage{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.takeFaultLocked(storage.OpList); err != nil {
		return storage.ListPage{}, err
	}
	parent, ok := a.objects[req.Parent]
	if !ok {
		if _, hidden := a.hidden[req.Parent]; hidden {
			return storage.ListPage{}, storage.ErrNotVisible
		}
		return storage.ListPage{}, storage.ErrNotFound
	}
	if parent.object.Kind != storage.KindFolder {
		return storage.ListPage{}, fmt.Errorf("%w: parent is not a folder", storage.ErrInvalidRequest)
	}

	children := make([]storage.Object, 0)
	for _, id := range a.order {
		rec := a.objects[id]
		if rec.object.Parent == req.Parent && id != req.Parent {
			children = append(children, rec.object)
		}
	}

	start := 0
	if req.Cursor != "" {
		n, err := strconv.Atoi(string(req.Cursor))
		if err != nil || n < 0 || n > len(children) {
			return storage.ListPage{}, fmt.Errorf("%w: invalid listing cursor", storage.ErrInvalidRequest)
		}
		start = n
	}
	size := req.PageSize
	if size == 0 {
		size = a.pageSize
	}
	end := start + size
	if end > len(children) {
		end = len(children)
	}
	page := storage.ListPage{Objects: append([]storage.Object(nil), children[start:end]...)}
	if end < len(children) {
		page.Next = storage.Cursor(strconv.Itoa(end))
	}
	return page, nil
}

// Stat implements storage.Provider.
func (a *Adapter) Stat(ctx context.Context, id storage.ObjectID) (storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.takeFaultLocked(storage.OpStat); err != nil {
		return storage.Object{}, err
	}
	if rec, ok := a.objects[id]; ok {
		return rec.object, nil
	}
	if _, ok := a.hidden[id]; ok {
		return storage.Object{}, storage.ErrNotVisible
	}
	return storage.Object{}, storage.ErrNotFound
}

// Open implements storage.Provider.
func (a *Adapter) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	if err := ctx.Err(); err != nil {
		return storage.ReadResult{}, err
	}
	if err := req.Validate(); err != nil {
		return storage.ReadResult{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.takeFaultLocked(storage.OpOpen); err != nil {
		return storage.ReadResult{}, err
	}
	rec, ok := a.objects[req.ID]
	if !ok {
		if _, hidden := a.hidden[req.ID]; hidden {
			return storage.ReadResult{}, storage.ErrNotVisible
		}
		return storage.ReadResult{}, storage.ErrNotFound
	}
	if rec.object.Kind != storage.KindFile {
		return storage.ReadResult{}, fmt.Errorf("%w: cannot read a folder", storage.ErrInvalidRequest)
	}
	var body io.ReadCloser = io.NopCloser(bytes.NewReader(rec.content))
	if a.readFault != nil {
		f := a.readFault
		a.readFault = nil
		body = &faultReader{r: bytes.NewReader(rec.content), after: f.after, err: f.err}
	}
	return storage.ReadResult{Object: rec.object, Body: body}, nil
}

// Write implements storage.Provider.
func (a *Adapter) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, err
	}
	if err := req.Validate(); err != nil {
		return storage.Object{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.takeFaultLocked(storage.OpWrite); err != nil {
		return storage.Object{}, err
	}
	content, err := io.ReadAll(req.Content)
	if err != nil {
		return storage.Object{}, fmt.Errorf("storage: read content: %w", err)
	}
	if req.Size >= 0 && int64(len(content)) != req.Size {
		return storage.Object{}, fmt.Errorf("%w: content is %d bytes, expected %d", storage.ErrInvalidRequest, len(content), req.Size)
	}
	return a.writeLocked(req.UploadRequest, content)
}

func (a *Adapter) writeLocked(req storage.UploadRequest, content []byte) (storage.Object, error) {
	switch req.Precondition {
	case storage.MustNotExist:
		if _, err := a.folderLocked(req.Parent); err != nil {
			return storage.Object{}, err
		}
		a.nextID++
		a.nextRev++
		obj := storage.Object{
			ID:       storage.ObjectID(fmt.Sprintf("obj-%d", a.nextID)),
			Parent:   req.Parent,
			Name:     req.Name,
			Kind:     storage.KindFile,
			Revision: storage.Revision(fmt.Sprintf("rev-%d", a.nextRev)),
			Size:     int64(len(content)),
			ModTime:  a.modTime(req.ModTime),
		}
		a.objects[obj.ID] = record{object: obj, content: append([]byte(nil), content...)}
		a.order = append(a.order, obj.ID)
		a.appendChangeLocked(storage.Change{Kind: storage.ChangeUpsert, Object: obj})
		return obj, nil

	case storage.MustMatchRevision:
		if !a.caps.ConditionalUpdate {
			return storage.Object{}, storage.ErrUnsupported
		}
		rec, ok := a.objects[req.ID]
		if !ok {
			if _, hidden := a.hidden[req.ID]; hidden {
				return storage.Object{}, storage.ErrNotVisible
			}
			return storage.Object{}, storage.ErrNotFound
		}
		if rec.object.Kind != storage.KindFile {
			return storage.Object{}, fmt.Errorf("%w: cannot write a folder", storage.ErrInvalidRequest)
		}
		if rec.object.Revision != req.Expected {
			return storage.Object{}, storage.ErrStaleRevision
		}
		if req.Name != "" && req.Name != rec.object.Name {
			return storage.Object{}, fmt.Errorf("%w: write cannot rename", storage.ErrInvalidRequest)
		}
		a.nextRev++
		obj := rec.object
		obj.Revision = storage.Revision(fmt.Sprintf("rev-%d", a.nextRev))
		obj.Size = int64(len(content))
		obj.ModTime = a.modTime(req.ModTime)
		a.objects[req.ID] = record{object: obj, content: append([]byte(nil), content...)}
		a.appendChangeLocked(storage.Change{Kind: storage.ChangeUpsert, Object: obj})
		return obj, nil

	default:
		return storage.Object{}, fmt.Errorf("%w: unknown precondition", storage.ErrInvalidRequest)
	}
}

// Delete implements storage.Provider.
func (a *Adapter) Delete(ctx context.Context, req storage.DeleteRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := req.Validate(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if req.ID == a.root.ID {
		return fmt.Errorf("%w: cannot delete the root", storage.ErrInvalidRequest)
	}
	if err := a.takeFaultLocked(storage.OpDelete); err != nil {
		return err
	}
	if !a.caps.ConditionalDelete {
		return storage.ErrUnsupported
	}
	rec, ok := a.objects[req.ID]
	if !ok {
		if _, hidden := a.hidden[req.ID]; hidden {
			return storage.ErrNotVisible
		}
		return storage.ErrNotFound
	}
	if rec.object.Revision != req.Expected {
		return storage.ErrStaleRevision
	}
	if rec.object.Kind == storage.KindFolder {
		for _, id := range a.order {
			if a.objects[id].object.Parent == req.ID {
				return storage.ErrNotEmpty
			}
		}
	}
	delete(a.objects, req.ID)
	a.removeOrderLocked(req.ID)
	a.appendChangeLocked(storage.Change{Kind: storage.ChangeRemoved, ID: req.ID, Reason: storage.RemovalDeleted})
	return nil
}

// CurrentCursor implements storage.ChangeFeed.
func (a *Adapter) CurrentCursor(ctx context.Context) (storage.Cursor, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.ChangeFeed {
		return "", storage.ErrUnsupported
	}
	if err := a.takeFaultLocked(storage.OpCurrentCursor); err != nil {
		return "", err
	}
	return storage.Cursor(strconv.FormatUint(a.cursor, 10)), nil
}

// Changes implements storage.ChangeFeed.
func (a *Adapter) Changes(ctx context.Context, cursor storage.Cursor, pageSize int) (storage.ChangePage, error) {
	if err := ctx.Err(); err != nil {
		return storage.ChangePage{}, err
	}
	if pageSize < 0 {
		return storage.ChangePage{}, fmt.Errorf("%w: negative page size", storage.ErrInvalidRequest)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.ChangeFeed {
		return storage.ChangePage{}, storage.ErrUnsupported
	}
	if err := a.takeFaultLocked(storage.OpChanges); err != nil {
		return storage.ChangePage{}, err
	}
	if cursor == "" {
		return storage.ChangePage{}, fmt.Errorf("%w: empty cursor", storage.ErrCursorExpired)
	}
	n, err := strconv.ParseUint(string(cursor), 10, 64)
	if err != nil || n > a.cursor || (n < a.expireAt && n != a.cursor) {
		return storage.ChangePage{}, storage.ErrCursorExpired
	}
	size := pageSize
	if size == 0 {
		size = a.pageSize
	}
	start := int(n)
	end := start + size
	if end > len(a.changes) {
		end = len(a.changes)
	}
	page := storage.ChangePage{Changes: append([]storage.Change(nil), a.changes[start:end]...)}
	page.Next = storage.Cursor(strconv.FormatUint(uint64(end), 10))
	return page, nil
}

// BeginUpload implements storage.ResumableUpload.
func (a *Adapter) BeginUpload(ctx context.Context, req storage.UploadRequest) (storage.UploadSession, error) {
	if err := ctx.Err(); err != nil {
		return storage.UploadSession{}, err
	}
	if err := req.Validate(); err != nil {
		return storage.UploadSession{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.ResumableUpload {
		return storage.UploadSession{}, storage.ErrUnsupported
	}
	if err := a.takeFaultLocked(storage.OpBeginUpload); err != nil {
		return storage.UploadSession{}, err
	}
	if _, err := a.folderLocked(req.Parent); err != nil {
		return storage.UploadSession{}, err
	}
	if req.Precondition == storage.MustMatchRevision {
		if !a.caps.ConditionalUpdate {
			return storage.UploadSession{}, storage.ErrUnsupported
		}
		rec, ok := a.objects[req.ID]
		if !ok {
			if _, hidden := a.hidden[req.ID]; hidden {
				return storage.UploadSession{}, storage.ErrNotVisible
			}
			return storage.UploadSession{}, storage.ErrNotFound
		}
		if rec.object.Kind != storage.KindFile {
			return storage.UploadSession{}, fmt.Errorf("%w: cannot write a folder", storage.ErrInvalidRequest)
		}
		if rec.object.Revision != req.Expected {
			return storage.UploadSession{}, storage.ErrStaleRevision
		}
	}
	a.nextUpload++
	token := fmt.Sprintf("upload-%d", a.nextUpload)
	a.uploads[token] = &upload{req: req}
	return storage.UploadSession{Token: token}, nil
}

// UploadChunk implements storage.ResumableUpload.
func (a *Adapter) UploadChunk(ctx context.Context, session storage.UploadSession, chunk []byte) (storage.UploadSession, error) {
	if err := ctx.Err(); err != nil {
		return storage.UploadSession{}, err
	}
	if err := session.Validate(); err != nil {
		return storage.UploadSession{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.ResumableUpload {
		return storage.UploadSession{}, storage.ErrUnsupported
	}
	if err := a.takeFaultLocked(storage.OpUploadChunk); err != nil {
		return storage.UploadSession{}, err
	}
	up, ok := a.uploads[session.Token]
	if !ok {
		return storage.UploadSession{}, fmt.Errorf("%w: unknown upload session", storage.ErrInvalidRequest)
	}
	if session.Offset != up.offset {
		return storage.UploadSession{}, fmt.Errorf("%w: offset %d, want %d", storage.ErrInvalidRequest, session.Offset, up.offset)
	}
	if up.req.Size >= 0 && up.offset+int64(len(chunk)) > up.req.Size {
		return storage.UploadSession{}, fmt.Errorf("%w: too much content", storage.ErrInvalidRequest)
	}
	_, _ = up.content.Write(chunk)
	up.offset += int64(len(chunk))
	return storage.UploadSession{Token: session.Token, Offset: up.offset}, nil
}

// FinishUpload implements storage.ResumableUpload.
func (a *Adapter) FinishUpload(ctx context.Context, session storage.UploadSession) (storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, err
	}
	if err := session.Validate(); err != nil {
		return storage.Object{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.ResumableUpload {
		return storage.Object{}, storage.ErrUnsupported
	}
	if err := a.takeFaultLocked(storage.OpFinishUpload); err != nil {
		return storage.Object{}, err
	}
	up, ok := a.uploads[session.Token]
	if !ok {
		return storage.Object{}, fmt.Errorf("%w: unknown upload session", storage.ErrInvalidRequest)
	}
	if session.Offset != up.offset {
		return storage.Object{}, fmt.Errorf("%w: offset %d, want %d", storage.ErrInvalidRequest, session.Offset, up.offset)
	}
	if up.req.Size >= 0 && up.offset != up.req.Size {
		return storage.Object{}, fmt.Errorf("%w: incomplete upload", storage.ErrInvalidRequest)
	}
	obj, err := a.writeLocked(up.req, up.content.Bytes())
	if err != nil {
		delete(a.uploads, session.Token)
		return storage.Object{}, err
	}
	delete(a.uploads, session.Token)
	return obj, nil
}

// Create adds an object and records an upsert change. It bypasses write
// preconditions and is intended for test setup. An empty name is generated.
func (a *Adapter) Create(ctx context.Context, parent storage.ObjectID, name string, kind storage.ObjectKind, content []byte) (storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.folderLocked(parent); err != nil {
		return storage.Object{}, err
	}
	if kind == 0 {
		if content == nil {
			kind = storage.KindFolder
		} else {
			kind = storage.KindFile
		}
	}
	if kind != storage.KindFile && kind != storage.KindFolder {
		return storage.Object{}, fmt.Errorf("%w: unknown object kind", storage.ErrInvalidRequest)
	}
	if kind == storage.KindFolder && len(content) > 0 {
		return storage.Object{}, fmt.Errorf("%w: a folder cannot have content", storage.ErrInvalidRequest)
	}
	if name != "" && !storage.ValidName(name) {
		return storage.Object{}, fmt.Errorf("%w: invalid name %q", storage.ErrInvalidRequest, name)
	}
	a.nextID++
	a.nextRev++
	id := storage.ObjectID(fmt.Sprintf("obj-%d", a.nextID))
	if name == "" {
		name = string(id)
	}
	obj := storage.Object{
		ID:       id,
		Parent:   parent,
		Name:     name,
		Kind:     kind,
		Revision: storage.Revision(fmt.Sprintf("rev-%d", a.nextRev)),
		Size:     int64(len(content)),
		ModTime:  a.clock(),
	}
	a.objects[id] = record{object: obj, content: append([]byte(nil), content...)}
	a.order = append(a.order, id)
	a.appendChangeLocked(storage.Change{Kind: storage.ChangeUpsert, Object: obj})
	return obj, nil
}

// Remove makes a test-only removal and records it in the change feed. Only
// RemovalDeleted removes the object; every other reason hides it so Stat and
// Open return ErrNotVisible.
func (a *Adapter) Remove(ctx context.Context, id storage.ObjectID, reason storage.RemovalReason) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.objects[id]
	if !ok {
		if _, hidden := a.hidden[id]; hidden {
			return storage.ErrNotVisible
		}
		return storage.ErrNotFound
	}
	if rec.object.Kind == storage.KindFolder {
		for _, child := range a.order {
			if a.objects[child].object.Parent == id {
				return storage.ErrNotEmpty
			}
		}
	}
	delete(a.objects, id)
	a.removeOrderLocked(id)
	if reason != storage.RemovalDeleted {
		a.hidden[id] = rec
	}
	a.appendChangeLocked(storage.Change{Kind: storage.ChangeRemoved, ID: id, Reason: reason})
	return nil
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

func (a *Adapter) appendChangeLocked(c storage.Change) {
	a.changes = append(a.changes, c)
	a.cursor++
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

type faultReader struct {
	r     io.Reader
	after int
	err   error
	read  int
}

func (r *faultReader) Read(p []byte) (int, error) {
	if r.read >= r.after {
		return 0, r.err
	}
	remaining := r.after - r.read
	if len(p) > remaining {
		p = p[:remaining]
	}
	n, err := r.r.Read(p)
	r.read += n
	if err != nil {
		return n, err
	}
	if r.read >= r.after {
		return n, r.err
	}
	return n, nil
}

func (r *faultReader) Close() error { return nil }
