package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// Rename changes a file's name by ID. Drive's update endpoint has no
// documented server-enforced content precondition, so this method never
// replaces bytes; it checks Expected before the metadata patch as a best-effort
// guard against a concurrent rename.
func (a *Adapter) Rename(ctx context.Context, req storage.RenameRequest) (storage.Object, error) {
	if req.ID == "" || !storage.ValidName(req.Name) {
		return storage.Object{}, fmt.Errorf("%w: rename needs an ID and a valid name", storage.ErrInvalidRequest)
	}
	current, err := a.Stat(ctx, req.ID)
	if err != nil {
		return storage.Object{}, err
	}
	if current.Kind != storage.KindFile {
		return storage.Object{}, fmt.Errorf("%w: only files can be renamed", storage.ErrUnsupported)
	}
	if req.Expected != "" && current.Revision != req.Expected {
		return storage.Object{}, storage.ErrStaleRevision
	}
	body, err := json.Marshal(map[string]string{"name": req.Name})
	if err != nil {
		return storage.Object{}, err
	}
	fields := url.QueryEscape("id,name,mimeType,parents,version,size,modifiedTime,trashed,driveId,shortcutDetails")
	resp, err := a.do(ctx, http.MethodPatch,
		a.apiBase+"/files/"+url.PathEscape(string(req.ID))+"?fields="+fields,
		bytes.NewReader(body), "application/json", true)
	if err != nil {
		return storage.Object{}, err
	}
	defer resp.Body.Close()
	var file fileResource
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&file); err != nil {
		return storage.Object{}, fmt.Errorf("%w: rename response", storage.ErrUnknownOutcome)
	}
	obj, err := a.mapFile(&file)
	if err != nil {
		return storage.Object{}, err
	}
	a.remember(obj)
	return obj, nil
}
