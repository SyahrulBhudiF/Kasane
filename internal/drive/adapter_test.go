package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func TestChangeCursorReplayAfterListingRace(t *testing.T) {
	h := newFakeHarness(t)
	ctx := context.Background()
	root, err := h.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cursor, err := h.CurrentCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.List(ctx, storage.ListRequest{Parent: root.ID, PageSize: 10}); err != nil {
		t.Fatal(err)
	}
	file, err := h.Create(ctx, root.ID, "race.txt", storage.KindFile, []byte("race"))
	if err != nil {
		t.Fatal(err)
	}
	page, err := h.Changes(ctx, cursor, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ch := range page.Changes {
		if ch.Kind == storage.ChangeUpsert && ch.Object.ID == file.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("listing-race change missing: %+v", page.Changes)
	}
}

func TestMovedOutChange(t *testing.T) {
	h := newFakeHarness(t)
	ctx := context.Background()
	root, err := h.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	file, err := h.Create(ctx, root.ID, "move.txt", storage.KindFile, []byte("move"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.List(ctx, storage.ListRequest{Parent: root.ID, PageSize: 10}); err != nil {
		t.Fatal(err)
	}
	cursor, err := h.CurrentCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Remove(ctx, file.ID, storage.RemovalMovedOut); err != nil {
		t.Fatal(err)
	}
	page, err := h.Changes(ctx, cursor, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ch := range page.Changes {
		if ch.Kind == storage.ChangeRemoved && ch.ID == file.ID && ch.Reason == storage.RemovalMovedOut {
			found = true
		}
	}
	if !found {
		t.Fatalf("moved-out change missing: %+v", page.Changes)
	}
}

func TestFolderRemovalClearsKnownSubtree(t *testing.T) {
	h := newFakeHarness(t)
	ctx := context.Background()
	root, err := h.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := h.Create(ctx, root.ID, "folder", storage.KindFolder, nil)
	if err != nil {
		t.Fatal(err)
	}
	child, err := h.Create(ctx, folder.ID, "child.txt", storage.KindFile, []byte("child"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.List(ctx, storage.ListRequest{Parent: root.ID, PageSize: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.List(ctx, storage.ListRequest{Parent: folder.ID, PageSize: 10}); err != nil {
		t.Fatal(err)
	}
	cursor, err := h.CurrentCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Remove(ctx, folder.ID, storage.RemovalDeleted); err != nil {
		t.Fatal(err)
	}
	page, err := h.Changes(ctx, cursor, 10)
	if err != nil {
		t.Fatal(err)
	}
	removed := make(map[storage.ObjectID]storage.RemovalReason)
	for _, ch := range page.Changes {
		if ch.Kind == storage.ChangeRemoved {
			removed[ch.ID] = ch.Reason
		}
	}
	if removed[folder.ID] != storage.RemovalDeleted || removed[child.ID] != storage.RemovalDeleted {
		t.Fatalf("subtree removals = %+v", removed)
	}
}

func TestRemovalWithMissingMetadataIsNotConfirmed(t *testing.T) {
	h := newFakeHarness(t)
	ctx := context.Background()
	root, err := h.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	file, err := h.Create(ctx, root.ID, "shared.txt", storage.KindFile, []byte("keep locally"))
	if err != nil {
		t.Fatal(err)
	}
	cursor, err := h.CurrentCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.fake.mu.Lock()
	delete(h.fake.objects, string(file.ID))
	h.fake.appendChangeLocked(string(file.ID), true)
	h.fake.mu.Unlock()
	page, err := h.Changes(ctx, cursor, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Changes) != 1 || page.Changes[0].Kind != storage.ChangeRemoved ||
		page.Changes[0].ID != file.ID || page.Changes[0].Reason != storage.RemovalUnknown {
		t.Fatalf("ambiguous removal = %+v", page.Changes)
	}
}

func TestUnsupportedDriveObjectsAreExplicit(t *testing.T) {
	f := newFakeDrive(t)
	f.mu.Lock()
	f.objects["doc"] = &fakeFile{
		id: "doc", parents: []string{"root"}, name: "Doc", mime: "application/vnd.google-apps.document",
		version: 1,
	}
	f.objects["shortcut"] = &fakeFile{
		id: "shortcut", parents: []string{"root"}, name: "Shortcut", mime: ShortcutMimeType,
		version: 1, shortcut: &shortcutDetails{TargetID: "target", TargetMimeType: "text/plain"},
	}
	f.order = append(f.order, "doc", "shortcut")
	f.mu.Unlock()

	a := f.adapter(Options{})
	ctx := context.Background()
	root, err := a.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	page, err := a.List(ctx, storage.ListRequest{Parent: root.ID, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 0 {
		t.Fatalf("unsupported objects listed: %+v", page.Objects)
	}
	issues := a.Issues()
	if len(issues) != 2 {
		t.Fatalf("issues = %+v, want 2", issues)
	}
	for _, id := range []storage.ObjectID{"doc", "shortcut"} {
		if _, err := a.Stat(ctx, id); !errors.Is(err, storage.ErrUnsupported) {
			t.Errorf("Stat(%s) = %v, want ErrUnsupported", id, err)
		}
		if _, err := a.Open(ctx, storage.ReadRequest{ID: id}); !errors.Is(err, storage.ErrUnsupported) {
			t.Errorf("Open(%s) = %v, want ErrUnsupported", id, err)
		}
	}
}

func TestDriveErrorMapping(t *testing.T) {
	f := newFakeDrive(t)
	a := f.adapter(Options{})
	ctx := context.Background()
	root, err := a.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}

	f.mu.Lock()
	f.failStatus[storage.OpList] = 401
	f.mu.Unlock()
	if _, err := a.List(ctx, storage.ListRequest{Parent: root.ID}); !errors.Is(err, storage.ErrAuthRequired) {
		t.Fatalf("401 list = %v", err)
	}

	f.mu.Lock()
	f.failStatus[storage.OpList] = 429
	f.mu.Unlock()
	if _, err := a.List(ctx, storage.ListRequest{Parent: root.ID}); !errors.Is(err, storage.ErrRetryable) {
		t.Fatalf("429 list = %v", err)
	}

	f.mu.Lock()
	f.failStatus[storage.OpWrite] = 500
	f.mu.Unlock()
	if _, err := a.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, Name: "x.txt", Precondition: storage.MustNotExist, Size: 1,
		},
		Content: bytes.NewReader([]byte("x")),
	}); !errors.Is(err, storage.ErrUnknownOutcome) {
		t.Fatalf("500 write = %v, want ErrUnknownOutcome", err)
	}

	f.mu.Lock()
	f.objects["open-fault"] = &fakeFile{
		id: "open-fault", parents: []string{"root"}, name: "open-fault.txt",
		mime: "text/plain", content: []byte("x"), version: 1,
	}
	f.order = append(f.order, "open-fault")
	f.failStatus[storage.OpOpen] = 500
	f.mu.Unlock()
	if _, err := a.Open(ctx, storage.ReadRequest{ID: "open-fault"}); !errors.Is(err, storage.ErrRetryable) {
		t.Fatalf("500 open = %v, want ErrRetryable", err)
	}
}

func TestConditionalOperationsAreBlocked(t *testing.T) {
	h := newFakeHarness(t)
	ctx := context.Background()
	root, err := h.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if root.Capabilities.ConditionalUpdate || root.Capabilities.ConditionalDelete {
		t.Fatalf("Drive advertised unsupported conditional capabilities: %+v", root.Capabilities)
	}
	file, err := h.Create(ctx, root.ID, "existing.txt", storage.KindFile, []byte("v1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: root.ID, ID: file.ID, Precondition: storage.MustMatchRevision,
			Expected: file.Revision, Size: 2,
		},
		Content: bytes.NewReader([]byte("v2")),
	}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("conditional update = %v", err)
	}
	if err := h.Delete(ctx, storage.DeleteRequest{ID: file.ID, Expected: file.Revision}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("conditional delete = %v", err)
	}
}

func TestResumableInterruptedChunk(t *testing.T) {
	h := newFakeHarness(t)
	ctx := context.Background()
	root, err := h.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	session, err := h.BeginUpload(ctx, storage.UploadRequest{
		Parent: root.ID, Name: "interrupted.bin", Precondition: storage.MustNotExist, Size: 6,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(session.Token, "http") {
		t.Fatalf("session token exposes the resumable URL: %q", session.Token)
	}
	h.fake.mu.Lock()
	h.fake.failStatus[storage.OpUploadChunk] = 503
	h.fake.mu.Unlock()
	if _, err := h.UploadChunk(ctx, session, []byte("abc")); !errors.Is(err, storage.ErrUnknownOutcome) {
		t.Fatalf("interrupted chunk = %v, want ErrUnknownOutcome", err)
	}
	session, err = h.UploadChunk(ctx, session, []byte("abc"))
	if err != nil {
		t.Fatal(err)
	}
	if session.Offset != 3 {
		t.Fatalf("offset after retry = %d", session.Offset)
	}
	session, err = h.UploadChunk(ctx, session, []byte("def"))
	if err != nil {
		t.Fatal(err)
	}
	obj, err := h.FinishUpload(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	result, err := h.Open(ctx, storage.ReadRequest{ID: obj.ID})
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(result.Body)
	_ = result.Body.Close()
	if err != nil || string(data) != "abcdef" {
		t.Fatalf("uploaded content = %q, %v", data, err)
	}
}

func TestManagedFoldersForRootSetup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/files" {
			t.Errorf("unexpected request to %s (no My Drive root lookup required)", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		switch r.Method {
		case http.MethodGet:
			filter := q.Get("q")
			for _, clause := range []string{"trashed = false", "'me' in owners", "mimeType = 'application/vnd.google-apps.folder'",
				"appProperties has { key='kasaneRoot' and value='1' }"} {
				if !strings.Contains(filter, clause) {
					t.Errorf("list does not filter by %s: %s", clause, filter)
				}
			}
			switch q.Get("pageToken") {
			case "":
				io.WriteString(w, `{"nextPageToken":"page-2","files":[{"id":"z","name":"Kasane"}]}`)
			case "page-2":
				io.WriteString(w, `{"files":[{"id":"a","name":"Kasane"}]}`)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case http.MethodPost:
			var body struct {
				Name          string
				MimeType      string
				Parents       []string
				AppProperties map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Name != "My backup" ||
				body.MimeType != FolderMimeType || body.Parents != nil || body.AppProperties["kasaneRoot"] != "1" || q.Get("fields") != "id,name" {
				t.Errorf("unexpected folder create: %+v fields=%q error=%v", body, q.Get("fields"), err)
			}
			io.WriteString(w, `{"id":"created","name":"My backup"}`)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	a, err := New(Options{RootID: "root", HTTPClient: server.Client(), APIBaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	folders, err := a.ManagedFolders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 || folders[0].ID != "a" || folders[1].ID != "z" || folders[0].Name != "Kasane" || folders[1].Name != "Kasane" {
		t.Fatalf("managed folders = %+v", folders)
	}
	folder, err := a.CreateManagedFolder(ctx, "My backup")
	if err != nil {
		t.Fatal(err)
	}
	if folder.ID != "created" || folder.Name != "My backup" {
		t.Fatalf("folder = %+v", folder)
	}
}

func TestSharedDriveRequiresDriveID(t *testing.T) {
	f := newFakeDrive(t)
	f.mu.Lock()
	f.objects[f.rootID].driveID = "shared-1"
	f.mu.Unlock()
	if _, err := f.adapter(Options{}).Root(context.Background()); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("shared root without DriveID = %v", err)
	}
	a := f.adapter(Options{DriveID: "shared-1"})
	root, err := a.Root(context.Background())
	if err != nil {
		t.Fatalf("shared root with DriveID: %v", err)
	}
	if root.ID != storage.ObjectID(f.rootID) {
		t.Fatalf("root = %+v", root)
	}
}
