package webdav

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/storagetest"
)

type testNode struct {
	kind    storage.ObjectKind
	content []byte
	modTime time.Time
	etag    string
	hidden  storage.RemovalReason
}

type testServer struct {
	mu      sync.Mutex
	nodes   map[storage.ObjectID]*testNode
	nextRev int
	weak    bool
}

func newTestServer() *testServer {
	s := &testServer{}
	s.reset()
	return s
}

func (s *testServer) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodes = map[storage.ObjectID]*testNode{
		"/": {kind: storage.KindFolder, modTime: time.Unix(1, 0), etag: `"root"`},
	}
	s.nextRev = 1
}

func (s *testServer) nextETagLocked() string {
	s.nextRev++
	if s.weak {
		return fmt.Sprintf(`W/"%d"`, s.nextRev)
	}
	return fmt.Sprintf(`"%d"`, s.nextRev)
}

func (s *testServer) createFolder(id storage.ObjectID) (storage.Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.nodes[id]; ok {
		return storage.Object{}, storage.ErrUnsupported
	}
	parent := parentID(id)
	p, ok := s.nodes[parent]
	if !ok || p.kind != storage.KindFolder || p.hidden != 0 {
		return storage.Object{}, storage.ErrNotFound
	}
	s.nodes[id] = &testNode{kind: storage.KindFolder, modTime: time.Now(), etag: s.nextETagLocked()}
	return s.objectLocked(id), nil
}

func (s *testServer) remove(id storage.ObjectID, reason storage.RemovalReason) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	node, ok := s.nodes[id]
	if !ok {
		return storage.ErrNotFound
	}
	if node.kind == storage.KindFolder {
		for child := range s.nodes {
			if child != id && parentID(child) == id && s.nodes[child].hidden == 0 {
				return storage.ErrNotEmpty
			}
		}
	}
	if reason == storage.RemovalDeleted {
		delete(s.nodes, id)
	} else {
		node.hidden = reason
	}
	return nil
}

func (s *testServer) objectLocked(id storage.ObjectID) storage.Object {
	node := s.nodes[id]
	name := nameOf(id)
	if id == "/" {
		name = "WebDAV"
	}
	size := int64(0)
	if node.kind == storage.KindFile {
		size = int64(len(node.content))
	}
	return storage.Object{
		ID: id, Parent: parentID(id), Name: name, Kind: node.kind,
		Revision: storage.Revision(node.etag), Size: size, ModTime: node.modTime,
	}
}

func (s *testServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/dav")
		if rel == "" {
			rel = "/"
		}
		id := storage.ObjectID(path.Clean(rel))
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.Method == http.MethodPut {
			s.putLocked(w, r, id)
			return
		}
		node, ok := s.nodes[id]
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if node.hidden != 0 {
			http.Error(w, "not visible", http.StatusForbidden)
			return
		}
		switch r.Method {
		case "PROPFIND":
			s.propfindLocked(w, id, r.Header.Get("Depth"))
		case http.MethodGet:
			if node.kind != storage.KindFile {
				http.Error(w, "not a file", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("ETag", node.etag)
			w.Header().Set("Content-Length", strconv.Itoa(len(node.content)))
			w.Header().Set("Last-Modified", node.modTime.UTC().Format(http.TimeFormat))
			_, _ = w.Write(node.content)
		case http.MethodDelete:
			s.deleteLocked(w, r, id)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

func (s *testServer) propfindLocked(w http.ResponseWriter, id storage.ObjectID, depth string) {
	ids := []storage.ObjectID{id}
	if depth == "1" {
		for child := range s.nodes {
			if child != id && parentID(child) == id && s.nodes[child].hidden == 0 {
				ids = append(ids, child)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
	for _, objectID := range ids {
		node := s.nodes[objectID]
		name := nameOf(objectID)
		if objectID == "/" {
			name = "WebDAV"
		}
		href := (&url.URL{Path: "/dav" + string(objectID)}).EscapedPath()
		if objectID == "/" {
			href = "/dav/"
		}
		resourceType := ""
		if node.kind == storage.KindFolder {
			resourceType = "<d:collection/>"
		}
		b.WriteString("<d:response><d:href>")
		writeXMLEscaped(&b, href)
		b.WriteString("</d:href><d:propstat><d:prop><d:displayname>")
		writeXMLEscaped(&b, name)
		b.WriteString("</d:displayname><d:resourcetype>")
		b.WriteString(resourceType)
		b.WriteString("</d:resourcetype><d:getcontentlength>")
		if node.kind == storage.KindFile {
			b.WriteString(strconv.Itoa(len(node.content)))
		} else {
			b.WriteString("0")
		}
		b.WriteString("</d:getcontentlength><d:getlastmodified>")
		b.WriteString(node.modTime.UTC().Format(http.TimeFormat))
		b.WriteString("</d:getlastmodified><d:getetag>")
		writeXMLEscaped(&b, node.etag)
		b.WriteString("</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
	}
	b.WriteString("</d:multistatus>")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = io.WriteString(w, b.String())
}

func writeXMLEscaped(b *strings.Builder, value string) {
	var escaped bytes.Buffer
	_ = xml.EscapeText(&escaped, []byte(value))
	b.Write(escaped.Bytes())
}

func (s *testServer) putLocked(w http.ResponseWriter, r *http.Request, id storage.ObjectID) {
	parent := parentID(id)
	p, ok := s.nodes[parent]
	if !ok || p.kind != storage.KindFolder || p.hidden != 0 {
		http.Error(w, "parent missing", http.StatusConflict)
		return
	}
	node, exists := s.nodes[id]
	if match := r.Header.Get("If-Match"); match != "" {
		if !exists || match != node.etag {
			http.Error(w, "precondition failed", http.StatusPreconditionFailed)
			return
		}
	}
	if r.Header.Get("If-None-Match") == "*" && exists {
		http.Error(w, "already exists", http.StatusPreconditionFailed)
		return
	}
	if exists && node.kind != storage.KindFile {
		http.Error(w, "not a file", http.StatusConflict)
		return
	}
	content, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	if !exists {
		node = &testNode{kind: storage.KindFile}
		s.nodes[id] = node
	}
	node.content = content
	node.modTime = time.Now()
	node.etag = s.nextETagLocked()
	w.Header().Set("ETag", node.etag)
	if exists {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
}

func (s *testServer) deleteLocked(w http.ResponseWriter, r *http.Request, id storage.ObjectID) {
	node := s.nodes[id]
	if match := r.Header.Get("If-Match"); match != "" && match != node.etag {
		http.Error(w, "precondition failed", http.StatusPreconditionFailed)
		return
	}
	if node.kind == storage.KindFolder {
		for child := range s.nodes {
			if child != id && parentID(child) == id && s.nodes[child].hidden == 0 {
				http.Error(w, "not empty", http.StatusConflict)
				return
			}
		}
	}
	delete(s.nodes, id)
	w.WriteHeader(http.StatusNoContent)
}

type testHarness struct {
	mu           sync.Mutex
	t            *testing.T
	server       *testServer
	httpServer   *httptest.Server
	adapter      *Adapter
	baseCaps     storage.Capabilities
	failures     map[storage.Op]error
	interrupt    int
	interruptErr error
	nextName     int
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	server := newTestServer()
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)
	base, err := url.Parse(httpServer.URL + "/dav/")
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := New(Options{BaseURL: base, HTTPClient: httpServer.Client(), Connection: "webdav-test"})
	if err != nil {
		t.Fatal(err)
	}
	return &testHarness{
		t: t, server: server, httpServer: httpServer, adapter: adapter,
		baseCaps: adapter.caps, failures: make(map[storage.Op]error),
	}
}

func (h *testHarness) Reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.server.reset()
	h.adapter.caps = h.baseCaps
	h.failures = make(map[storage.Op]error)
	h.interrupt, h.interruptErr = 0, nil
}

func (h *testHarness) Root(ctx context.Context) (storage.Root, error) {
	if err := h.failure(storage.OpRoot); err != nil {
		return storage.Root{}, err
	}
	return h.adapter.Root(ctx)
}

func (h *testHarness) List(ctx context.Context, req storage.ListRequest) (storage.ListPage, error) {
	if err := h.failure(storage.OpList); err != nil {
		return storage.ListPage{}, err
	}
	return h.adapter.List(ctx, req)
}

func (h *testHarness) Stat(ctx context.Context, id storage.ObjectID) (storage.Object, error) {
	if err := h.failure(storage.OpStat); err != nil {
		return storage.Object{}, err
	}
	return h.adapter.Stat(ctx, id)
}

func (h *testHarness) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	if err := h.failure(storage.OpOpen); err != nil {
		return storage.ReadResult{}, err
	}
	result, err := h.adapter.Open(ctx, req)
	if err != nil {
		return result, err
	}
	h.mu.Lock()
	interrupt, interruptErr := h.interrupt, h.interruptErr
	h.interrupt = 0
	h.mu.Unlock()
	if interrupt <= 0 {
		return result, nil
	}
	result.Body = &interruptBody{ReadCloser: result.Body, remaining: interrupt, err: interruptErr}
	return result, nil
}

func (h *testHarness) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	if err := h.failure(storage.OpWrite); err != nil {
		return storage.Object{}, err
	}
	return h.adapter.Write(ctx, req)
}

func (h *testHarness) Delete(ctx context.Context, req storage.DeleteRequest) error {
	if err := h.failure(storage.OpDelete); err != nil {
		return err
	}
	return h.adapter.Delete(ctx, req)
}

func (h *testHarness) Create(ctx context.Context, parent storage.ObjectID, name string, kind storage.ObjectKind, content []byte) (storage.Object, error) {
	if name == "" {
		h.nextName++
		name = fmt.Sprintf("generated-%d", h.nextName)
	}
	id, err := joinID(parent, name)
	if err != nil {
		return storage.Object{}, err
	}
	h.server.mu.Lock()
	_, exists := h.server.nodes[id]
	h.server.mu.Unlock()
	if exists {
		return storage.Object{}, storage.ErrUnsupported
	}
	if kind == storage.KindFolder {
		return h.server.createFolder(id)
	}
	return h.adapter.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: parent, Name: name, Precondition: storage.MustNotExist, Size: int64(len(content)),
		},
		Content: bytes.NewReader(content),
	})
}

func (h *testHarness) Remove(ctx context.Context, id storage.ObjectID, reason storage.RemovalReason) error {
	return h.server.remove(id, reason)
}

func (h *testHarness) SetCapabilities(caps storage.Capabilities) {
	h.adapter.caps = caps
}

func (h *testHarness) FailNext(op storage.Op, err error) {
	if err == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failures[op] = err
}

func (h *testHarness) InterruptRead(n int, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.interrupt = n
	h.interruptErr = err
	if h.interruptErr == nil {
		h.interruptErr = storage.ErrRetryable
	}
}

func (h *testHarness) ExpireBefore(storage.Cursor) error { return nil }

func (h *testHarness) failure(op storage.Op) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.failures[op]
	delete(h.failures, op)
	return err
}

type interruptBody struct {
	io.ReadCloser
	remaining int
	err       error
}

func (b *interruptBody) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		return 0, b.err
	}
	if len(p) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= n
	if err != nil {
		return n, err
	}
	if b.remaining == 0 {
		return n, b.err
	}
	return n, nil
}

func (h *testHarness) CurrentCursor(ctx context.Context) (storage.Cursor, error) {
	return h.adapter.CurrentCursor(ctx)
}

func (h *testHarness) Changes(ctx context.Context, cursor storage.Cursor, pageSize int) (storage.ChangePage, error) {
	return h.adapter.Changes(ctx, cursor, pageSize)
}

func (h *testHarness) BeginUpload(ctx context.Context, req storage.UploadRequest) (storage.UploadSession, error) {
	return h.adapter.BeginUpload(ctx, req)
}

func (h *testHarness) UploadChunk(ctx context.Context, session storage.UploadSession, chunk []byte) (storage.UploadSession, error) {
	return h.adapter.UploadChunk(ctx, session, chunk)
}

func (h *testHarness) FinishUpload(ctx context.Context, session storage.UploadSession) (storage.Object, error) {
	return h.adapter.FinishUpload(ctx, session)
}

var _ storagetest.Harness = (*testHarness)(nil)

func TestContract(t *testing.T) {
	storagetest.Run(t, newTestHarness(t))
}

func TestAdapterRejectsCrossHostRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("cross-host redirect was followed")
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	base, _ := url.Parse(server.URL + "/dav/")
	adapter, err := New(Options{BaseURL: base, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Root(context.Background()); err == nil {
		t.Fatal("cross-host redirect did not fail")
	}
}

func TestAdapterBasicAuthAndVisibility(t *testing.T) {
	server := newTestServer()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "user" || pass != "app-password" {
			w.Header().Set("WWW-Authenticate", `Basic realm="kasane"`)
			http.Error(w, "auth required", http.StatusUnauthorized)
			return
		}
		server.handler().ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	base, _ := url.Parse(httpServer.URL + "/dav/")
	adapter, err := New(Options{
		BaseURL: base,
		HTTPClient: &http.Client{Transport: &basicAuthTransport{
			base: httpServer.Client().Transport, user: "user", password: "app-password",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Root(context.Background()); err != nil {
		t.Fatalf("authenticated Root: %v", err)
	}
}

type basicAuthTransport struct {
	base     http.RoundTripper
	user     string
	password string
}

func (t *basicAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.SetBasicAuth(t.user, t.password)
	return t.base.RoundTrip(clone)
}
