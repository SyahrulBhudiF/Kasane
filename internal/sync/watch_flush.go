package sync

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
)

func (w *Watcher) flush(ctx context.Context) {
	if len(w.pending) == 0 {
		return
	}
	rels := make([]string, 0, len(w.pending))
	for rel := range w.pending {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	w.pending = make(map[string]struct{})
	matcher := w.currentMatcher()

	var upserts []Entry
	var removals []Removal
	var problems []Problem
	partial := false

	for _, rel := range rels {
		if isStatePath(rel, w.stateRel) || matcher.Excluded(rel) {
			continue
		}
		info, err := w.root.root.Lstat(rel)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				w.removePath(rel, RemovedDeleted, &removals)
				continue
			}
			problems = append(problems, Problem{RelPath: rel, Kind: ProblemUnreadable, Detail: err.Error()})
			partial = true
			continue
		}
		mode := info.Mode()
		if mode&fs.ModeSymlink != 0 {
			problems = append(problems, Problem{RelPath: rel, Kind: ProblemSymlink, Detail: "symbolic links are not synced"})
			w.removePath(rel, RemovedUnavailable, &removals)
			continue
		}
		if info.IsDir() {
			if !matcher.IncludeDir(rel) {
				continue
			}
			old, known := w.inventory[rel]
			if known && old.Kind != EntryDir {
				w.removePath(rel, RemovedDeleted, &removals)
				known = false
			}
			entry := entryFromInfo(rel, EntryDir, info)
			if !known || !sameEntry(old, entry) {
				w.inventory[rel] = entry
				upserts = append(upserts, entry)
			}
			if !known {
				// Watch the new directory before scanning it, so files created
				// during the scan are not lost.
				w.watchDir(rel, &problems, &partial)
				res, err := scanTree(ctx, w.root.root, matcher, w.stateRel, rel)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					problems = append(problems, Problem{RelPath: rel, Kind: ProblemUnreadable, Detail: err.Error()})
					partial = true
					continue
				}
				for relPath, e := range res.entries {
					if relPath == rel {
						continue
					}
					w.inventory[relPath] = e
					upserts = append(upserts, e)
				}
				problems = append(problems, res.problems...)
				partial = partial || res.partial
				wp, wpartial, werr := w.addWatches(res.dirs)
				problems = append(problems, wp...)
				partial = partial || wpartial
				if werr != nil {
					problems = append(problems, Problem{RelPath: rel, Kind: ProblemUnreadable, Detail: werr.Error()})
					partial = true
				}
			}
			continue
		}
		if mode.IsRegular() {
			if !matcher.Match(rel, false) {
				continue
			}
			old, known := w.inventory[rel]
			if known && old.Kind == EntryDir {
				w.removePath(rel, RemovedDeleted, &removals)
			}
			entry := entryFromInfo(rel, EntryFile, info)
			w.inventory[rel] = entry
			// An event is a hint: always report a file as changed, even when
			// size and mtime look unchanged.
			upserts = append(upserts, entry)
			continue
		}
		problems = append(problems, Problem{RelPath: rel, Kind: ProblemUnsupported, Detail: "unsupported file type"})
		w.removePath(rel, RemovedUnavailable, &removals)
	}

	upserts = dedupeEntries(upserts)
	sortEntries(upserts)
	sortRemovals(removals)
	sortProblems(problems)
	if len(upserts) == 0 && len(removals) == 0 && len(problems) == 0 {
		return
	}
	state := StateComplete
	if partial {
		state = StatePartial
	}
	w.emit(Batch{Full: false, State: state, Upserts: upserts, Removals: removals, Problems: problems})
}

func (w *Watcher) watchDir(rel string, problems *[]Problem, partial *bool) {
	if _, ok := w.watched[rel]; ok {
		return
	}
	abs := filepath.Join(w.root.path, filepath.FromSlash(rel))
	if err := w.fw.Add(abs); err != nil {
		*problems = append(*problems, Problem{RelPath: rel, Kind: ProblemUnreadable, Detail: err.Error()})
		*partial = true
		return
	}
	w.watched[rel] = struct{}{}
}

func (w *Watcher) removePath(rel string, reason RemovalReason, removals *[]Removal) {
	for known := range w.inventory {
		if under(known, rel) {
			delete(w.inventory, known)
			*removals = append(*removals, Removal{RelPath: known, Reason: reason})
		}
	}
}

func dedupeEntries(entries []Entry) []Entry {
	if len(entries) < 2 {
		return entries
	}
	seen := make(map[string]Entry, len(entries))
	for _, entry := range entries {
		seen[entry.RelPath] = entry
	}
	out := make([]Entry, 0, len(seen))
	for _, entry := range seen {
		out = append(out, entry)
	}
	return out
}
