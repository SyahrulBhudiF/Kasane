package sync

import (
	"context"
	"fmt"
	"path/filepath"
)

func (w *Watcher) rescan(ctx context.Context) {
	newRoot, err := openRoot(w.opts.RootID, w.opts.Path, w.opts.Fingerprint)
	if err != nil {
		w.markUnavailable(err)
		return
	}
	oldRoot := w.root
	w.root = newRoot
	_ = oldRoot.close()

	matcher := w.currentMatcher()
	res, err := scanTree(ctx, w.root.root, matcher, w.stateRel, ".")
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		w.markUnavailable(err)
		return
	}
	watchProblems, watchPartial, watchErr := w.syncWatches(res.dirs)
	if watchErr != nil {
		w.markUnavailable(watchErr)
		return
	}
	res.problems = append(res.problems, watchProblems...)
	res.partial = res.partial || watchPartial
	sortProblems(res.problems)

	upserts, removals := diffEntries(w.inventory, res.entries, matcher, res.partial)
	if res.partial {
		for rel, entry := range res.entries {
			w.inventory[rel] = entry
		}
		for _, removal := range removals {
			if removal.Reason == RemovedExcluded {
				delete(w.inventory, removal.RelPath)
			}
		}
		w.emit(Batch{Full: false, State: StatePartial, Upserts: upserts, Removals: removals, Problems: res.problems})
		return
	}
	w.inventory = res.entries
	w.emit(Batch{
		Full:     true,
		State:    StateComplete,
		Entries:  sortedEntries(res.entries),
		Removals: removals,
		Problems: res.problems,
	})
	w.mu.Lock()
	w.info.Fingerprint = w.root.fingerprint
	w.mu.Unlock()
	w.unavailable = false
}

func (w *Watcher) checkHealth(ctx context.Context) {
	if err := w.root.check(); err != nil {
		w.markUnavailable(err)
		return
	}
	if w.unavailable {
		w.unavailable = false
		w.rescan(ctx)
	}
}

func (w *Watcher) markUnavailable(err error) {
	if w.unavailable {
		return
	}
	w.unavailable = true
	w.emit(Batch{
		State: StateUnavailable,
		Problems: []Problem{{
			RelPath: ".",
			Kind:    ProblemRootUnavailable,
			Detail:  err.Error(),
		}},
	})
}

func (w *Watcher) snapshotBatch(res scanResult) Batch {
	entries := sortedEntries(res.entries)
	if res.partial {
		return Batch{Full: false, State: StatePartial, Upserts: entries, Problems: res.problems}
	}
	return Batch{Full: true, State: StateComplete, Entries: entries, Problems: res.problems}
}

func (w *Watcher) addWatches(dirs map[string]struct{}) ([]Problem, bool, error) {
	var problems []Problem
	partial := false
	for dir := range dirs {
		if _, ok := w.watched[dir]; ok {
			continue
		}
		abs := filepath.Join(w.root.path, filepath.FromSlash(dir))
		if err := w.fw.Add(abs); err != nil {
			if dir == "." {
				return problems, partial, fmt.Errorf("%w: %v", ErrRootUnavailable, err)
			}
			problems = append(problems, Problem{RelPath: dir, Kind: ProblemUnreadable, Detail: err.Error()})
			partial = true
			continue
		}
		w.watched[dir] = struct{}{}
	}
	sortProblems(problems)
	return problems, partial, nil
}

func (w *Watcher) syncWatches(dirs map[string]struct{}) ([]Problem, bool, error) {
	for dir := range w.watched {
		abs := filepath.Join(w.root.path, filepath.FromSlash(dir))
		_ = w.fw.Remove(abs)
		delete(w.watched, dir)
	}
	return w.addWatches(dirs)
}
