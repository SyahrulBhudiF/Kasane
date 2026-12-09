package fixture

import (
	"context"
	"fmt"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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

// ReserveFolderID returns an unused ID for an idempotent folder create.
func (a *Adapter) ReserveFolderID(ctx context.Context) (storage.ObjectID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.FolderCreate {
		return "", storage.ErrUnsupported
	}
	a.nextID++
	return storage.ObjectID(fmt.Sprintf("obj-%d", a.nextID)), nil
}

// CreateFolder uses the reserved ID and validates a repeated create.
func (a *Adapter) CreateFolder(ctx context.Context, parent, id storage.ObjectID, name string) (storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, err
	}
	if parent == "" || id == "" || !storage.ValidName(name) {
		return storage.Object{}, storage.ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.FolderCreate {
		return storage.Object{}, storage.ErrUnsupported
	}
	if _, err := a.folderLocked(parent); err != nil {
		return storage.Object{}, err
	}
	if rec, ok := a.objects[id]; ok {
		if rec.object.Parent != parent || rec.object.Name != name || rec.object.Kind != storage.KindFolder {
			return storage.Object{}, storage.ErrStaleRevision
		}
		return rec.object, nil
	}
	if _, hidden := a.hidden[id]; hidden {
		return storage.Object{}, storage.ErrNotVisible
	}
	a.nextRev++
	obj := storage.Object{ID: id, Parent: parent, Name: name, Kind: storage.KindFolder,
		Revision: storage.Revision(fmt.Sprintf("rev-%d", a.nextRev)), ModTime: a.clock()}
	a.objects[id] = record{object: obj}
	a.order = append(a.order, id)
	a.appendChangeLocked(storage.Change{Kind: storage.ChangeUpsert, Object: obj})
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
