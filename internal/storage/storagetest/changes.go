package storagetest

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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
