package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"sort"
	stdsync "sync"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// Executor applies planner actions through a durable queue. Transfers run in
// bounded workers; downloads are staged beside their destination and renamed
// only after verification.
type Executor struct {
	opts   ExecutorOptions
	store  Store
	root   *os.Root
	remote storage.Root

	updates chan Update
	wake    chan struct{}
	done    chan struct{}

	closeOnce stdsync.Once
	wg        stdsync.WaitGroup

	mu           stdsync.Mutex
	state        ExecutorState
	running      map[string]context.CancelFunc
	runningPaths map[string]struct{}
	started      bool
	closed       bool
	fatal        error
	journalDirty bool
	total        int
	cancel       context.CancelFunc
	clock        func() time.Time
	// Saved creates use a fresh listing once per parent, shared by concurrent
	// workers. New plans already have a fresh observation.
	savedCreates map[storage.ObjectID]*func() (map[string][]storage.Object, error)
}

// NewExecutor loads durable state and opens the local root. Start performs the
// provider handshake and recovery.
func NewExecutor(opts ExecutorOptions) (*Executor, error) {
	if opts.RootID == "" {
		return nil, fmt.Errorf("%w: root ID is required", ErrInvalidConfig)
	}
	if opts.RootPath == "" {
		return nil, fmt.Errorf("%w: root path is required", ErrInvalidConfig)
	}
	if opts.Provider == nil {
		return nil, fmt.Errorf("%w: provider is required", ErrInvalidConfig)
	}
	if opts.Store == nil {
		return nil, fmt.Errorf("%w: store is required", ErrInvalidConfig)
	}
	if opts.Workers <= 0 {
		opts.Workers = 2
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 5
	}
	if opts.RetryBase <= 0 {
		opts.RetryBase = time.Second
	}
	if opts.RetryMax <= 0 {
		opts.RetryMax = time.Minute
	}
	if opts.ResumableThreshold <= 0 {
		opts.ResumableThreshold = 8 << 20
	}
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = 1 << 20
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}

	root, err := os.OpenRoot(opts.RootPath)
	if err != nil {
		return nil, err
	}
	state, err := opts.Store.Load()
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	if state.Version == 0 {
		state.Version = ExecutorStateVersion
	}
	if state.Version != ExecutorStateVersion {
		_ = root.Close()
		return nil, fmt.Errorf("%w: unsupported version %d", ErrStateMismatch, state.Version)
	}
	if state.RootID == "" {
		state.RootID = opts.RootID
	}
	if state.RootID != opts.RootID {
		_ = root.Close()
		return nil, fmt.Errorf("%w: state root %q, want %q", ErrStateMismatch, state.RootID, opts.RootID)
	}
	if state.Baseline == nil {
		state.Baseline = Baseline{}
	}
	return &Executor{
		opts:         opts,
		store:        opts.Store,
		root:         root,
		updates:      make(chan Update, 64),
		wake:         make(chan struct{}, 1),
		done:         make(chan struct{}),
		state:        state,
		total:        len(state.Items),
		running:      make(map[string]context.CancelFunc),
		runningPaths: make(map[string]struct{}),
		clock:        opts.Clock,
	}, nil
}

// Start performs the provider handshake, recovers in-flight items, and starts
// the scheduler.
func (e *Executor) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return ErrClosed
	}
	if e.started {
		e.mu.Unlock()
		return ErrAlreadyStarted
	}
	root, err := e.opts.Provider.Root(ctx)
	if err != nil {
		e.mu.Unlock()
		return err
	}
	e.remote = root

	now := e.clock()
	items := e.state.Items[:0]
	for _, item := range e.state.Items {
		switch item.State {
		case ItemRunning, ItemStaged, ItemVerifying:
			item.State = ItemQueued
			item.Recovered = true
			item.NextAttempt = now
			item.LastError = "recovered after restart"
			items = append(items, item)
		case ItemCommitted:
			// Terminal items are removed.
		default:
			items = append(items, item)
		}
	}
	e.state.Items = items
	e.total = len(items)
	if err := e.saveLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	e.started = true
	runCtx, cancel := context.WithCancel(ctx)
	e.cancel = cancel
	e.wg.Add(1)
	go e.run(runCtx)
	e.mu.Unlock()
	e.signal()
	return nil
}

// Submit merges a plan into the durable queue and applies baseline updates for
// skips. A running path rejects replacement with ErrPathBusy.
func (e *Executor) Submit(plan Plan, input Input) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	if e.fatal != nil {
		return e.fatal
	}

	replace := make(map[string]struct{}, len(plan.Actions))
	ids := make(map[string]Action, len(plan.Actions))
	for _, action := range plan.Actions {
		ids[itemID(action)] = action
		if _, ok := replace[action.Path]; ok {
			return fmt.Errorf("%w: duplicate action for %s", ErrPathBusy, action.Path)
		}
		replace[action.Path] = struct{}{}
		if _, busy := e.runningPaths[action.Path]; busy {
			return fmt.Errorf("%w: %s", ErrPathBusy, action.Path)
		}
	}
	for _, action := range plan.Actions {
		if dep := action.DependsOn; dep != "" {
			if _, ok := ids[dep]; !ok && !e.state.Completed[dep] {
				return fmt.Errorf("%w: missing dependency %s", ErrUnsupportedConflict, dep)
			}
		}
		if (action.Kind == ActionUpload || action.Kind == ActionCreateRemoteFolder) && action.Parent == "" {
			parent, ok := ids[action.DependsOn]
			if !ok || parent.Kind != ActionCreateRemoteFolder || parent.Path != path.Dir(action.Path) {
				return fmt.Errorf("%w: remote parent folder is missing", ErrUnsupportedConflict)
			}
		}
	}

	next := make([]Item, 0, len(e.state.Items)+len(plan.Actions))
	for _, item := range e.state.Items {
		if _, ok := replace[item.Action.Path]; ok {
			if item.State == ItemRunning || item.State == ItemStaged || item.State == ItemVerifying {
				return fmt.Errorf("%w: %s", ErrPathBusy, item.Action.Path)
			}
			continue
		}
		next = append(next, item)
	}
	added := make([]Item, 0, len(plan.Actions))
	for _, action := range plan.Actions {
		item := Item{
			ID:         itemID(action),
			Action:     action,
			State:      ItemQueued,
			BytesTotal: actionBytesTotal(action),
		}
		switch {
		case action.Kind == ActionDeleteRemote || action.Kind == ActionDeleteLocal:
			if !e.opts.AllowDestructive {
				item.State = ItemBlocked
				item.LastError = ErrDestructiveDisabled.Error()
				item.BlockedAt = e.clock()
			}
		}
		next = append(next, item)
		added = append(added, item)
	}
	if e.opts.MaxQueue > 0 && len(next) > e.opts.MaxQueue {
		return ErrQueueFull
	}

	locals := localMap(input)
	remotes := remoteMap(input)
	for _, skip := range plan.Skipped {
		switch skip.Reason {
		case SkipUnchanged, SkipEqualContent:
			local, ok := locals[skip.Path]
			list := remotes[skip.Path]
			if !ok || len(list) != 1 || local.Kind != EntryFile || list[0].Kind != EntryFile {
				continue
			}
			base := e.state.Baseline[skip.Path]
			localState := localVersion(local)
			if localState.Hash == "" {
				localState.Hash = base.Local.Hash
			}
			remoteState := remoteVersion(list[0])
			if remoteState.Hash == "" {
				remoteState.Hash = base.Remote.Hash
			}
			e.state.Baseline[skip.Path] = BaselineEntry{
				Path:   skip.Path,
				Local:  localState,
				Remote: remoteState,
			}
		case SkipMetadataOnly:
			local, ok := locals[skip.Path]
			if !ok || local.Kind != EntryFile {
				continue
			}
			base := e.state.Baseline[skip.Path]
			base.Local = localVersion(local)
			if list := remotes[skip.Path]; len(list) == 1 && list[0].Kind == EntryFile {
				remoteState := remoteVersion(list[0])
				if remoteState.Hash == "" {
					remoteState.Hash = base.Remote.Hash
				}
				base.Remote = remoteState
			}
			if base.Remote.Hash == "" {
				base.Remote.Hash = base.Local.Hash
			}
			e.state.Baseline[skip.Path] = base
		case SkipExcluded, SkipBothDeleted:
			delete(e.state.Baseline, skip.Path)
		}
	}
	e.state.Items = next
	e.total = len(next)
	pruneCompleted(&e.state)
	if err := e.saveLocked(); err != nil {
		return err
	}
	for _, item := range added {
		e.emitLocked(itemUpdate(item))
	}
	e.signal()
	return nil
}

// Pause stops scheduling new work. Running transfers continue to a checkpoint.
func (e *Executor) Pause() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	e.state.Paused = true
	if err := e.saveLocked(); err != nil {
		return err
	}
	e.signal()
	return nil
}

// Resume allows scheduling again.
func (e *Executor) Resume() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	e.state.Paused = false
	if err := e.saveLocked(); err != nil {
		return err
	}
	e.signal()
	return nil
}

// Checkpoint persists a remote cursor after the caller durably records the
// corresponding changes.
func (e *Executor) Checkpoint(cursor storage.Cursor) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	e.state.Cursor = cursor
	return e.saveLocked()
}

// Baseline returns a copy of the last-common state.
func (e *Executor) Baseline() Baseline {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(Baseline, len(e.state.Baseline))
	for path, entry := range e.state.Baseline {
		out[path] = entry
	}
	return out
}

// ClearBlocked removes blocked items so a replan can replace them.
func (e *Executor) ClearBlocked() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	out := e.state.Items[:0]
	for _, item := range e.state.Items {
		if item.State != ItemBlocked {
			out = append(out, item)
		}
	}
	e.state.Items = out
	if err := e.saveLocked(); err != nil {
		return err
	}
	e.signal()
	return nil
}

// Status returns a consistent snapshot.
func (e *Executor) Status() ExecutorStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	total := e.total
	if total < len(e.state.Items) {
		total = len(e.state.Items)
	}
	status := ExecutorStatus{RootID: e.state.RootID, Paused: e.state.Paused, Total: total,
		StorageFull: e.state.QuotaRetryAt.After(e.clock())}
	if e.fatal != nil {
		status.Fatal = e.fatal.Error()
	}
	for _, item := range e.state.Items {
		switch item.State {
		case ItemQueued:
			status.Queued++
		case ItemRunning, ItemStaged, ItemVerifying:
			status.Running++
		case ItemRetryable:
			status.Retryable++
		case ItemBlocked:
			status.Blocked++
		}
		status.Items = append(status.Items, ItemStatus{
			ID:         item.ID,
			Path:       item.Action.Path,
			Kind:       item.Action.Kind,
			State:      item.State,
			BytesDone:  item.BytesDone,
			BytesTotal: item.BytesTotal,
			Attempts:   item.Attempts,
			LastError:  item.LastError,
		})
	}
	sort.Slice(status.Items, func(i, j int) bool {
		if status.Items[i].Path != status.Items[j].Path {
			return status.Items[i].Path < status.Items[j].Path
		}
		return status.Items[i].ID < status.Items[j].ID
	})
	return status
}

// Updates returns progress notifications. The channel closes after Close.
func (e *Executor) Updates() <-chan Update { return e.updates }

// Close stops scheduling, cancels running work, and releases the local root.
// It is idempotent.
func (e *Executor) Close(ctx context.Context) error {
	var closeErr error
	e.closeOnce.Do(func() {
		e.mu.Lock()
		e.closed = true
		started := e.started
		if e.cancel != nil {
			e.cancel()
		}
		close(e.done)
		e.mu.Unlock()

		if started {
			done := make(chan struct{})
			go func() {
				e.wg.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-ctx.Done():
				closeErr = ctx.Err()
				return
			}
		}
		e.mu.Lock()
		if e.journalDirty && e.fatal == nil {
			// All effects are already durable. Replacing the journal with a
			// checkpoint here just keeps the file small between passes.
			closeErr = e.store.Save(e.state)
		}
		close(e.updates)
		_ = e.root.Close()
		e.mu.Unlock()
	})
	return closeErr
}

func (e *Executor) run(ctx context.Context) {
	defer e.wg.Done()
	timer := time.NewTimer(time.Hour)
	stopTimer(timer)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.done:
			return
		case <-e.wake:
		case <-timer.C:
		}
		wait := e.schedule(ctx)
		if wait > 0 {
			resetTimer(timer, wait)
		} else {
			stopTimer(timer)
		}
	}
}

func (e *Executor) schedule(ctx context.Context) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ctx.Err() != nil || e.closed || e.fatal != nil || e.state.Paused {
		return 0
	}
	now := e.clock()
	if e.state.QuotaRetryAt.After(now) {
		return e.state.QuotaRetryAt.Sub(now)
	}
	slots := e.opts.Workers - len(e.running)
	var batch []*Item
	var change journalUpdate
	for i := 0; i < len(e.state.Items) && len(batch) < slots; i++ {
		item := &e.state.Items[i]
		if item.State != ItemQueued && item.State != ItemRetryable {
			continue
		}
		if !item.NextAttempt.IsZero() && item.NextAttempt.After(now) {
			continue
		}
		if _, busy := e.runningPaths[item.Action.Path]; busy {
			continue
		}
		if dep := item.Action.DependsOn; dep != "" && !e.state.Completed[dep] {
			continue
		}
		item.State = ItemRunning
		item.Attempts++
		item.NextAttempt = time.Time{}
		item.LastError = ""
		item.BytesDone = item.UploadOffset
		batch = append(batch, item)
		change.Items = append(change.Items, *item)
	}
	if len(batch) > 0 {
		e.state.QuotaRetryAt = time.Time{}
		if err := e.saveUpdateLocked(change); err != nil {
			for _, item := range batch {
				item.State, item.LastError = ItemQueued, err.Error()
			}
			e.emitLocked(Update{Err: err.Error()})
			return 0
		}
	}
	for _, item := range batch {
		wctx, cancel := context.WithCancel(ctx)
		e.running[item.ID] = cancel
		e.runningPaths[item.Action.Path] = struct{}{}
		e.emitLocked(itemUpdate(*item))
		e.wg.Add(1)
		go e.worker(wctx, item.ID)
	}
	return e.nextWaitLocked(now)
}

func (e *Executor) worker(ctx context.Context, id string) {
	defer e.wg.Done()
	e.mu.Lock()
	item, ok := e.itemLocked(id)
	if !ok {
		e.mu.Unlock()
		e.signal()
		return
	}
	queued := *item
	action := queued.Action
	e.mu.Unlock()

	result := e.execute(ctx, queued)

	e.mu.Lock()
	e.running[id]()
	delete(e.running, id)
	delete(e.runningPaths, action.Path)
	current, ok := e.itemLocked(id)
	if !ok {
		e.mu.Unlock()
		e.signal()
		return
	}
	change := journalUpdate{Baseline: result.baseline}
	if result.baseline != nil {
		e.state.Baseline[action.Path] = *result.baseline
	} else if result.removeBaseline {
		delete(e.state.Baseline, action.Path)
		change.RemoveBaseline = action.Path
	}
	dependencyFailure := "the conflict copy did not complete"
	if action.Kind == ActionCreateRemoteFolder {
		dependencyFailure = "the parent folder could not be created"
	}
	switch {
	case result.err == nil:
		update := itemUpdate(*current)
		update.State = ItemCommitted
		if result.createdFolder != "" {
			for i := range e.state.Items {
				child := &e.state.Items[i]
				if child.Action.DependsOn == id && child.Action.Parent == "" {
					child.Action.Parent = result.createdFolder
					change.Items = append(change.Items, *child)
				}
			}
		}
		if e.state.Completed == nil {
			e.state.Completed = make(map[string]bool)
		}
		e.state.Completed[id] = true
		e.removeItemLocked(id)
		pruneCompleted(&e.state)
		change.Committed = id
		e.emitLocked(update)
	case result.effectApplied || errors.Is(result.err, storage.ErrUnknownOutcome):
		current.State = ItemBlocked
		current.LastError = result.err.Error()
		current.BlockedAt = e.clock()
		change.Items = e.blockDependentsLocked(id, dependencyFailure)
		e.emitLocked(itemUpdate(*current))
	case errors.Is(result.err, storage.ErrInsufficientStorage):
		// A definitive rejection is safe to retry. Stop dispatching new
		// effects while the account is full, including across a restart.
		e.state.QuotaRetryAt = e.clock().Add(time.Minute)
		current.State = ItemRetryable
		current.LastError = storage.ErrInsufficientStorage.Error()
		e.emitLocked(itemUpdate(*current))
	case errors.Is(result.err, context.Canceled) || errors.Is(result.err, context.DeadlineExceeded):
		current.State = ItemQueued
		current.NextAttempt = e.clock()
		current.LastError = "interrupted"
		e.emitLocked(itemUpdate(*current))
	case errors.Is(result.err, storage.ErrRetryable), errors.Is(result.err, ErrIntegrity) && current.Attempts < e.opts.MaxAttempts:
		current.State = ItemRetryable
		current.NextAttempt = e.clock().Add(e.retryDelay(result.err, current.Attempts))
		current.LastError = result.err.Error()
		e.emitLocked(itemUpdate(*current))
	default:
		current.State = ItemBlocked
		current.LastError = result.err.Error()
		current.BlockedAt = e.clock()
		change.Items = e.blockDependentsLocked(id, dependencyFailure)
		e.emitLocked(itemUpdate(*current))
	}
	if change.Committed == "" {
		change.Items = append(change.Items, *current)
	}
	_ = e.saveUpdateLocked(change)
	e.mu.Unlock()
	e.signal()
}

func (e *Executor) itemLocked(id string) (*Item, bool) {
	for i := range e.state.Items {
		if e.state.Items[i].ID == id {
			return &e.state.Items[i], true
		}
	}
	return nil, false
}

func (e *Executor) removeItemLocked(id string) {
	out := e.state.Items[:0]
	for _, item := range e.state.Items {
		if item.ID != id {
			out = append(out, item)
		}
	}
	e.state.Items = out
}

func pruneCompleted(state *ExecutorState) {
	if len(state.Completed) == 0 {
		return
	}
	needed := make(map[string]struct{})
	for _, item := range state.Items {
		if dep := item.Action.DependsOn; dep != "" {
			needed[dep] = struct{}{}
		}
	}
	for id := range state.Completed {
		if _, ok := needed[id]; !ok {
			delete(state.Completed, id)
		}
	}
}

func (e *Executor) blockDependentsLocked(id, reason string) []Item {
	var items []Item
	blocked := map[string]bool{id: true}
	for changed := true; changed; {
		changed = false
		for i := range e.state.Items {
			item := &e.state.Items[i]
			if !blocked[item.Action.DependsOn] || blocked[item.ID] || item.State == ItemCommitted {
				continue
			}
			blocked[item.ID] = true
			changed = true
			if item.State != ItemBlocked {
				item.State = ItemBlocked
				item.LastError = reason
				item.BlockedAt = e.clock()
				e.emitLocked(itemUpdate(*item))
				items = append(items, *item)
			}
		}
	}
	return items
}

func (e *Executor) nextWaitLocked(now time.Time) time.Duration {
	var next time.Time
	for _, item := range e.state.Items {
		if item.State != ItemQueued && item.State != ItemRetryable {
			continue
		}
		if dep := item.Action.DependsOn; dep != "" && !e.state.Completed[dep] {
			continue
		}
		if _, busy := e.runningPaths[item.Action.Path]; busy {
			continue
		}
		if item.NextAttempt.IsZero() || !item.NextAttempt.After(now) {
			return 0
		}
		if next.IsZero() || item.NextAttempt.Before(next) {
			next = item.NextAttempt
		}
	}
	if next.IsZero() {
		return 0
	}
	return next.Sub(now)
}

func (e *Executor) saveLocked() error {
	if e.fatal != nil {
		return e.fatal
	}
	if err := e.store.Save(e.state); err != nil {
		e.fatal = err
		return err
	}
	e.journalDirty = false
	return nil
}

func (e *Executor) saveUpdateLocked(update journalUpdate) error {
	if e.fatal != nil {
		return e.fatal
	}
	store, ok := e.store.(*FileStore)
	if !ok {
		return e.saveLocked()
	}
	update.QuotaRetryAt = e.state.QuotaRetryAt
	if err := store.appendUpdate(update); err != nil {
		e.fatal = err
		return err
	}
	e.journalDirty = true
	return nil
}

func (e *Executor) signal() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Executor) emitLocked(update Update) {
	select {
	case e.updates <- update:
	default:
	}
}

func (e *Executor) retryDelay(err error, attempt int) time.Duration {
	var hint interface{ RetryAfter() time.Duration }
	if errors.As(err, &hint) {
		if d := hint.RetryAfter(); d > 0 {
			if d > e.opts.RetryMax {
				return e.opts.RetryMax
			}
			return d
		}
	}
	delay := e.opts.RetryBase
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= e.opts.RetryMax {
			return e.opts.RetryMax
		}
	}
	return delay
}

func itemID(action Action) string {
	h := sha256.New()
	hash := ""
	if action.ExpectedLocal != nil {
		hash = action.ExpectedLocal.Hash
	}
	fmt.Fprintf(h, "%d|%s|%s|%s|%s|%s", action.Kind, action.Path, action.Parent, action.Name, action.ExpectedRemote, hash)
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func actionBytesTotal(action Action) int64 {
	switch action.Kind {
	case ActionUpload:
		if action.Local != nil {
			return action.Local.Size
		}
	case ActionDownload:
		if action.Remote != nil {
			return action.Remote.Size
		}
	case ActionCopyLocal:
		if action.Local != nil {
			return action.Local.Size
		}
	}
	return 0
}

func itemUpdate(item Item) Update {
	return Update{
		ItemID:     item.ID,
		Path:       item.Action.Path,
		Kind:       item.Action.Kind,
		State:      item.State,
		BytesDone:  item.BytesDone,
		BytesTotal: item.BytesTotal,
		Attempts:   item.Attempts,
		Err:        item.LastError,
	}
}
