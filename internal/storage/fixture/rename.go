package fixture

import (
	"context"
	"fmt"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// Rename implements storage.Renamer for the deterministic adapter.
func (a *Adapter) Rename(ctx context.Context, req storage.RenameRequest) (storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, err
	}
	if req.ID == "" || !storage.ValidName(req.Name) {
		return storage.Object{}, fmt.Errorf("%w: rename needs an ID and a valid name", storage.ErrInvalidRequest)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.objects[req.ID]
	if !ok {
		return storage.Object{}, storage.ErrNotFound
	}
	if rec.object.Kind != storage.KindFile {
		return storage.Object{}, fmt.Errorf("%w: only files can be renamed", storage.ErrUnsupported)
	}
	if req.Expected != "" && rec.object.Revision != req.Expected {
		return storage.Object{}, storage.ErrStaleRevision
	}
	a.nextRev++
	rec.object.Name = req.Name
	rec.object.Revision = storage.Revision(fmt.Sprintf("rev-%d", a.nextRev))
	rec.object.ModTime = a.clock()
	a.objects[req.ID] = rec
	a.appendChangeLocked(storage.Change{Kind: storage.ChangeUpsert, Object: rec.object})
	return rec.object, nil
}
