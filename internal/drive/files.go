package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// AccountInfo is non-secret display metadata for the signed-in Google Drive
// account returned by Drive's /about endpoint.
type AccountInfo struct {
	Email       string
	DisplayName string
}

// AccountInfo reads the signed-in Google user's display metadata.
func (a *Adapter) AccountInfo(ctx context.Context) (AccountInfo, error) {
	q := url.Values{}
	q.Set("fields", "user(emailAddress,displayName)")
	var resp struct {
		User struct {
			EmailAddress string `json:"emailAddress"`
			DisplayName  string `json:"displayName"`
		} `json:"user"`
	}
	if err := a.getJSON(ctx, a.apiBase+"/about?"+q.Encode(), &resp); err != nil {
		return AccountInfo{}, err
	}
	return AccountInfo{
		Email:       resp.User.EmailAddress,
		DisplayName: resp.User.DisplayName,
	}, nil
}

// List returns direct children of a folder under the selected root.
func (a *Adapter) List(ctx context.Context, req storage.ListRequest) (storage.ListPage, error) {
	if err := req.Validate(); err != nil {
		return storage.ListPage{}, err
	}
	parent, err := a.Stat(ctx, req.Parent)
	if err != nil {
		return storage.ListPage{}, err
	}
	if parent.Kind != storage.KindFolder {
		return storage.ListPage{}, fmt.Errorf("%w: parent is not a folder", storage.ErrInvalidRequest)
	}
	pageSize := req.PageSize
	if pageSize == 0 {
		pageSize = a.pageSize
	}
	if pageSize > 1000 {
		pageSize = 1000
	}
	q := url.Values{}
	q.Set("q", fmt.Sprintf("'%s' in parents and trashed = false", req.Parent))
	q.Set("pageSize", strconv.Itoa(pageSize))
	q.Set("fields", "nextPageToken,files("+fileFields+")")
	q.Set("supportsAllDrives", "true")
	q.Set("spaces", "drive")
	if a.driveID != "" {
		q.Set("corpora", "drive")
		q.Set("driveId", a.driveID)
		q.Set("includeItemsFromAllDrives", "true")
	} else {
		q.Set("corpora", "user")
	}
	if req.Cursor != "" {
		q.Set("pageToken", string(req.Cursor))
	}
	var page fileList
	if err := a.getJSON(ctx, a.apiBase+"/files?"+q.Encode(), &page); err != nil {
		return storage.ListPage{}, err
	}
	out := make([]storage.Object, 0, len(page.Files))
	for i := range page.Files {
		file := &page.Files[i]
		if file.Trashed {
			continue
		}
		if file.DriveID != "" {
			if a.driveID == "" {
				a.recordIssue(Issue{
					ID: storage.ObjectID(file.ID), Name: file.Name, MimeType: file.MimeType,
					Detail: "shared-drive object is outside the selected My Drive root",
				})
				continue
			}
			if file.DriveID != a.driveID {
				continue
			}
		}
		obj, err := a.mapFile(file)
		if err != nil {
			if !errors.Is(err, storage.ErrUnsupported) {
				return storage.ListPage{}, err
			}
			continue
		}
		if obj.Parent != req.Parent {
			continue
		}
		a.remember(obj)
		out = append(out, obj)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return storage.ListPage{Objects: out, Next: storage.Cursor(page.NextPageToken)}, nil
}

// Stat returns metadata for one object under the selected root.
func (a *Adapter) Stat(ctx context.Context, id storage.ObjectID) (storage.Object, error) {
	if id == "" {
		return storage.Object{}, fmt.Errorf("%w: stat needs an object ID", storage.ErrInvalidRequest)
	}
	file, err := a.getFile(ctx, id)
	if err != nil {
		return storage.Object{}, err
	}
	if id == a.rootID {
		if file.Trashed {
			return storage.Object{}, storage.ErrNotFound
		}
		if file.MimeType != FolderMimeType {
			return storage.Object{}, fmt.Errorf("%w: root is not a folder", storage.ErrUnsupported)
		}
		obj := storage.Object{
			ID: storage.ObjectID(file.ID), Name: file.Name, Kind: storage.KindFolder,
		}
		if file.Version != "" {
			obj.Revision = storage.Revision(file.Version)
		} else if file.ModifiedTime != "" {
			obj.Revision = storage.Revision(file.ModifiedTime)
		} else {
			obj.Revision = "0"
		}
		return obj, nil
	}
	obj, err := a.mapVisible(ctx, file)
	if err != nil {
		return storage.Object{}, err
	}
	a.remember(obj)
	return obj, nil
}

// Open downloads a file's bytes.
func (a *Adapter) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	if err := req.Validate(); err != nil {
		return storage.ReadResult{}, err
	}
	obj, err := a.Stat(ctx, req.ID)
	if err != nil {
		return storage.ReadResult{}, err
	}
	if obj.Kind != storage.KindFile {
		return storage.ReadResult{}, fmt.Errorf("%w: object is not a file", storage.ErrInvalidRequest)
	}
	q := url.Values{}
	q.Set("alt", "media")
	q.Set("supportsAllDrives", "true")
	resp, err := a.do(ctx, http.MethodGet, a.apiBase+"/files/"+url.PathEscape(string(req.ID))+"?"+q.Encode(), nil, "", false)
	if err != nil {
		return storage.ReadResult{}, err
	}
	return storage.ReadResult{Object: obj, Body: &retryBody{ReadCloser: resp.Body}}, nil
}

type retryBody struct {
	io.ReadCloser
}

func (r *retryBody) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return n, err
		}
		return n, fmt.Errorf("%w: interrupted download", storage.ErrRetryable)
	}
	return n, err
}

const managedRootProperty = "kasaneRoot"

// ManagedFolders lists app-created sync roots owned by the signed-in user.
// It does not traverse My Drive or require access to the My Drive root.
func (a *Adapter) ManagedFolders(ctx context.Context) ([]storage.Root, error) {
	q := url.Values{
		"q": {"trashed = false and 'me' in owners and mimeType = '" + FolderMimeType +
			"' and appProperties has { key='" + managedRootProperty + "' and value='1' }"},
		"fields": {"nextPageToken,files(id,name)"},
		"spaces": {"drive"}, "corpora": {"user"},
		"pageSize": {strconv.Itoa(a.pageSize)},
	}
	var folders []storage.Root
	for {
		var page fileList
		if err := a.getJSON(ctx, a.apiBase+"/files?"+q.Encode(), &page); err != nil {
			return nil, err
		}
		for _, file := range page.Files {
			folders = append(folders, storage.Root{ID: storage.ObjectID(file.ID), Name: file.Name})
		}
		if page.NextPageToken == "" {
			break
		}
		q.Set("pageToken", page.NextPageToken)
	}
	sort.Slice(folders, func(i, j int) bool {
		if folders[i].Name != folders[j].Name {
			return folders[i].Name < folders[j].Name
		}
		return folders[i].ID < folders[j].ID
	})
	return folders, nil
}

// CreateManagedFolder creates a sync root in My Drive. Omitting parents lets
// Drive place it there without first reading the My Drive root's metadata.
func (a *Adapter) CreateManagedFolder(ctx context.Context, name string) (storage.Root, error) {
	if !storage.ValidName(name) {
		return storage.Root{}, fmt.Errorf("%w: folder needs a valid name", storage.ErrInvalidRequest)
	}
	body, err := json.Marshal(map[string]any{
		"name": name, "mimeType": FolderMimeType,
		"appProperties": map[string]string{managedRootProperty: "1"},
	})
	if err != nil {
		return storage.Root{}, err
	}
	q := url.Values{}
	q.Set("fields", "id,name")
	resp, err := a.do(ctx, http.MethodPost, a.apiBase+"/files?"+q.Encode(), bytes.NewReader(body),
		"application/json; charset=UTF-8", true)
	if err != nil {
		return storage.Root{}, err
	}
	defer resp.Body.Close()
	var file fileResource
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&file); err != nil {
		return storage.Root{}, fmt.Errorf("%w: decode created folder response: %v", storage.ErrUnknownOutcome, err)
	}
	if file.ID == "" {
		return storage.Root{}, fmt.Errorf("%w: created folder response is missing an ID", storage.ErrUnknownOutcome)
	}
	return storage.Root{ID: storage.ObjectID(file.ID), Name: file.Name}, nil
}

// ReserveFolderID obtains a Drive-generated ID to journal before creation.
func (a *Adapter) ReserveFolderID(ctx context.Context) (storage.ObjectID, error) {
	var result struct {
		IDs []string `json:"ids"`
	}
	if err := a.getJSON(ctx, a.apiBase+"/files/generateIds?count=1&space=drive&type=files", &result); err != nil {
		return "", err
	}
	if len(result.IDs) != 1 || result.IDs[0] == "" {
		return "", fmt.Errorf("%w: Drive returned no folder ID", storage.ErrRetryable)
	}
	return storage.ObjectID(result.IDs[0]), nil
}

// CreateFolder can be retried with the same reserved ID without creating a
// second object. A 409 or an uncertain response is checked by that exact ID.
func (a *Adapter) CreateFolder(ctx context.Context, parent, id storage.ObjectID, name string) (storage.Object, error) {
	if parent == "" || id == "" || !storage.ValidName(name) {
		return storage.Object{}, storage.ErrInvalidRequest
	}
	folder, err := a.Stat(ctx, parent)
	if err != nil {
		return storage.Object{}, err
	}
	if folder.Kind != storage.KindFolder {
		return storage.Object{}, storage.ErrInvalidRequest
	}
	body, err := json.Marshal(map[string]any{
		"id": string(id), "name": name, "parents": []string{string(parent)}, "mimeType": FolderMimeType,
	})
	if err != nil {
		return storage.Object{}, err
	}
	q := url.Values{}
	q.Set("supportsAllDrives", "true")
	q.Set("fields", fileFields)
	resp, err := a.do(ctx, http.MethodPost, a.apiBase+"/files?"+q.Encode(), bytes.NewReader(body), "application/json; charset=UTF-8", true)
	if err == nil {
		var file fileResource
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&file)
		resp.Body.Close()
		if decodeErr == nil {
			obj, mapErr := a.mapVisible(ctx, &file)
			if mapErr == nil && obj.ID == id && obj.Parent == parent && obj.Name == name && obj.Kind == storage.KindFolder {
				a.remember(obj)
				return obj, nil
			}
		}
		err = storage.ErrUnknownOutcome
	}
	if !errors.Is(err, storage.ErrUnknownOutcome) {
		return storage.Object{}, err
	}
	obj, statErr := a.Stat(ctx, id)
	if statErr != nil {
		if errors.Is(statErr, storage.ErrNotFound) || errors.Is(statErr, storage.ErrRetryable) {
			return storage.Object{}, fmt.Errorf("%w: folder create not confirmed", storage.ErrRetryable)
		}
		return storage.Object{}, statErr
	}
	if obj.ID != id || obj.Parent != parent || obj.Name != name || obj.Kind != storage.KindFolder {
		return storage.Object{}, storage.ErrStaleRevision
	}
	return obj, nil
}

// Write creates a file with a bounded in-memory multipart request. Drive v3
// has no documented conditional update, so updates are blocked rather than
// raced.
func (a *Adapter) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	if err := req.Validate(); err != nil {
		return storage.Object{}, err
	}
	if req.Precondition != storage.MustNotExist {
		return storage.Object{}, fmt.Errorf("%w: Drive has no conditional update", storage.ErrUnsupported)
	}
	parent, err := a.Stat(ctx, req.Parent)
	if err != nil {
		return storage.Object{}, err
	}
	if parent.Kind != storage.KindFolder {
		return storage.Object{}, fmt.Errorf("%w: parent is not a folder", storage.ErrInvalidRequest)
	}
	var content bytes.Buffer
	n, err := io.Copy(&content, io.LimitReader(req.Content, a.maxSimple+1))
	if err != nil {
		return storage.Object{}, err
	}
	if n > a.maxSimple {
		return storage.Object{}, fmt.Errorf("%w: file exceeds simple-write limit; use resumable upload", storage.ErrUnsupported)
	}
	if req.Size >= 0 && n != req.Size {
		return storage.Object{}, fmt.Errorf("%w: content is %d bytes, expected %d", storage.ErrInvalidRequest, n, req.Size)
	}

	metadata := map[string]any{
		"name":     req.Name,
		"parents":  []string{string(req.Parent)},
		"mimeType": "application/octet-stream",
	}
	if !req.ModTime.IsZero() {
		metadata["modifiedTime"] = req.ModTime.UTC().Format(time.RFC3339Nano)
	}
	metaJSON, err := json.Marshal(metadata)
	if err != nil {
		return storage.Object{}, err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	metaPart, err := writer.CreatePart(map[string][]string{
		"Content-Type":        {"application/json; charset=UTF-8"},
		"Content-Disposition": {`form-data; name="metadata"`},
	})
	if err != nil {
		return storage.Object{}, err
	}
	if _, err := metaPart.Write(metaJSON); err != nil {
		return storage.Object{}, err
	}
	mediaPart, err := writer.CreatePart(map[string][]string{
		"Content-Type":        {"application/octet-stream"},
		"Content-Disposition": {`form-data; name="file"`},
	})
	if err != nil {
		return storage.Object{}, err
	}
	if _, err := mediaPart.Write(content.Bytes()); err != nil {
		return storage.Object{}, err
	}
	if err := writer.Close(); err != nil {
		return storage.Object{}, err
	}

	q := url.Values{}
	q.Set("uploadType", "multipart")
	q.Set("supportsAllDrives", "true")
	q.Set("fields", fileFields)
	resp, err := a.do(ctx, http.MethodPost, a.uploadBase+"/files?"+q.Encode(), &body,
		"multipart/related; boundary="+writer.Boundary(), true)
	if err != nil {
		return storage.Object{}, err
	}
	defer resp.Body.Close()
	var file fileResource
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&file); err != nil {
		return storage.Object{}, fmt.Errorf("%w: could not confirm the created file", storage.ErrUnknownOutcome)
	}
	obj, err := a.mapFile(&file)
	if err != nil || obj.ID == "" || obj.Parent != req.Parent || obj.Name != req.Name || obj.Kind != storage.KindFile {
		return storage.Object{}, fmt.Errorf("%w: could not confirm the created file", storage.ErrUnknownOutcome)
	}
	a.remember(obj)
	return obj, nil
}

// Delete is blocked because Drive does not offer a documented revision
// precondition for deletion.
func (a *Adapter) Delete(ctx context.Context, req storage.DeleteRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if req.ID == a.rootID {
		return fmt.Errorf("%w: cannot delete the selected root", storage.ErrInvalidRequest)
	}
	return fmt.Errorf("%w: Drive has no conditional delete", storage.ErrUnsupported)
}
