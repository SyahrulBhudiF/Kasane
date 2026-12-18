package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// BeginUpload starts a resumable create. Conditional updates are blocked.
func (a *Adapter) BeginUpload(ctx context.Context, req storage.UploadRequest) (storage.UploadSession, error) {
	if err := req.Validate(); err != nil {
		return storage.UploadSession{}, err
	}
	if !a.capabilities().ResumableUpload {
		return storage.UploadSession{}, fmt.Errorf("%w: resumable upload disabled", storage.ErrUnsupported)
	}
	if req.Precondition != storage.MustNotExist {
		return storage.UploadSession{}, fmt.Errorf("%w: Drive has no conditional update", storage.ErrUnsupported)
	}
	if req.Size < 0 {
		return storage.UploadSession{}, fmt.Errorf("%w: resumable upload needs a known size", storage.ErrInvalidRequest)
	}
	parent, err := a.Stat(ctx, req.Parent)
	if err != nil {
		return storage.UploadSession{}, err
	}
	if parent.Kind != storage.KindFolder {
		return storage.UploadSession{}, fmt.Errorf("%w: parent is not a folder", storage.ErrInvalidRequest)
	}
	metadata := map[string]any{
		"name":     req.Name,
		"parents":  []string{string(req.Parent)},
		"mimeType": "application/octet-stream",
	}
	if !req.ModTime.IsZero() {
		metadata["modifiedTime"] = req.ModTime.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
	}
	body, err := json.Marshal(metadata)
	if err != nil {
		return storage.UploadSession{}, err
	}
	q := url.Values{}
	q.Set("uploadType", "resumable")
	q.Set("supportsAllDrives", "true")
	q.Set("fields", fileFields)
	reqHTTP, err := http.NewRequestWithContext(ctx, http.MethodPost, a.uploadBase+"/files?"+q.Encode(), bytes.NewReader(body))
	if err != nil {
		return storage.UploadSession{}, fmt.Errorf("%w: build upload request", storage.ErrInvalidRequest)
	}
	reqHTTP.Header.Set("Content-Type", "application/json; charset=UTF-8")
	reqHTTP.Header.Set("X-Upload-Content-Type", "application/octet-stream")
	reqHTTP.Header.Set("X-Upload-Content-Length", strconv.FormatInt(req.Size, 10))
	resp, err := a.httpClient.Do(reqHTTP)
	if err != nil {
		return storage.UploadSession{}, fmt.Errorf("%w: begin upload", storage.ErrUnknownOutcome)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return storage.UploadSession{}, responseError(resp, true)
	}
	sessionURL := resp.Header.Get("Location")
	if sessionURL == "" {
		return storage.UploadSession{}, fmt.Errorf("%w: upload response has no session", storage.ErrUnknownOutcome)
	}
	token, err := newSessionToken()
	if err != nil {
		return storage.UploadSession{}, err
	}
	session := &uploadSession{url: sessionURL, req: req}
	a.mu.Lock()
	a.sessions[token] = session
	a.mu.Unlock()
	return storage.UploadSession{Token: token, Offset: 0}, nil
}

// UploadChunk sends one chunk. A 308 response reports the bytes Drive actually
// accepted, which may be fewer than the chunk sent.
func (a *Adapter) UploadChunk(ctx context.Context, session storage.UploadSession, chunk []byte) (storage.UploadSession, error) {
	if err := session.Validate(); err != nil {
		return session, err
	}
	a.mu.Lock()
	s := a.sessions[session.Token]
	a.mu.Unlock()
	if s == nil {
		return session, fmt.Errorf("%w: unknown or expired upload session", storage.ErrInvalidRequest)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.complete {
		return session, fmt.Errorf("%w: upload session is complete", storage.ErrInvalidRequest)
	}
	if session.Offset != s.offset {
		return storage.UploadSession{Token: session.Token, Offset: s.offset},
			fmt.Errorf("%w: offset %d, expected %d", storage.ErrInvalidRequest, session.Offset, s.offset)
	}
	if len(chunk) == 0 {
		return storage.UploadSession{Token: session.Token, Offset: s.offset},
			fmt.Errorf("%w: empty chunk", storage.ErrInvalidRequest)
	}
	if s.req.Size >= 0 && s.offset+int64(len(chunk)) > s.req.Size {
		return storage.UploadSession{Token: session.Token, Offset: s.offset},
			fmt.Errorf("%w: chunk exceeds declared size", storage.ErrInvalidRequest)
	}
	start := s.offset
	end := start + int64(len(chunk)) - 1
	total := s.req.Size
	reqHTTP, err := http.NewRequestWithContext(ctx, http.MethodPut, s.url, bytes.NewReader(chunk))
	if err != nil {
		return storage.UploadSession{Token: session.Token, Offset: s.offset}, fmt.Errorf("%w: build chunk", storage.ErrInvalidRequest)
	}
	reqHTTP.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	reqHTTP.Header.Set("Content-Type", "application/octet-stream")
	resp, err := a.httpClient.Do(reqHTTP)
	if err != nil {
		return storage.UploadSession{Token: session.Token, Offset: s.offset},
			fmt.Errorf("%w: upload chunk", storage.ErrUnknownOutcome)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 308:
		s.offset = acceptedOffset(resp.Header.Get("Range"), s.offset)
		return storage.UploadSession{Token: session.Token, Offset: s.offset}, nil
	case http.StatusOK, http.StatusCreated:
		var file fileResource
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&file); err != nil {
			return storage.UploadSession{Token: session.Token, Offset: s.offset},
				fmt.Errorf("%w: could not confirm the created file", storage.ErrUnknownOutcome)
		}
		obj, err := a.mapFile(&file)
		if err != nil || obj.ID == "" || obj.Parent != s.req.Parent || obj.Name != s.req.Name || obj.Kind != storage.KindFile {
			return storage.UploadSession{Token: session.Token, Offset: s.offset},
				fmt.Errorf("%w: could not confirm the created file", storage.ErrUnknownOutcome)
		}
		a.remember(obj)
		s.object = obj
		s.offset = s.req.Size
		s.complete = true
		return storage.UploadSession{Token: session.Token, Offset: s.offset}, nil
	case http.StatusNotFound:
		a.mu.Lock()
		delete(a.sessions, session.Token)
		a.mu.Unlock()
		return session, fmt.Errorf("%w: upload session expired", storage.ErrInvalidRequest)
	default:
		return storage.UploadSession{Token: session.Token, Offset: s.offset}, responseError(resp, true)
	}
}

func acceptedOffset(rangeHeader string, current int64) int64 {
	if rangeHeader == "" {
		return current
	}
	// Drive returns bytes=0-42 for the accepted prefix.
	const prefix = "bytes="
	if !strings.HasPrefix(rangeHeader, prefix) {
		return current
	}
	parts := strings.SplitN(strings.TrimPrefix(rangeHeader, prefix), "-", 2)
	if len(parts) != 2 {
		return current
	}
	end, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || end < 0 {
		return current
	}
	return end + 1
}

// FinishUpload returns the object committed by the final chunk.
func (a *Adapter) FinishUpload(ctx context.Context, session storage.UploadSession) (storage.Object, error) {
	if err := session.Validate(); err != nil {
		return storage.Object{}, err
	}
	a.mu.Lock()
	s := a.sessions[session.Token]
	a.mu.Unlock()
	if s == nil {
		return storage.Object{}, fmt.Errorf("%w: unknown or expired upload session", storage.ErrInvalidRequest)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.complete {
		return storage.Object{}, fmt.Errorf("%w: upload is not complete", storage.ErrInvalidRequest)
	}
	a.mu.Lock()
	delete(a.sessions, session.Token)
	a.mu.Unlock()
	return s.object, nil
}
