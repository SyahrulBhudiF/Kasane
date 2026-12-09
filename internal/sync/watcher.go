package sync

import (
	"context"
	"path/filepath"
	"strings"
	stdsync "sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Options configures a Watcher. Zero durations and sizes use safe defaults:
// 150ms debounce, 250ms repair delay, 30s health check, 256 queued batches, and
// 4096 pending paths.
type Options struct {
	RootID         RootID
	Path           string
	Rules          Rules
	StateDir       string
	Fingerprint    string
	Debounce       time.Duration
	RepairDelay    time.Duration
	HealthInterval time.Duration
	QueueSize      int
	MaxPending     int
	Clock          func() time.Time
}

// Watcher scans one root and watches it for changes. Start it once, read
// Batches until the channel closes, and call Close when finished.
type Watcher struct {
	opts     Options
	stateRel string
	root     *rootHandle
	fw       *fsnotify.Watcher

	batches  chan Batch
	errs     chan error
	rescanCh chan struct{}
	repairCh chan struct{}
	done     chan struct{}
	closeOne stdsync.Once
	wg       stdsync.WaitGroup

	mu              stdsync.Mutex
	matcher         *Matcher
	info            RootInfo
	started         bool
	closed          bool
	repairScheduled bool

	// Owned by the run goroutine after Start.
	inventory   map[string]Entry
	watched     map[string]struct{}
	pending     map[string]struct{}
	sequence    uint64
	unavailable bool
}

// NewWatcher validates the root and rules, opens the root, and prepares the
// filesystem watcher. Call Start to perform the initial scan and begin events.
func NewWatcher(opts Options) (*Watcher, error) {
	if opts.Debounce <= 0 {
		opts.Debounce = 150 * time.Millisecond
	}
	if opts.RepairDelay <= 0 {
		opts.RepairDelay = 250 * time.Millisecond
	}
	if opts.HealthInterval <= 0 {
		opts.HealthInterval = 30 * time.Second
	}
	if opts.QueueSize <= 0 {
		opts.QueueSize = 256
	}
	if opts.MaxPending <= 0 {
		opts.MaxPending = 4096
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	matcher, err := CompileRules(opts.Rules)
	if err != nil {
		return nil, err
	}
	root, err := openRoot(opts.RootID, opts.Path, opts.Fingerprint)
	if err != nil {
		return nil, err
	}
	stateRel, err := stateRelative(root.path, opts.StateDir)
	if err != nil {
		_ = root.close()
		return nil, err
	}
	if opts.Fingerprint == "" {
		opts.Fingerprint = root.fingerprint
	}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		_ = root.close()
		return nil, err
	}
	return &Watcher{
		opts:      opts,
		stateRel:  stateRel,
		root:      root,
		fw:        fw,
		batches:   make(chan Batch, opts.QueueSize),
		errs:      make(chan error, opts.QueueSize),
		rescanCh:  make(chan struct{}, 1),
		repairCh:  make(chan struct{}, 1),
		done:      make(chan struct{}),
		matcher:   matcher,
		info:      root.rootInfo(),
		inventory: make(map[string]Entry),
		watched:   make(map[string]struct{}),
		pending:   make(map[string]struct{}),
	}, nil
}

// Batches returns inventory updates. It is closed when the watcher stops.
func (w *Watcher) Batches() <-chan Batch { return w.batches }

// Errors returns non-fatal watcher errors. It is closed when the watcher stops.
func (w *Watcher) Errors() <-chan error { return w.errs }

// Info returns the opened root and its fingerprint.
func (w *Watcher) Info() RootInfo {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.info
}

// Start performs the initial scan, adds watches, emits the first batch, and
// starts the event loop.
func (w *Watcher) Start(ctx context.Context) error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return ErrClosed
	}
	if w.started {
		w.mu.Unlock()
		return ErrAlreadyStarted
	}
	w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	matcher := w.currentMatcher()
	res, err := scanTree(ctx, w.root.root, matcher, w.stateRel, ".")
	if err != nil {
		return err
	}
	watchProblems, watchPartial, err := w.addWatches(res.dirs)
	if err != nil {
		return err
	}
	res.problems = append(res.problems, watchProblems...)
	res.partial = res.partial || watchPartial
	sortProblems(res.problems)

	w.inventory = res.entries
	batch := w.snapshotBatch(res)
	batch.RootID = w.opts.RootID
	batch.Sequence = 1
	batch.At = w.opts.Clock()
	w.sequence = 1

	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return ErrClosed
	}
	w.started = true
	w.wg.Add(1)
	w.mu.Unlock()

	w.batches <- batch
	go w.run(ctx)
	return nil
}

// SetRules replaces the rule set and triggers a rescan when running. Excluded
// entries leave the inventory with RemovedExcluded, never RemovedDeleted.
func (w *Watcher) SetRules(r Rules) error {
	m, err := CompileRules(r)
	if err != nil {
		return err
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return ErrClosed
	}
	w.matcher = m
	started := w.started
	w.mu.Unlock()
	if started {
		w.requestRescan()
	}
	return nil
}

// Rescan asks the watcher to rebuild its inventory. The resulting batch is
// delivered on Batches.
func (w *Watcher) Rescan() error {
	w.mu.Lock()
	closed := w.closed
	started := w.started
	w.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if !started {
		return ErrNotStarted
	}
	w.requestRescan()
	return nil
}

// Close stops the watcher and releases its filesystem handles. It is
// idempotent. Do not call Start and Close concurrently.
func (w *Watcher) Close() error {
	var closeErr error
	w.closeOne.Do(func() {
		w.mu.Lock()
		w.closed = true
		started := w.started
		w.mu.Unlock()
		close(w.done)
		if started {
			w.wg.Wait()
			return
		}
		if err := w.fw.Close(); err != nil {
			closeErr = err
		}
		if err := w.root.close(); err != nil && closeErr == nil {
			closeErr = err
		}
		close(w.batches)
		close(w.errs)
	})
	return closeErr
}

func (w *Watcher) currentMatcher() *Matcher {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.matcher
}

func (w *Watcher) relative(name string) (string, error) {
	rel, err := filepath.Rel(w.root.path, name)
	if err != nil {
		return "", err
	}
	if rel == "." {
		return "", ErrInvalidPath
	}
	return NormalizeRel(filepath.ToSlash(rel))
}

func stateRelative(rootPath, stateDir string) (string, error) {
	if stateDir == "" {
		return "", nil
	}
	abs, err := filepath.Abs(stateDir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootPath, abs)
	if err != nil {
		// Windows cannot make a relative path across volumes. A state
		// directory on another drive is outside the root by definition.
		return "", nil
	}
	if rel == "." {
		return "", ErrInvalidStateDir
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", nil
	}
	rel = filepath.ToSlash(rel)
	if _, err := NormalizeRel(rel); err != nil {
		return "", err
	}
	return rel, nil
}
