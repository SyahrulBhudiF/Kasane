package storagetest

import (
	"context"
	"errors"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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
