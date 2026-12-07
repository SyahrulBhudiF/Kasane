package sync

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

type scanResult struct {
	entries  map[string]Entry
	dirs     map[string]struct{}
	problems []Problem
	partial  bool
}

func scanTree(ctx context.Context, root *os.Root, matcher *Matcher, stateRel, start string) (scanResult, error) {
	res := scanResult{
		entries: make(map[string]Entry),
		dirs:    make(map[string]struct{}),
	}
	if err := scanDir(ctx, root, matcher, stateRel, start, &res); err != nil {
		return res, err
	}
	collisions := caseCollisions(res.entries)
	if len(collisions) > 0 {
		res.problems = append(res.problems, collisions...)
		res.partial = true
	}
	sortProblems(res.problems)
	return res, nil
}

func scanDir(ctx context.Context, root *os.Root, matcher *Matcher, stateRel, dir string, res *scanResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if isStatePath(dir, stateRel) {
		return nil
	}
	f, err := root.Open(dir)
	if err != nil {
		if dir == "." {
			return fmt.Errorf("%w: %v", ErrRootUnavailable, err)
		}
		res.problems = append(res.problems, Problem{RelPath: dir, Kind: ProblemUnreadable, Detail: err.Error()})
		res.partial = true
		return nil
	}
	entries, readErr := f.ReadDir(-1)
	_ = f.Close()
	if readErr != nil {
		if dir == "." {
			return fmt.Errorf("%w: %v", ErrRootUnavailable, readErr)
		}
		res.problems = append(res.problems, Problem{RelPath: dir, Kind: ProblemUnreadable, Detail: readErr.Error()})
		res.partial = true
		return nil
	}
	res.dirs[dir] = struct{}{}

	for _, de := range entries {
		name := de.Name()
		rel := name
		if dir != "." {
			rel = path.Join(dir, name)
		}
		if isStatePath(rel, stateRel) {
			continue
		}
		typ := de.Type()
		if typ&fs.ModeSymlink != 0 {
			res.problems = append(res.problems, Problem{
				RelPath: rel,
				Kind:    ProblemSymlink,
				Detail:  "symbolic links are not synced",
			})
			continue
		}
		if de.IsDir() {
			if !matcher.IncludeDir(rel) {
				continue
			}
			info, err := de.Info()
			if err != nil {
				res.problems = append(res.problems, Problem{RelPath: rel, Kind: ProblemUnreadable, Detail: err.Error()})
				res.partial = true
				continue
			}
			res.entries[rel] = entryFromInfo(rel, EntryDir, info)
			if err := scanDir(ctx, root, matcher, stateRel, rel, res); err != nil {
				return err
			}
			continue
		}
		if typ.IsRegular() {
			if !matcher.Match(rel, false) {
				continue
			}
			info, err := de.Info()
			if err != nil {
				res.problems = append(res.problems, Problem{RelPath: rel, Kind: ProblemUnreadable, Detail: err.Error()})
				res.partial = true
				continue
			}
			res.entries[rel] = entryFromInfo(rel, EntryFile, info)
			continue
		}
		res.problems = append(res.problems, Problem{
			RelPath: rel,
			Kind:    ProblemUnsupported,
			Detail:  "unsupported file type",
		})
	}
	return nil
}

func entryFromInfo(rel string, kind EntryKind, info fs.FileInfo) Entry {
	size := info.Size()
	if kind == EntryDir {
		size = 0
	}
	return Entry{
		RelPath: rel,
		Kind:    kind,
		Size:    size,
		ModTime: info.ModTime(),
		Mode:    info.Mode(),
		FileID:  fileIdentity(info),
	}
}

func caseCollisions(entries map[string]Entry) []Problem {
	seen := make(map[string]string, len(entries))
	var problems []Problem
	for rel := range entries {
		key := strings.ToLower(rel)
		if prev, ok := seen[key]; ok && prev != rel {
			problems = append(problems, Problem{
				RelPath: rel,
				Kind:    ProblemCaseCollision,
				Detail:  fmt.Sprintf("%s conflicts with %s", rel, prev),
			})
			continue
		}
		seen[key] = rel
	}
	return problems
}

func diffEntries(old, next map[string]Entry, matcher *Matcher, partial bool) ([]Entry, []Removal) {
	upserts := make([]Entry, 0)
	for rel, entry := range next {
		prev, ok := old[rel]
		if !ok || !sameEntry(prev, entry) {
			upserts = append(upserts, entry)
		}
	}
	removals := make([]Removal, 0)
	for rel, prev := range old {
		if _, ok := next[rel]; ok {
			continue
		}
		switch {
		case !matcher.Includes(rel, prev.Kind):
			removals = append(removals, Removal{RelPath: rel, Reason: RemovedExcluded})
		case partial:
			removals = append(removals, Removal{RelPath: rel, Reason: RemovedUnavailable})
		default:
			removals = append(removals, Removal{RelPath: rel, Reason: RemovedDeleted})
		}
	}
	sortEntries(upserts)
	sortRemovals(removals)
	return upserts, removals
}

func sameEntry(a, b Entry) bool {
	if a.Kind != b.Kind {
		return false
	}
	if a.Kind == EntryDir {
		return a.Mode == b.Mode
	}
	return a.Size == b.Size && a.ModTime.Equal(b.ModTime) && a.Mode == b.Mode && a.FileID == b.FileID
}

func sortedEntries(entries map[string]Entry) []Entry {
	out := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry)
	}
	sortEntries(out)
	return out
}

func sortEntries(entries []Entry) {
	sort.Slice(entries, func(i, j int) bool { return entries[i].RelPath < entries[j].RelPath })
}

func sortRemovals(removals []Removal) {
	sort.Slice(removals, func(i, j int) bool { return removals[i].RelPath < removals[j].RelPath })
}

func sortProblems(problems []Problem) {
	sort.Slice(problems, func(i, j int) bool {
		if problems[i].RelPath != problems[j].RelPath {
			return problems[i].RelPath < problems[j].RelPath
		}
		return problems[i].Kind < problems[j].Kind
	})
}
