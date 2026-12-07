package fixture

import (
	"context"
	"fmt"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// BeginUpload implements storage.ResumableUpload.
func (a *Adapter) BeginUpload(ctx context.Context, req storage.UploadRequest) (storage.UploadSession, error) {
	if err := ctx.Err(); err != nil {
		return storage.UploadSession{}, err
	}
	if err := req.Validate(); err != nil {
		return storage.UploadSession{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.ResumableUpload {
		return storage.UploadSession{}, storage.ErrUnsupported
	}
	if err := a.takeFaultLocked(storage.OpBeginUpload); err != nil {
		return storage.UploadSession{}, err
	}
	if _, err := a.folderLocked(req.Parent); err != nil {
		return storage.UploadSession{}, err
	}
	if req.Precondition == storage.MustMatchRevision {
		if !a.caps.ConditionalUpdate {
			return storage.UploadSession{}, storage.ErrUnsupported
		}
		rec, ok := a.objects[req.ID]
		if !ok {
			if _, hidden := a.hidden[req.ID]; hidden {
				return storage.UploadSession{}, storage.ErrNotVisible
			}
			return storage.UploadSession{}, storage.ErrNotFound
		}
		if rec.object.Kind != storage.KindFile {
			return storage.UploadSession{}, fmt.Errorf("%w: cannot write a folder", storage.ErrInvalidRequest)
		}
		if rec.object.Revision != req.Expected {
			return storage.UploadSession{}, storage.ErrStaleRevision
		}
	}
	a.nextUpload++
	token := fmt.Sprintf("upload-%d", a.nextUpload)
	a.uploads[token] = &upload{req: req}
	return storage.UploadSession{Token: token}, nil
}

// UploadChunk implements storage.ResumableUpload.
func (a *Adapter) UploadChunk(ctx context.Context, session storage.UploadSession, chunk []byte) (storage.UploadSession, error) {
	if err := ctx.Err(); err != nil {
		return storage.UploadSession{}, err
	}
	if err := session.Validate(); err != nil {
		return storage.UploadSession{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.ResumableUpload {
		return storage.UploadSession{}, storage.ErrUnsupported
	}
	if err := a.takeFaultLocked(storage.OpUploadChunk); err != nil {
		return storage.UploadSession{}, err
	}
	up, ok := a.uploads[session.Token]
	if !ok {
		return storage.UploadSession{}, fmt.Errorf("%w: unknown upload session", storage.ErrInvalidRequest)
	}
	if session.Offset != up.offset {
		return storage.UploadSession{}, fmt.Errorf("%w: offset %d, want %d", storage.ErrInvalidRequest, session.Offset, up.offset)
	}
	if up.req.Size >= 0 && up.offset+int64(len(chunk)) > up.req.Size {
		return storage.UploadSession{}, fmt.Errorf("%w: too much content", storage.ErrInvalidRequest)
	}
	_, _ = up.content.Write(chunk)
	up.offset += int64(len(chunk))
	return storage.UploadSession{Token: session.Token, Offset: up.offset}, nil
}

// FinishUpload implements storage.ResumableUpload.
func (a *Adapter) FinishUpload(ctx context.Context, session storage.UploadSession) (storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return storage.Object{}, err
	}
	if err := session.Validate(); err != nil {
		return storage.Object{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.caps.ResumableUpload {
		return storage.Object{}, storage.ErrUnsupported
	}
	if err := a.takeFaultLocked(storage.OpFinishUpload); err != nil {
		return storage.Object{}, err
	}
	up, ok := a.uploads[session.Token]
	if !ok {
		return storage.Object{}, fmt.Errorf("%w: unknown upload session", storage.ErrInvalidRequest)
	}
	if session.Offset != up.offset {
		return storage.Object{}, fmt.Errorf("%w: offset %d, want %d", storage.ErrInvalidRequest, session.Offset, up.offset)
	}
	if up.req.Size >= 0 && up.offset != up.req.Size {
		return storage.Object{}, fmt.Errorf("%w: incomplete upload", storage.ErrInvalidRequest)
	}
	obj, err := a.writeLocked(up.req, up.content.Bytes())
	if err != nil {
		delete(a.uploads, session.Token)
		return storage.Object{}, err
	}
	delete(a.uploads, session.Token)
	return obj, nil
}
