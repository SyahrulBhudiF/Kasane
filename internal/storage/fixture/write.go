package fixture

import (
	"context"
	"crypto/md5"
	"fmt"
	"io"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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
			MD5:      fmt.Sprintf("%x", md5.Sum(content)),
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
		obj.MD5 = fmt.Sprintf("%x", md5.Sum(content))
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
