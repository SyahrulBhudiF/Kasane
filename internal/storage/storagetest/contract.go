// Package storagetest provides the behavioral contract every storage adapter
// must pass. Run the same suite against a new adapter's test harness so
// pagination, revision checks, removal reasons, change replay, and capability
// differences behave the same way.
package storagetest

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

type Harness interface {
	storage.Provider
	// Reset clears all state and restores the capabilities the adapter was
	// created with.
	Reset()
	// Create adds an object without a write precondition and records an
	// upsert change. An empty name is generated.
	Create(ctx context.Context, parent storage.ObjectID, name string, kind storage.ObjectKind, content []byte) (storage.Object, error)
	// Remove makes a test-only removal with an explicit reason.
	Remove(ctx context.Context, id storage.ObjectID, reason storage.RemovalReason) error
	// SetCapabilities changes what the adapter advertises and enforces.
	SetCapabilities(storage.Capabilities)
	// FailNext makes the next call to op return err.
	FailNext(op storage.Op, err error)
	// InterruptRead makes the next Open fail after n bytes.
	InterruptRead(n int, err error)
	// ExpireBefore makes cursors older than cursor return ErrCursorExpired.
	ExpireBefore(cursor storage.Cursor) error
}

// Run exercises the storage contract. Subtests run sequentially and reset the
// harness before each scenario. A provider that sets UniqueNames is tested for
// rejecting a duplicate create rather than producing a second sibling.
func Run(t *testing.T, h Harness) {
	t.Helper()
	t.Run("root", func(t *testing.T) { testRoot(t, h) })
	t.Run("listing", func(t *testing.T) { testListing(t, h) })
	t.Run("duplicate names", func(t *testing.T) { testDuplicateNames(t, h) })
	t.Run("read", func(t *testing.T) { testRead(t, h) })
	t.Run("interrupted read", func(t *testing.T) { testInterruptedRead(t, h) })
	t.Run("interrupted listing", func(t *testing.T) { testInterruptedListing(t, h) })
	t.Run("write preconditions", func(t *testing.T) { testWritePreconditions(t, h) })
	t.Run("delete preconditions", func(t *testing.T) { testDeletePreconditions(t, h) })
	t.Run("removal reasons", func(t *testing.T) { testRemovalReasons(t, h) })
	t.Run("error taxonomy", func(t *testing.T) { testErrors(t, h) })
	t.Run("changes", func(t *testing.T) { testChanges(t, h) })
	t.Run("resumable upload", func(t *testing.T) { testResumable(t, h) })
	t.Run("concurrent use", func(t *testing.T) { testConcurrent(t, h) })
}

func fresh(t *testing.T, h Harness) storage.Root {
	t.Helper()
	h.Reset()
	root, err := h.Root(context.Background())
	if err != nil {
		t.Fatalf("Root after reset: %v", err)
	}
	if root.ID == "" {
		t.Fatal("root ID is empty")
	}
	return root
}

func feed(t *testing.T, h Harness) storage.ChangeFeed {
	t.Helper()
	f, ok := h.(storage.ChangeFeed)
	if !ok {
		t.Fatal("provider advertises ChangeFeed but does not implement it")
	}
	return f
}

func resumable(t *testing.T, h Harness) storage.ResumableUpload {
	t.Helper()
	r, ok := h.(storage.ResumableUpload)
	if !ok {
		t.Fatal("provider advertises ResumableUpload but does not implement it")
	}
	return r
}

func collect(ctx context.Context, p storage.Provider, parent storage.ObjectID, pageSize int) ([]storage.Object, error) {
	var all []storage.Object
	var cursor storage.Cursor
	for {
		page, err := p.List(ctx, storage.ListRequest{Parent: parent, Cursor: cursor, PageSize: pageSize})
		if err != nil {
			return nil, err
		}
		all = append(all, page.Objects...)
		if page.Next == "" {
			return all, nil
		}
		cursor = page.Next
		if len(all) > 10000 {
			return nil, errors.New("listing did not terminate")
		}
	}
}

func collectChanges(ctx context.Context, f storage.ChangeFeed, cursor storage.Cursor) ([]storage.Change, error) {
	var all []storage.Change
	for {
		page, err := f.Changes(ctx, cursor, 0)
		if err != nil {
			return nil, err
		}
		all = append(all, page.Changes...)
		if len(page.Changes) == 0 && page.Next == cursor {
			return all, nil
		}
		if page.Next == "" {
			return nil, errors.New("change page has an empty Next")
		}
		cursor = page.Next
		if len(all) > 1000 {
			return nil, errors.New("change feed did not terminate")
		}
	}
}

type changeKey struct {
	kind     storage.ChangeKind
	id       storage.ObjectID
	revision storage.Revision
	reason   storage.RemovalReason
}

func changeKeys(changes []storage.Change) []changeKey {
	keys := make([]changeKey, len(changes))
	for i, change := range changes {
		id := change.ID
		if change.Kind == storage.ChangeUpsert {
			id = change.Object.ID
		}
		keys[i] = changeKey{
			kind:     change.Kind,
			id:       id,
			revision: change.Object.Revision,
			reason:   change.Reason,
		}
	}
	return keys
}

func assertContent(t *testing.T, p storage.Provider, id storage.ObjectID, want string) {
	t.Helper()
	result, err := p.Open(context.Background(), storage.ReadRequest{ID: id})
	if err != nil {
		t.Fatalf("Open %s: %v", id, err)
	}
	defer result.Body.Close()
	got, err := io.ReadAll(result.Body)
	if err != nil {
		t.Fatalf("read %s: %v", id, err)
	}
	if string(got) != want {
		t.Errorf("content of %s = %q, want %q", id, got, want)
	}
}
