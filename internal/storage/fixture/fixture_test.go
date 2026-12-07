package fixture_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

func full(t *testing.T) (*fixture.Adapter, storage.Root) {
	t.Helper()
	a := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	root, err := a.Root(context.Background())
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	return a, root
}

func TestHiddenFolderRejectsChildren(t *testing.T) {
	ctx := context.Background()
	a, root := full(t)
	folder, err := a.Create(ctx, root.ID, "folder", storage.KindFolder, nil)
	if err != nil {
		t.Fatalf("Create folder: %v", err)
	}
	child, err := a.Create(ctx, folder.ID, "child.txt", storage.KindFile, []byte("x"))
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}
	if err := a.Remove(ctx, child.ID, storage.RemovalDeleted); err != nil {
		t.Fatalf("Remove child: %v", err)
	}
	if err := a.Remove(ctx, folder.ID, storage.RemovalUnshared); err != nil {
		t.Fatalf("Remove folder: %v", err)
	}
	if _, err := a.List(ctx, storage.ListRequest{Parent: folder.ID}); !errors.Is(err, storage.ErrNotVisible) {
		t.Errorf("List(hidden folder) error = %v, want ErrNotVisible", err)
	}
	if _, err := a.Create(ctx, folder.ID, "new.txt", storage.KindFile, nil); !errors.Is(err, storage.ErrNotVisible) {
		t.Errorf("Create(hidden folder) error = %v, want ErrNotVisible", err)
	}
}

func TestWriteRejectsUnsafeChanges(t *testing.T) {
	ctx := context.Background()
	a, root := full(t)
	file, err := a.Create(ctx, root.ID, "a.txt", storage.KindFile, []byte("x"))
	if err != nil {
		t.Fatalf("Create file: %v", err)
	}
	folder, err := a.Create(ctx, root.ID, "folder", storage.KindFolder, nil)
	if err != nil {
		t.Fatalf("Create folder: %v", err)
	}

	rename := storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, ID: file.ID, Name: "b.txt",
			Precondition: storage.MustMatchRevision, Expected: file.Revision, Size: 1,
		},
		Content: strings.NewReader("y"),
	}
	if _, err := a.Write(ctx, rename); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("rename error = %v, want ErrInvalidRequest", err)
	}

	folderWrite := storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, ID: folder.ID,
			Precondition: storage.MustMatchRevision, Expected: folder.Revision, Size: 1,
		},
		Content: strings.NewReader("y"),
	}
	if _, err := a.Write(ctx, folderWrite); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("folder write error = %v, want ErrInvalidRequest", err)
	}

	if err := a.Remove(ctx, file.ID, storage.RemovalUnshared); err != nil {
		t.Fatalf("Remove file: %v", err)
	}
	hiddenWrite := storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, ID: file.ID,
			Precondition: storage.MustMatchRevision, Expected: file.Revision, Size: 1,
		},
		Content: strings.NewReader("y"),
	}
	if _, err := a.Write(ctx, hiddenWrite); !errors.Is(err, storage.ErrNotVisible) {
		t.Errorf("hidden write error = %v, want ErrNotVisible", err)
	}
}

func TestCreateValidation(t *testing.T) {
	ctx := context.Background()
	a, root := full(t)
	cases := []struct {
		name string
		call func() error
	}{
		{"separator", func() error {
			_, err := a.Create(ctx, root.ID, "a/b", storage.KindFile, nil)
			return err
		}},
		{"folder content", func() error {
			_, err := a.Create(ctx, root.ID, "folder", storage.KindFolder, []byte("x"))
			return err
		}},
		{"kind", func() error {
			_, err := a.Create(ctx, root.ID, "kind", storage.ObjectKind(99), nil)
			return err
		}},
	}
	for _, tc := range cases {
		if err := tc.call(); !errors.Is(err, storage.ErrInvalidRequest) {
			t.Errorf("%s: error = %v, want ErrInvalidRequest", tc.name, err)
		}
	}
}

func TestRemoveErrors(t *testing.T) {
	ctx := context.Background()
	a, root := full(t)
	if err := a.Remove(ctx, "missing", storage.RemovalDeleted); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Remove(missing) error = %v, want ErrNotFound", err)
	}
	folder, err := a.Create(ctx, root.ID, "folder", storage.KindFolder, nil)
	if err != nil {
		t.Fatalf("Create folder: %v", err)
	}
	if _, err := a.Create(ctx, folder.ID, "child", storage.KindFile, nil); err != nil {
		t.Fatalf("Create child: %v", err)
	}
	if err := a.Remove(ctx, folder.ID, storage.RemovalDeleted); !errors.Is(err, storage.ErrNotEmpty) {
		t.Errorf("Remove(non-empty folder) error = %v, want ErrNotEmpty", err)
	}
}

func TestUploadSessionErrors(t *testing.T) {
	ctx := context.Background()
	a, root := full(t)
	session, err := a.BeginUpload(ctx, storage.UploadRequest{
		Parent: root.ID, Name: "x", Precondition: storage.MustNotExist, Size: 2,
	})
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if _, err := a.UploadChunk(ctx, session, []byte("abc")); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("oversized chunk error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.UploadChunk(ctx, storage.UploadSession{Token: "missing"}, []byte("x")); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("unknown session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.FinishUpload(ctx, storage.UploadSession{Token: "missing"}); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("unknown finish error = %v, want ErrInvalidRequest", err)
	}
}

func TestBeginUploadValidation(t *testing.T) {
	ctx := context.Background()
	a, root := full(t)
	if _, err := a.BeginUpload(ctx, storage.UploadRequest{
		Parent: root.ID, ID: "missing", Precondition: storage.MustMatchRevision, Expected: "rev", Size: 1,
	}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("missing target error = %v, want ErrNotFound", err)
	}
	folder, err := a.Create(ctx, root.ID, "folder", storage.KindFolder, nil)
	if err != nil {
		t.Fatalf("Create folder: %v", err)
	}
	if _, err := a.BeginUpload(ctx, storage.UploadRequest{
		Parent: root.ID, ID: folder.ID, Precondition: storage.MustMatchRevision, Expected: folder.Revision, Size: 1,
	}); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("folder target error = %v, want ErrInvalidRequest", err)
	}
}

func TestChangesValidation(t *testing.T) {
	ctx := context.Background()
	a, _ := full(t)
	if _, err := a.Changes(ctx, "0", -1); !errors.Is(err, storage.ErrInvalidRequest) {
		t.Errorf("negative page size error = %v, want ErrInvalidRequest", err)
	}
}

func TestCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, root := full(t)
	if _, err := a.Root(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Root error = %v, want context.Canceled", err)
	}
	if _, err := a.List(ctx, storage.ListRequest{Parent: root.ID}); !errors.Is(err, context.Canceled) {
		t.Errorf("List error = %v, want context.Canceled", err)
	}
	if _, err := a.Stat(ctx, root.ID); !errors.Is(err, context.Canceled) {
		t.Errorf("Stat error = %v, want context.Canceled", err)
	}
	if _, err := a.Open(ctx, storage.ReadRequest{ID: root.ID}); !errors.Is(err, context.Canceled) {
		t.Errorf("Open error = %v, want context.Canceled", err)
	}
	if _, err := a.Write(ctx, storage.WriteRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Write error = %v, want context.Canceled", err)
	}
	if err := a.Delete(ctx, storage.DeleteRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Delete error = %v, want context.Canceled", err)
	}
}
