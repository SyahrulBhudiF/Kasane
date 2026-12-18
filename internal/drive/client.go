package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

type fileResource struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	MimeType        string           `json:"mimeType"`
	Parents         []string         `json:"parents"`
	Version         string           `json:"version"`
	Size            string           `json:"size"`
	ModifiedTime    string           `json:"modifiedTime"`
	MD5Checksum     string           `json:"md5Checksum"`
	Trashed         bool             `json:"trashed"`
	DriveID         string           `json:"driveId"`
	ShortcutDetails *shortcutDetails `json:"shortcutDetails"`
}

type shortcutDetails struct {
	TargetID       string `json:"targetId"`
	TargetMimeType string `json:"targetMimeType"`
}

type fileList struct {
	NextPageToken string         `json:"nextPageToken"`
	Files         []fileResource `json:"files"`
}

type startPageToken struct {
	StartPageToken string `json:"startPageToken"`
}

type changeResource struct {
	FileID     string        `json:"fileId"`
	Removed    bool          `json:"removed"`
	ChangeType string        `json:"changeType"`
	File       *fileResource `json:"file"`
}

type changeList struct {
	NextPageToken     string           `json:"nextPageToken"`
	NewStartPageToken string           `json:"newStartPageToken"`
	Changes           []changeResource `json:"changes"`
}

type apiErrorBody struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

const fileFields = "id,name,mimeType,parents,version,size,modifiedTime,md5Checksum,trashed,driveId,shortcutDetails"

func (a *Adapter) getFile(ctx context.Context, id storage.ObjectID) (*fileResource, error) {
	q := url.Values{}
	q.Set("fields", fileFields)
	q.Set("supportsAllDrives", "true")
	var out fileResource
	if err := a.getJSON(ctx, a.apiBase+"/files/"+url.PathEscape(string(id))+"?"+q.Encode(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *Adapter) getJSON(ctx context.Context, rawURL string, out any) error {
	resp, err := a.do(ctx, http.MethodGet, rawURL, nil, "", false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
		return fmt.Errorf("%w: drive response could not be decoded: %v", storage.ErrRetryable, err)
	}
	return nil
}

func (a *Adapter) do(ctx context.Context, method, rawURL string, body io.Reader, contentType string, write bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("%w: build request", storage.ErrInvalidRequest)
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		if write {
			return nil, fmt.Errorf("%w: network request failed", storage.ErrUnknownOutcome)
		}
		return nil, fmt.Errorf("%w: network request failed", storage.ErrRetryable)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	return nil, responseError(resp, write)
}

func responseError(resp *http.Response, write bool) error {
	defer resp.Body.Close()
	var body apiErrorBody
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	for _, detail := range body.Error.Errors {
		if detail.Reason == "storageQuotaExceeded" {
			return storage.ErrInsufficientStorage
		}
	}
	reason := ""
	if len(body.Error.Errors) > 0 {
		reason = body.Error.Errors[0].Reason
	}
	status := resp.StatusCode
	switch status {
	case http.StatusInsufficientStorage:
		return storage.ErrInsufficientStorage
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: HTTP 401", storage.ErrAuthRequired)
	case http.StatusForbidden:
		switch reason {
		case "rateLimitExceeded", "userRateLimitExceeded", "quotaExceeded":
			return fmt.Errorf("%w: HTTP 403 %s", storage.ErrRetryable, reason)
		case "insufficientFilePermissions", "cannotAccessFile", "appNotAuthorizedToFile", "forbidden":
			return fmt.Errorf("%w: HTTP 403 %s", storage.ErrNotVisible, reason)
		default:
			return fmt.Errorf("%w: HTTP 403", storage.ErrNotVisible)
		}
	case http.StatusNotFound:
		return fmt.Errorf("%w: HTTP 404", storage.ErrNotFound)
	case http.StatusGone:
		return fmt.Errorf("%w: HTTP 410", storage.ErrCursorExpired)
	case http.StatusPreconditionFailed:
		return fmt.Errorf("%w: HTTP 412", storage.ErrStaleRevision)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%w: HTTP 429", storage.ErrRetryable)
	case http.StatusRequestTimeout:
		if write {
			return fmt.Errorf("%w: HTTP 408", storage.ErrUnknownOutcome)
		}
		return fmt.Errorf("%w: HTTP 408", storage.ErrRetryable)
	case http.StatusBadRequest:
		return fmt.Errorf("%w: HTTP 400", storage.ErrInvalidRequest)
	case http.StatusConflict:
		if write {
			return fmt.Errorf("%w: HTTP 409", storage.ErrUnknownOutcome)
		}
		return fmt.Errorf("%w: HTTP 409", storage.ErrInvalidRequest)
	}
	if status >= 500 {
		if write {
			return fmt.Errorf("%w: HTTP %d", storage.ErrUnknownOutcome, status)
		}
		return fmt.Errorf("%w: HTTP %d", storage.ErrRetryable, status)
	}
	return fmt.Errorf("%w: HTTP %d", storage.ErrInvalidRequest, status)
}

func classify(file *fileResource) (storage.ObjectKind, *Issue) {
	if file.Trashed {
		return 0, nil
	}
	if file.ShortcutDetails != nil || file.MimeType == ShortcutMimeType ||
		strings.HasPrefix(file.MimeType, "application/vnd.google-apps.drive-sdk") {
		return 0, &Issue{
			ID: storage.ObjectID(file.ID), Name: file.Name, MimeType: file.MimeType,
			Detail: "Drive shortcuts are not ordinary file bytes",
		}
	}
	if file.MimeType == FolderMimeType {
		if !storage.ValidName(file.Name) {
			return 0, &Issue{ID: storage.ObjectID(file.ID), Name: file.Name, MimeType: file.MimeType, Detail: "invalid Drive folder name"}
		}
		return storage.KindFolder, nil
	}
	if file.MimeType == "" || strings.HasPrefix(file.MimeType, "application/vnd.google-apps.") {
		return 0, &Issue{
			ID: storage.ObjectID(file.ID), Name: file.Name, MimeType: file.MimeType,
			Detail: "Google Workspace documents are not exposed as file bytes",
		}
	}
	if !storage.ValidName(file.Name) {
		return 0, &Issue{ID: storage.ObjectID(file.ID), Name: file.Name, MimeType: file.MimeType, Detail: "invalid Drive file name"}
	}
	return storage.KindFile, nil
}

func (a *Adapter) mapFile(file *fileResource) (storage.Object, error) {
	if file.Trashed {
		return storage.Object{}, storage.ErrNotFound
	}
	kind, issue := classify(file)
	if issue != nil {
		a.recordIssue(*issue)
		return storage.Object{}, fmt.Errorf("%w: %s", storage.ErrUnsupported, issue.Detail)
	}
	if len(file.Parents) != 1 {
		a.recordIssue(Issue{
			ID: storage.ObjectID(file.ID), Name: file.Name, MimeType: file.MimeType,
			Detail: "Drive object has multiple parents; the sync tree is ambiguous",
		})
		return storage.Object{}, fmt.Errorf("%w: multiple parents", storage.ErrUnsupported)
	}
	obj := storage.Object{
		ID:     storage.ObjectID(file.ID),
		Parent: storage.ObjectID(file.Parents[0]),
		Name:   file.Name,
		Kind:   kind,
		MD5:    file.MD5Checksum,
	}
	if file.Version != "" {
		obj.Revision = storage.Revision(file.Version)
	} else if file.ModifiedTime != "" {
		obj.Revision = storage.Revision(file.ModifiedTime)
	} else {
		obj.Revision = "0"
	}
	if kind == storage.KindFile {
		obj.Size = -1
		if file.Size != "" {
			if n, err := strconv.ParseInt(file.Size, 10, 64); err == nil {
				obj.Size = n
			}
		}
	}
	if file.ModifiedTime != "" {
		if t, err := time.Parse(time.RFC3339Nano, file.ModifiedTime); err == nil {
			obj.ModTime = t
		} else if t, err := time.Parse(time.RFC3339, file.ModifiedTime); err == nil {
			obj.ModTime = t
		}
	}
	return obj, nil
}

// underRoot walks the parent chain. A file outside the selected folder is not
// visible to this connection even when the OAuth grant can see it.
func (a *Adapter) underRoot(ctx context.Context, file *fileResource) (bool, error) {
	if file.ID == string(a.rootID) {
		return true, nil
	}
	if len(file.Parents) != 1 {
		return false, nil
	}
	parent := file.Parents[0]
	seen := make(map[string]struct{})
	for depth := 0; depth < 100; depth++ {
		if parent == string(a.rootID) {
			return true, nil
		}
		if _, ok := seen[parent]; ok {
			return false, nil
		}
		seen[parent] = struct{}{}
		p, err := a.getFile(ctx, storage.ObjectID(parent))
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrNotVisible) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if p.Trashed || len(p.Parents) != 1 {
			return false, nil
		}
		parent = p.Parents[0]
	}
	return false, nil
}

func (a *Adapter) mapVisible(ctx context.Context, file *fileResource) (storage.Object, error) {
	obj, err := a.mapFile(file)
	if err != nil {
		return storage.Object{}, err
	}
	ok, err := a.underRoot(ctx, file)
	if err != nil {
		return storage.Object{}, err
	}
	if !ok {
		return storage.Object{}, storage.ErrNotVisible
	}
	return obj, nil
}
