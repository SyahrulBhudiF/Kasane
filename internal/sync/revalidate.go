package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	stdsync "sync"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// savedDestination checks the visible siblings of a create from an earlier
// observation. A failed listing is never cached as an empty folder.
func (e *Executor) savedDestination(ctx context.Context, item Item) (storage.Object, error) {
	action := item.Action
	if !action.Create || e.savedCreates == nil && item.Attempts <= 1 {
		return storage.Object{}, nil
	}
	list := func() (map[string][]storage.Object, error) {
		objects, err := e.listChildren(ctx, action.Parent)
		if err != nil {
			return nil, err
		}
		byName := make(map[string][]storage.Object, len(objects))
		for _, obj := range objects {
			key := portablePathKey(obj.Name)
			byName[key] = append(byName[key], obj)
		}
		return byName, nil
	}
	var byName map[string][]storage.Object
	var err error
	if item.Attempts > 1 {
		// The destination can change during backoff. Never reuse the earlier
		// evidence of absence when retrying a create.
		byName, err = list()
	} else {
		e.mu.Lock()
		lookup := e.savedCreates[action.Parent]
		if lookup == nil {
			shared := stdsync.OnceValues(list)
			lookup = &shared
			e.savedCreates[action.Parent] = lookup
		}
		e.mu.Unlock()
		byName, err = (*lookup)()
		if err != nil {
			e.mu.Lock()
			if e.savedCreates[action.Parent] == lookup {
				delete(e.savedCreates, action.Parent)
			}
			e.mu.Unlock()
		}
	}
	if err != nil {
		return storage.Object{}, err
	}
	matches := byName[portablePathKey(action.Name)]
	if len(matches) == 0 {
		return storage.Object{}, nil
	}
	if len(matches) != 1 || matches[0].Name != action.Name {
		return storage.Object{}, ErrAmbiguousRemote
	}
	return matches[0], nil
}

// revalidateBackoff limits repeated destination reads for an item that cannot
// be resolved yet. The item stays visible as blocked.
const revalidateBackoff = 10 * time.Minute

// revalidateGrace is how long a blocked create waits before a complete
// listing that still has no matching object is treated as proof that the
// effect did not happen. It prevents immediate replay while allowing a later
// retry when the destination is clearly empty.
const revalidateGrace = time.Hour

// revalidateMaxBytes bounds the extra download used to verify an unconfirmed
// upload. Larger files stay blocked rather than consuming unbounded bandwidth.
const revalidateMaxBytes = 64 << 20

// RevalidateBlocked resolves blocked create-only transfers when the
// destination proves the effect already happened. It never retries an unknown
// outcome, never replaces an object, and never deletes anything.
func (e *Executor) RevalidateBlocked(ctx context.Context) (int, error) {
	e.mu.Lock()
	if e.closed || e.started {
		e.mu.Unlock()
		return 0, ErrAlreadyStarted
	}
	items := append([]Item(nil), e.state.Items...)
	now := e.clock()
	e.mu.Unlock()

	resolved := 0
	for _, item := range items {
		if item.State != ItemBlocked {
			continue
		}
		if !item.NextAttempt.IsZero() && item.NextAttempt.After(now) {
			continue
		}
		outcome, err := e.revalidateBlockedItem(ctx, item, now)
		e.mu.Lock()
		current, ok := e.itemLocked(item.ID)
		if !ok {
			e.mu.Unlock()
			continue
		}
		switch {
		case err != nil:
			current.NextAttempt = now.Add(revalidateBackoff)
			current.LastError = "could not check the saved transfer: " + err.Error()
		case outcome.committed:
			e.state.Baseline[item.Action.Path] = outcome.baseline
			if e.state.Completed == nil {
				e.state.Completed = make(map[string]bool)
			}
			e.state.Completed[item.ID] = true
			e.removeItemLocked(item.ID)
			resolved++
		case outcome.retry:
			current.State = ItemQueued
			current.Attempts = 0
			current.NextAttempt = time.Time{}
			current.LastError = ""
			current.Recovered = false
			current.BlockedAt = time.Time{}
			current.UploadToken = ""
			current.UploadOffset = 0
			current.TempPath = ""
		default:
			current.NextAttempt = now.Add(revalidateBackoff)
			current.LastError = outcome.reason
		}
		e.mu.Unlock()
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.state.Completed) != 0 {
		e.pruneCompletedLocked()
	}
	return resolved, e.saveLocked()
}

type revalidateOutcome struct {
	committed bool
	retry     bool
	baseline  BaselineEntry
	reason    string
}

func (e *Executor) revalidateBlockedItem(ctx context.Context, item Item, now time.Time) (revalidateOutcome, error) {
	action := item.Action
	switch {
	case action.Kind == ActionUpload && action.Create && action.Local != nil:
		return e.revalidateBlockedUpload(ctx, item, now)
	case action.Kind == ActionDownload && action.Create && action.Remote != nil:
		return e.revalidateBlockedDownload(ctx, item, now)
	default:
		return revalidateOutcome{reason: "this saved transfer needs a manual decision"}, nil
	}
}

func (e *Executor) revalidateBlockedUpload(ctx context.Context, item Item, now time.Time) (revalidateOutcome, error) {
	action := item.Action
	if action.Parent == "" {
		return revalidateOutcome{reason: "the Drive folder for this file is missing"}, nil
	}
	info, err := e.root.Lstat(action.Path)
	if err != nil {
		return revalidateOutcome{}, err
	}
	if !info.Mode().IsRegular() {
		return revalidateOutcome{reason: "the local file is no longer a regular file"}, nil
	}
	hash, size, err := hashFile(e.root, action.Path)
	if err != nil {
		return revalidateOutcome{}, err
	}
	if !matchesLocal(action.ExpectedLocal, info, hash) {
		return revalidateOutcome{reason: "the local file changed while the transfer was uncertain"}, nil
	}
	objects, err := e.listChildren(ctx, action.Parent)
	if err != nil {
		return revalidateOutcome{}, err
	}
	var matches []storage.Object
	for _, obj := range objects {
		if portablePathKey(obj.Name) == portablePathKey(action.Name) {
			matches = append(matches, obj)
		}
	}
	switch len(matches) {
	case 0:
		if size > revalidateMaxBytes {
			return revalidateOutcome{reason: "Drive has no confirmed copy of this large file yet"}, nil
		}
		// A missing object is not proof that the write failed: Drive listings
		// can lag a completed write. After a grace period, a fresh complete
		// listing is strong enough evidence to try the create again.
		if item.BlockedAt.IsZero() || now.Sub(item.BlockedAt) >= revalidateGrace {
			return revalidateOutcome{retry: true}, nil
		}
		return revalidateOutcome{reason: "Drive has no confirmed copy of this file yet"}, nil
	case 1:
	default:
		return revalidateOutcome{reason: "Drive has more than one file with this name"}, nil
	}
	obj := matches[0]
	if obj.Name != action.Name {
		return revalidateOutcome{reason: "Drive already has a different file with this name"}, nil
	}
	if obj.MD5 == "" && size > revalidateMaxBytes {
		return revalidateOutcome{reason: "the saved transfer is too large to verify automatically"}, nil
	}
	match, err := matchesRemoteFile(ctx, e.root, e.opts.Provider, action.Path, hash, size, obj)
	if err != nil {
		return revalidateOutcome{}, err
	}
	if !match {
		return revalidateOutcome{reason: "Drive already has a different file with this name"}, nil
	}
	return revalidateOutcome{
		committed: true,
		baseline: BaselineEntry{
			Path:  action.Path,
			Local: LocalVersion{Kind: EntryFile, Size: size, ModTime: info.ModTime(), FileID: fileIdentity(info), Hash: hash},
			Remote: RemoteVersion{ID: obj.ID, Kind: EntryFile, Revision: obj.Revision,
				Size: size, ModTime: obj.ModTime, Hash: hash},
		},
	}, nil
}

func (e *Executor) revalidateBlockedDownload(ctx context.Context, item Item, now time.Time) (revalidateOutcome, error) {
	action := item.Action
	info, err := e.root.Lstat(action.Path)
	if errors.Is(err, fs.ErrNotExist) {
		if item.BlockedAt.IsZero() || now.Sub(item.BlockedAt) >= revalidateGrace {
			return revalidateOutcome{retry: true}, nil
		}
		return revalidateOutcome{reason: "the file is not on this computer yet"}, nil
	}
	if err != nil {
		return revalidateOutcome{}, err
	}
	if !info.Mode().IsRegular() {
		return revalidateOutcome{reason: "the local file is no longer a regular file"}, nil
	}
	if action.Remote.Size > revalidateMaxBytes {
		return revalidateOutcome{reason: "the saved transfer is too large to verify automatically"}, nil
	}
	hash, size, err := hashFile(e.root, action.Path)
	if err != nil {
		return revalidateOutcome{}, err
	}
	remoteHash, remoteSize, err := hashRemoteObject(ctx, e.opts.Provider, action.Remote.ID, action.ExpectedRemote)
	if err != nil {
		return revalidateOutcome{}, err
	}
	if size != remoteSize || hash != remoteHash {
		return revalidateOutcome{reason: "the local file differs from the Drive copy"}, nil
	}
	return revalidateOutcome{
		committed: true,
		baseline: BaselineEntry{
			Path:  action.Path,
			Local: LocalVersion{Kind: EntryFile, Size: size, ModTime: info.ModTime(), FileID: fileIdentity(info), Hash: hash},
			Remote: RemoteVersion{ID: action.Remote.ID, Kind: EntryFile, Revision: action.Remote.Revision,
				Size: remoteSize, ModTime: action.Remote.ModTime, Hash: remoteHash},
		},
	}, nil
}

func (e *Executor) listChildren(ctx context.Context, parent storage.ObjectID) ([]storage.Object, error) {
	var out []storage.Object
	cursors := make(map[storage.Cursor]bool)
	for cursor := storage.Cursor(""); ; {
		page, err := e.opts.Provider.List(ctx, storage.ListRequest{Parent: parent, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Objects {
			if obj.Parent != parent {
				return nil, ErrObservationIncomplete
			}
			out = append(out, obj)
		}
		if page.Next == "" {
			return out, nil
		}
		if cursors[page.Next] {
			return nil, ErrObservationIncomplete
		}
		cursors[page.Next] = true
		cursor = page.Next
	}
}

func matchesRemoteFile(ctx context.Context, root *os.Root, provider storage.Provider, rel, hash string, size int64, obj storage.Object) (bool, error) {
	if obj.Kind != storage.KindFile || obj.Size != size {
		return false, nil
	}
	if obj.MD5 != "" {
		checksum, n, err := md5File(root, rel)
		return n == size && checksum == obj.MD5, err
	}
	if size > revalidateMaxBytes {
		return false, nil
	}
	remoteHash, n, err := hashRemoteObject(ctx, provider, obj.ID, obj.Revision)
	return n == size && remoteHash == hash, err
}

func hashRemoteObject(ctx context.Context, provider storage.Provider, id storage.ObjectID, revision storage.Revision) (string, int64, error) {
	result, err := provider.Open(ctx, storage.ReadRequest{ID: id})
	if err != nil {
		return "", 0, err
	}
	defer result.Body.Close()
	if result.Object.Revision != revision {
		return "", 0, storage.ErrStaleRevision
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(result.Body, revalidateMaxBytes+1))
	if err != nil {
		return "", 0, err
	}
	current, err := provider.Stat(ctx, id)
	if err != nil {
		return "", 0, err
	}
	if current.Revision != revision {
		return "", 0, storage.ErrStaleRevision
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
