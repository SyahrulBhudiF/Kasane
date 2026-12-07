package storagetest

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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
