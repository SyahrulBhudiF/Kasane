package fixture

import (
	"context"
	"fmt"
	"strconv"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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

func (a *Adapter) appendChangeLocked(c storage.Change) {
	a.changes = append(a.changes, c)
	a.cursor++
}
