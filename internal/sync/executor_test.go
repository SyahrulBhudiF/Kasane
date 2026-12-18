package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
)

func shaBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeLocal(t *testing.T, root, rel string, content []byte) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func localEntryFromPath(t *testing.T, root, rel string) LocalEntry {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	return LocalEntry{
		Path:    rel,
		Kind:    EntryFile,
		Size:    info.Size(),
		ModTime: info.ModTime(),
		FileID:  fileIdentity(info),
		Hash:    shaBytes(data),
	}
}

func fixtureRemoteState(t *testing.T, p storage.Provider) RemoteState {
	t.Helper()
	ctx := context.Background()
	root, err := p.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state := RemoteState{State: StateComplete, RootID: root.ID}
	page, err := p.List(ctx, storage.ListRequest{Parent: root.ID, PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range page.Objects {
		if obj.Kind != storage.KindFile {
			continue
		}
		result, err := p.Open(ctx, storage.ReadRequest{ID: obj.ID})
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(result.Body)
		_ = result.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		state.Entries = append(state.Entries, RemoteEntry{
			Path:     obj.Name,
			ID:       obj.ID,
			Parent:   obj.Parent,
			Name:     obj.Name,
			Kind:     EntryFile,
			Revision: obj.Revision,
			Size:     obj.Size,
			ModTime:  obj.ModTime,
			Hash:     shaBytes(data),
		})
	}
	return state
}

func newTestExecutor(t *testing.T, localRoot string, p storage.Provider, store Store, mutate ...func(*ExecutorOptions)) *Executor {
	t.Helper()
	opts := ExecutorOptions{
		RootID:             "root",
		RootPath:           localRoot,
		Provider:           p,
		Store:              store,
		Workers:            2,
		MaxQueue:           64,
		MaxAttempts:        3,
		RetryBase:          10 * time.Millisecond,
		RetryMax:           50 * time.Millisecond,
		ResumableThreshold: 1 << 20,
		ChunkSize:          4,
	}
	for _, fn := range mutate {
		fn(&opts)
	}
	e, err := NewExecutor(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	return e
}

func waitExecutor(t *testing.T, e *Executor, timeout time.Duration) ExecutorStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		status := e.Status()
		if status.Fatal != "" {
			t.Fatalf("executor fatal: %s", status.Fatal)
		}
		if status.Running == 0 && status.Queued == 0 && status.Retryable == 0 {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("executor timeout: %+v", status)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func planForLocal(t *testing.T, localRoot, rel string, remote RemoteState) (Input, Plan) {
	t.Helper()
	input := Input{
		Local:  LocalState{State: StateComplete, Entries: []LocalEntry{localEntryFromPath(t, localRoot, rel)}},
		Remote: remote,
	}
	return input, BuildPlan(input)
}

func requireRemoteContent(t *testing.T, p storage.Provider, id storage.ObjectID, want string) {
	t.Helper()
	result, err := p.Open(context.Background(), storage.ReadRequest{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(result.Body)
	_ = result.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("remote content = %q, want %q", data, want)
	}
}

func TestExecutorRejectsQueuedPathOutsideRoot(t *testing.T) {
	for _, rel := range []string{"../escape.txt", "/escape.txt", `..\escape.txt`, "nested/../../escape.txt"} {
		t.Run(rel, func(t *testing.T) {
			parent := t.TempDir()
			localRoot := filepath.Join(parent, "local")
			if err := os.Mkdir(localRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			p := fixture.New(fixture.Options{})
			remote, err := p.Create(context.Background(), "root", "escape.txt", storage.KindFile, []byte("remote"))
			if err != nil {
				t.Fatal(err)
			}
			action := Action{
				Kind:   ActionDownload,
				Path:   rel,
				Remote: &RemoteEntry{Path: rel, ID: remote.ID, Parent: remote.Parent, Name: "escape.txt", Kind: EntryFile, Revision: remote.Revision, Size: remote.Size},
				Create: true, Reason: ReasonRemoteCreated,
			}
			e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
			if err := e.Submit(Plan{Actions: []Action{action}}, Input{}); err != nil {
				t.Fatal(err)
			}
			status := waitExecutor(t, e, 5*time.Second)
			if status.Blocked != 1 || status.Items[0].LastError != ErrInvalidPath.Error() {
				t.Fatalf("status = %+v, want blocked invalid path", status)
			}
			if _, err := os.Stat(filepath.Join(parent, "escape.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("queued path escaped the root: %v", err)
			}
		})
	}
}

type gatedOpenProvider struct {
	storage.Provider
	mu      stdsync.Mutex
	calls   int
	started chan struct{}
	release chan struct{}
}

func (p *gatedOpenProvider) Open(ctx context.Context, req storage.ReadRequest) (storage.ReadResult, error) {
	p.mu.Lock()
	p.calls++
	calls := p.calls
	if calls == 2 {
		close(p.started)
	}
	p.mu.Unlock()
	select {
	case <-ctx.Done():
		return storage.ReadResult{}, ctx.Err()
	case <-p.release:
		return p.Provider.Open(ctx, req)
	}
}

func TestExecutorUsesTwoWorkersForIndependentDownloads(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	for _, name := range []string{"a.txt", "b.txt"} {
		if _, err := p.Create(ctx, "root", name, storage.KindFile, []byte("remote")); err != nil {
			t.Fatal(err)
		}
	}
	gated := &gatedOpenProvider{
		Provider: p, started: make(chan struct{}), release: make(chan struct{}),
	}
	input := Input{Local: LocalState{State: StateComplete}, Remote: fixtureRemoteState(t, p)}
	plan := BuildPlan(input)
	if len(plan.Actions) != 2 {
		t.Fatalf("actions = %+v, want two downloads", plan.Actions)
	}
	e := newTestExecutor(t, localRoot, gated, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gated.started:
	case <-time.After(5 * time.Second):
		t.Fatal("two downloads did not start concurrently")
	}
	if status := e.Status(); status.Running != 2 {
		t.Fatalf("running = %d, want two workers", status.Running)
	}
	close(gated.release)
	if status := waitExecutor(t, e, 5*time.Second); status.Blocked != 0 {
		t.Fatalf("status = %+v, want both downloads committed", status)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		data, err := os.ReadFile(filepath.Join(localRoot, name))
		if err != nil || string(data) != "remote" {
			t.Fatalf("%s = %q, %v", name, data, err)
		}
	}
}

func TestExecutorUploadDownloadRoundTrip(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("hello"))
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	store := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	e := newTestExecutor(t, localRoot, p, store)

	input, plan := planForLocal(t, localRoot, "a.txt", fixtureRemoteState(t, p))
	requireAction(t, plan, ActionUpload, "a.txt")
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, e, 5*time.Second)
	base := e.Baseline()
	uploaded, ok := base["a.txt"]
	if !ok {
		t.Fatal("baseline missing a.txt after upload")
	}
	requireRemoteContent(t, p, uploaded.Remote.ID, "hello")
	if uploaded.Remote.Hash != shaBytes([]byte("hello")) {
		t.Errorf("baseline remote hash = %q, want hello hash", uploaded.Remote.Hash)
	}

	local := localEntryFromPath(t, localRoot, "a.txt")
	nextInput := Input{
		Local:    LocalState{State: StateComplete, Entries: []LocalEntry{local}},
		Remote:   fixtureRemoteState(t, p),
		Baseline: base,
	}
	nextPlan := BuildPlan(nextInput)
	requireNoActions(t, nextPlan)
	if err := e.Submit(nextPlan, nextInput); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, e, 5*time.Second)

	if _, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: "root", Name: "b.txt", Precondition: storage.MustNotExist, Size: 6},
		Content:       strings.NewReader("remote"),
	}); err != nil {
		t.Fatal(err)
	}
	downloadInput := Input{
		Local:    LocalState{State: StateComplete, Entries: []LocalEntry{local}},
		Remote:   fixtureRemoteState(t, p),
		Baseline: e.Baseline(),
	}
	downloadPlan := BuildPlan(downloadInput)
	requireAction(t, downloadPlan, ActionDownload, "b.txt")
	if err := e.Submit(downloadPlan, downloadInput); err != nil {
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
}

type flakyProvider struct {
	storage.Provider
	mu     stdsync.Mutex
	writes int
	fail   int
}

func (p *flakyProvider) Write(ctx context.Context, req storage.WriteRequest) (storage.Object, error) {
	p.mu.Lock()
	p.writes++
	attempt := p.writes
	p.mu.Unlock()
	if attempt <= p.fail {
		return storage.Object{}, storage.ErrRetryable
	}
	return p.Provider.Write(ctx, req)
}

func TestExecutorKeepsBothCopiesBeforeOverwriting(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "doc.txt", []byte("local bytes"))
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	remote, err := p.Create(ctx, "root", "doc.txt", storage.KindFile, []byte("remote bytes"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{
		Local:        completeLocal(localEntryFromPath(t, localRoot, "doc.txt")),
		Remote:       fixtureRemoteState(t, p),
		Capabilities: fixture.FullCapabilities(),
	}
	conflict := requireConflict(t, BuildPlan(input), ConflictBothCreated, "doc.txt")
	plan, err := Resolve(input, conflict, Resolution{Choice: KeepBoth})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 2 || plan.Actions[1].DependsOn == "" {
		t.Fatalf("plan = %+v, want an ordered copy and overwrite", plan.Actions)
	}
	store := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	e := newTestExecutor(t, localRoot, p, store)
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	status := waitExecutor(t, e, 5*time.Second)
	if status.Blocked != 0 {
		t.Fatalf("status = %+v, want no blocked items", status)
	}
	if data, err := os.ReadFile(filepath.Join(localRoot, "doc.txt")); err != nil || string(data) != "local bytes" {
		t.Fatalf("local original = %q, %v", data, err)
	}
	copyPath := plan.Actions[0].Path
	if data, err := os.ReadFile(filepath.Join(localRoot, copyPath)); err != nil || string(data) != "remote bytes" {
		t.Fatalf("local conflict copy = %q, %v; want the pre-overwrite remote bytes", data, err)
	}
	requireRemoteContent(t, p, remote.ID, "local bytes")
	state, err := store.Load()
	if err != nil || len(state.Items) != 0 || len(state.Completed) != 0 {
		t.Fatalf("journal = %+v, %v; want no pending work or completed dependencies", state, err)
	}
}

func TestExecutorKeepsLocalCopyBeforeRemoteOverwrite(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "doc.txt", []byte("local bytes"))
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	remote, err := p.Create(ctx, "root", "doc.txt", storage.KindFile, []byte("remote bytes"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{
		Local:        completeLocal(localEntryFromPath(t, localRoot, "doc.txt")),
		Remote:       fixtureRemoteState(t, p),
		Capabilities: fixture.FullCapabilities(),
	}
	conflict := requireConflict(t, BuildPlan(input), ConflictBothCreated, "doc.txt")
	plan, err := Resolve(input, conflict, Resolution{Choice: KeepRemote})
	if err != nil {
		t.Fatal(err)
	}
	store := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	e := newTestExecutor(t, localRoot, p, store)
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	if status := waitExecutor(t, e, 5*time.Second); status.Blocked != 0 {
		t.Fatalf("status = %+v, want no blocked items", status)
	}
	if data, err := os.ReadFile(filepath.Join(localRoot, "doc.txt")); err != nil || string(data) != "remote bytes" {
		t.Fatalf("local original = %q, %v; want the remote version", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(localRoot, plan.Actions[0].Path)); err != nil || string(data) != "local bytes" {
		t.Fatalf("local conflict copy = %q, %v; want the pre-overwrite local bytes", data, err)
	}
	requireRemoteContent(t, p, remote.ID, "remote bytes")
}

func TestExecutorRetriesUpload(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("retry"))
	// Recover even when the disconnect outlasts the usual attempt limit.
	p := &flakyProvider{Provider: fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()}), fail: 4}
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))

	input, plan := planForLocal(t, localRoot, "a.txt", fixtureRemoteState(t, p))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, e, 5*time.Second)
	base := e.Baseline()
	if _, ok := base["a.txt"]; !ok {
		t.Fatal("baseline missing after retry")
	}
	requireRemoteContent(t, p, base["a.txt"].Remote.ID, "retry")
}

func TestExecutorPauseResume(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("paused"))
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")))
	if err := e.Pause(); err != nil {
		t.Fatal(err)
	}
	input, plan := planForLocal(t, localRoot, "a.txt", fixtureRemoteState(t, p))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	status := e.Status()
	if !status.Paused || status.Queued != 1 {
		t.Fatalf("paused status = %+v, want one queued item", status)
	}
	page, err := p.List(ctx, storage.ListRequest{Parent: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 0 {
		t.Fatal("paused executor transferred an item")
	}
	if err := e.Resume(); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, e, 5*time.Second)
	base := e.Baseline()
	requireRemoteContent(t, p, base["a.txt"].Remote.ID, "paused")
}

func TestExecutorDestructiveDisabled(t *testing.T) {
	ctx := context.Background()
	localRoot := t.TempDir()
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	obj, err := p.Write(ctx, storage.WriteRequest{
		UploadRequest: storage.UploadRequest{Parent: "root", Name: "a.txt", Precondition: storage.MustNotExist, Size: 1},
		Content:       strings.NewReader("x"),
	})
	if err != nil {
		t.Fatal(err)
	}
	remote := RemoteEntry{Path: "a.txt", ID: obj.ID, Parent: "root", Name: "a.txt", Kind: EntryFile, Revision: obj.Revision, Size: 1}
	plan := Plan{Actions: []Action{{
		Kind:           ActionDeleteRemote,
		Path:           "a.txt",
		Remote:         &remote,
		ExpectedRemote: obj.Revision,
		Reason:         ReasonLocalDeleted,
	}}}
	storePath := filepath.Join(t.TempDir(), "state.json")
	e := newTestExecutor(t, localRoot, p, NewFileStore(storePath))
	if err := e.Submit(plan, Input{}); err != nil {
		t.Fatal(err)
	}
	status := waitExecutor(t, e, 5*time.Second)
	if status.Blocked != 1 {
		t.Fatalf("status = %+v, want one blocked delete", status)
	}
	if _, err := p.Stat(ctx, obj.ID); err != nil {
		t.Fatalf("remote object was deleted: %v", err)
	}
	if err := e.ClearBlocked(); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	destructive := newTestExecutor(t, localRoot, p, NewFileStore(storePath), func(o *ExecutorOptions) {
		o.AllowDestructive = true
	})
	if err := destructive.Submit(plan, Input{}); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, destructive, 5*time.Second)
	if _, err := p.Stat(ctx, obj.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat after allowed delete = %v, want ErrNotFound", err)
	}
}

func TestExecutorRestartKeepsBaseline(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("restart"))
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	storePath := filepath.Join(t.TempDir(), "state.json")
	e := newTestExecutor(t, localRoot, p, NewFileStore(storePath))
	input, plan := planForLocal(t, localRoot, "a.txt", fixtureRemoteState(t, p))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, e, 5*time.Second)
	if err := e.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	restarted := newTestExecutor(t, localRoot, p, NewFileStore(storePath))
	status := restarted.Status()
	if status.Queued != 0 || status.Running != 0 || status.Retryable != 0 {
		t.Fatalf("restart status = %+v, want no queued work", status)
	}
	base := restarted.Baseline()
	if _, ok := base["a.txt"]; !ok {
		t.Fatal("baseline was not durable")
	}
	page, err := p.List(context.Background(), storage.ListRequest{Parent: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 1 {
		t.Fatalf("remote has %d objects after restart, want 1", len(page.Objects))
	}
}

func TestExecutorRecoversDownloadAfterRename(t *testing.T) {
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
	writeLocal(t, localRoot, "b.txt", []byte("remote"))
	remote := RemoteEntry{Path: "b.txt", ID: obj.ID, Parent: "root", Name: "b.txt", Kind: EntryFile, Revision: obj.Revision, Size: 6, Hash: shaBytes([]byte("remote"))}
	action := Action{Kind: ActionDownload, Path: "b.txt", Remote: &remote, ExpectedRemote: obj.Revision, Create: true, Reason: ReasonRemoteCreated}
	store := NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err := store.Save(ExecutorState{
		Version: ExecutorStateVersion,
		RootID:  "root",
		Items: []Item{{
			ID:         itemID(action),
			Action:     action,
			State:      ItemRunning,
			BytesTotal: 6,
		}},
		Baseline: Baseline{},
	}); err != nil {
		t.Fatal(err)
	}

	e := newTestExecutor(t, localRoot, p, store)
	status := waitExecutor(t, e, 5*time.Second)
	if status.Blocked != 0 {
		t.Fatalf("recovery status = %+v, want committed", status)
	}
	base := e.Baseline()
	if _, ok := base["b.txt"]; !ok {
		t.Fatal("recovered download did not update the baseline")
	}
	data, err := os.ReadFile(filepath.Join(localRoot, "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "remote" {
		t.Fatalf("local b.txt = %q, want remote", data)
	}
}

func TestExecutorHashMismatchBlocks(t *testing.T) {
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
	remote := RemoteEntry{Path: "b.txt", ID: obj.ID, Parent: "root", Name: "b.txt", Kind: EntryFile, Revision: obj.Revision, Size: 6, Hash: shaBytes([]byte("wrong"))}
	input := Input{Local: LocalState{State: StateComplete}, Remote: RemoteState{State: StateComplete, RootID: "root", Entries: []RemoteEntry{remote}}}
	plan := BuildPlan(input)
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")), func(o *ExecutorOptions) {
		o.MaxAttempts = 1
	})
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	status := waitExecutor(t, e, 5*time.Second)
	if status.Blocked != 1 {
		t.Fatalf("status = %+v, want one blocked download", status)
	}
	if _, err := os.Stat(filepath.Join(localRoot, "b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination exists after hash mismatch: %v", err)
	}
}

type partialChunkProvider struct{ *fixture.Adapter }

func (p partialChunkProvider) UploadChunk(ctx context.Context, session storage.UploadSession, data []byte) (storage.UploadSession, error) {
	if session.Offset == 0 && len(data) > 1 {
		data = data[:1]
	}
	return p.Adapter.UploadChunk(ctx, session, data)
}

func TestExecutorResumableUpload(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("abcdef"))
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	e := newTestExecutor(t, localRoot, partialChunkProvider{p}, NewFileStore(filepath.Join(t.TempDir(), "state.json")), func(o *ExecutorOptions) {
		o.ResumableThreshold = 1
		o.ChunkSize = 3
	})
	input, plan := planForLocal(t, localRoot, "a.txt", fixtureRemoteState(t, p))
	if err := e.Submit(plan, input); err != nil {
		t.Fatal(err)
	}
	waitExecutor(t, e, 5*time.Second)
	base := e.Baseline()
	requireRemoteContent(t, p, base["a.txt"].Remote.ID, "abcdef")
}

func TestExecutorQueueFull(t *testing.T) {
	localRoot := t.TempDir()
	writeLocal(t, localRoot, "a.txt", []byte("a"))
	writeLocal(t, localRoot, "b.txt", []byte("b"))
	p := fixture.New(fixture.Options{Capabilities: fixture.FullCapabilities()})
	e := newTestExecutor(t, localRoot, p, NewFileStore(filepath.Join(t.TempDir(), "state.json")), func(o *ExecutorOptions) {
		o.MaxQueue = 1
	})
	input := Input{
		Local:  LocalState{State: StateComplete, Entries: []LocalEntry{localEntryFromPath(t, localRoot, "a.txt"), localEntryFromPath(t, localRoot, "b.txt")}},
		Remote: fixtureRemoteState(t, p),
	}
	plan := BuildPlan(input)
	if len(plan.Actions) != 2 {
		t.Fatalf("actions = %d, want 2", len(plan.Actions))
	}
	if err := e.Submit(plan, input); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("Submit error = %v, want ErrQueueFull", err)
	}
	page, err := p.List(context.Background(), storage.ListRequest{Parent: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 0 {
		t.Fatal("queue-full submit transferred objects")
	}
}
