package webdav

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func TestAdapterCapabilities(t *testing.T) {
	h := newTestHarness(t)
	root, err := h.Root(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !root.Capabilities.UniqueNames || !root.Capabilities.ConditionalUpdate ||
		!root.Capabilities.ConditionalDelete || root.Capabilities.ChangeFeed ||
		root.Capabilities.ResumableUpload {
		t.Fatalf("capabilities = %+v", root.Capabilities)
	}
}

func TestAdapterWeakETagsBlockConditionalWrites(t *testing.T) {
	h := newTestHarness(t)
	h.server.mu.Lock()
	h.server.weak = true
	h.server.mu.Unlock()
	root, err := h.Root(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	file, err := h.Create(context.Background(), root.ID, "weak.txt", storage.KindFile, []byte("v1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Write(context.Background(), storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: "weak.txt", ID: file.ID,
			Precondition: storage.MustMatchRevision, Expected: file.Revision, Size: 2,
		},
		Content: strings.NewReader("v2"),
	}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("weak ETag update = %v, want ErrUnsupported", err)
	}
	if err := h.Delete(context.Background(), storage.DeleteRequest{ID: file.ID, Expected: file.Revision}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("weak ETag delete = %v, want ErrUnsupported", err)
	}
}

func TestAdapterCanDisableConditionalWrites(t *testing.T) {
	h := newTestHarness(t)
	base, _ := url.Parse(h.httpServer.URL + "/dav/")
	adapter, err := New(Options{
		BaseURL: base, HTTPClient: h.httpServer.Client(), DisableConditionalWrites: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	root, err := adapter.Root(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if root.Capabilities.ConditionalUpdate || root.Capabilities.ConditionalDelete {
		t.Fatalf("capabilities = %+v, want conditional writes disabled", root.Capabilities)
	}
	file, err := adapter.Write(context.Background(), storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: "readonly.txt", Precondition: storage.MustNotExist, Size: 1,
		},
		Content: strings.NewReader("x"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Write(context.Background(), storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: "readonly.txt", ID: file.ID,
			Precondition: storage.MustMatchRevision, Expected: file.Revision, Size: 1,
		},
		Content: strings.NewReader("y"),
	}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("disabled update = %v, want ErrUnsupported", err)
	}
	if err := adapter.Delete(context.Background(), storage.DeleteRequest{ID: file.ID, Expected: file.Revision}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("disabled delete = %v, want ErrUnsupported", err)
	}
}

func TestAdapterErrorsDoNotExposeCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "password=app-password token=SECRET", http.StatusInternalServerError)
	}))
	defer server.Close()
	base, _ := url.Parse(server.URL + "/dav/")
	adapter, err := New(Options{BaseURL: base, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = adapter.Root(context.Background())
	if err == nil {
		t.Fatal("server error was ignored")
	}
	for _, secret := range []string{"app-password", "SECRET"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked %q: %v", secret, err)
		}
	}
}

func TestAdapterRejectsHrefOutsideCollection(t *testing.T) {
	base, _ := url.Parse("https://dav.example.com/dav/")
	adapter := &Adapter{base: base}
	for _, href := range []string{
		"https://dav.example.com/other/file",
		"https://other.example.com/dav/file",
		"https://dav.example.com/dav/../file",
	} {
		if _, err := adapter.idForHref(href); !errors.Is(err, storage.ErrNotVisible) {
			t.Fatalf("idForHref(%q) = %v, want ErrNotVisible", href, err)
		}
	}
}
