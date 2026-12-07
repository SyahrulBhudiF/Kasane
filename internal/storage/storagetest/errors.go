package storagetest

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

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
