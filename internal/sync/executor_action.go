package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

type executionResult struct {
	baseline       *BaselineEntry
	removeBaseline bool
	effectApplied  bool
	createdFolder  storage.ObjectID
	err            error
}

func failure(err error) executionResult { return executionResult{err: err} }

func (e *Executor) execute(ctx context.Context, item Item) executionResult {
	if err := e.checkTransferPathKind(item.Action.Path, item.Action.Kind == ActionCreateRemoteFolder); err != nil {
		return failure(err)
	}
	if action := item.Action; action.Reason == ReasonResolutionKeepBoth && action.DependsOn == "" && !action.Create {
		// A replacement without a durable conflict copy could lose the
		// remote version. A create is safe on its own.
		return failure(fmt.Errorf("%w: keep both requires an ordered conflict copy", ErrUnsupportedConflict))
	}
	switch item.Action.Kind {
	case ActionUpload:
		return e.executeUpload(ctx, item)
	case ActionDownload:
		return e.executeDownload(ctx, item)
	case ActionDeleteRemote:
		return e.executeDeleteRemote(ctx, item)
	case ActionDeleteLocal:
		return e.executeDeleteLocal(ctx, item)
	case ActionCopyLocal:
		return e.executeCopyLocal(ctx, item)
	case ActionCreateRemoteFolder:
		return e.executeCreateRemoteFolder(ctx, item)
	default:
		return failure(fmt.Errorf("%w: unknown action", ErrUnsupportedConflict))
	}
}

// Check again at the effect boundary: a queued path can outlive the scan that
// observed it. os.Root separately enforces containment during the actual I/O.
func (e *Executor) checkTransferPath(rel string) error {
	return e.checkTransferPathKind(rel, false)
}

func (e *Executor) checkTransferPathKind(rel string, directory bool) error {
	if !validTransferPath(rel) {
		return ErrInvalidPath
	}
	var prefix string
	for part := range strings.SplitSeq(rel, "/") {
		prefix = path.Join(prefix, part)
		info, err := e.root.Lstat(prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if (prefix != rel || directory) && !info.IsDir() || prefix == rel && !directory && !info.Mode().IsRegular() {
			return ErrLocalChanged
		}
	}
	return nil
}

func (e *Executor) executeCreateRemoteFolder(ctx context.Context, item Item) executionResult {
	action := item.Action
	creator, ok := e.opts.Provider.(storage.FolderCreator)
	if !ok || !e.remote.Capabilities.FolderCreate {
		return failure(storage.ErrUnsupported)
	}
	if action.Parent == "" || action.Local == nil || action.ExpectedLocal == nil || action.ExpectedLocal.Kind != EntryDir {
		return failure(ErrUnsupportedConflict)
	}
	check := func() error {
		if err := e.checkTransferPathKind(action.Path, true); err != nil {
			return err
		}
		info, err := e.root.Lstat(action.Path)
		if err != nil {
			return err
		}
		id := fileIdentity(info)
		if !info.IsDir() || action.ExpectedLocal.FileID != "" && id != "" && action.ExpectedLocal.FileID != id {
			return ErrLocalChanged
		}
		return nil
	}
	if err := check(); err != nil {
		return failure(err)
	}
	existing, err := e.savedDestination(ctx, item)
	if err != nil {
		return failure(err)
	}
	if existing.ID != "" {
		if existing.Kind != storage.KindFolder {
			return failure(storage.ErrStaleRevision)
		}
		return executionResult{createdFolder: existing.ID}
	}
	id := item.FolderID
	if id == "" {
		var err error
		id, err = creator.ReserveFolderID(ctx)
		if err != nil {
			return failure(err)
		}
		if id == "" {
			return failure(storage.ErrInvalidRequest)
		}
		e.mu.Lock()
		current, found := e.itemLocked(item.ID)
		if !found {
			e.mu.Unlock()
			return failure(ErrClosed)
		}
		current.FolderID = id
		err = e.saveUpdateLocked(journalUpdate{Items: []Item{*current}})
		e.mu.Unlock()
		if err != nil {
			return failure(err)
		}
	}
	if err := check(); err != nil {
		return failure(err)
	}
	obj, err := creator.CreateFolder(ctx, action.Parent, id, action.Name)
	if err != nil {
		// Reusing the journaled ID is safe even if the response was lost.
		if errors.Is(err, storage.ErrUnknownOutcome) {
			return failure(fmt.Errorf("%w: folder creation not confirmed", storage.ErrRetryable))
		}
		return failure(err)
	}
	if obj.ID != id || obj.Parent != action.Parent || obj.Name != action.Name || obj.Kind != storage.KindFolder {
		return failure(storage.ErrStaleRevision)
	}
	return executionResult{createdFolder: id}
}

func (e *Executor) executeUpload(ctx context.Context, item Item) executionResult {
	action := item.Action
	if action.Local == nil {
		return failure(fmt.Errorf("%w: upload has no local entry", ErrUnsupportedConflict))
	}

	info, err := e.root.Lstat(action.Path)
	if err != nil {
		return failure(err)
	}
	hash, size, err := hashFile(e.root, action.Path)
	if err != nil {
		return failure(err)
	}
	if !matchesLocal(action.ExpectedLocal, info, hash) {
		return failure(ErrLocalChanged)
	}
	existing, err := e.savedDestination(ctx, item)
	if err != nil {
		return failure(err)
	}
	if existing.ID != "" {
		match, err := matchesRemoteFile(ctx, e.root, e.opts.Provider, action.Path, hash, size, existing)
		if err != nil {
			return failure(err)
		}
		if !match {
			return failure(storage.ErrStaleRevision)
		}
		baseline := baselineForUpload(action, hash, existing)
		return executionResult{baseline: &baseline}
	}
	if item.Recovered {
		handled, result := e.recoverUpload(ctx, item)
		if handled {
			return result
		}
		if err := e.clearRecovered(item.ID); err != nil {
			return failure(err)
		}
	}

	var (
		obj       storage.Object
		uploaded  string
		uploadedN int64
	)
	if e.remote.Capabilities.ResumableUpload && size >= e.opts.ResumableThreshold {
		obj, err = e.uploadResumable(ctx, item)
		uploaded, uploadedN = hash, size
	} else {
		obj, uploaded, uploadedN, err = e.uploadSimple(ctx, item)
	}
	if err != nil {
		return failure(err)
	}
	if uploadedN != size {
		return executionResult{effectApplied: true, err: ErrIntegrity}
	}

	baseline := baselineForUpload(action, uploaded, obj)
	after, statErr := e.root.Lstat(action.Path)
	if statErr != nil || !matchesLocal(action.ExpectedLocal, after, hash) {
		return executionResult{baseline: &baseline, effectApplied: true, err: ErrLocalChanged}
	}
	return executionResult{baseline: &baseline, effectApplied: true}
}

func (e *Executor) uploadSimple(ctx context.Context, item Item) (storage.Object, string, int64, error) {
	action := item.Action
	f, err := e.root.Open(action.Path)
	if err != nil {
		return storage.Object{}, "", 0, err
	}
	defer f.Close()
	reader := newHashReader(f)
	var content io.Reader = reader
	if action.Local.Size > 0 {
		content = &progressReader{r: reader, report: func(done int64) {
			_ = e.progress(item.ID, done, action.Local.Size, false)
		}}
	}
	request := storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent:       action.Parent,
			Name:         action.Name,
			ID:           remoteID(action),
			Precondition: writePrecondition(action),
			Expected:     action.ExpectedRemote,
			Size:         action.Local.Size,
			ModTime:      action.Local.ModTime,
		},
		Content: content,
	}
	obj, err := e.opts.Provider.Write(ctx, request)
	_ = e.progress(item.ID, reader.n, action.Local.Size, false)
	if err != nil {
		return storage.Object{}, "", reader.n, err
	}
	return obj, reader.Hash(), reader.n, nil
}

func (e *Executor) uploadResumable(ctx context.Context, item Item) (storage.Object, error) {
	action := item.Action
	uploader, ok := e.opts.Provider.(storage.ResumableUpload)
	if !ok {
		obj, _, _, err := e.uploadSimple(ctx, item)
		return obj, err
	}
	request := storage.UploadRequest{
		Parent:       action.Parent,
		Name:         action.Name,
		ID:           remoteID(action),
		Precondition: writePrecondition(action),
		Expected:     action.ExpectedRemote,
		Size:         action.Local.Size,
		ModTime:      action.Local.ModTime,
	}
	token := item.UploadToken
	offset := item.UploadOffset
	if token == "" {
		session, err := uploader.BeginUpload(ctx, request)
		if errors.Is(err, storage.ErrUnsupported) {
			obj, _, _, simpleErr := e.uploadSimple(ctx, item)
			return obj, simpleErr
		}
		if err != nil {
			return storage.Object{}, err
		}
		token, offset = session.Token, session.Offset
		if err := e.updateUploadSession(item.ID, token, offset); err != nil {
			return storage.Object{}, err
		}
	}

	f, err := e.root.Open(action.Path)
	if err != nil {
		return storage.Object{}, err
	}
	defer f.Close()
	buf := make([]byte, e.opts.ChunkSize)
	for {
		n, readErr := f.ReadAt(buf, offset)
		if n > 0 {
			session, err := uploader.UploadChunk(ctx, storage.UploadSession{Token: token, Offset: offset}, buf[:n])
			if err != nil {
				if errors.Is(err, storage.ErrInvalidRequest) {
					if resetErr := e.updateUploadSession(item.ID, "", 0); resetErr != nil {
						return storage.Object{}, resetErr
					}
					return storage.Object{}, storage.ErrRetryable
				}
				return storage.Object{}, err
			}
			if session.Offset <= offset {
				return storage.Object{}, storage.ErrRetryable
			}
			offset = session.Offset
			if err := e.updateUploadSession(item.ID, token, offset); err != nil {
				return storage.Object{}, err
			}
		}
		if readErr == io.EOF && n == 0 {
			break
		}
		if readErr != nil && readErr != io.EOF {
			return storage.Object{}, readErr
		}
	}
	if action.Local.Size >= 0 && offset != action.Local.Size {
		return storage.Object{}, ErrIntegrity
	}
	return uploader.FinishUpload(ctx, storage.UploadSession{Token: token, Offset: offset})
}

func (e *Executor) executeDownload(ctx context.Context, item Item) executionResult {
	action := item.Action
	if action.Remote == nil {
		return failure(fmt.Errorf("%w: download has no remote entry", ErrUnsupportedConflict))
	}
	if item.Recovered {
		handled, result := e.recoverDownload(ctx, item)
		if handled {
			return result
		}
		if err := e.clearRecovered(item.ID); err != nil {
			return failure(err)
		}
	}
	if parent := path.Dir(action.Path); parent != "." {
		if err := e.root.MkdirAll(parent, 0o755); err != nil {
			return failure(err)
		}
	}
	result, err := e.opts.Provider.Open(ctx, storage.ReadRequest{ID: action.Remote.ID})
	if err != nil {
		return failure(err)
	}
	defer result.Body.Close()
	if action.ExpectedRemote != "" && result.Object.Revision != action.ExpectedRemote {
		return failure(storage.ErrStaleRevision)
	}

	if err := e.checkTransferPath(action.Path); err != nil {
		return failure(err)
	}
	tempRel := downloadTempPath(item.ID, action.Path)
	tmp, err := e.root.OpenFile(tempRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return failure(err)
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = e.root.Remove(tempRel)
	}
	if err := e.setStage(item.ID, ItemRunning, tempRel, ""); err != nil {
		cleanup()
		return failure(err)
	}

	h := sha256.New()
	buf := make([]byte, 64*1024)
	var written int64
	for {
		n, readErr := result.Body.Read(buf)
		if n > 0 {
			if _, err := tmp.Write(buf[:n]); err != nil {
				cleanup()
				return failure(err)
			}
			_, _ = h.Write(buf[:n])
			written += int64(n)
			if action.Remote.Size >= 0 && written > action.Remote.Size {
				cleanup()
				return failure(ErrIntegrity)
			}
			_ = e.progress(item.ID, written, action.Remote.Size, false)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanup()
			return failure(readErr)
		}
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return failure(err)
	}
	if err := tmp.Close(); err != nil {
		_ = e.root.Remove(tempRel)
		return failure(err)
	}
	if action.Remote.Size >= 0 && written != action.Remote.Size {
		_ = e.root.Remove(tempRel)
		return failure(ErrIntegrity)
	}
	hash := hex.EncodeToString(h.Sum(nil))
	if action.Remote.Hash != "" && action.Remote.Hash != hash {
		_ = e.root.Remove(tempRel)
		return failure(ErrIntegrity)
	}
	if err := e.setStage(item.ID, ItemStaged, tempRel, hash); err != nil {
		_ = e.root.Remove(tempRel)
		return failure(err)
	}
	if err := e.verifyDownloadDestination(action); err != nil {
		_ = e.root.Remove(tempRel)
		return failure(err)
	}
	if err := e.setStage(item.ID, ItemVerifying, tempRel, hash); err != nil {
		_ = e.root.Remove(tempRel)
		return failure(err)
	}
	if action.Create {
		// Link publishes the fully written file without replacing a name that
		// appeared after verifyDownloadDestination.
		err = e.root.Link(tempRel, action.Path)
		_ = e.root.Remove(tempRel)
		if errors.Is(err, fs.ErrExist) {
			err = ErrLocalChanged
		}
	} else {
		err = e.root.Rename(tempRel, action.Path)
		if err != nil {
			_ = e.root.Remove(tempRel)
		}
	}
	if err != nil {
		return failure(err)
	}
	info, err := e.root.Lstat(action.Path)
	if err != nil {
		return executionResult{effectApplied: true, err: err}
	}
	baseline := baselineForDownload(action, hash, written, info, result.Object.Revision)
	return executionResult{baseline: &baseline, effectApplied: true}
}

func (e *Executor) verifyDownloadDestination(action Action) error {
	if err := e.checkTransferPath(action.Path); err != nil {
		return err
	}
	info, err := e.root.Lstat(action.Path)
	if errors.Is(err, fs.ErrNotExist) {
		if action.Create {
			return nil
		}
		return ErrLocalChanged
	}
	if err != nil {
		return err
	}
	if action.Create {
		return ErrLocalChanged
	}
	hash, _, err := hashFile(e.root, action.Path)
	if err != nil {
		return err
	}
	if !matchesLocal(action.ExpectedLocal, info, hash) {
		return ErrLocalChanged
	}
	return nil
}

// executeCopyLocal preserves a local file under a new name. It reads the
// source once, verifies the bytes and the source identity, then publishes the
// copy with a create-only link so an existing destination is never replaced.
func (e *Executor) executeCopyLocal(ctx context.Context, item Item) executionResult {
	action := item.Action
	if action.Local == nil || action.Local.Path == "" || action.Path == "" || action.Path == action.Local.Path {
		return failure(fmt.Errorf("%w: local copy needs distinct source and destination", ErrUnsupportedConflict))
	}
	if err := e.checkTransferPath(action.Local.Path); err != nil {
		return failure(err)
	}
	if err := e.checkTransferPath(action.Path); err != nil {
		return failure(err)
	}
	info, err := e.root.Lstat(action.Local.Path)
	if err != nil {
		return failure(err)
	}
	hash, size, err := hashFile(e.root, action.Local.Path)
	if err != nil {
		return failure(err)
	}
	if !matchesLocal(action.ExpectedLocal, info, hash) {
		return failure(ErrLocalChanged)
	}
	src, err := e.root.Open(action.Local.Path)
	if err != nil {
		return failure(err)
	}
	defer src.Close()

	tempRel := downloadTempPath(item.ID, action.Path)
	tmp, err := e.root.OpenFile(tempRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return failure(err)
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = e.root.Remove(tempRel)
	}
	h := sha256.New()
	buf := make([]byte, 64*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			cleanup()
			return failure(err)
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, err := tmp.Write(buf[:n]); err != nil {
				cleanup()
				return failure(err)
			}
			_, _ = h.Write(buf[:n])
			written += int64(n)
			_ = e.progress(item.ID, written, size, false)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanup()
			return failure(readErr)
		}
	}
	if written != size || hex.EncodeToString(h.Sum(nil)) != hash {
		cleanup()
		return failure(ErrLocalChanged)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return failure(err)
	}
	if err := tmp.Close(); err != nil {
		_ = e.root.Remove(tempRel)
		return failure(err)
	}
	after, err := e.root.Lstat(action.Local.Path)
	if err != nil || !matchesLocal(action.ExpectedLocal, after, hash) {
		_ = e.root.Remove(tempRel)
		return failure(ErrLocalChanged)
	}
	if err := e.root.Link(tempRel, action.Path); err != nil {
		_ = e.root.Remove(tempRel)
		if errors.Is(err, fs.ErrExist) {
			return failure(ErrLocalChanged)
		}
		return failure(err)
	}
	_ = e.root.Remove(tempRel)
	return executionResult{effectApplied: true}
}

func (e *Executor) executeDeleteRemote(ctx context.Context, item Item) executionResult {
	if !e.opts.AllowDestructive {
		return failure(ErrDestructiveDisabled)
	}
	action := item.Action
	if action.Remote == nil {
		return failure(fmt.Errorf("%w: delete has no remote entry", ErrUnsupportedConflict))
	}
	if item.Recovered {
		handled, result := e.recoverDeleteRemote(ctx, item)
		if handled {
			return result
		}
		if err := e.clearRecovered(item.ID); err != nil {
			return failure(err)
		}
	}
	err := e.opts.Provider.Delete(ctx, storage.DeleteRequest{ID: action.Remote.ID, Expected: action.ExpectedRemote})
	if err != nil {
		if errors.Is(err, storage.ErrUnknownOutcome) {
			if _, statErr := e.opts.Provider.Stat(ctx, action.Remote.ID); errors.Is(statErr, storage.ErrNotFound) {
				return executionResult{removeBaseline: true, effectApplied: true}
			}
		}
		return failure(err)
	}
	return executionResult{removeBaseline: true, effectApplied: true}
}

func (e *Executor) executeDeleteLocal(ctx context.Context, item Item) executionResult {
	if !e.opts.AllowDestructive {
		return failure(ErrDestructiveDisabled)
	}
	action := item.Action
	if action.Local == nil {
		return failure(fmt.Errorf("%w: delete has no local entry", ErrUnsupportedConflict))
	}
	if item.Recovered {
		handled, result := e.recoverDeleteLocal(ctx, item)
		if handled {
			return result
		}
		if err := e.clearRecovered(item.ID); err != nil {
			return failure(err)
		}
	}
	info, err := e.root.Lstat(action.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return executionResult{removeBaseline: true, effectApplied: true}
	}
	if err != nil {
		return failure(err)
	}
	hash, _, err := hashFile(e.root, action.Path)
	if err != nil {
		return failure(err)
	}
	if !matchesLocal(action.ExpectedLocal, info, hash) {
		return failure(ErrLocalChanged)
	}
	if err := e.root.Remove(action.Path); err != nil {
		return failure(err)
	}
	return executionResult{removeBaseline: true, effectApplied: true}
}

func (e *Executor) recoverUpload(ctx context.Context, item Item) (bool, executionResult) {
	action := item.Action
	if action.Remote == nil {
		return true, failure(storage.ErrUnknownOutcome)
	}
	obj, err := e.opts.Provider.Stat(ctx, action.Remote.ID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrNotVisible) {
			return true, failure(storage.ErrUnknownOutcome)
		}
		return true, failure(err)
	}
	if obj.Revision == action.ExpectedRemote {
		return false, executionResult{}
	}
	return true, failure(storage.ErrUnknownOutcome)
}

func (e *Executor) recoverDownload(ctx context.Context, item Item) (bool, executionResult) {
	action := item.Action
	if action.Remote == nil {
		return true, failure(fmt.Errorf("%w: download has no remote entry", ErrUnsupportedConflict))
	}
	if item.TempPath != "" {
		_ = e.root.Remove(item.TempPath)
	}
	info, err := e.root.Lstat(action.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, executionResult{}
	}
	if err != nil {
		return true, failure(err)
	}
	if !info.Mode().IsRegular() {
		return true, failure(ErrLocalChanged)
	}
	hash, size, err := hashFile(e.root, action.Path)
	if err != nil {
		return true, failure(err)
	}
	if action.ExpectedLocal != nil && matchesLocal(action.ExpectedLocal, info, hash) {
		return false, executionResult{}
	}
	if action.Remote.Size >= 0 && size != action.Remote.Size {
		return true, failure(ErrLocalChanged)
	}
	want := item.DownloadHash
	if want == "" {
		want = action.Remote.Hash
	}
	if want == "" && size <= revalidateMaxBytes {
		// Older journals may not have a staged hash. Check the exact remote
		// revision instead of accepting an unrelated file of the same size.
		remoteHash, remoteSize, err := hashRemoteObject(ctx, e.opts.Provider, action.Remote.ID, action.Remote.Revision)
		if err != nil {
			return true, failure(err)
		}
		if remoteSize == size {
			want = remoteHash
		}
	}
	if want == "" || want != hash {
		return true, failure(ErrLocalChanged)
	}
	baseline := baselineForDownload(action, hash, size, info, action.Remote.Revision)
	return true, executionResult{baseline: &baseline, effectApplied: true}
}

func (e *Executor) recoverDeleteRemote(ctx context.Context, item Item) (bool, executionResult) {
	action := item.Action
	obj, err := e.opts.Provider.Stat(ctx, action.Remote.ID)
	if errors.Is(err, storage.ErrNotFound) {
		return true, executionResult{removeBaseline: true, effectApplied: true}
	}
	if err != nil {
		return true, failure(err)
	}
	if obj.Revision == action.ExpectedRemote {
		return false, executionResult{}
	}
	return true, failure(storage.ErrUnknownOutcome)
}

func (e *Executor) recoverDeleteLocal(ctx context.Context, item Item) (bool, executionResult) {
	action := item.Action
	info, err := e.root.Lstat(action.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, executionResult{removeBaseline: true, effectApplied: true}
	}
	if err != nil {
		return true, failure(err)
	}
	hash, _, err := hashFile(e.root, action.Path)
	if err != nil {
		return true, failure(err)
	}
	if matchesLocal(action.ExpectedLocal, info, hash) {
		return false, executionResult{}
	}
	return true, failure(ErrLocalChanged)
}

func (e *Executor) updateUploadSession(id, token string, offset int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ok := e.itemLocked(id)
	if !ok {
		return ErrClosed
	}
	item.UploadToken = token
	item.UploadOffset = offset
	item.BytesDone = offset
	if err := e.saveUpdateLocked(journalUpdate{Items: []Item{*item}}); err != nil {
		return err
	}
	e.emitLocked(itemUpdate(*item))
	return nil
}

func (e *Executor) progress(id string, done, total int64, persist bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ok := e.itemLocked(id)
	if !ok {
		return ErrClosed
	}
	item.BytesDone = done
	item.BytesTotal = total
	e.emitLocked(itemUpdate(*item))
	if persist {
		return e.saveLocked()
	}
	return nil
}

func (e *Executor) setStage(id string, state ItemState, temp, hash string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ok := e.itemLocked(id)
	if !ok {
		return ErrClosed
	}
	item.State = state
	item.TempPath, item.DownloadHash = temp, hash
	e.emitLocked(itemUpdate(*item))
	return e.saveUpdateLocked(journalUpdate{Items: []Item{*item}})
}

func (e *Executor) clearRecovered(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ok := e.itemLocked(id)
	if !ok {
		return ErrClosed
	}
	item.Recovered = false
	return e.saveUpdateLocked(journalUpdate{Items: []Item{*item}})
}

func remoteID(action Action) storage.ObjectID {
	if action.Remote != nil {
		return action.Remote.ID
	}
	return ""
}

func writePrecondition(action Action) storage.Precondition {
	if action.Create {
		return storage.MustNotExist
	}
	return storage.MustMatchRevision
}

func baselineForUpload(action Action, hash string, obj storage.Object) BaselineEntry {
	local := LocalVersion{Kind: EntryFile, Size: obj.Size, ModTime: action.Local.ModTime, FileID: action.Local.FileID, Hash: hash}
	if action.ExpectedLocal != nil {
		local = *action.ExpectedLocal
		local.Size = obj.Size
		local.Hash = hash
	}
	return BaselineEntry{
		Path:  action.Path,
		Local: local,
		Remote: RemoteVersion{
			ID:       obj.ID,
			Kind:     EntryFile,
			Revision: obj.Revision,
			Size:     obj.Size,
			ModTime:  obj.ModTime,
			Hash:     hash,
		},
	}
}

func baselineForDownload(action Action, hash string, size int64, info os.FileInfo, revision storage.Revision) BaselineEntry {
	local := LocalVersion{
		Kind:    EntryFile,
		Size:    size,
		ModTime: info.ModTime(),
		FileID:  fileIdentity(info),
		Hash:    hash,
	}
	remote := remoteVersion(*action.Remote)
	remote.Hash = hash
	remote.Size = size
	remote.Revision = revision
	return BaselineEntry{Path: action.Path, Local: local, Remote: remote}
}

func matchesLocal(expected *LocalVersion, info os.FileInfo, hash string) bool {
	if expected == nil {
		return true
	}
	if expected.Kind != EntryFile || !info.Mode().IsRegular() {
		return false
	}
	if expected.Size != info.Size() {
		return false
	}
	if expected.FileID != "" && fileIdentity(info) != "" && expected.FileID != fileIdentity(info) {
		return false
	}
	if expected.Hash != "" {
		return expected.Hash == hash
	}
	if !expected.ModTime.IsZero() && !expected.ModTime.Equal(info.ModTime()) {
		return false
	}
	return true
}

func hashFile(root *os.Root, rel string) (string, int64, error) {
	f, err := root.Open(rel)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func downloadTempPath(id, destination string) string {
	return path.Join(path.Dir(destination), downloadTempPrefix+id)
}

type hashReader struct {
	r io.Reader
	h hash.Hash
	n int64
}

type progressReader struct {
	r      io.Reader
	done   int64
	next   int64
	report func(int64)
}

func (r *progressReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.done += int64(n)
		if r.report != nil && r.done >= r.next {
			r.next = r.done + 256<<10
			r.report(r.done)
		}
	}
	return n, err
}

func newHashReader(r io.Reader) *hashReader {
	return &hashReader{r: r, h: sha256.New()}
}

func (r *hashReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		_, _ = r.h.Write(p[:n])
		r.n += int64(n)
	}
	return n, err
}

func (r *hashReader) Hash() string {
	return hex.EncodeToString(r.h.Sum(nil))
}
