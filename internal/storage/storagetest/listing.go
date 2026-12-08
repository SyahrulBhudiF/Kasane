package storagetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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
	if root.Capabilities.UniqueNames {
		if _, err := h.Create(ctx, root.ID, "notes.txt", storage.KindFile, []byte("two")); !errors.Is(err, storage.ErrUnsupported) &&
			!errors.Is(err, storage.ErrStaleRevision) {
			t.Fatalf("duplicate create error = %v, want ErrUnsupported or ErrStaleRevision", err)
		}
		assertContent(t, h, first.ID, "one")
		return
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
