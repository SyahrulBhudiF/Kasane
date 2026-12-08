// Package webdav implements the storage.Provider contract over RFC 4918
// WebDAV. It uses collection listings and strong ETags; it deliberately does
// not advertise a change feed or resumable uploads because neither is part of
// the portable WebDAV baseline.
package webdav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// Options configures one selected WebDAV collection.
type Options struct {
	// BaseURL is the selected collection URL. It must be absolute and is
	// treated as a trust boundary; redirects to another host are refused.
	BaseURL *url.URL
	// HTTPClient must carry the connection's Basic or bearer authentication.
	// It is cloned so the adapter can install its redirect policy.
	HTTPClient *http.Client
	// Connection identifies the configured account/server.
	Connection storage.ConnectionID
	// RootName is the display name shown by the desktop. It defaults to the
	// final path component of BaseURL.
	RootName string
	// DisableConditionalWrites is for servers without usable strong ETags.
	// Updates and deletes then return ErrUnsupported instead of risking a
	// blind overwrite. Creates still use If-None-Match.
	DisableConditionalWrites bool
}

// Adapter is safe for concurrent use. All state is immutable after New.
type Adapter struct {
	base       *url.URL
	client     *http.Client
	connection storage.ConnectionID
	rootName   string
	caps       storage.Capabilities
}

// New validates opts and returns an adapter for one collection.
func New(opts Options) (*Adapter, error) {
	if opts.BaseURL == nil {
		return nil, fmt.Errorf("%w: WebDAV base URL is required", storage.ErrInvalidRequest)
	}
	base := *opts.BaseURL
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, fmt.Errorf("%w: WebDAV base URL must be http or https", storage.ErrInvalidRequest)
	}
	if base.Host == "" {
		return nil, fmt.Errorf("%w: WebDAV base URL has no host", storage.ErrInvalidRequest)
	}
	if base.Path == "" {
		base.Path = "/"
	}
	if !strings.HasSuffix(base.Path, "/") {
		base.Path += "/"
	}
	base.RawQuery, base.Fragment = "", ""
	if opts.HTTPClient == nil {
		return nil, fmt.Errorf("%w: WebDAV HTTP client is required", storage.ErrInvalidRequest)
	}
	client := *opts.HTTPClient
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) != 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			return errors.New("webdav: refusing a cross-host redirect")
		}
		if len(via) >= 10 {
			return errors.New("webdav: too many redirects")
		}
		return nil
	}
	connection := opts.Connection
	if connection == "" {
		connection = "webdav"
	}
	name := opts.RootName
	if name == "" {
		name = path.Base(strings.TrimSuffix(base.Path, "/"))
		if name == "." || name == "/" {
			name = "WebDAV"
		}
	}
	caps := storage.Capabilities{
		ConditionalUpdate: !opts.DisableConditionalWrites,
		ConditionalDelete: !opts.DisableConditionalWrites,
		UniqueNames:       true,
	}
	return &Adapter{
		base: &base, client: &client, connection: connection, rootName: name, caps: caps,
	}, nil
}

// Root verifies the selected collection and returns its capabilities.
func (a *Adapter) Root(ctx context.Context) (storage.Root, error) {
	obj, err := a.Stat(ctx, "/")
	if err != nil {
		return storage.Root{}, err
	}
	if obj.Kind != storage.KindFolder {
		return storage.Root{}, fmt.Errorf("%w: WebDAV root is not a collection", storage.ErrInvalidRequest)
	}
	return storage.Root{
		Connection: a.connection, ID: "/", Name: a.rootName, Capabilities: a.caps,
	}, nil
}

// List returns direct children. WebDAV has no standard pagination, so the
// adapter fetches one collection listing and slices it with an opaque offset
// cursor. A collection changing between pages can cause a skipped or repeated
// entry; callers treat a complete listing as the observation boundary.
func (a *Adapter) List(ctx context.Context, req storage.ListRequest) (storage.ListPage, error) {
	if err := req.Validate(); err != nil {
		return storage.ListPage{}, err
	}
	parent, err := a.Stat(ctx, req.Parent)
	if err != nil {
		return storage.ListPage{}, err
	}
	if parent.Kind != storage.KindFolder {
		return storage.ListPage{}, fmt.Errorf("%w: WebDAV parent is not a collection", storage.ErrInvalidRequest)
	}
	objects, err := a.list(ctx, req.Parent)
	if err != nil {
		return storage.ListPage{}, err
	}
	start := 0
	if req.Cursor != "" {
		start, err = strconv.Atoi(string(req.Cursor))
		if err != nil || start < 0 || start > len(objects) {
			return storage.ListPage{}, fmt.Errorf("%w: invalid WebDAV listing cursor", storage.ErrInvalidRequest)
		}
	}
	end := len(objects)
	if req.PageSize > 0 && start+req.PageSize < end {
		end = start + req.PageSize
	}
	page := storage.ListPage{Objects: append([]storage.Object(nil), objects[start:end]...)}
	if end < len(objects) {
		page.Next = storage.Cursor(strconv.Itoa(end))
	}
	return page, nil
}

// Stat returns one object's current metadata.
func (a *Adapter) Stat(ctx context.Context, id storage.ObjectID) (storage.Object, error) {
	objects, err := a.propfind(ctx, id, "0")
	if err != nil {
		return storage.Object{}, err
	}
	for _, obj := range objects {
		if obj.ID == id {
			return obj, nil
		}
	}
	return storage.Object{}, fmt.Errorf("%w: WebDAV object is absent from PROPFIND", storage.ErrNotFound)
}

// Open returns a file's current bytes. A collection is not readable as a file.
func (a *Adapter) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	if err := req.Validate(); err != nil {
		return storage.ReadResult{}, err
	}
	obj, err := a.Stat(ctx, req.ID)
	if err != nil {
		return storage.ReadResult{}, err
	}
	if obj.Kind != storage.KindFile {
		return storage.ReadResult{}, fmt.Errorf("%w: WebDAV collection is not a file", storage.ErrInvalidRequest)
	}
	u, err := a.urlFor(req.ID)
	if err != nil {
		return storage.ReadResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return storage.ReadResult{}, fmt.Errorf("%w: build WebDAV read", storage.ErrInvalidRequest)
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return storage.ReadResult{}, fmt.Errorf("%w: WebDAV read failed", storage.ErrRetryable)
	}
	if err := readStatus(resp); err != nil {
		_ = resp.Body.Close()
		return storage.ReadResult{}, err
	}
	if etag := strongETag(resp.Header.Get("ETag")); etag != "" {
		obj.Revision = storage.Revision(etag)
	}
	if resp.ContentLength >= 0 {
		obj.Size = resp.ContentLength
	}
	return storage.ReadResult{Object: obj, Body: resp.Body}, nil
}

// Write creates or updates one file. Creates use If-None-Match: * and updates
// use If-Match with the caller's strong ETag. The destination is checked first
// so a server that ignores a conditional header cannot turn a create into an
// overwrite.
func (a *Adapter) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	if err := req.Validate(); err != nil {
		return storage.Object{}, err
	}
	if req.Precondition == storage.MustMatchRevision && !a.caps.ConditionalUpdate {
		return storage.Object{}, fmt.Errorf("%w: WebDAV conditional update is disabled", storage.ErrUnsupported)
	}
	if _, err := a.Stat(ctx, req.Parent); err != nil {
		return storage.Object{}, err
	}
	var dest storage.ObjectID
	var err error
	switch req.Precondition {
	case storage.MustNotExist:
		dest, err = joinID(req.Parent, req.Name)
	case storage.MustMatchRevision:
		var clean string
		clean, err = validID(req.ID)
		dest = storage.ObjectID(clean)
		if err == nil && req.Name != "" && req.Name != nameOf(req.ID) {
			err = fmt.Errorf("%w: WebDAV update cannot rename", storage.ErrUnsupported)
		}
	default:
		err = fmt.Errorf("%w: unknown WebDAV precondition", storage.ErrInvalidRequest)
	}
	if err != nil {
		return storage.Object{}, err
	}

	existing, statErr := a.Stat(ctx, dest)
	switch req.Precondition {
	case storage.MustNotExist:
		if statErr == nil {
			return storage.Object{}, fmt.Errorf("%w: WebDAV destination already exists", storage.ErrStaleRevision)
		}
		if !errors.Is(statErr, storage.ErrNotFound) {
			return storage.Object{}, statErr
		}
	case storage.MustMatchRevision:
		if statErr != nil {
			return storage.Object{}, statErr
		}
		if existing.Kind != storage.KindFile {
			return storage.Object{}, fmt.Errorf("%w: WebDAV destination is not a file", storage.ErrInvalidRequest)
		}
		if !strongRevision(existing.Revision) {
			return storage.Object{}, fmt.Errorf("%w: WebDAV server has no strong ETag", storage.ErrUnsupported)
		}
	}

	u, err := a.urlFor(dest)
	if err != nil {
		return storage.Object{}, err
	}
	body := req.Content
	if req.Size >= 0 {
		body = &sizedReader{reader: req.Content, remaining: req.Size}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), body)
	if err != nil {
		return storage.Object{}, fmt.Errorf("%w: build WebDAV write", storage.ErrInvalidRequest)
	}
	httpReq.Header.Set("Content-Type", "application/octet-stream")
	if req.Size >= 0 {
		httpReq.ContentLength = req.Size
	}
	if req.Precondition == storage.MustNotExist {
		httpReq.Header.Set("If-None-Match", "*")
	} else {
		httpReq.Header.Set("If-Match", string(req.Expected))
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return storage.Object{}, fmt.Errorf("%w: WebDAV content is shorter than declared", storage.ErrInvalidRequest)
		}
		return storage.Object{}, fmt.Errorf("%w: WebDAV write outcome is unknown", storage.ErrUnknownOutcome)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
	case resp.StatusCode == http.StatusPreconditionFailed:
		return storage.Object{}, fmt.Errorf("%w: WebDAV precondition failed", storage.ErrStaleRevision)
	case resp.StatusCode == http.StatusUnauthorized:
		return storage.Object{}, fmt.Errorf("%w: WebDAV authentication required", storage.ErrAuthRequired)
	case resp.StatusCode == http.StatusForbidden:
		return storage.Object{}, fmt.Errorf("%w: WebDAV write is not visible", storage.ErrNotVisible)
	case resp.StatusCode == http.StatusNotFound:
		return storage.Object{}, fmt.Errorf("%w: WebDAV parent is missing", storage.ErrNotFound)
	case resp.StatusCode == http.StatusConflict:
		return storage.Object{}, fmt.Errorf("%w: WebDAV destination conflicts", storage.ErrStaleRevision)
	case resp.StatusCode == http.StatusLocked || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return storage.Object{}, fmt.Errorf("%w: WebDAV write failed with HTTP %d", storage.ErrUnknownOutcome, resp.StatusCode)
	default:
		return storage.Object{}, fmt.Errorf("%w: WebDAV write failed with HTTP %d", storage.ErrInvalidRequest, resp.StatusCode)
	}
	updated, statErr := a.Stat(ctx, dest)
	if statErr != nil {
		// The write may have applied. Do not report a failure that invites a
		// blind replay; return the best metadata available.
		updated = storage.Object{
			ID: dest, Parent: parentID(dest), Name: nameOf(dest), Kind: storage.KindFile,
			Revision: storage.Revision(strongETag(resp.Header.Get("ETag"))), Size: req.Size,
		}
		if updated.Revision == "" {
			return storage.Object{}, fmt.Errorf("%w: WebDAV write applied but metadata is unavailable", storage.ErrUnknownOutcome)
		}
	}
	return updated, nil
}

// Delete removes one file or empty collection when the server can enforce the
// caller's ETag precondition.
func (a *Adapter) Delete(ctx context.Context, req storage.DeleteRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if req.ID == "/" {
		return fmt.Errorf("%w: cannot delete the WebDAV root", storage.ErrInvalidRequest)
	}
	if !a.caps.ConditionalDelete {
		return fmt.Errorf("%w: WebDAV conditional delete is disabled", storage.ErrUnsupported)
	}
	existing, err := a.Stat(ctx, req.ID)
	if err != nil {
		return err
	}
	if !strongRevision(existing.Revision) {
		return fmt.Errorf("%w: WebDAV server has no strong ETag", storage.ErrUnsupported)
	}
	u, err := a.urlFor(req.ID)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, u.String(), nil)
	if err != nil {
		return fmt.Errorf("%w: build WebDAV delete", storage.ErrInvalidRequest)
	}
	httpReq.Header.Set("If-Match", string(req.Expected))
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("%w: WebDAV delete outcome is unknown", storage.ErrUnknownOutcome)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusPreconditionFailed:
		return fmt.Errorf("%w: WebDAV delete precondition failed", storage.ErrStaleRevision)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: WebDAV object is missing", storage.ErrNotFound)
	case resp.StatusCode == http.StatusConflict:
		return fmt.Errorf("%w: WebDAV collection is not empty", storage.ErrNotEmpty)
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%w: WebDAV authentication required", storage.ErrAuthRequired)
	case resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: WebDAV delete is not visible", storage.ErrNotVisible)
	case resp.StatusCode == http.StatusLocked || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return fmt.Errorf("%w: WebDAV delete failed with HTTP %d", storage.ErrUnknownOutcome, resp.StatusCode)
	default:
		return fmt.Errorf("%w: WebDAV delete failed with HTTP %d", storage.ErrInvalidRequest, resp.StatusCode)
	}
}

// CurrentCursor reports that WebDAV has no portable change feed.
func (a *Adapter) CurrentCursor(context.Context) (storage.Cursor, error) {
	return "", fmt.Errorf("%w: WebDAV has no change feed", storage.ErrUnsupported)
}

// Changes reports that WebDAV has no portable change feed.
func (a *Adapter) Changes(context.Context, storage.Cursor, int) (storage.ChangePage, error) {
	return storage.ChangePage{}, fmt.Errorf("%w: WebDAV has no change feed", storage.ErrUnsupported)
}

// BeginUpload reports that WebDAV has no portable resumable upload.
func (a *Adapter) BeginUpload(context.Context, storage.UploadRequest) (storage.UploadSession, error) {
	return storage.UploadSession{}, fmt.Errorf("%w: WebDAV has no resumable upload", storage.ErrUnsupported)
}

// UploadChunk reports that WebDAV has no portable resumable upload.
func (a *Adapter) UploadChunk(context.Context, storage.UploadSession, []byte) (storage.UploadSession, error) {
	return storage.UploadSession{}, fmt.Errorf("%w: WebDAV has no resumable upload", storage.ErrUnsupported)
}

// FinishUpload reports that WebDAV has no portable resumable upload.
func (a *Adapter) FinishUpload(context.Context, storage.UploadSession) (storage.Object, error) {
	return storage.Object{}, fmt.Errorf("%w: WebDAV has no resumable upload", storage.ErrUnsupported)
}

func (a *Adapter) list(ctx context.Context, parent storage.ObjectID) ([]storage.Object, error) {
	objects, err := a.propfind(ctx, parent, "1")
	if err != nil {
		return nil, err
	}
	out := make([]storage.Object, 0, len(objects))
	for _, obj := range objects {
		if obj.ID == parent {
			continue
		}
		out = append(out, obj)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

type sizedReader struct {
	reader    io.Reader
	remaining int64
}

func (r *sizedReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.reader.Read(p)
	r.remaining -= int64(n)
	if errors.Is(err, io.EOF) && r.remaining > 0 {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

func strongETag(value string) string {
	value = strings.TrimSpace(value)
	if len(value) < 2 || strings.HasPrefix(value, "W/") || value[0] != '"' || value[len(value)-1] != '"' {
		return ""
	}
	return value
}

func strongRevision(rev storage.Revision) bool {
	return strongETag(string(rev)) != ""
}

func readStatus(resp *http.Response) error {
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%w: WebDAV authentication required", storage.ErrAuthRequired)
	case resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: WebDAV object is not visible", storage.ErrNotVisible)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: WebDAV object is missing", storage.ErrNotFound)
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return fmt.Errorf("%w: WebDAV read failed with HTTP %d", storage.ErrRetryable, resp.StatusCode)
	default:
		return fmt.Errorf("%w: WebDAV read failed with HTTP %d", storage.ErrInvalidRequest, resp.StatusCode)
	}
}

var _ storage.Provider = (*Adapter)(nil)
var _ storage.ChangeFeed = (*Adapter)(nil)
var _ storage.ResumableUpload = (*Adapter)(nil)
