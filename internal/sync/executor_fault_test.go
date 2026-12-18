package sync

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

type interruptedWriteProvider struct {
	storage.Provider
	mu     stdsync.Mutex
	writes int
}

type interruptedFolderProvider struct {
	*fixture.Adapter
	created chan struct{}
	once    stdsync.Once
}

func (p *interruptedFolderProvider) CreateFolder(ctx context.Context, parent, id storage.ObjectID, name string) (storage.Object, error) {
	obj, err := p.Adapter.CreateFolder(ctx, parent, id, name)
	if err != nil {
		return obj, err
	}
	interrupted := false
	p.once.Do(func() {
		interrupted = true
		close(p.created)
	})
	if interrupted {
		<-ctx.Done()
		return storage.Object{}, storage.ErrUnknownOutcome
	}
	return obj, nil
}

func TestExecutorResumesFolderCreateAfterLostResponse(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "art/2026/photo.jpg", []byte("photo"))
	p := &interruptedFolderProvider{Adapter: fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()}), created: make(chan struct{})}
	store := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	preview, err := PreviewNewFiles(context.Background(), RootConfig{ID: "root", Path: localRoot}, p, store)
	if err != nil {
		t.Fatal(err)
	}
	e := newTestExecutor(t, localRoot, p, store)
	if err := e.Submit(preview.Plan, Input{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.created:
	case <-time.After(5 * time.Second):
		t.Fatal("folder creation did not start")
	}
	if err := e.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil || len(state.Items) == 0 || state.Items[0].FolderID == "" {
		t.Fatalf("reserved folder ID not saved: %+v, %v", state, err)
	}
	resumed := newTestExecutor(t, localRoot, p, store)
	if status := waitExecutor(t, resumed, 5*time.Second); status.Blocked != 0 {
		t.Fatalf("resumed queue = %+v", status)
	}
	root, err := p.List(context.Background(), storage.ListRequest{Parent: "root"})
	if err != nil || len(root.Objects) != 1 || root.Objects[0].ID != state.Items[0].FolderID {
		t.Fatalf("expected one folder with reserved ID: %+v, %v", root, err)
	}
	art, err := p.List(context.Background(), storage.ListRequest{Parent: root.Objects[0].ID})
	if err != nil || len(art.Objects) != 1 || art.Objects[0].Name != "2026" {
		t.Fatalf("nested folder = %+v, %v", art, err)
	}
	files, err := p.List(context.Background(), storage.ListRequest{Parent: art.Objects[0].ID})
	if err != nil || len(files.Objects) != 1 || files.Objects[0].Name != "photo.jpg" {
		t.Fatalf("nested files = %+v, %v", files, err)
	}
}

type deniedFolderProvider struct{ *fixture.Adapter }

func (p deniedFolderProvider) CreateFolder(context.Context, storage.ObjectID, storage.ObjectID, string) (storage.Object, error) {
	return storage.Object{}, storage.ErrAuthRequired
}

func TestExecutorBlocksAllChildrenWhenFolderFails(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "art/2026/photo.jpg", []byte("photo"))
	p := deniedFolderProvider{fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})}
	store := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	preview, err := PreviewNewFiles(context.Background(), RootConfig{ID: "root", Path: localRoot}, p, store)
	if err != nil {
		t.Fatal(err)
	}
	e := newTestExecutor(t, localRoot, p, store)
	if err := e.Submit(preview.Plan, Input{}); err != nil {
		t.Fatal(err)
	}
	if status := waitExecutor(t, e, 5*time.Second); status.Blocked != 3 {
		t.Fatalf("folder and all children should be blocked: %+v", status)
	}
}

func (p *interruptedWriteProvider) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	p.mu.Lock()
	p.writes++
	attempt := p.writes
	p.mu.Unlock()
	if attempt == 1 {
		buf := make([]byte, 2)
		_, _ = io.ReadFull(req.Content, buf)
		return storage.Object{}, storage.ErrRetryable
	}
	return p.Provider.Write(ctx, req)
}

func TestExecutorRetriesInterruptedUpload(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("abcdef"))
	p := &interruptedWriteProvider{Provider: fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})}
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	input, plan := planForLocal(t, localRoot, "a.txt", fixtureRemoteState(t, p))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, e, 5*time.Second)
	if p.writes != 2 {
		t.Fatalf("writes = %d, want 2", p.writes)
	}
	page, err := p.List(context.Background(), storage.ListRequest{Parent: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 {
		t.Fatalf("remote objects = %d, want 1 (no duplicate after retry)", len(page.Objects))
	}
	base := e.Baseline()
	requireRemoteContent(t, p, base["a.txt"].Remote.ID, "abcdef")
}

type failingBody struct {
	io.ReadCloser
	after int
	read  int
}

func (b *failingBody) Read(p []byte) (int, error) {
	if b.read >= b.after {
		return 0, storage.ErrRetryable
	}
	remaining := b.after - b.read
	if len(p) > remaining {
		p = p[:remaining]
	}
	n, err := b.ReadCloser.Read(p)
	b.read += n
	if err != nil {
		return n, err
	}
	if b.read >= b.after {
		return n, storage.ErrRetryable
	}
	return n, nil
}

type faultyBodyProvider struct {
	storage.Provider
	mu    stdsync.Mutex
	first bool
}

func (p *faultyBodyProvider) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	result, err := p.Provider.Open(ctx, req)
	if err != nil {
		return result, err
	}
	p.mu.Lock()
	first := p.first
	p.first = false
	p.mu.Unlock()
	if first {
		result.Body = &failingBody{ReadCloser: result.Body, after: 2}
	}
	return result, nil
}

func TestExecutorRetriesInterruptedDownload(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	p := &faultyBodyProvider{Provider: fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()}), first: true}
	obj, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: "root", Name: "b.txt", Precondition: storage.MustNotExist, Size: 6},
		Content:       strings.NewReader("remote"),
	})
	if err != nil {
		t.Fatal(err)
	}
	remote := RemoteEntry{Path: "b.txt", ID: obj.ID, Parent: "root", Name: "b.txt", Kind: EntryFile, Revision: obj.Revision, Size: 6, Hash: shaBytes([]byte("remote"))}
	input := Input{Local: LocalState{State: StateComplete}, Remote: RemoteState{State: StateComplete, RootID: "root", Entries: []RemoteEntry{remote}}}
	plan := BuildPlan(input)
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, e, 5*time.Second)
	data, err := os.ReadFile(filepath.Join(localRoot, "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "remote" {
		t.Fatalf("local b.txt = %q, want remote", data)
	}
	entries, err := os.ReadDir(localRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".kasane-download-") {
			t.Fatalf("leftover staged file %q", entry.Name())
		}
	}
}

type concurrentCreateStore struct {
	Store
	destination string
}

func (s concurrentCreateStore) Save(state ExecutorState) error {
	for _, item := range state.Items {
		if item.State == ItemVerifying {
			if err := os.WriteFile(s.destination, []byte("local!"), 0o600); err != nil {
				return err
			}
		}
	}
	return s.Store.Save(state)
}

func TestExecutorCreateDownloadDoesNotReplaceNewLocalFile(t *testing.T) {
	localRoot := t.TempDir()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := p.Write(context.Background(), storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: "root", Name: "b.txt", Precondition: storage.MustNotExist, Size: 6},
		Content:       strings.NewReader("remote"),
	}); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(localRoot, "b.txt")
	store := concurrentCreateStore{NewFileStore(filepath.Join(t.TempDir(), "state.json")), destination}
	e := newTestExecutor(t, localRoot, p, store)
	input := Input{Local: LocalState{State: StateComplete}, Remote: fixtureRemoteState(t, p)}
	if err := e.Submit(BuildPlan(input), input); err != nil {
		t.Fatal(err)
	}
	status := waitExecutor(t, e, 5*time.Second)
	data, err := os.ReadFile(destination)
	if status.Blocked != 1 || err != nil || string(data) != "local!" {
		t.Fatalf("local bytes = %q (%v), blocked transfers = %d", data, err, status.Blocked)
	}
}

type unknownOutcomeProvider struct {
	storage.Provider
	once stdsync.Once
}

func (p *unknownOutcomeProvider) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	var firstErr error
	p.once.Do(func() { firstErr = storage.ErrUnknownOutcome })
	if firstErr != nil {
		return storage.Object{}, firstErr
	}
	return p.Provider.Write(ctx, req)
}

func TestExecutorUnknownOutcomeBlocks(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("unknown"))
	p := &unknownOutcomeProvider{Provider: fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})}
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	input, plan := planForLocal(t, localRoot, "a.txt", fixtureRemoteState(t, p))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	status := waitExecutor(t, e, 5*time.Second)
	if status.Blocked != 1 {
		t.Fatalf("status = %+v, want one blocked unknown outcome", status)
	}
	page, err := p.List(context.Background(), storage.ListRequest{Parent: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 0 {
		t.Fatal("unknown outcome was blindly replayed")
	}
}

func TestExecutorStaleRevisionBlocks(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("old"))
	baseLocal := localEntryFromPath(t, localRoot, "a.txt")
	writeLocal(t, localRoot, "a.txt", []byte("new"))
	localNew := localEntryFromPath(t, localRoot, "a.txt")

	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	obj, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: "root", Name: "a.txt", Precondition: storage.MustNotExist, Size: 3},
		Content:       strings.NewReader("old"),
	})
	if err != nil {
		t.Fatal(err)
	}
	remoteOld := RemoteEntry{Path: "a.txt", ID: obj.ID, Parent: "root", Name: "a.txt", Kind: EntryFile, Revision: obj.Revision, Size: 3, Hash: shaBytes([]byte("old"))}
	input := Input{
		Local:    LocalState{State: StateComplete, Entries: []LocalEntry{localNew}},
		Remote:   RemoteState{State: StateComplete, RootID: "root", Entries: []RemoteEntry{remoteOld}},
		Baseline: Baseline{"a.txt": {Path: "a.txt", Local: localVersion(baseLocal), Remote: remoteVersion(remoteOld)}},
	}
	plan := BuildPlan(input)
	requireAction(t, plan, ActionUpload, "a.txt")

	if _, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{
			Parent: "root", Name: "a.txt", ID: remoteOld.ID,
			Precondition: storage.MustMatchRevision, Expected: remoteOld.Revision, Size: 5,
		},
		Content: strings.NewReader("other"),
	}); err != nil {
		t.Fatal(err)
	}

	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	status := waitExecutor(t, e, 5*time.Second)
	if status.Blocked != 1 {
		t.Fatalf("status = %+v, want one blocked stale revision", status)
	}
	requireRemoteContent(t, p, remoteOld.ID, "other")
}

func TestExecutorBlocksDownloadThroughReplacedParent(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	p := fixture.New(fixture.Options{})
	folder, err := p.Create(ctx, "root", "selected", storage.KindFolder, nil)
	if err != nil {
		t.Fatal(err)
	}
	file, err := p.Create(ctx, folder.ID, "file.txt", storage.KindFile, []byte("remote bytes"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{
		Local: completeLocal(LocalEntry{Path: "selected", Kind: EntryDir}),
		Remote: completeRemote(
			RemoteEntry{Path: "selected", ID: folder.ID, Name: folder.Name, Kind: EntryDir},
			RemoteEntry{Path: "selected/file.txt", ID: file.ID, Parent: folder.ID, Name: file.Name, Kind: EntryFile, Revision: file.Revision, Size: file.Size},
		),
	}
	plan := BuildPlan(input)
	requireAction(t, plan, ActionDownload, "selected/file.txt")
	// os.Root alone allows links within the root; this transfer must not.
	writeLocal(t, localRoot, "other/untouched.txt", []byte("local bytes"))
	if err := os.Symlink("other", filepath.Join(localRoot, "selected")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	status := waitExecutor(t, e, 5*time.Second)
	if status.Blocked != 1 || status.Items[0].LastError != ErrLocalChanged.Error() {
		t.Fatalf("status = %+v, want blocked download", status)
	}
	entries, err := os.ReadDir(filepath.Join(localRoot, "other"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "untouched.txt" {
		t.Fatalf("redirected directory = %v, %v; want only untouched.txt", entries, err)
	}
}

func TestExecutorBlocksDownloadWhenDestinationIsReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions are not enforced the same way on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	localRoot := t.TempDir()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	if _, err := p.Create(context.Background(), "root", "b.txt", storage.KindFile, []byte("remote")); err != nil {
		t.Fatal(err)
	}
	input := Input{Local: LocalState{State: StateComplete}, Remote: fixtureRemoteState(t, p)}
	plan := BuildPlan(input)
	requireAction(t, plan, ActionDownload, "b.txt")
	if err := os.Chmod(localRoot, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(localRoot, 0o755) })
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	status := waitExecutor(t, e, 5*time.Second)
	if status.Blocked != 1 {
		t.Fatalf("status = %+v, want one blocked download", status)
	}
	if _, err := os.Stat(filepath.Join(localRoot, "b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("blocked download left a destination: %v", err)
	}
}

func TestExecutorDoesNotRemoveAnUnownedStagingFile(t *testing.T) {
	localRoot := t.TempDir()
	p := fixture.New(fixture.Options{})
	if _, err := p.Create(context.Background(), "root", "report.txt", storage.KindFile, []byte("remote")); err != nil {
		t.Fatal(err)
	}
	input := Input{Local: completeLocal(), Remote: fixtureRemoteState(t, p)}
	plan := BuildPlan(input)
	action := requireAction(t, plan, ActionDownload, "report.txt")
	tempPath := downloadTempPath(itemID(action), action.Path)
	writeLocal(t, localRoot, tempPath, []byte("do not remove"))
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	if status := waitExecutor(t, e, 5*time.Second); status.Blocked != 1 {
		t.Fatalf("status = %+v, want blocked download", status)
	}
	if content, err := os.ReadFile(filepath.Join(localRoot, tempPath)); err != nil || string(content) != "do not remove" {
		t.Fatalf("pre-existing staging file = %q, %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(localRoot, action.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("blocked download appeared: %v", err)
	}
}

func TestExecutorRecoversStagedDownload(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	obj, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: "root", Name: "b.txt", Precondition: storage.MustNotExist, Size: 6},
		Content:       strings.NewReader("remote"),
	})
	if err != nil {
		t.Fatal(err)
	}
	remote := RemoteEntry{Path: "b.txt", ID: obj.ID, Parent: "root", Name: "b.txt", Kind: EntryFile, Revision: obj.Revision, Size: 6, Hash: shaBytes([]byte("remote"))}
	action := Action{Kind: ActionDownload, Path: "b.txt", Remote: &remote, ExpectedRemote: obj.Revision, Create: true, Reason: ReasonRemoteCreated}
	tempPath := downloadTempPath(itemID(action), "b.txt")
	writeLocal(t, localRoot, tempPath, []byte("rem"))
	store := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err := store.Save(ExecutorState{
		Version: ExecutorStateVersion,
		RootID:  "root",
		Items: []Item{{
			ID:         itemID(action),
			Action:     action,
			State:      ItemStaged,
			TempPath:   tempPath,
			BytesTotal: 6,
		}},
		Baseline: Baseline{},
	}); err != nil {
		t.Fatal(err)
	}

	e := newTestExecutor(t, localRoot, p, store)
	waitExecutor(t, e, 5*time.Second)
	data, err := os.ReadFile(filepath.Join(localRoot, "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "remote" {
		t.Fatalf("local b.txt = %q, want remote", data)
	}
	if _, err := os.Stat(filepath.Join(localRoot, tempPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged file still exists: %v", err)
	}
	base := e.Baseline()
	if _, ok := base["b.txt"]; !ok {
		t.Fatal("recovered staged download did not update the baseline")
	}
}

func TestRecoveredDownloadMustMatchContent(t *testing.T) {
	for _, localBytes := range []string{"drive", "local"} {
		t.Run(localBytes, func(t *testing.T) {
			ctx := context.Background()
			local := RootConfig{ID: "pair", Path: t.TempDir()}
			p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
			obj, err := p.Create(ctx, "root", "a.txt", storage.KindFile, []byte("drive"))
			if err != nil {
				t.Fatal(err)
			}
			writeLocal(t, local.Path, "a.txt", []byte(localBytes))
			remote := RemoteEntry{ID: obj.ID, Name: "a.txt", Path: "a.txt", Kind: EntryFile, Revision: obj.Revision, Size: 5}
			action := Action{Kind: ActionDownload, Path: "a.txt", Remote: &remote, ExpectedRemote: obj.Revision, Create: true}
			store := NewFileStore(filepath.Join(t.TempDir(), "sync.json"))
			if err := store.Save(ExecutorState{RootID: local.ID, Items: []Item{{ID: itemID(action), Action: action, State: ItemRunning}}}); err != nil {
				t.Fatal(err)
			}
			result, err := ResumeTransfers(ctx, local, p, store, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if localBytes == "drive" {
				if len(result.Transfers.Items) != 0 {
					t.Fatalf("matching copy should be accepted: %+v", result.Transfers)
				}
				return
			}
			if result.Transfers.Blocked != 1 {
				t.Errorf("same size does not prove completion: %+v", result.Transfers)
			}
			if _, err := p.Write(ctx, storage.WriteRequest{
				UploadRequest: storage.UploadRequest{Parent: "root", ID: obj.ID, Expected: obj.Revision, Size: 7, Precondition: storage.MustMatchRevision},
				Content:       strings.NewReader("revised"),
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := SyncNewFiles(ctx, local, p, store); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(local.Path, "a.txt"))
			if err != nil || string(data) != localBytes {
				t.Fatalf("remote edit replaced a different local file: %q, %v", data, err)
			}
		})
	}
}

func TestExecutorProgressAndCheckpoint(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("hello"))
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	storePath := filepath.Join(t.TempDir(), "state.json")
	store := NewFileStore(storePath)
	e := newTestExecutor(t, localRoot, p, store)
	if err := e.Checkpoint("cursor-1"); err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if state.Cursor != "cursor-1" {
		t.Fatalf("cursor = %q, want cursor-1", state.Cursor)
	}

	input, plan := planForLocal(t, localRoot, "a.txt", fixtureRemoteState(t, p))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	seen := false
	for !seen {
		select {
		case update := <-e.Updates():
			if update.Path == "a.txt" && update.State == ItemCommitted {
				if update.BytesTotal != 5 {
					t.Errorf("committed update bytes = %d, want 5", update.BytesTotal)
				}
				seen = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for a committed progress update")
		}
	}
	waitExecutor(t, e, 5*time.Second)
	state, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if state.Cursor != "cursor-1" {
		t.Fatalf("cursor after upload = %q, want cursor-1", state.Cursor)
	}
	// Copy the live journal, then simulate a crash midway through an append.
	// Completed effects must survive, without trusting the incomplete record.
	data, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	crashedPath := filepath.Join(t.TempDir(), "crashed.json")
	if err := os.WriteFile(crashedPath, append(data, `{"items":[`...), 0o600); err != nil {
		t.Fatal(err)
	}
	crashed := NewFileStore(crashedPath)
	state, err = crashed.Load()
	if err != nil || len(state.Items) != 0 || state.Baseline["a.txt"].Remote.ID == "" || state.Cursor != "cursor-1" {
		t.Fatalf("torn append lost the last completed transfer: %+v, %v", state, err)
	}
	writeLocal(t, localRoot, "b.txt", []byte("next"))
	if _, err := SyncNewFiles(context.Background(), RootConfig{ID: "root", Path: localRoot}, p, crashed); err != nil {
		t.Fatal(err)
	}
	state, err = crashed.Load()
	if err != nil || len(state.Items) != 0 || state.Baseline["b.txt"].Remote.ID == "" || state.Baseline["a.txt"].Remote.ID == "" {
		t.Fatalf("could not append after recovery: %+v, %v", state, err)
	}
}
