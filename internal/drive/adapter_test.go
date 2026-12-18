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
	"sync"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

func TestDriveCreateDistinguishesStorageQuotaFromRateLimit(t *testing.T) {
	for _, tc := range []struct {
		reason string
		want   error
	}{
		{"storageQuotaExceeded", storage.ErrInsufficientStorage},
		{"quotaExceeded", storage.ErrRetryable},
		{"userRateLimitExceeded", storage.ErrRetryable},
		{"insufficientFilePermissions", storage.ErrNotVisible},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/files/root" {
					_ = json.NewEncoder(w).Encode(fileResource{ID: "root", MimeType: FolderMimeType})
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/files" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"error":{"errors":[{"reason":"`+tc.reason+`"}]}}`)
			}))
			defer server.Close()
			a, err := New(Options{RootID: "root", HTTPClient: server.Client(), APIBaseURL: server.URL, UploadBaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			req := storage.UploadRequest{Parent: "root", Name: "upload.txt", Size: 4, Precondition: storage.MustNotExist}
			if _, err := a.Write(context.Background(), storage.WriteRequest{UploadRequest: req, Content: strings.NewReader("data")}); !errors.Is(err, tc.want) {
				t.Fatalf("multipart create = %v, want %v", err, tc.want)
			}
			if _, err := a.BeginUpload(context.Background(), req); !errors.Is(err, tc.want) {
				t.Fatalf("resumable create = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestDriveResumableCreateValidatesResponse(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"malformed JSON", `{`},
		{"missing ID", `{"name":"upload.txt","mimeType":"application/octet-stream","parents":["root"]}`},
		{"wrong name", `{"id":"f1","name":"other.txt","mimeType":"application/octet-stream","parents":["root"]}`},
		{"wrong parent", `{"id":"f1","name":"upload.txt","mimeType":"application/octet-stream","parents":["elsewhere"]}`},
		{"folder kind", `{"id":"f1","name":"upload.txt","mimeType":"` + FolderMimeType + `","parents":["root"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/files/root":
					_ = json.NewEncoder(w).Encode(fileResource{ID: "root", MimeType: FolderMimeType})
				case r.Method == http.MethodPost && r.URL.Path == "/files":
					w.Header().Set("Location", server.URL+"/session/1")
					w.WriteHeader(http.StatusOK)
				case r.Method == http.MethodPut && r.URL.Path == "/session/1":
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, tc.body)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			a, err := New(Options{RootID: "root", HTTPClient: server.Client(), APIBaseURL: server.URL, UploadBaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			session, err := a.BeginUpload(context.Background(), storage.UploadRequest{
				Parent: "root", Name: "upload.txt", Size: 4, Precondition: storage.MustNotExist,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.UploadChunk(context.Background(), session, []byte("data")); !errors.Is(err, storage.ErrUnknownOutcome) {
				t.Fatalf("UploadChunk = %v, want ErrUnknownOutcome", err)
			}
		})
	}
}

func TestDriveAccountInfoReadsUserMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/about" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"user":{"emailAddress":"work@example.com","displayName":"Work Account"}}`)
	}))
	defer server.Close()
	a, err := New(Options{RootID: "root", HTTPClient: server.Client(), APIBaseURL: server.URL, UploadBaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.AccountInfo(context.Background())
	if err != nil {
		t.Fatalf("AccountInfo: %v", err)
	}
	if info.Email != "work@example.com" || info.DisplayName != "Work Account" {
		t.Fatalf("AccountInfo = %+v", info)
	}
}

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

func TestReserveFolderID(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		want           storage.ObjectID
		wantErr        error
	}{
		{name: "one ID", response: `{"ids":["reserved"]}`, want: "reserved"},
		{name: "no IDs", response: `{"ids":[]}`, wantErr: storage.ErrRetryable},
		{name: "empty ID", response: `{"ids":[""]}`, wantErr: storage.ErrRetryable},
		{name: "multiple IDs", response: `{"ids":["a","b"]}`, wantErr: storage.ErrRetryable},
		{name: "malformed response", response: `{"ids":`, wantErr: storage.ErrRetryable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/files/generateIds" ||
					r.URL.Query().Get("count") != "1" || r.URL.Query().Get("space") != "drive" || r.URL.Query().Get("type") != "files" {
					t.Errorf("unexpected ID request: %s %s", r.Method, r.URL.String())
				}
				io.WriteString(w, tc.response)
			}))
			defer server.Close()
			a, err := New(Options{RootID: "root", HTTPClient: server.Client(), APIBaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			id, err := a.ReserveFolderID(context.Background())
			if id != tc.want || !errors.Is(err, tc.wantErr) {
				t.Fatalf("ReserveFolderID = %q, %v; want %q, %v", id, err, tc.want, tc.wantErr)
			}
		})
	}
}

// folderCreateServer checks every request, including the exact-ID recovery
// lookup. The selected parent is itself nested below the root.
type folderCreateServer struct {
	mu           sync.Mutex
	posts        int
	lookups      int
	postStatus   int
	postBody     string
	lookupStatus int
	lookupBody   string
}

const folderResource = `{"id":"reserved","name":"child","mimeType":"application/vnd.google-apps.folder","parents":["parent"],"version":"1"}`

func (f *folderCreateServer) serve(t *testing.T) *Adapter {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/files/root":
			io.WriteString(w, `{"id":"root","name":"Root","mimeType":"application/vnd.google-apps.folder"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/files/parent":
			io.WriteString(w, `{"id":"parent","name":"Parent","mimeType":"application/vnd.google-apps.folder","parents":["root"]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/files/other-parent":
			io.WriteString(w, `{"id":"other-parent","name":"Other","mimeType":"application/vnd.google-apps.folder","parents":["root"]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/files/reserved":
			f.lookups++
			if f.lookupStatus != 0 {
				w.WriteHeader(f.lookupStatus)
			}
			io.WriteString(w, f.lookupBody)
		case r.Method == http.MethodPost && r.URL.Path == "/files":
			f.posts++
			var body struct {
				ID       string   `json:"id"`
				Name     string   `json:"name"`
				MimeType string   `json:"mimeType"`
				Parents  []string `json:"parents"`
			}
			err := json.NewDecoder(r.Body).Decode(&body)
			if err != nil || body.ID != "reserved" || body.Name != "child" || body.MimeType != FolderMimeType ||
				len(body.Parents) != 1 || body.Parents[0] != "parent" ||
				r.URL.Query().Get("supportsAllDrives") != "true" || r.URL.Query().Get("fields") != fileFields {
				t.Errorf("bad folder request: %+v, query=%s, err=%v", body, r.URL.RawQuery, err)
			}
			if f.postStatus != 0 {
				w.WriteHeader(f.postStatus)
			}
			io.WriteString(w, f.postBody)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	a, err := New(Options{RootID: "root", HTTPClient: server.Client(), APIBaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCreateFolderAndRepeat(t *testing.T) {
	f := &folderCreateServer{postBody: folderResource, lookupBody: folderResource}
	a := f.serve(t)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if i == 1 {
			f.mu.Lock()
			f.postStatus = http.StatusConflict
			f.mu.Unlock()
		}
		obj, err := a.CreateFolder(ctx, "parent", "reserved", "child")
		if err != nil || obj.ID != "reserved" || obj.Parent != "parent" || obj.Name != "child" || obj.Kind != storage.KindFolder {
			t.Fatalf("create %d = %+v, %v", i+1, obj, err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.posts != 2 || f.lookups != 1 {
		t.Fatalf("posts=%d exact-ID lookups=%d, want 2 and 1", f.posts, f.lookups)
	}
}

func TestCreateFolderRecovery(t *testing.T) {
	for _, tc := range []struct {
		name         string
		postStatus   int
		postBody     string
		lookupStatus int
		lookupBody   string
		wantErr      error
	}{
		{name: "server failure after create", postStatus: http.StatusServiceUnavailable, lookupBody: folderResource},
		{name: "malformed success", postBody: `{"id":`, lookupBody: folderResource},
		{name: "mismatched success recovered by ID", postBody: strings.Replace(folderResource, `"child"`, `"wrong"`, 1), lookupBody: folderResource},
		{name: "not yet found", postStatus: http.StatusConflict, lookupStatus: http.StatusNotFound, wantErr: storage.ErrRetryable},
		{name: "lookup unavailable", postStatus: http.StatusConflict, lookupStatus: http.StatusServiceUnavailable, wantErr: storage.ErrRetryable},
		{name: "malformed lookup", postStatus: http.StatusConflict, lookupBody: `{"id":`, wantErr: storage.ErrRetryable},
		{name: "wrong ID", postStatus: http.StatusConflict, lookupBody: strings.Replace(folderResource, `"reserved"`, `"wrong"`, 1), wantErr: storage.ErrStaleRevision},
		{name: "wrong name", postStatus: http.StatusConflict, lookupBody: strings.Replace(folderResource, `"child"`, `"wrong"`, 1), wantErr: storage.ErrStaleRevision},
		{name: "wrong parent", postStatus: http.StatusConflict, lookupBody: strings.Replace(folderResource, `"parent"`, `"other-parent"`, 1), wantErr: storage.ErrStaleRevision},
		{name: "not a folder", postStatus: http.StatusConflict, lookupBody: strings.Replace(folderResource, FolderMimeType, "text/plain", 1), wantErr: storage.ErrStaleRevision},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &folderCreateServer{postStatus: tc.postStatus, postBody: tc.postBody, lookupStatus: tc.lookupStatus, lookupBody: tc.lookupBody}
			a := f.serve(t)
			obj, err := a.CreateFolder(context.Background(), "parent", "reserved", "child")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("CreateFolder = %+v, %v; want error %v", obj, err, tc.wantErr)
			}
			if tc.wantErr == nil && (obj.ID != "reserved" || obj.Parent != "parent" || obj.Name != "child" || obj.Kind != storage.KindFolder) {
				t.Fatalf("recovered wrong object: %+v", obj)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.posts != 1 || f.lookups != 1 {
				t.Fatalf("posts=%d exact-ID lookups=%d, want 1 each", f.posts, f.lookups)
			}
		})
	}
}

func TestCreateFolderRejectsInvalidRequest(t *testing.T) {
	f := &folderCreateServer{}
	a := f.serve(t)
	for _, tc := range []struct{ parent, id, name string }{
		{"", "reserved", "child"}, {"parent", "", "child"}, {"parent", "reserved", "../child"},
	} {
		if _, err := a.CreateFolder(context.Background(), storage.ObjectID(tc.parent), storage.ObjectID(tc.id), tc.name); !errors.Is(err, storage.ErrInvalidRequest) {
			t.Errorf("CreateFolder(%q, %q, %q) = %v", tc.parent, tc.id, tc.name, err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.posts != 0 || f.lookups != 0 {
		t.Fatalf("invalid requests sent: posts=%d lookups=%d", f.posts, f.lookups)
	}
}
