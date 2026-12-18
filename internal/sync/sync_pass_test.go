package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

// The bulk test exercises admission and scheduling. The restart test below
// uses FileStore to verify durability independently of filesystem speed.
type bulkStore struct{ state ExecutorState }

func (s *bulkStore) Load() (ExecutorState, error) { return s.state, nil }
func (s *bulkStore) Save(state ExecutorState) error {
	s.state = state
	return nil
}

func TestSyncNewFilesBeyondFormerQueueLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const files = 1003
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	store := &bulkStore{}
	for i := range files {
		writeLocal(t, local.Path, fmt.Sprintf("nested/%04d.txt", i), []byte(fmt.Sprint(i)))
	}
	var progress Progress
	result, err := SyncNewFilesWithProgress(ctx, local, p, store, func(p Progress) { progress = p })
	if err != nil || len(result.Transfers.Items) != 0 || progress.Done != files+1 || progress.Total != files+1 {
		t.Fatalf("bulk sync: %v, %d pending, progress %+v", err, len(result.Transfers.Items), progress)
	}
	state, err := store.Load()
	if err != nil || len(state.Items) != 0 || len(state.Baseline) != files {
		t.Fatalf("journal: %v, %d pending, %d baselines", err, len(state.Items), len(state.Baseline))
	}
	for _, i := range []int{0, 999, 1002} {
		requireRemoteContent(t, p, state.Baseline[fmt.Sprintf("nested/%04d.txt", i)].Remote.ID, fmt.Sprint(i))
	}
}

func TestSyncQuotaAndNetworkRecoveryRechecksSavedCreates(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities(), PageSize: 1})
	journal := filepath.Join(t.TempDir(), "sync.json")
	store := NewFileStore(journal)
	for _, name := range []string{"same.txt", "different.txt", "outstanding.txt"} {
		writeLocal(t, local.Path, name, []byte("local"))
	}
	p.FailNext(storage.OpWrite, storage.ErrInsufficientStorage)
	result, err := applyPass(ctx, local, p, store, applyOptions{workers: 1, decide: func(input Input, pending []Item) (Plan, error) {
		return newFilePlan(input, local.Direction, pending), nil
	}})
	if !errors.Is(err, storage.ErrInsufficientStorage) || len(result.Transfers.Items) != 3 || result.Transfers.Retryable != 1 || !result.Transfers.StorageFull {
		t.Fatalf("quota rejection lost work or progress: %v, %+v", err, result.Transfers)
	}
	store = NewFileStore(journal)
	if _, err := ResumeTransfers(ctx, local, p, store, nil, nil); !errors.Is(err, storage.ErrInsufficientStorage) {
		t.Fatalf("restart during cooldown: %v", err)
	}
	same, err := p.Create(ctx, "root", "same.txt", storage.KindFile, []byte("local"))
	if err != nil {
		t.Fatal(err)
	}
	different, err := p.Create(ctx, "root", "different.txt", storage.KindFile, []byte("other"))
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	state.QuotaRetryAt = time.Now().Add(-time.Second)
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	p.FailNext(storage.OpList, storage.ErrRetryable)
	p.FailNext(storage.OpWrite, storage.ErrRetryable)
	result, err = ResumeTransfers(ctx, local, p, store, nil, nil)
	if err != nil || len(result.Transfers.Items) != 1 || result.Transfers.Blocked != 1 || result.Transfers.Items[0].Path != "different.txt" {
		t.Fatalf("resume: %v, %+v", err, result.Transfers)
	}
	state, err = store.Load()
	if err != nil || len(state.Baseline) != 2 || state.Baseline["same.txt"].Remote.ID != same.ID {
		t.Fatalf("existing copy not reused: %v, %+v", err, state.Baseline)
	}
	requireRemoteContent(t, p, state.Baseline["outstanding.txt"].Remote.ID, "local")
	requireRemoteContent(t, p, different.ID, "other")
	if got, err := os.ReadFile(filepath.Join(local.Path, "different.txt")); err != nil || string(got) != "local" {
		t.Fatalf("different local copy = %q, %v", got, err)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root", PageSize: 10})
	if err != nil || len(page.Objects) != 3 || page.Next != "" {
		t.Fatalf("unexpected remote copies: %+v, %v", page, err)
	}
}

type uploadBetweenAttempts struct {
	*fixture.Adapter
	existing storage.Object
}

func (p *uploadBetweenAttempts) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	if p.existing.ID != "" {
		return p.Adapter.Write(ctx, req)
	}
	var err error
	p.existing, err = p.Create(ctx, req.Parent, req.Name, storage.KindFile, []byte("same"))
	if err != nil {
		return storage.Object{}, err
	}
	return storage.Object{}, storage.ErrRetryable
}

func TestSyncRetryRechecksForAManualUpload(t *testing.T) {
	for _, saved := range []bool{false, true} {
		t.Run(fmt.Sprintf("saved=%t", saved), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			local := RootConfig{ID: "pair", Path: t.TempDir()}
			writeLocal(t, local.Path, "a.txt", []byte("same"))
			p := &uploadBetweenAttempts{Adapter: fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})}
			store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
			if saved {
				_, plan := planForLocal(t, local.Path, "a.txt", fixtureRemoteState(t, p.Adapter))
				action := plan.Actions[0]
				if err := store.Save(ExecutorState{RootID: local.ID, Items: []Item{{ID: itemID(action), Action: action, State: ItemQueued}}}); err != nil {
					t.Fatal(err)
				}
				result, err := ResumeTransfers(ctx, local, p, store, nil, nil)
				if err != nil || len(result.Transfers.Items) != 0 {
					t.Fatalf("resume: %+v, %v", result.Transfers, err)
				}
			} else {
				result, err := SyncNewFiles(ctx, local, p, store)
				if err != nil || len(result.Transfers.Items) != 0 {
					t.Fatalf("first pass: %+v, %v", result.Transfers, err)
				}
			}
			page, err := p.List(ctx, storage.ListRequest{Parent: "root"})
			if err != nil || len(page.Objects) != 1 || page.Objects[0].ID != p.existing.ID {
				t.Fatalf("retry should reuse the manual upload: %+v, %v", page.Objects, err)
			}
		})
	}
}

func TestSyncReconcilesLargeBaselinedFileWithMD5(t *testing.T) {
	prev := metadataHashMaxBytes
	metadataHashMaxBytes = 4
	t.Cleanup(func() { metadataHashMaxBytes = prev })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))

	writeLocal(t, local.Path, "large.bin", []byte("initial content!"))
	if _, err := SyncNewFiles(ctx, local, p, store); err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	remote := state.Baseline["large.bin"].Remote
	updated := "updated content!"
	writeLocal(t, local.Path, "large.bin", []byte(updated))
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(filepath.Join(local.Path, "large.bin"), future, future); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: "root", ID: remote.ID, Expected: remote.Revision, Size: int64(len(updated)), Precondition: storage.MustMatchRevision},
		Content:       strings.NewReader(updated),
	}); err != nil {
		t.Fatal(err)
	}
	result, err := SyncNewFiles(ctx, local, p, store)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Plan.Conflicts) != 0 || len(result.Plan.Actions) != 0 {
		t.Fatalf("expected MD5 reconciliation without conflict or upload: %+v", result.Plan)
	}
	requireSkip(t, result.Plan, SkipEqualContent, "large.bin")
}

func TestSyncNewFilesRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{PageSize: 1, Capabilities: fixture.FullCapabilities()})
	create := func(parent storage.ObjectID, name string, kind storage.ObjectKind, data []byte) storage.Object {
		t.Helper()
		obj, err := p.Create(ctx, parent, name, kind, data)
		if err != nil {
			t.Fatal(err)
		}
		return obj
	}
	dirName := "資料"
	local := RootConfig{ID: "pair", Path: t.TempDir(), Rules: Rules{Include: []string{dirName}, Exclude: []string{dirName + "/private"}}}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	upload, download := dirName+"/up.bin", dirName+"/down.bin"
	wantUp, wantDown := []byte{0, 3, 0xff, 8, 11}, []byte{0xfe, 0, 9, 1, 2, 3}
	writeLocal(t, local.Path, upload, wantUp)
	writeLocal(t, local.Path, dirName+"/private/local.txt", []byte("local only"))
	writeLocal(t, local.Path, dirName+"/conflict.txt", []byte("local edit"))
	writeLocal(t, local.Path, dirName+"/same.txt", []byte("matching upload"))
	dir := create("root", dirName, storage.KindFolder, nil)
	same, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: dir.ID, Name: "same.txt", Size: 15, Precondition: storage.MustNotExist},
		Content:       strings.NewReader("matching upload"),
	})
	if err != nil {
		t.Fatal(err)
	}
	remote := create(dir.ID, "down.bin", storage.KindFile, wantDown)
	private := create(dir.ID, "private", storage.KindFolder, nil)
	create(private.ID, "remote.txt", storage.KindFile, []byte("remote only"))
	conflict := create(dir.ID, "conflict.txt", storage.KindFile, []byte("remote edit"))
	create("root", "outside.txt", storage.KindFile, []byte("not selected"))
	p.FailNext(storage.OpOpen, storage.ErrRetryable)

	result, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || result.Transfers.Blocked != 0 || len(result.Plan.Actions) != 2 {
		t.Fatalf("initial sync = %+v, %v; want two successful transfers", result, err)
	}
	requireConflict(t, result.Plan, ConflictBothCreated, dirName+"/conflict.txt")
	requireSkip(t, result.Plan, SkipEqualContent, dirName+"/same.txt")
	localBytes := func(rel string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(local.Path, filepath.FromSlash(rel)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("local %s = %q, %v; want %q", rel, got, err, want)
		}
	}
	localBytes(download, wantDown)
	localBytes(dirName+"/conflict.txt", []byte("local edit"))
	for _, rel := range []string{dirName + "/private/remote.txt", "outside.txt"} {
		if _, err := os.Stat(filepath.Join(local.Path, filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("excluded file %s appeared: %v", rel, err)
		}
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: private.ID, PageSize: 10})
	if err != nil || len(page.Objects) != 1 || page.Objects[0].Name != "remote.txt" {
		t.Fatalf("excluded remote folder changed: %+v, %v", page, err)
	}
	state, err := store.Load()
	if err != nil || len(state.Items) != 0 || len(state.Baseline) != 3 || state.Baseline[download].Remote.ID != remote.ID || state.Baseline[dirName+"/same.txt"].Remote.ID != same.ID {
		t.Fatalf("journal = %+v, %v; want three checkpoints and no queued work", state, err)
	}
	upID := state.Baseline[upload].Remote.ID
	requireRemoteContent(t, p, upID, string(wantUp))
	requireRemoteContent(t, p, conflict.ID, "remote edit")

	// A fresh executor must reuse the journal, not create duplicate objects.
	result, err = SyncNewFiles(ctx, local, p, store)
	if err != nil || len(result.Plan.Actions) != 0 {
		t.Fatalf("repeat sync = %+v, %v; want no transfers", result, err)
	}
	requireSkip(t, result.Plan, SkipUnchanged, upload)
	requireSkip(t, result.Plan, SkipUnchanged, download)
	page, err = p.List(ctx, storage.ListRequest{Parent: dir.ID, PageSize: 10})
	if err != nil || len(page.Objects) != 5 {
		t.Fatalf("remote folder = %+v, %v; expected five objects without duplicates", page, err)
	}

	// A remote-only edit is safe to download because the local copy still
	// matches the baseline. A local-only edit needs an explicit replace.
	writeLocal(t, local.Path, upload, []byte("longer local edit"))
	writeLocal(t, local.Path, dirName+"/same.txt", []byte("same new version"))
	if _, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: dir.ID, ID: same.ID, Expected: same.Revision, Precondition: storage.MustMatchRevision, Size: 16},
		Content:       strings.NewReader("same new version"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: dir.ID, ID: remote.ID, Expected: remote.Revision, Precondition: storage.MustMatchRevision, Size: 4},
		Content:       strings.NewReader("edit"),
	}); err != nil {
		t.Fatal(err)
	}
	result, err = SyncNewFiles(ctx, local, p, store)
	if err != nil || len(result.Plan.Actions) != 1 {
		t.Fatalf("sync after edits = %+v, %v; want one remote update", result, err)
	}
	requireAction(t, result.Plan, ActionDownload, download)
	requireSkip(t, result.Plan, SkipUnsupported, upload)
	requireSkip(t, result.Plan, SkipEqualContent, dirName+"/same.txt")
	localBytes(download, []byte("edit"))
	requireRemoteContent(t, p, upID, string(wantUp))
}

func TestSyncNewFilesCreatesNestedFolders(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir(), Rules: Rules{Exclude: []string{"art/private"}}}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "art/2026/photo.jpg", []byte("photo"))
	writeLocal(t, local.Path, "art/2026/sketch.png", []byte("sketch"))
	writeLocal(t, local.Path, "art/private/secret.txt", []byte("excluded"))
	if err := os.MkdirAll(filepath.Join(local.Path, "art", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || result.Transfers.Blocked != 0 {
		t.Fatalf("sync = %+v, %v", result, err)
	}
	for _, rel := range []string{"art", "art/2026", "art/empty"} {
		requireAction(t, result.Plan, ActionCreateRemoteFolder, rel)
	}
	for _, rel := range []string{"art/2026/photo.jpg", "art/2026/sketch.png"} {
		requireAction(t, result.Plan, ActionUpload, rel)
	}
	art, err := p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(art.Objects) != 1 || art.Objects[0].Name != "art" {
		t.Fatalf("root = %+v, %v", art, err)
	}
	children, err := p.List(ctx, storage.ListRequest{Parent: art.Objects[0].ID})
	if err != nil || len(children.Objects) != 2 {
		t.Fatalf("art = %+v, %v", children, err)
	}
	for _, child := range children.Objects {
		if child.Name != "2026" && child.Name != "empty" {
			t.Fatalf("unexpected child: %+v", child)
		}
		files, err := p.List(ctx, storage.ListRequest{Parent: child.ID})
		if err != nil || child.Name == "2026" && len(files.Objects) != 2 || child.Name == "empty" && len(files.Objects) != 0 {
			t.Fatalf("folder %s = %+v, %v", child.Name, files, err)
		}
	}
	result, err = SyncNewFiles(ctx, local, p, store)
	if err != nil || len(result.Plan.Actions) != 0 {
		t.Fatalf("repeat sync = %+v, %v", result, err)
	}
}

func TestSyncNewFilesDoesNotCreateAmbiguousOrDownloadOnlyFolders(t *testing.T) {
	for _, direction := range []Direction{TwoWay, DownloadOnly} {
		t.Run(string(direction), func(t *testing.T) {
			ctx := context.Background()
			p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
			local := RootConfig{ID: "pair", Path: t.TempDir(), Direction: direction}
			writeLocal(t, local.Path, "art/nested/photo.jpg", []byte("photo"))
			if direction == TwoWay {
				for range 2 {
					if _, err := p.Create(ctx, "root", "art", storage.KindFolder, nil); err != nil {
						t.Fatal(err)
					}
				}
			}
			store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
			result, err := SyncNewFiles(ctx, local, p, store)
			if err != nil || len(result.Plan.Actions) != 0 {
				t.Fatalf("unsafe actions: %+v, %v", result.Plan, err)
			}
			if direction == TwoWay {
				requireConflict(t, result.Plan, ConflictDuplicateRemote, "art")
			}
		})
	}
}

func TestSyncNewFilesReportsProgress(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "photo.jpg", []byte("photo bytes"))
	var phases []ProgressPhase
	var transfer Progress
	result, err := SyncNewFilesWithProgress(ctx, local, p, store, func(progress Progress) {
		phases = append(phases, progress.Phase)
		if progress.Phase == ProgressTransferring {
			transfer = progress
		}
	})
	if err != nil || len(result.Plan.Actions) != 1 {
		t.Fatalf("sync = %+v, %v", result, err)
	}
	want := map[ProgressPhase]bool{ProgressChecking: false, ProgressComparing: false, ProgressTransferring: false}
	for _, phase := range phases {
		want[phase] = true
	}
	for phase, seen := range want {
		if !seen {
			t.Fatalf("phase %v missing from %v", phase, phases)
		}
	}
	if transfer.Total != 1 {
		t.Fatalf("transfer progress = %+v; want one file", transfer)
	}
}

type laterPageFailure struct{ storage.Provider }

func (p laterPageFailure) List(ctx context.Context, req storage.ListRequest) (storage.ListPage, error) {
	if req.Cursor != "" {
		return storage.ListPage{}, storage.ErrRetryable
	}
	return p.Provider.List(ctx, req)
}

func TestSyncNewFilesDoesNotTransferFromPartialListing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{PageSize: 1, Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "upload.txt", []byte("local"))
	for _, name := range []string{"first.txt", "second.txt"} {
		if _, err := p.Create(ctx, "root", name, storage.KindFile, []byte("remote")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SyncNewFiles(ctx, local, laterPageFailure{p}, store); !errors.Is(err, storage.ErrRetryable) {
		t.Fatalf("sync = %v; want retryable page error", err)
	}
	entries, err := os.ReadDir(local.Path)
	if err != nil || len(entries) != 1 || entries[0].Name() != "upload.txt" {
		t.Fatalf("local root = %v, %v; want original file only", entries, err)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root", PageSize: 10})
	if err != nil || len(page.Objects) != 2 {
		t.Fatalf("remote root = %+v, %v; want original two files", page, err)
	}
	state, err := store.Load()
	if err != nil || len(state.Items)+len(state.Baseline) != 0 {
		t.Fatalf("journal = %+v, %v; want no transfer or baseline", state, err)
	}
}

func TestSyncNewFilesDoesNotReplayUnknownWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "upload.txt", []byte("local"))
	p.FailNext(storage.OpWrite, storage.ErrUnknownOutcome)
	first, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || first.Transfers.Blocked != 1 {
		t.Fatalf("first pass = %+v, %v; want a blocked transfer", first, err)
	}
	if err := os.Remove(filepath.Join(local.Path, "upload.txt")); err != nil {
		t.Fatal(err)
	}
	writeLocal(t, local.Path, "UPLOAD.txt", []byte("same portable path"))
	writeLocal(t, local.Path, "different.txt", []byte("safe upload"))
	before, err := store.Load()
	if err != nil || len(before.Items) != 1 {
		t.Fatalf("saved transfers = %+v, %v", before.Items, err)
	}
	preview, err := PreviewNewFiles(ctx, local, p, store)
	if err != nil || len(preview.Actions) != 1 || preview.Actions[0].Path != "different.txt" {
		t.Fatalf("preview = %+v, %v; want only the unrelated file", preview.Plan, err)
	}
	requireSkip(t, preview.Plan, SkipSavedTransfer, "upload.txt")
	page, err := p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(page.Objects) != 0 {
		t.Fatalf("remote root = %+v, %v; preview wrote a file", page, err)
	}
	second, err := ApplyNewFilePreview(ctx, preview, p, store, nil, nil)
	if err != nil || second.Transfers.Blocked != 1 || second.Transfers.Items[0].ID != before.Items[0].ID {
		t.Fatalf("apply = %+v, %v; want the original blocked transfer retained", second, err)
	}
	writeLocal(t, local.Path, "another.txt", []byte("automatic upload"))
	third, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || third.Transfers.Blocked != 1 || third.Transfers.Items[0].ID != before.Items[0].ID {
		t.Fatalf("automatic pass = %+v, %v; want the original blocked transfer retained", third, err)
	}
	page, err = p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(page.Objects) != 2 {
		t.Fatalf("remote root = %+v, %v; want only the two unrelated uploads", page, err)
	}
	for _, obj := range page.Objects {
		switch obj.Name {
		case "another.txt":
			requireRemoteContent(t, p, obj.ID, "automatic upload")
		case "different.txt":
			requireRemoteContent(t, p, obj.ID, "safe upload")
		default:
			t.Fatalf("unexpected remote object: %s", obj.Name)
		}
	}
}

func TestSyncNewFilesCommitsConfirmedBlockedUpload(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "photo.jpg", []byte("photo bytes"))
	p.FailNext(storage.OpWrite, storage.ErrUnknownOutcome)
	first, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || first.Transfers.Blocked != 1 {
		t.Fatalf("first pass = %+v, %v; want a blocked transfer", first, err)
	}

	// The write reached Drive but its response was lost.
	if _, err := p.Create(ctx, "root", "photo.jpg", storage.KindFile, []byte("photo bytes")); err != nil {
		t.Fatal(err)
	}
	second, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || second.Transfers.Blocked != 0 || second.Revalidated != 1 {
		t.Fatalf("recheck = %+v, %v; want the confirmed upload committed", second, err)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(page.Objects) != 1 {
		t.Fatalf("remote root = %+v, %v; want one object", page, err)
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := state.Baseline["photo.jpg"]; !ok || len(state.Items) != 0 {
		t.Fatalf("journal = %+v, %v; want a committed baseline", state, err)
	}
}

func TestSyncNewFilesRetriesOldBlockedUpload(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "photo.jpg", []byte("photo bytes"))
	p.FailNext(storage.OpWrite, storage.ErrUnknownOutcome)
	first, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || first.Transfers.Blocked != 1 {
		t.Fatalf("first pass = %+v, %v; want a blocked transfer", first, err)
	}
	state, err := store.Load()
	if err != nil || len(state.Items) != 1 {
		t.Fatalf("journal = %+v, %v", state, err)
	}
	// A journal written before BlockedAt existed has no timestamp. A complete
	// listing with no matching object is then enough to retry.
	state.Items[0].BlockedAt = time.Time{}
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncNewFiles(ctx, local, p, store); !errors.Is(err, ErrPendingTransfers) {
		t.Fatalf("recheck = %v; want the queued retry", err)
	}
	result, err := ResumeTransfers(ctx, local, p, store, nil, nil)
	if err != nil || result.Transfers.Blocked != 0 {
		t.Fatalf("resume = %+v, %v; want the retry committed", result, err)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(page.Objects) != 1 {
		t.Fatalf("remote root = %+v, %v; want one uploaded object", page, err)
	}
	requireRemoteContent(t, p, page.Objects[0].ID, "photo bytes")
}

func TestSyncNewFilesIgnoresMetadataOnlyChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "photo.jpg", []byte("photo bytes"))
	first, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || len(first.Plan.Actions) != 1 {
		t.Fatalf("first pass = %+v, %v; want the initial upload", first, err)
	}
	state, err := store.Load()
	if err != nil || state.Baseline["photo.jpg"].Local.Hash == "" {
		t.Fatalf("baseline = %+v, %v; want a content hash", state, err)
	}

	// Only the timestamp changes; the bytes are identical.
	path := filepath.Join(local.Path, "photo.jpg")
	later := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || len(second.Plan.Actions) != 0 {
		t.Fatalf("metadata pass = %+v, %v; want no transfer", second, err)
	}
	requireSkip(t, second.Plan, SkipMetadataOnly, "photo.jpg")
	state, err = store.Load()
	if err != nil || !state.Baseline["photo.jpg"].Local.ModTime.Equal(info.ModTime()) {
		t.Fatalf("baseline was not refreshed: %+v, %v", state, err)
	}
	third, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || len(third.Plan.Actions) != 0 {
		t.Fatalf("repeat pass = %+v, %v; want no transfer", third, err)
	}
	requireSkip(t, third.Plan, SkipUnchanged, "photo.jpg")
}

func TestSyncNewFilesRepairsMissingBaselineMetadata(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "photo.jpg", []byte("photo bytes"))
	if _, err := SyncNewFiles(ctx, local, p, store); err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	base := state.Baseline["photo.jpg"]
	base.Local.Hash = ""
	base.Remote.Hash = ""
	state.Baseline["photo.jpg"] = base
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(local.Path, "photo.jpg")
	later := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || len(result.Plan.Actions) != 0 {
		t.Fatalf("repair pass = %+v, %v; want no transfer", result, err)
	}
	requireSkip(t, result.Plan, SkipMetadataOnly, "photo.jpg")
	state, err = store.Load()
	if err != nil || !state.Baseline["photo.jpg"].Local.ModTime.Equal(info.ModTime()) {
		t.Fatalf("baseline metadata was not repaired: %+v, %v", state, err)
	}
}

func TestSyncNewFilesIgnoresRemoteRevisionOnlyChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "photo.jpg", []byte("photo bytes"))
	if _, err := SyncNewFiles(ctx, local, p, store); err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	base := state.Baseline["photo.jpg"]
	// Rewrite the same bytes so Drive gets a new revision without a content
	// change.
	obj, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: "root", ID: base.Remote.ID, Expected: base.Remote.Revision,
			Precondition: storage.MustMatchRevision, Size: int64(len("photo bytes")),
		},
		Content: strings.NewReader("photo bytes"),
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || len(result.Plan.Actions) != 0 {
		t.Fatalf("revision pass = %+v, %v; want no download", result, err)
	}
	requireSkip(t, result.Plan, SkipMetadataOnly, "photo.jpg")
	state, err = store.Load()
	if err != nil || state.Baseline["photo.jpg"].Remote.Revision != obj.Revision {
		t.Fatalf("baseline remote revision = %+v, %v; want %s", state, err, obj.Revision)
	}
	if data, err := os.ReadFile(filepath.Join(local.Path, "photo.jpg")); err != nil || string(data) != "photo bytes" {
		t.Fatalf("local photo = %q, %v", data, err)
	}
	requireRemoteContent(t, p, obj.ID, "photo bytes")
}

func TestSyncNewFilesKeepsMismatchedBlockedUpload(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
	writeLocal(t, local.Path, "photo.jpg", []byte("photo bytes"))
	p.FailNext(storage.OpWrite, storage.ErrUnknownOutcome)
	if _, err := SyncNewFiles(ctx, local, p, store); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, "root", "photo.jpg", storage.KindFile, []byte("different")); err != nil {
		t.Fatal(err)
	}
	second, err := SyncNewFiles(ctx, local, p, store)
	if err != nil || second.Transfers.Blocked != 1 {
		t.Fatalf("recheck = %+v, %v; want the mismatched upload blocked", second, err)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(page.Objects) != 1 {
		t.Fatalf("remote root = %+v, %v; want the existing object untouched", page, err)
	}
	requireRemoteContent(t, p, page.Objects[0].ID, "different")
}

type checkpointFailure struct {
	Store
	err error
}

func (s checkpointFailure) Save(state ExecutorState) error {
	for _, item := range state.Items {
		if item.State == ItemRunning {
			return s.err
		}
	}
	return s.Store.Save(state)
}

func TestSyncNewFilesStopsWhenJournalCannotCheckpoint(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	local := RootConfig{ID: "pair", Path: t.TempDir()}
	writeLocal(t, local.Path, "upload.txt", []byte("local"))
	noSpace := errors.New("no space for journal checkpoint")
	store := checkpointFailure{Store: NewFileStore(filepath.Join(t.TempDir(), "sync.json")), err: noSpace}
	if _, err := SyncNewFiles(ctx, local, p, store); !errors.Is(err, noSpace) {
		t.Fatalf("sync = %v; want journal failure without waiting for cancellation", err)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil || len(page.Objects) != 0 {
		t.Fatalf("remote root = %+v, %v; upload ran without a checkpoint", page, err)
	}
}

func TestApplyNewFilePreviewRejectsReplacedDirectoryWithSamePlan(t *testing.T) {
	ctx := context.Background()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := p.Create(ctx, "root", "remote.txt", storage.KindFile, []byte("remote payload")); err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	local := RootConfig{ID: "pair", Path: filepath.Join(parent, "selected")}
	if err := os.Mkdir(local.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(t.TempDir(), "sync.json")
	store := NewFileStore(journal)
	preview, err := PreviewNewFiles(ctx, local, p, store)
	if err != nil || len(preview.Actions) != 1 || preview.Actions[0].Kind != ActionDownload {
		t.Fatalf("preview = %+v, %v; want one download", preview.Plan, err)
	}
	if err := os.Rename(local.Path, filepath.Join(parent, "original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(local.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyNewFilePreview(ctx, preview, p, store, nil, nil); !errors.Is(err, ErrRootReplaced) {
		t.Fatalf("apply = %v; want replacement to block identical download plan", err)
	}
	for _, name := range []string{journal, filepath.Join(local.Path, "remote.txt")} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("replaced directory caused a write at %s: %v", name, err)
		}
	}
}
