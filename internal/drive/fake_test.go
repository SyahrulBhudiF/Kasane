package drive

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/storagetest"
)

type fakeFile struct {
	id       string
	parents  []string
	name     string
	mime     string
	content  []byte
	version  int64
	modified time.Time
	trashed  bool
	hidden   bool
	driveID  string
	shortcut *shortcutDetails
}

type fakeChange struct {
	seq     uint64
	fileID  string
	removed bool
}

type fakeUpload struct {
	file   *fakeFile
	total  int64
	offset int64
}

type fakeDrive struct {
	t       *testing.T
	mu      sync.Mutex
	server  *httptest.Server
	rootID  string
	driveID string

	objects  map[string]*fakeFile
	order    []string
	changes  []fakeChange
	nextSeq  uint64
	expireAt uint64
	nextID   int

	sessions    map[string]*fakeUpload
	nextSession int

	failStatus map[storage.Op]int
	interrupt  int
}

func newFakeDrive(t *testing.T) *fakeDrive {
	t.Helper()
	f := &fakeDrive{t: t, rootID: "root"}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	f.reset()
	return f
}

func (f *fakeDrive) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects = make(map[string]*fakeFile)
	f.order = nil
	f.changes = nil
	f.nextSeq = 0
	f.expireAt = 0
	f.nextID = 0
	f.sessions = make(map[string]*fakeUpload)
	f.nextSession = 0
	f.failStatus = make(map[storage.Op]int)
	f.interrupt = 0
	root := &fakeFile{
		id: f.rootID, name: "Fake Drive", mime: FolderMimeType,
		version: 1, modified: time.Unix(1_700_000_000, 0).UTC(),
	}
	f.objects[root.id] = root
	f.order = append(f.order, root.id)
}

func (f *fakeDrive) adapter(opts Options) *Adapter {
	opts.Connection = "fake-drive"
	opts.RootID = storage.ObjectID(f.rootID)
	opts.HTTPClient = f.server.Client()
	opts.APIBaseURL = f.server.URL + "/drive/v3"
	opts.UploadBaseURL = f.server.URL + "/upload/drive/v3"
	opts.PageSize = 2
	a, err := New(opts)
	if err != nil {
		f.t.Fatalf("New adapter: %v", err)
	}
	return a
}

func (f *fakeDrive) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	status := f.failStatus[opForRequest(r)]
	if status != 0 {
		delete(f.failStatus, opForRequest(r))
		f.mu.Unlock()
		http.Error(w, "injected", status)
		return
	}
	f.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/drive/v3/files":
		f.list(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
		f.get(w, r)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
		f.patch(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files":
		f.createMetadata(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/upload/drive/v3/files":
		f.createUpload(w, r)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/upload/session/"):
		f.chunk(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/drive/v3/changes/startPageToken":
		f.startToken(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/drive/v3/changes":
		f.changesPage(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
		f.delete(w, r)
	default:
		http.NotFound(w, r)
	}
}

func opForRequest(r *http.Request) storage.Op {
	switch {
	case r.URL.Path == "/drive/v3/changes/startPageToken":
		return storage.OpCurrentCursor
	case r.URL.Path == "/drive/v3/changes":
		return storage.OpChanges
	case strings.HasPrefix(r.URL.Path, "/upload/session/"):
		return storage.OpUploadChunk
	case r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files":
		return storage.OpWrite
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/upload/"):
		if r.URL.Query().Get("uploadType") == "resumable" {
			return storage.OpBeginUpload
		}
		return storage.OpWrite
	case strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
		if r.URL.Query().Get("alt") == "media" {
			return storage.OpOpen
		}
		if r.Method == http.MethodDelete {
			return storage.OpDelete
		}
		if r.URL.Query().Get("q") != "" {
			return storage.OpList
		}
		return storage.OpStat
	case r.URL.Path == "/drive/v3/files":
		return storage.OpList
	}
	return 0
}

func (f *fakeDrive) list(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parent := parentFromQuery(r.URL.Query().Get("q"))
	if parent == "" {
		http.Error(w, "bad q", http.StatusBadRequest)
		return
	}
	p, ok := f.objects[parent]
	if !ok || p.hidden {
		http.NotFound(w, r)
		return
	}
	if p.mime != FolderMimeType {
		http.Error(w, "parent is not a folder", http.StatusBadRequest)
		return
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	if pageSize <= 0 {
		pageSize = 100
	}
	offset := 0
	if tok := r.URL.Query().Get("pageToken"); tok != "" {
		var err error
		offset, err = strconv.Atoi(tok)
		if err != nil || offset < 0 {
			http.Error(w, "bad page token", http.StatusBadRequest)
			return
		}
	}
	var children []*fakeFile
	for _, id := range f.order {
		obj := f.objects[id]
		if obj == nil || obj.trashed || obj.hidden {
			continue
		}
		if len(obj.parents) == 1 && obj.parents[0] == parent {
			children = append(children, obj)
		}
	}
	sort.SliceStable(children, func(i, j int) bool { return children[i].id < children[j].id })
	start := offset
	if start > len(children) {
		start = len(children)
	}
	end := start + pageSize
	if end > len(children) {
		end = len(children)
	}
	files := make([]any, 0, end-start)
	for _, obj := range children[start:end] {
		files = append(files, f.fileJSON(obj))
	}
	resp := map[string]any{"files": files}
	if end < len(children) {
		resp["nextPageToken"] = strconv.Itoa(end)
	}
	writeJSON(w, resp)
}

func parentFromQuery(q string) string {
	const suffix = "' in parents"
	i := strings.Index(q, suffix)
	if i < 0 {
		return ""
	}
	s := q[:i]
	if strings.HasPrefix(s, "'") {
		s = s[1:]
	}
	return s
}

func (f *fakeDrive) get(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
	obj, ok := f.objects[id]
	if !ok {
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if obj.hidden {
		f.mu.Unlock()
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.URL.Query().Get("alt") == "media" {
		if obj.mime == FolderMimeType {
			f.mu.Unlock()
			http.Error(w, "folder has no media", http.StatusBadRequest)
			return
		}
		if obj.trashed {
			f.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		content := append([]byte(nil), obj.content...)
		interrupt := f.interrupt
		f.interrupt = 0
		f.mu.Unlock()
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		w.WriteHeader(http.StatusOK)
		if interrupt > 0 && interrupt < len(content) {
			_, _ = w.Write(content[:interrupt])
			return
		}
		_, _ = w.Write(content)
		return
	}
	data := f.fileJSON(obj)
	f.mu.Unlock()
	writeJSON(w, data)
}

func (f *fakeDrive) patch(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
	obj, ok := f.objects[id]
	if !ok || obj.trashed || obj.hidden {
		http.NotFound(w, r)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || body.Name == "" {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	obj.name = body.Name
	obj.version++
	obj.modified = time.Now()
	writeJSON(w, f.fileJSON(obj))
}

func (f *fakeDrive) delete(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
	obj, ok := f.objects[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if obj.mime == FolderMimeType {
		for _, child := range f.objects {
			if len(child.parents) == 1 && child.parents[0] == id {
				http.Error(w, "folder is not empty", http.StatusBadRequest)
				return
			}
		}
	}
	delete(f.objects, id)
	f.appendChangeLocked(id, true)
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeDrive) createMetadata(w http.ResponseWriter, r *http.Request) {
	var metadata map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&metadata); err != nil {
		http.Error(w, "bad metadata", http.StatusBadRequest)
		return
	}
	obj, status, detail := f.createObject(metadata, nil)
	if status != 0 {
		http.Error(w, detail, status)
		return
	}
	data := f.fileJSON(obj)
	if r.URL.Query().Get("fields") == "" {
		for key := range data {
			switch key {
			case "id", "name", "mimeType", "kind":
			default:
				delete(data, key)
			}
		}
	}
	writeJSON(w, data)
}

func (f *fakeDrive) createUpload(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("uploadType") == "resumable" {
		f.beginUpload(w, r)
		return
	}
	f.createMultipart(w, r)
}

func (f *fakeDrive) createMultipart(w http.ResponseWriter, r *http.Request) {
	mediaType := r.Header.Get("Content-Type")
	if !strings.HasPrefix(mediaType, "multipart/related") {
		http.Error(w, "expected multipart/related", http.StatusBadRequest)
		return
	}
	_, params, err := mime.ParseMediaType(mediaType)
	if err != nil {
		http.Error(w, "bad content type", http.StatusBadRequest)
		return
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	var metadata map[string]any
	var content []byte
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(part)
		if metadata == nil {
			if err := json.Unmarshal(data, &metadata); err != nil {
				http.Error(w, "bad metadata", http.StatusBadRequest)
				return
			}
		} else {
			content = data
		}
	}
	obj, status, detail := f.createObject(metadata, content)
	if status != 0 {
		http.Error(w, detail, status)
		return
	}
	writeJSON(w, f.fileJSON(obj))
}

func (f *fakeDrive) beginUpload(w http.ResponseWriter, r *http.Request) {
	var metadata map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&metadata); err != nil {
		http.Error(w, "bad metadata", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.nextSession++
	token := "session-" + strconv.Itoa(f.nextSession)
	size, _ := strconv.ParseInt(r.Header.Get("X-Upload-Content-Length"), 10, 64)
	parent := firstString(metadata["parents"])
	name, _ := metadata["name"].(string)
	mimeType, _ := metadata["mimeType"].(string)
	if parent == "" || name == "" {
		f.mu.Unlock()
		http.Error(w, "bad metadata", http.StatusBadRequest)
		return
	}
	if p, ok := f.objects[parent]; !ok || p.hidden || p.mime != FolderMimeType {
		f.mu.Unlock()
		http.Error(w, "bad parent", http.StatusBadRequest)
		return
	}
	f.sessions[token] = &fakeUpload{
		file:  &fakeFile{parents: []string{parent}, name: name, mime: mimeType},
		total: size,
	}
	f.mu.Unlock()
	w.Header().Set("Location", f.server.URL+"/upload/session/"+token)
	w.WriteHeader(http.StatusOK)
}

func (f *fakeDrive) chunk(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.URL.Path, "/upload/session/")
	f.mu.Lock()
	s := f.sessions[token]
	if s == nil {
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	rangeHeader := r.Header.Get("Content-Range")
	start, end, total, ok := parseContentRange(rangeHeader)
	if !ok || start != s.offset || end < start || total != s.total || end+1 > total {
		f.mu.Unlock()
		http.Error(w, "bad range", http.StatusBadRequest)
		return
	}
	chunk, _ := io.ReadAll(r.Body)
	if int64(len(chunk)) != end-start+1 {
		f.mu.Unlock()
		http.Error(w, "bad chunk length", http.StatusBadRequest)
		return
	}
	s.file.content = append(s.file.content, chunk...)
	s.offset = end + 1
	if s.offset < s.total {
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", s.offset-1))
		f.mu.Unlock()
		w.WriteHeader(308)
		return
	}
	obj, status, detail := f.createObjectLocked(s.file.parents[0], s.file.name, s.file.mime, s.file.content)
	delete(f.sessions, token)
	f.mu.Unlock()
	if status != 0 {
		http.Error(w, detail, status)
		return
	}
	writeJSON(w, f.fileJSON(obj))
}

func parseContentRange(h string) (start, end, total int64, ok bool) {
	const prefix = "bytes "
	if !strings.HasPrefix(h, prefix) {
		return 0, 0, 0, false
	}
	s := strings.TrimPrefix(h, prefix)
	parts := strings.SplitN(s, "/", 2)
	if len(parts) != 2 {
		return 0, 0, 0, false
	}
	rng := strings.SplitN(parts[0], "-", 2)
	if len(rng) != 2 {
		return 0, 0, 0, false
	}
	start, err1 := strconv.ParseInt(rng[0], 10, 64)
	end, err2 := strconv.ParseInt(rng[1], 10, 64)
	total, err3 := strconv.ParseInt(parts[1], 10, 64)
	return start, end, total, err1 == nil && err2 == nil && err3 == nil
}

func (f *fakeDrive) createObject(metadata map[string]any, content []byte) (*fakeFile, int, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parent := firstString(metadata["parents"])
	name, _ := metadata["name"].(string)
	mimeType, _ := metadata["mimeType"].(string)
	return f.createObjectLocked(parent, name, mimeType, content)
}

func (f *fakeDrive) createObjectLocked(parent, name, mimeType string, content []byte) (*fakeFile, int, string) {
	if parent == "" || name == "" {
		return nil, http.StatusBadRequest, "bad metadata"
	}
	p, ok := f.objects[parent]
	if !ok || p.hidden {
		return nil, http.StatusBadRequest, "bad parent"
	}
	if p.mime != FolderMimeType {
		return nil, http.StatusBadRequest, "parent is not a folder"
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	f.nextID++
	obj := &fakeFile{
		id: "file-" + strconv.Itoa(f.nextID), parents: []string{parent},
		name: name, mime: mimeType, content: append([]byte(nil), content...),
		version: 1, modified: time.Now().UTC(),
	}
	f.objects[obj.id] = obj
	f.order = append(f.order, obj.id)
	f.appendChangeLocked(obj.id, false)
	return obj, 0, ""
}

func (f *fakeDrive) startToken(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	seq := f.nextSeq
	f.mu.Unlock()
	writeJSON(w, map[string]string{"startPageToken": strconv.FormatUint(seq, 10)})
}

func (f *fakeDrive) changesPage(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	token := r.URL.Query().Get("pageToken")
	cur, err := strconv.ParseUint(token, 10, 64)
	if err != nil || cur > f.nextSeq || cur < f.expireAt {
		http.Error(w, "expired cursor", http.StatusGone)
		return
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	if pageSize <= 0 {
		pageSize = 100
	}
	var pending []fakeChange
	for _, ch := range f.changes {
		if ch.seq > cur {
			pending = append(pending, ch)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].seq < pending[j].seq })
	end := pageSize
	if end > len(pending) {
		end = len(pending)
	}
	changes := make([]any, 0, end)
	for _, ch := range pending[:end] {
		item := map[string]any{"fileId": ch.fileID, "removed": ch.removed}
		if obj, ok := f.objects[ch.fileID]; ok && !obj.hidden {
			item["file"] = f.fileJSON(obj)
		}
		changes = append(changes, item)
	}
	resp := map[string]any{"changes": changes}
	if end < len(pending) {
		resp["nextPageToken"] = strconv.FormatUint(pending[end].seq-1, 10)
	} else {
		resp["newStartPageToken"] = strconv.FormatUint(f.nextSeq, 10)
	}
	writeJSON(w, resp)
}

func (f *fakeDrive) appendChangeLocked(id string, removed bool) {
	f.nextSeq++
	f.changes = append(f.changes, fakeChange{seq: f.nextSeq, fileID: id, removed: removed})
}

func (f *fakeDrive) fileJSON(obj *fakeFile) map[string]any {
	parents := append([]string(nil), obj.parents...)
	out := map[string]any{
		"id": obj.id, "name": obj.name, "mimeType": obj.mime,
		"parents": parents, "version": strconv.FormatInt(obj.version, 10),
		"modifiedTime": obj.modified.UTC().Format(time.RFC3339Nano),
		"trashed":      obj.trashed, "driveId": obj.driveID,
	}
	if obj.mime != FolderMimeType {
		out["size"] = strconv.Itoa(len(obj.content))
	}
	if obj.shortcut != nil {
		out["shortcutDetails"] = map[string]string{
			"targetId": obj.shortcut.TargetID, "targetMimeType": obj.shortcut.TargetMimeType,
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func firstString(v any) string {
	values, ok := v.([]any)
	if !ok || len(values) == 0 {
		return ""
	}
	s, _ := values[0].(string)
	return s
}

// fakeHarness adapts the fake server and adapter to storagetest.Harness.
type fakeHarness struct {
	t       *testing.T
	fake    *fakeDrive
	adapter *Adapter
	initial storage.Capabilities
	caps    storage.Capabilities
	faults  map[storage.Op][]error
}

func newFakeHarness(t *testing.T) *fakeHarness {
	f := newFakeDrive(t)
	h := &fakeHarness{
		t: t, fake: f,
		initial: storage.Capabilities{ChangeFeed: true, ResumableUpload: true},
		faults:  make(map[storage.Op][]error),
	}
	h.caps = h.initial
	h.adapter = f.adapter(Options{})
	h.adapter.setCapabilities(h.caps)
	return h
}

func (h *fakeHarness) Reset() {
	h.fake.reset()
	h.faults = make(map[storage.Op][]error)
	h.caps = h.initial
	h.adapter = h.fake.adapter(Options{})
	h.adapter.setCapabilities(h.caps)
}

func (h *fakeHarness) take(op storage.Op) error {
	if len(h.faults[op]) == 0 {
		return nil
	}
	err := h.faults[op][0]
	h.faults[op] = h.faults[op][1:]
	return err
}

func (h *fakeHarness) Root(ctx context.Context) (storage.Root, error) {
	if err := h.take(storage.OpRoot); err != nil {
		return storage.Root{}, err
	}
	return h.adapter.Root(ctx)
}

func (h *fakeHarness) List(ctx context.Context, req storage.ListRequest) (storage.ListPage, error) {
	if err := h.take(storage.OpList); err != nil {
		return storage.ListPage{}, err
	}
	return h.adapter.List(ctx, req)
}

func (h *fakeHarness) Stat(ctx context.Context, id storage.ObjectID) (storage.Object, error) {
	if err := h.take(storage.OpStat); err != nil {
		return storage.Object{}, err
	}
	return h.adapter.Stat(ctx, id)
}

func (h *fakeHarness) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	if err := h.take(storage.OpOpen); err != nil {
		return storage.ReadResult{}, err
	}
	return h.adapter.Open(ctx, req)
}

func (h *fakeHarness) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	if err := h.take(storage.OpWrite); err != nil {
		return storage.Object{}, err
	}
	return h.adapter.Write(ctx, req)
}

func (h *fakeHarness) Delete(ctx context.Context, req storage.DeleteRequest) error {
	if err := h.take(storage.OpDelete); err != nil {
		return err
	}
	return h.adapter.Delete(ctx, req)
}

func (h *fakeHarness) CurrentCursor(ctx context.Context) (storage.Cursor, error) {
	if err := h.take(storage.OpCurrentCursor); err != nil {
		return "", err
	}
	return h.adapter.CurrentCursor(ctx)
}

func (h *fakeHarness) Changes(ctx context.Context, cursor storage.Cursor, pageSize int) (storage.ChangePage, error) {
	if err := h.take(storage.OpChanges); err != nil {
		return storage.ChangePage{}, err
	}
	return h.adapter.Changes(ctx, cursor, pageSize)
}

func (h *fakeHarness) BeginUpload(ctx context.Context, req storage.UploadRequest) (storage.UploadSession, error) {
	if err := h.take(storage.OpBeginUpload); err != nil {
		return storage.UploadSession{}, err
	}
	return h.adapter.BeginUpload(ctx, req)
}

func (h *fakeHarness) UploadChunk(ctx context.Context, session storage.UploadSession, chunk []byte) (storage.UploadSession, error) {
	if err := h.take(storage.OpUploadChunk); err != nil {
		return session, err
	}
	return h.adapter.UploadChunk(ctx, session, chunk)
}

func (h *fakeHarness) FinishUpload(ctx context.Context, session storage.UploadSession) (storage.Object, error) {
	if err := h.take(storage.OpFinishUpload); err != nil {
		return storage.Object{}, err
	}
	return h.adapter.FinishUpload(ctx, session)
}

func (h *fakeHarness) Create(ctx context.Context, parent storage.ObjectID, name string, kind storage.ObjectKind, content []byte) (storage.Object, error) {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	p, ok := h.fake.objects[string(parent)]
	if !ok || p.hidden {
		return storage.Object{}, storage.ErrNotFound
	}
	if p.mime != FolderMimeType {
		return storage.Object{}, storage.ErrInvalidRequest
	}
	if name == "" {
		h.fake.nextID++
		name = fmt.Sprintf("object-%d", h.fake.nextID)
	}
	mime := "application/octet-stream"
	if kind == storage.KindFolder {
		mime = FolderMimeType
	}
	h.fake.nextID++
	obj := &fakeFile{
		id: "file-" + strconv.Itoa(h.fake.nextID), parents: []string{string(parent)},
		name: name, mime: mime, content: append([]byte(nil), content...),
		version: 1, modified: time.Now().UTC(),
	}
	h.fake.objects[obj.id] = obj
	h.fake.order = append(h.fake.order, obj.id)
	h.fake.appendChangeLocked(obj.id, false)
	return h.object(obj), nil
}

func (h *fakeHarness) Remove(ctx context.Context, id storage.ObjectID, reason storage.RemovalReason) error {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	obj, ok := h.fake.objects[string(id)]
	if !ok {
		return storage.ErrNotFound
	}
	switch reason {
	case storage.RemovalDeleted:
		obj.trashed = true
		h.fake.appendChangeLocked(string(id), true)
	case storage.RemovalUnshared:
		obj.hidden = true
		h.fake.appendChangeLocked(string(id), true)
	case storage.RemovalMovedOut:
		obj.parents = []string{"outside"}
		h.fake.appendChangeLocked(string(id), false)
	default:
		obj.hidden = true
		h.fake.appendChangeLocked(string(id), true)
	}
	return nil
}

func (h *fakeHarness) SetCapabilities(c storage.Capabilities) {
	h.caps = c
	h.adapter.setCapabilities(c)
}

func (h *fakeHarness) FailNext(op storage.Op, err error) {
	h.faults[op] = append(h.faults[op], err)
}

func (h *fakeHarness) InterruptRead(n int, err error) {
	h.fake.mu.Lock()
	h.fake.interrupt = n
	h.fake.mu.Unlock()
}

func (h *fakeHarness) ExpireBefore(cursor storage.Cursor) error {
	n, err := strconv.ParseUint(string(cursor), 10, 64)
	if err != nil {
		return err
	}
	h.fake.mu.Lock()
	h.fake.expireAt = n + 1
	h.fake.mu.Unlock()
	return nil
}

func (h *fakeHarness) object(obj *fakeFile) storage.Object {
	out := storage.Object{
		ID: storage.ObjectID(obj.id), Name: obj.name, Kind: storage.KindFile,
		Revision: storage.Revision(strconv.FormatInt(obj.version, 10)),
		Size:     int64(len(obj.content)), ModTime: obj.modified,
	}
	if len(obj.parents) == 1 {
		out.Parent = storage.ObjectID(obj.parents[0])
	}
	if obj.mime == FolderMimeType {
		out.Kind = storage.KindFolder
		out.Size = 0
	}
	return out
}

var _ storagetest.Harness = (*fakeHarness)(nil)
var _ storage.ChangeFeed = (*fakeHarness)(nil)
var _ storage.ResumableUpload = (*fakeHarness)(nil)

func TestContract(t *testing.T) {
	storagetest.Run(t, newFakeHarness(t))
}
