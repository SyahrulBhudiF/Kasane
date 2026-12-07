package fixture

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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
