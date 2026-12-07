package drive

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// CurrentCursor returns a token for the current Drive change state.
func (a *Adapter) CurrentCursor(ctx context.Context) (storage.Cursor, error) {
	if !a.capabilities().ChangeFeed {
		return "", fmt.Errorf("%w: change feed disabled", storage.ErrUnsupported)
	}
	q := url.Values{}
	q.Set("supportsAllDrives", "true")
	if a.driveID != "" {
		q.Set("driveId", a.driveID)
	}
	var page startPageToken
	if err := a.getJSON(ctx, a.apiBase+"/changes/startPageToken?"+q.Encode(), &page); err != nil {
		return "", err
	}
	if page.StartPageToken == "" {
		return "", fmt.Errorf("%w: empty start page token", storage.ErrRetryable)
	}
	return storage.Cursor(page.StartPageToken), nil
}

// Changes returns the next page after cursor. Removed objects are classified
// as deleted, unshared, moved out, or unknown; unknown removals never become
// confirmed deletions.
func (a *Adapter) Changes(ctx context.Context, cursor storage.Cursor, pageSize int) (storage.ChangePage, error) {
	if !a.capabilities().ChangeFeed {
		return storage.ChangePage{}, fmt.Errorf("%w: change feed disabled", storage.ErrUnsupported)
	}
	if cursor == "" {
		return storage.ChangePage{}, fmt.Errorf("%w: empty cursor", storage.ErrCursorExpired)
	}
	if pageSize <= 0 {
		pageSize = a.pageSize
	}
	if pageSize > 1000 {
		pageSize = 1000
	}
	q := url.Values{}
	q.Set("pageToken", string(cursor))
	q.Set("pageSize", strconv.Itoa(pageSize))
	q.Set("includeRemoved", "true")
	q.Set("supportsAllDrives", "true")
	q.Set("fields", "nextPageToken,newStartPageToken,changes(changeType,fileId,removed,file("+fileFields+"))")
	if a.driveID != "" {
		q.Set("driveId", a.driveID)
		q.Set("includeItemsFromAllDrives", "true")
	} else {
		q.Set("restrictToMyDrive", "true")
	}
	var page changeList
	if err := a.getJSON(ctx, a.apiBase+"/changes?"+q.Encode(), &page); err != nil {
		if errors.Is(err, storage.ErrInvalidRequest) {
			return storage.ChangePage{}, fmt.Errorf("%w: invalid page token", storage.ErrCursorExpired)
		}
		return storage.ChangePage{}, err
	}
	out := make([]storage.Change, 0, len(page.Changes))
	for i := range page.Changes {
		change := &page.Changes[i]
		id := storage.ObjectID(change.FileID)
		if id == "" {
			continue
		}
		var changes []storage.Change
		var err error
		if change.Removed {
			changes, err = a.removedChange(ctx, id)
		} else {
			changes, err = a.upsertChange(ctx, change.File)
		}
		if err != nil {
			return storage.ChangePage{}, err
		}
		out = append(out, changes...)
	}
	next := cursor
	if page.NextPageToken != "" {
		next = storage.Cursor(page.NextPageToken)
	} else if page.NewStartPageToken != "" {
		next = storage.Cursor(page.NewStartPageToken)
	}
	return storage.ChangePage{Changes: out, Next: next}, nil
}

func (a *Adapter) upsertChange(ctx context.Context, file *fileResource) ([]storage.Change, error) {
	if file == nil || file.ID == "" {
		return nil, nil
	}
	id := storage.ObjectID(file.ID)
	if id == a.rootID {
		return nil, nil
	}
	if file.DriveID != "" {
		if a.driveID == "" || file.DriveID != a.driveID {
			return a.outsideChange(id)
		}
	}
	if file.Trashed {
		return a.removalChanges(id, storage.RemovalDeleted), nil
	}
	obj, err := a.mapFile(file)
	if err != nil {
		if errors.Is(err, storage.ErrUnsupported) {
			if a.isKnown(id) {
				return a.removalChanges(id, storage.RemovalUnknown), nil
			}
			return nil, nil
		}
		return nil, err
	}
	under, err := a.underRoot(ctx, file)
	if err != nil {
		return nil, err
	}
	if !under {
		return a.outsideChange(id)
	}
	a.remember(obj)
	return []storage.Change{{Kind: storage.ChangeUpsert, Object: obj}}, nil
}

func (a *Adapter) outsideChange(id storage.ObjectID) ([]storage.Change, error) {
	if !a.isKnown(id) {
		return nil, nil
	}
	return a.removalChanges(id, storage.RemovalMovedOut), nil
}

func (a *Adapter) removedChange(ctx context.Context, id storage.ObjectID) ([]storage.Change, error) {
	file, err := a.getFile(ctx, id)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		// Drive returns 404 for both missing files and lost read access.
		return a.removalChanges(id, storage.RemovalUnknown), nil
	case errors.Is(err, storage.ErrNotVisible):
		return a.removalChanges(id, storage.RemovalUnshared), nil
	case err != nil:
		return nil, err
	}
	if file.Trashed {
		return a.removalChanges(id, storage.RemovalDeleted), nil
	}
	if file.DriveID != "" && (a.driveID == "" || file.DriveID != a.driveID) {
		return a.outsideChange(id)
	}
	under, err := a.underRoot(ctx, file)
	if err != nil {
		return nil, err
	}
	if !under {
		return a.outsideChange(id)
	}
	// A removed change can also mean the object is still visible (for example
	// a permission or metadata change). Surface its current state as an upsert.
	obj, err := a.mapFile(file)
	if err != nil {
		if errors.Is(err, storage.ErrUnsupported) {
			if a.isKnown(id) {
				return a.removalChanges(id, storage.RemovalUnknown), nil
			}
			return nil, nil
		}
		return nil, err
	}
	a.remember(obj)
	return []storage.Change{{Kind: storage.ChangeUpsert, Object: obj}}, nil
}

// removalChanges returns a removal for id and every known descendant. A folder
// removal must clear the core's paths for the whole subtree, not only the
// folder object.
func (a *Adapter) removalChanges(id storage.ObjectID, reason storage.RemovalReason) []storage.Change {
	ids := a.takeKnownSubtree(id)
	if len(ids) == 0 {
		ids = []storage.ObjectID{id}
	}
	out := make([]storage.Change, 0, len(ids))
	for _, oid := range ids {
		out = append(out, storage.Change{Kind: storage.ChangeRemoved, ID: oid, Reason: reason})
	}
	return out
}

// takeKnownSubtree removes and returns id and known descendants from the
// observed set.
func (a *Adapter) takeKnownSubtree(id storage.ObjectID) []storage.ObjectID {
	a.mu.Lock()
	defer a.mu.Unlock()
	children := make(map[storage.ObjectID][]storage.ObjectID)
	for oid, parent := range a.known {
		children[parent] = append(children[parent], oid)
	}
	seen := make(map[storage.ObjectID]struct{})
	queue := []storage.ObjectID{id}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if _, ok := seen[cur]; ok {
			continue
		}
		seen[cur] = struct{}{}
		queue = append(queue, children[cur]...)
	}
	out := make([]storage.ObjectID, 0, len(seen))
	for oid := range seen {
		out = append(out, oid)
		delete(a.known, oid)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
