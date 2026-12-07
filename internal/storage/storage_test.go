package storage_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func TestValidName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"notes.txt", true},
		{"photo 2026.jpg", true},
		{"日本語.txt", true},
		{"", false},
		{".", false},
		{"..", false},
		{"a/b", false},
		{`a\b`, false},
		{"a\x00b", false},
	}
	for _, tc := range cases {
		if got := storage.ValidName(tc.name); got != tc.want {
			t.Errorf("ValidName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRequestValidation(t *testing.T) {
	valid := []struct {
		name string
		err  error
	}{
		{"list", storage.ListRequest{Parent: "root"}.Validate()},
		{"read", storage.ReadRequest{ID: "obj"}.Validate()},
		{"create", storage.UploadRequest{Parent: "root", Name: "a", Precondition: storage.MustNotExist, Size: -1}.Validate()},
		{"update", storage.UploadRequest{Parent: "root", ID: "obj", Precondition: storage.MustMatchRevision, Expected: "rev"}.Validate()},
		{"write", storage.WriteRequest{
			UploadRequest: storage.UploadRequest{Parent: "root", Name: "a", Precondition: storage.MustNotExist},
			Content:       strings.NewReader("x"),
		}.Validate()},
		{"delete", storage.DeleteRequest{ID: "obj", Expected: "rev"}.Validate()},
		{"session", storage.UploadSession{Token: "token"}.Validate()},
	}
	for _, tc := range valid {
		if tc.err != nil {
			t.Errorf("%s: unexpected error %v", tc.name, tc.err)
		}
	}

	invalid := []struct {
		name string
		err  error
	}{
		{"list parent", storage.ListRequest{}.Validate()},
		{"list page size", storage.ListRequest{Parent: "root", PageSize: -1}.Validate()},
		{"read id", storage.ReadRequest{}.Validate()},
		{"create name", storage.UploadRequest{Parent: "root", Precondition: storage.MustNotExist}.Validate()},
		{"create id", storage.UploadRequest{Parent: "root", Name: "a", ID: "obj", Precondition: storage.MustNotExist}.Validate()},
		{"create expected", storage.UploadRequest{Parent: "root", Name: "a", Expected: "rev", Precondition: storage.MustNotExist}.Validate()},
		{"create separator", storage.UploadRequest{Parent: "root", Name: "a/b", Precondition: storage.MustNotExist}.Validate()},
		{"update id", storage.UploadRequest{Parent: "root", Precondition: storage.MustMatchRevision, Expected: "rev"}.Validate()},
		{"update expected", storage.UploadRequest{Parent: "root", ID: "obj", Precondition: storage.MustMatchRevision}.Validate()},
		{"unknown precondition", storage.UploadRequest{Parent: "root", Name: "a", Precondition: 99}.Validate()},
		{"negative size", storage.UploadRequest{Parent: "root", Name: "a", Precondition: storage.MustNotExist, Size: -2}.Validate()},
		{"write content", storage.WriteRequest{
			UploadRequest: storage.UploadRequest{Parent: "root", Name: "a", Precondition: storage.MustNotExist},
		}.Validate()},
		{"delete id", storage.DeleteRequest{Expected: "rev"}.Validate()},
		{"delete expected", storage.DeleteRequest{ID: "obj"}.Validate()},
		{"session token", storage.UploadSession{}.Validate()},
		{"session offset", storage.UploadSession{Token: "token", Offset: -1}.Validate()},
	}
	for _, tc := range invalid {
		if !errors.Is(tc.err, storage.ErrInvalidRequest) {
			t.Errorf("%s: error = %v, want ErrInvalidRequest", tc.name, tc.err)
		}
	}
}

func TestRemovalReasonConfirmed(t *testing.T) {
	if !storage.RemovalDeleted.Confirmed() {
		t.Error("RemovalDeleted must be confirmed")
	}
	for _, reason := range []storage.RemovalReason{
		storage.RemovalUnknown,
		storage.RemovalUnshared,
		storage.RemovalMovedOut,
	} {
		if reason.Confirmed() {
			t.Errorf("%v must not be confirmed", reason)
		}
	}
}

func TestOpString(t *testing.T) {
	cases := map[storage.Op]string{
		storage.OpRoot:          "root",
		storage.OpList:          "list",
		storage.OpStat:          "stat",
		storage.OpOpen:          "open",
		storage.OpWrite:         "write",
		storage.OpDelete:        "delete",
		storage.OpCurrentCursor: "current-cursor",
		storage.OpChanges:       "changes",
		storage.OpBeginUpload:   "begin-upload",
		storage.OpUploadChunk:   "upload-chunk",
		storage.OpFinishUpload:  "finish-upload",
	}
	for op, want := range cases {
		if got := op.String(); got != want {
			t.Errorf("Op(%d).String() = %q, want %q", op, got, want)
		}
	}
	if got := storage.Op(255).String(); got != "op(255)" {
		t.Errorf("unknown Op String() = %q, want %q", got, "op(255)")
	}
}
