package drive

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func TestRenameMetadataOnly(t *testing.T) {
	f := newFakeDrive(t)
	f.mu.Lock()
	f.objects["file"] = &fakeFile{
		id: "file", parents: []string{"root"}, name: "old.txt", mime: "text/plain",
		version: 1, content: []byte("unchanged"),
	}
	f.order = append(f.order, "file")
	f.mu.Unlock()
	a := f.adapter(Options{})
	ctx := context.Background()
	obj, err := a.Rename(ctx, storage.RenameRequest{ID: "file", Name: "new.txt", Expected: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if obj.Name != "new.txt" || obj.ID != "file" {
		t.Fatalf("renamed object = %+v", obj)
	}
	read, err := a.Open(ctx, storage.ReadRequest{ID: "file"})
	if err != nil {
		t.Fatal(err)
	}
	defer read.Body.Close()
	data, err := io.ReadAll(read.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "unchanged" {
		t.Fatalf("content changed to %q", data)
	}
	if _, err := a.Rename(ctx, storage.RenameRequest{ID: "file", Name: "stale.txt", Expected: "1"}); !errors.Is(err, storage.ErrStaleRevision) {
		t.Fatalf("stale rename error = %v", err)
	}
}
