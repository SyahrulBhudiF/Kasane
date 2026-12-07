package sync

import (
	"context"
	"errors"
	"time"

	"github.com/fsnotify/fsnotify"
)

func (w *Watcher) run(ctx context.Context) {
	defer w.wg.Done()
	defer close(w.batches)
	defer close(w.errs)
	defer w.fw.Close()
	defer w.root.close()

	debounce := time.NewTimer(time.Hour)
	stopTimer(debounce)
	defer debounce.Stop()
	health := time.NewTicker(w.opts.HealthInterval)
	defer health.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-w.done:
			return
		case ev, ok := <-w.fw.Events:
			if !ok {
				return
			}
			w.handleEvent(ev, debounce)
		case err, ok := <-w.fw.Errors:
			if !ok {
				return
			}
			w.handleWatchError(err)
		case <-debounce.C:
			w.flush(ctx)
		case <-health.C:
			w.checkHealth(ctx)
		case <-w.rescanCh:
			w.rescan(ctx)
		case <-w.repairCh:
			w.mu.Lock()
			w.repairScheduled = false
			w.mu.Unlock()
			w.rescan(ctx)
		}
	}
}

func (w *Watcher) handleEvent(ev fsnotify.Event, debounce *time.Timer) {
	rel, err := w.relative(ev.Name)
	if err != nil {
		return
	}
	if isStatePath(rel, w.stateRel) || w.currentMatcher().Excluded(rel) {
		return
	}
	w.pending[rel] = struct{}{}
	if len(w.pending) > w.opts.MaxPending {
		w.pending = make(map[string]struct{})
		w.scheduleRepair()
		return
	}
	resetTimer(debounce, w.opts.Debounce)
}

func (w *Watcher) handleWatchError(err error) {
	if errors.Is(err, fsnotify.ErrEventOverflow) {
		w.scheduleRepair()
		return
	}
	w.sendError(err)
	w.scheduleRepair()
}

func (w *Watcher) emit(batch Batch) {
	batch.RootID = w.opts.RootID
	batch.Sequence = w.sequence + 1
	batch.At = w.opts.Clock()
	w.sequence++
	select {
	case w.batches <- batch:
	default:
		w.scheduleRepair()
	}
}

func (w *Watcher) scheduleRepair() {
	w.mu.Lock()
	if w.repairScheduled || w.closed {
		w.mu.Unlock()
		return
	}
	w.repairScheduled = true
	w.mu.Unlock()
	time.AfterFunc(w.opts.RepairDelay, func() {
		select {
		case w.repairCh <- struct{}{}:
		default:
		}
	})
}

func (w *Watcher) sendError(err error) {
	select {
	case w.errs <- err:
	default:
		w.scheduleRepair()
	}
}

func (w *Watcher) requestRescan() {
	select {
	case w.rescanCh <- struct{}{}:
	default:
	}
}

func stopTimer(t *time.Timer) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
}

func resetTimer(t *time.Timer, d time.Duration) {
	stopTimer(t)
	t.Reset(d)
}
