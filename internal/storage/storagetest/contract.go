// Package storagetest provides the behavioral contract every storage adapter
// must pass. Run the same suite against a new adapter's test harness so
// pagination, revision checks, removal reasons, change replay, and capability
// differences behave the same way.
package storagetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// Harness is a provider plus deterministic test controls. Adapters implement
// it around their fixture server; the fixture package implements it directly.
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
// harness before each scenario.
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

func testRoot(t *testing.T, h Harness) {
	root := fresh(t, h)
	if root.Connection == "" {
		t.Error("connection ID is empty")
	}
	if root.Name == "" {
		t.Error("root name is empty")
	}
	if root.Capabilities.ChangeFeed {
		if _, ok := h.(storage.ChangeFeed); !ok {
			t.Error("advertises ChangeFeed without implementing it")
		}
	}
	if root.Capabilities.ResumableUpload {
		if _, ok := h.(storage.ResumableUpload); !ok {
			t.Error("advertises ResumableUpload without implementing it")
		}
	}

	h.SetCapabilities(storage.Capabilities{ChangeFeed: true})
	changed, err := h.Root(context.Background())
	if err != nil {
		t.Fatalf("Root after SetCapabilities: %v", err)
	}
	if !changed.Capabilities.ChangeFeed {
		t.Error("Root does not reflect SetCapabilities")
	}

	h.FailNext(storage.OpRoot, storage.ErrAuthRequired)
	if _, err := h.Root(context.Background()); !errors.Is(err, storage.ErrAuthRequired) {
		t.Errorf("Root error = %v, want ErrAuthRequired", err)
	}
	h.Reset()
}

func testListing(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		if _, err := h.Create(ctx, root.ID, name, storage.KindFile, []byte(name)); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
	}

	objects, err := collect(ctx, h, root.ID, 2)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(objects) != 5 {
		t.Fatalf("listed %d objects, want 5", len(objects))
	}
	seen := make(map[storage.ObjectID]bool, len(objects))
	for _, obj := range objects {
		if seen[obj.ID] {
			t.Errorf("duplicate object %q in listing", obj.ID)
		}
		seen[obj.ID] = true
	}

	page, err := h.List(ctx, storage.ListRequest{Parent: root.ID, PageSize: 2})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page.Objects) != 2 {
		t.Errorf("page has %d objects, want 2", len(page.Objects))
	}
	if page.Next == "" {
		t.Error("first page claims to be complete")
	}
	last, err := h.List(ctx, storage.ListRequest{Parent: root.ID, Cursor: page.Next, PageSize: 100})
	if err != nil {
		t.Fatalf("List last page: %v", err)
	}
	if last.Next != "" {
		t.Errorf("last page Next = %q, want empty", last.Next)
	}
	if len(last.Objects) != 3 {
		t.Errorf("last page has %d objects, want 3", len(last.Objects))
	}

	file, err := h.Create(ctx, root.ID, "file", storage.KindFile, []byte("x"))
	if err != nil {
		t.Fatalf("Create file: %v", err)
	}
	if _, err := h.List(ctx, storage.ListRequest{Parent: file.ID}); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("List(file) error = %v, want ErrInvalidRequest", err)
	}
	if _, err := h.List(ctx, storage.ListRequest{Parent: "missing"}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("List(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := h.List(ctx, storage.ListRequest{Parent: root.ID, Cursor: "not-a-cursor"}); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("List(bad cursor) error = %v, want ErrInvalidRequest", err)
	}
}

func testDuplicateNames(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	first, err := h.Create(ctx, root.ID, "notes.txt", storage.KindFile, []byte("one"))
	if err != nil {
		t.Fatalf("Create first: %v", err)
	}
	second, err := h.Create(ctx, root.ID, "notes.txt", storage.KindFile, []byte("two"))
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}
	if first.ID == second.ID {
		t.Fatal("duplicate names reused an object ID")
	}

	objects, err := collect(ctx, h, root.ID, 10)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	count := 0
	for _, obj := range objects {
		if obj.Name == "notes.txt" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("listing has %d notes.txt objects, want 2", count)
	}
	assertContent(t, h, first.ID, "one")
	assertContent(t, h, second.ID, "two")

	third, err := h.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: "notes.txt", Precondition: storage.MustNotExist, Size: 5,
		},
		Content: bytes.NewReader([]byte("three")),
	})
	if err != nil {
		t.Fatalf("Write third: %v", err)
	}
	if third.ID == first.ID || third.ID == second.ID {
		t.Fatal("create replaced an existing object")
	}
	assertContent(t, h, first.ID, "one")
	assertContent(t, h, second.ID, "two")
	assertContent(t, h, third.ID, "three")
}

func testRead(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	file, err := h.Create(ctx, root.ID, "bytes.bin", storage.KindFile, []byte{0, 1, 2, 255})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	result, err := h.Open(ctx, storage.ReadRequest{ID: file.ID})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := io.ReadAll(result.Body)
	if closeErr := result.Body.Close(); closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, []byte{0, 1, 2, 255}) {
		t.Errorf("content = %v, want [0 1 2 255]", got)
	}

	folder, err := h.Create(ctx, root.ID, "folder", storage.KindFolder, nil)
	if err != nil {
		t.Fatalf("Create folder: %v", err)
	}
	if _, err := h.Open(ctx, storage.ReadRequest{ID: folder.ID}); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("Open(folder) error = %v, want ErrInvalidRequest", err)
	}
	if _, err := h.Open(ctx, storage.ReadRequest{ID: "missing"}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Open(missing) error = %v, want ErrNotFound", err)
	}
	if err := h.Remove(ctx, file.ID, storage.RemovalUnshared); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := h.Open(ctx, storage.ReadRequest{ID: file.ID}); !errors.Is(err, storage.ErrNotVisible) {
		t.Errorf("Open(unshared) error = %v, want ErrNotVisible", err)
	}
}

func testInterruptedRead(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	file, err := h.Create(ctx, root.ID, "partial.bin", storage.KindFile, []byte("abcd"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	h.InterruptRead(2, storage.ErrRetryable)
	result, err := h.Open(ctx, storage.ReadRequest{ID: file.ID})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, readErr := io.ReadAll(result.Body)
	_ = result.Body.Close()
	if !errors.Is(readErr, storage.ErrRetryable) {
		t.Fatalf("read error = %v, want ErrRetryable", readErr)
	}
	if len(got) >= 4 {
		t.Fatalf("interrupted read returned %d bytes, want fewer than 4", len(got))
	}
	assertContent(t, h, file.ID, "abcd")
}

func testInterruptedListing(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		if _, err := h.Create(ctx, root.ID, name, storage.KindFile, []byte(name)); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
	}

	h.FailNext(storage.OpList, storage.ErrRetryable)
	objects, err := collect(ctx, h, root.ID, 2)
	if !errors.Is(err, storage.ErrRetryable) {
		t.Fatalf("collect error = %v, want ErrRetryable", err)
	}
	if objects != nil {
		t.Fatalf("partial listing returned %d objects, want nil", len(objects))
	}

	page, err := h.List(ctx, storage.ListRequest{Parent: root.ID, PageSize: 2})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if page.Next == "" {
		t.Fatal("first page claims completeness")
	}
	h.FailNext(storage.OpList, storage.ErrRetryable)
	if _, err := h.List(ctx, storage.ListRequest{Parent: root.ID, Cursor: page.Next, PageSize: 2}); !errors.Is(err, storage.ErrRetryable) {
		t.Fatalf("second page error = %v, want ErrRetryable", err)
	}
}

func testWritePreconditions(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	file, err := h.Create(ctx, root.ID, "doc.txt", storage.KindFile, []byte("v1"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if root.Capabilities.ConditionalUpdate {
		updated, err := h.Write(ctx, storage.WriteRequest{
			UploadRequest: storage.UploadRequest{
				Parent: root.ID, Name: "doc.txt", ID: file.ID,
				Precondition: storage.MustMatchRevision, Expected: file.Revision, Size: 2,
			},
			Content: bytes.NewReader([]byte("v2")),
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		if updated.Revision == file.Revision {
			t.Fatal("update did not change the revision")
		}
		if _, err := h.Write(ctx, storage.WriteRequest{
			UploadRequest: storage.UploadRequest{
				Parent: root.ID, Name: "doc.txt", ID: file.ID,
				Precondition: storage.MustMatchRevision, Expected: file.Revision, Size: 2,
			},
			Content: bytes.NewReader([]byte("v3")),
		}); !errors.Is(err, storage.ErrStaleRevision) {
			t.Fatalf("stale update error = %v, want ErrStaleRevision", err)
		}
		assertContent(t, h, file.ID, "v2")
		if _, err := h.Write(ctx, storage.WriteRequest{
			UploadRequest: storage.UploadRequest{
				Parent: root.ID, ID: "missing", Precondition: storage.MustMatchRevision, Expected: "rev", Size: 1,
			},
			Content: bytes.NewReader([]byte("x")),
		}); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("update missing error = %v, want ErrNotFound", err)
		}
	} else {
		if _, err := h.Write(ctx, storage.WriteRequest{
			UploadRequest: storage.UploadRequest{
				Parent: root.ID, Name: "doc.txt", ID: file.ID,
				Precondition: storage.MustMatchRevision, Expected: file.Revision, Size: 2,
			},
			Content: bytes.NewReader([]byte("v2")),
		}); !errors.Is(err, storage.ErrUnsupported) {
			t.Fatalf("unsupported update error = %v, want ErrUnsupported", err)
		}
		assertContent(t, h, file.ID, "v1")
	}

	if _, err := h.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: "new.txt", ID: "forbidden", Precondition: storage.MustNotExist, Size: 1,
		},
		Content: bytes.NewReader([]byte("x")),
	}); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Fatalf("create with ID error = %v, want ErrInvalidRequest", err)
	}

	if _, err := h.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: "short.txt", Precondition: storage.MustNotExist, Size: 10,
		},
		Content: bytes.NewReader([]byte("x")),
	}); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Fatalf("size mismatch error = %v, want ErrInvalidRequest", err)
	}
}

func testDeletePreconditions(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	file, err := h.Create(ctx, root.ID, "delete.txt", storage.KindFile, []byte("x"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if root.Capabilities.ConditionalDelete {
		if err := h.Delete(ctx, storage.DeleteRequest{ID: file.ID, Expected: "stale"}); !errors.Is(err, storage.ErrStaleRevision) {
			t.Fatalf("stale delete error = %v, want ErrStaleRevision", err)
		}
		if _, err := h.Stat(ctx, file.ID); err != nil {
			t.Fatalf("Stat after stale delete: %v", err)
		}
		if err := h.Delete(ctx, storage.DeleteRequest{ID: file.ID, Expected: file.Revision}); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if _, err := h.Stat(ctx, file.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Stat after delete = %v, want ErrNotFound", err)
		}

		folder, err := h.Create(ctx, root.ID, "folder", storage.KindFolder, nil)
		if err != nil {
			t.Fatalf("Create folder: %v", err)
		}
		child, err := h.Create(ctx, folder.ID, "child.txt", storage.KindFile, []byte("x"))
		if err != nil {
			t.Fatalf("Create child: %v", err)
		}
		if err := h.Delete(ctx, storage.DeleteRequest{ID: folder.ID, Expected: folder.Revision}); !errors.Is(err, storage.ErrNotEmpty) {
			t.Fatalf("delete non-empty folder error = %v, want ErrNotEmpty", err)
		}
		if err := h.Delete(ctx, storage.DeleteRequest{ID: child.ID, Expected: child.Revision}); err != nil {
			t.Fatalf("delete child: %v", err)
		}
		if err := h.Delete(ctx, storage.DeleteRequest{ID: folder.ID, Expected: folder.Revision}); err != nil {
			t.Fatalf("delete empty folder: %v", err)
		}
	} else {
		if err := h.Delete(ctx, storage.DeleteRequest{ID: file.ID, Expected: file.Revision}); !errors.Is(err, storage.ErrUnsupported) {
			t.Fatalf("unsupported delete error = %v, want ErrUnsupported", err)
		}
		if _, err := h.Stat(ctx, file.ID); err != nil {
			t.Fatalf("Stat after unsupported delete: %v", err)
		}
	}

	if err := h.Delete(ctx, storage.DeleteRequest{ID: root.ID, Expected: "root"}); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Fatalf("delete root error = %v, want ErrInvalidRequest", err)
	}
}

func testRemovalReasons(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()

	var cursor storage.Cursor
	if root.Capabilities.ChangeFeed {
		var err error
		cursor, err = feed(t, h).CurrentCursor(ctx)
		if err != nil {
			t.Fatalf("CurrentCursor: %v", err)
		}
	}

	deleted, err := h.Create(ctx, root.ID, "deleted.txt", storage.KindFile, []byte("x"))
	if err != nil {
		t.Fatalf("Create deleted: %v", err)
	}
	if err := h.Remove(ctx, deleted.ID, storage.RemovalDeleted); err != nil {
		t.Fatalf("Remove deleted: %v", err)
	}
	if _, err := h.Stat(ctx, deleted.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat deleted = %v, want ErrNotFound", err)
	}

	unshared, err := h.Create(ctx, root.ID, "unshared.txt", storage.KindFile, []byte("x"))
	if err != nil {
		t.Fatalf("Create unshared: %v", err)
	}
	if err := h.Remove(ctx, unshared.ID, storage.RemovalUnshared); err != nil {
		t.Fatalf("Remove unshared: %v", err)
	}
	if _, err := h.Stat(ctx, unshared.ID); !errors.Is(err, storage.ErrNotVisible) {
		t.Fatalf("Stat unshared = %v, want ErrNotVisible", err)
	}
	if _, err := h.Open(ctx, storage.ReadRequest{ID: unshared.ID}); !errors.Is(err, storage.ErrNotVisible) {
		t.Fatalf("Open unshared = %v, want ErrNotVisible", err)
	}

	if !storage.RemovalDeleted.Confirmed() {
		t.Error("RemovalDeleted must be confirmed")
	}
	for _, reason := range []storage.RemovalReason{storage.RemovalUnknown, storage.RemovalUnshared, storage.RemovalMovedOut} {
		if reason.Confirmed() {
			t.Errorf("%v must not be a confirmed deletion", reason)
		}
	}

	if !root.Capabilities.ChangeFeed {
		return
	}
	changes, err := collectChanges(ctx, feed(t, h), cursor)
	if err != nil {
		t.Fatalf("collectChanges: %v", err)
	}
	// A provider may coalesce intermediate upserts, but it must report a
	// removal for each object with the reason it observed.
	reasons := make(map[storage.ObjectID]storage.RemovalReason)
	for _, change := range changes {
		if change.Kind == storage.ChangeRemoved {
			reasons[change.ID] = change.Reason
		}
	}
	if reasons[deleted.ID] != storage.RemovalDeleted {
		t.Errorf("reason for deleted = %v, want RemovalDeleted", reasons[deleted.ID])
	}
	if reasons[unshared.ID] != storage.RemovalUnshared {
		t.Errorf("reason for unshared = %v, want RemovalUnshared", reasons[unshared.ID])
	}
}

func testErrors(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	file, err := h.Create(ctx, root.ID, "err.txt", storage.KindFile, []byte("x"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cases := []struct {
		op   storage.Op
		want error
		call func() error
	}{
		{storage.OpRoot, storage.ErrAuthRequired, func() error {
			_, err := h.Root(ctx)
			return err
		}},
		{storage.OpList, storage.ErrRetryable, func() error {
			_, err := h.List(ctx, storage.ListRequest{Parent: root.ID})
			return err
		}},
		{storage.OpStat, storage.ErrNotVisible, func() error {
			_, err := h.Stat(ctx, file.ID)
			return err
		}},
		{storage.OpOpen, storage.ErrUnknownOutcome, func() error {
			_, err := h.Open(ctx, storage.ReadRequest{ID: file.ID})
			return err
		}},
		{storage.OpWrite, storage.ErrUnknownOutcome, func() error {
			_, err := h.Write(ctx, storage.WriteRequest{
				UploadRequest: storage.UploadRequest{
					Parent: root.ID, Name: "fault.txt", Precondition: storage.MustNotExist, Size: 1,
				},
				Content: bytes.NewReader([]byte("x")),
			})
			return err
		}},
		{storage.OpDelete, storage.ErrRetryable, func() error {
			return h.Delete(ctx, storage.DeleteRequest{ID: file.ID, Expected: file.Revision})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.op.String(), func(t *testing.T) {
			h.FailNext(tc.op, tc.want)
			if err := tc.call(); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func testChanges(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	if !root.Capabilities.ChangeFeed {
		if _, err := feed(t, h).CurrentCursor(ctx); !errors.Is(err, storage.ErrUnsupported) {
			t.Fatalf("CurrentCursor error = %v, want ErrUnsupported", err)
		}
		if _, err := feed(t, h).Changes(ctx, "0", 0); !errors.Is(err, storage.ErrUnsupported) {
			t.Fatalf("Changes error = %v, want ErrUnsupported", err)
		}
		return
	}

	f := feed(t, h)
	c0, err := f.CurrentCursor(ctx)
	if err != nil {
		t.Fatalf("CurrentCursor: %v", err)
	}
	file, err := h.Create(ctx, root.ID, "change.txt", storage.KindFile, []byte("v1"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if root.Capabilities.ConditionalUpdate {
		updated, err := h.Write(ctx, storage.WriteRequest{
			UploadRequest: storage.UploadRequest{
				Parent: root.ID, ID: file.ID, Precondition: storage.MustMatchRevision, Expected: file.Revision, Size: 2,
			},
			Content: bytes.NewReader([]byte("v2")),
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		file = updated
	}
	if err := h.Remove(ctx, file.ID, storage.RemovalDeleted); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	var got []storage.Change
	cursor := c0
	for {
		page, err := f.Changes(ctx, cursor, 1)
		if err != nil {
			t.Fatalf("Changes(%s): %v", cursor, err)
		}
		if len(page.Changes) > 1 {
			t.Fatalf("page has %d changes, want at most 1", len(page.Changes))
		}
		got = append(got, page.Changes...)
		if len(page.Changes) == 0 && page.Next == cursor {
			break
		}
		if page.Next == "" {
			t.Fatal("change page has an empty Next")
		}
		if page.Next == cursor {
			t.Fatalf("change page made no progress at %s", cursor)
		}
		cursor = page.Next
		if len(got) > 10 {
			t.Fatal("change feed did not terminate")
		}
	}
	if len(got) == 0 {
		t.Fatal("change feed is empty after changes")
	}

	// A provider may coalesce intermediate upserts. The final entry for the
	// object must still be the confirmed removal.
	var last *storage.Change
	for i := range got {
		if got[i].ID == file.ID || got[i].Object.ID == file.ID {
			last = &got[i]
		}
	}
	if last == nil {
		t.Fatalf("change feed has no entry for %s", file.ID)
	}
	if last.Kind != storage.ChangeRemoved || last.Reason != storage.RemovalDeleted {
		t.Errorf("last change for %s = %+v, want confirmed removal", file.ID, *last)
	}

	replay, err := collectChanges(ctx, f, c0)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !slices.Equal(changeKeys(got), changeKeys(replay)) {
		t.Errorf("replay differs:\nfirst %v\nagain %v", changeKeys(got), changeKeys(replay))
	}

	end, err := f.CurrentCursor(ctx)
	if err != nil {
		t.Fatalf("CurrentCursor end: %v", err)
	}
	none, err := f.Changes(ctx, end, 0)
	if err != nil {
		t.Fatalf("Changes(end): %v", err)
	}
	if len(none.Changes) != 0 || none.Next != end {
		t.Errorf("end page = %+v, want no changes and Next %s", none, end)
	}

	if err := h.ExpireBefore(c0); err != nil {
		t.Fatalf("ExpireBefore: %v", err)
	}
	if _, err := f.Changes(ctx, c0, 1); !errors.Is(err, storage.ErrCursorExpired) {
		t.Fatalf("expired cursor error = %v, want ErrCursorExpired", err)
	}
	if _, err := f.Changes(ctx, "999", 1); !errors.Is(err, storage.ErrCursorExpired) {
		t.Fatalf("unknown cursor error = %v, want ErrCursorExpired", err)
	}
	if _, err := f.Changes(ctx, "", 1); !errors.Is(err, storage.ErrCursorExpired) {
		t.Fatalf("empty cursor error = %v, want ErrCursorExpired", err)
	}
}

func testResumable(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	if !root.Capabilities.ResumableUpload {
		if _, err := resumable(t, h).BeginUpload(ctx, storage.UploadRequest{
			Parent: root.ID, Name: "x", Precondition: storage.MustNotExist, Size: 1,
		}); !errors.Is(err, storage.ErrUnsupported) {
			t.Fatalf("BeginUpload error = %v, want ErrUnsupported", err)
		}
		return
	}

	u := resumable(t, h)
	session, err := u.BeginUpload(ctx, storage.UploadRequest{
		Parent: root.ID, Name: "large.bin", Precondition: storage.MustNotExist, Size: 6,
	})
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if session.Offset != 0 {
		t.Fatalf("initial offset = %d, want 0", session.Offset)
	}
	session, err = u.UploadChunk(ctx, session, []byte("abc"))
	if err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	if session.Offset != 3 {
		t.Fatalf("offset = %d, want 3", session.Offset)
	}
	session, err = u.UploadChunk(ctx, session, []byte("def"))
	if err != nil {
		t.Fatalf("resumed chunk: %v", err)
	}
	if session.Offset != 6 {
		t.Fatalf("offset = %d, want 6", session.Offset)
	}
	obj, err := u.FinishUpload(ctx, session)
	if err != nil {
		t.Fatalf("FinishUpload: %v", err)
	}
	assertContent(t, h, obj.ID, "abcdef")
	if _, err := u.FinishUpload(ctx, session); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Fatalf("second FinishUpload error = %v, want ErrInvalidRequest", err)
	}

	other, err := u.BeginUpload(ctx, storage.UploadRequest{
		Parent: root.ID, Name: "other.bin", Precondition: storage.MustNotExist, Size: 2,
	})
	if err != nil {
		t.Fatalf("BeginUpload other: %v", err)
	}
	if _, err := u.UploadChunk(ctx, storage.UploadSession{Token: other.Token, Offset: 1}, []byte("x")); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Fatalf("wrong offset error = %v, want ErrInvalidRequest", err)
	}
	if _, err := u.FinishUpload(ctx, other); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Fatalf("incomplete FinishUpload error = %v, want ErrInvalidRequest", err)
	}

	target, err := h.Create(ctx, root.ID, "target.txt", storage.KindFile, []byte("old"))
	if err != nil {
		t.Fatalf("Create target: %v", err)
	}
	if root.Capabilities.ConditionalUpdate {
		if _, err := u.BeginUpload(ctx, storage.UploadRequest{
			Parent: root.ID, ID: target.ID, Precondition: storage.MustMatchRevision, Expected: "stale", Size: 3,
		}); !errors.Is(err, storage.ErrStaleRevision) {
			t.Fatalf("stale BeginUpload error = %v, want ErrStaleRevision", err)
		}
	} else {
		if _, err := u.BeginUpload(ctx, storage.UploadRequest{
			Parent: root.ID, ID: target.ID, Precondition: storage.MustMatchRevision, Expected: target.Revision, Size: 3,
		}); !errors.Is(err, storage.ErrUnsupported) {
			t.Fatalf("unsupported BeginUpload error = %v, want ErrUnsupported", err)
		}
	}
}

func testConcurrent(t *testing.T, h Harness) {
	root := fresh(t, h)
	ctx := context.Background()
	file, err := h.Create(ctx, root.ID, "concurrent.txt", storage.KindFile, []byte("data"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := h.List(ctx, storage.ListRequest{Parent: root.ID}); err != nil {
					t.Errorf("concurrent List: %v", err)
				}
				if _, err := h.Stat(ctx, file.ID); err != nil {
					t.Errorf("concurrent Stat: %v", err)
				}
			}
		}()
	}
	wg.Wait()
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
