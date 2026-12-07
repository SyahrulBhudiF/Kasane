package history

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

// cleanRel validates and normalizes a slash-separated path relative to the
// root. It mirrors the sync package's path rules without importing it.
func cleanRel(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	s := strings.ReplaceAll(rel, `\`, "/")
	if strings.HasPrefix(s, "/") {
		return "", fmt.Errorf("%w: absolute path %q", ErrInvalidPath, rel)
	}
	for _, segment := range strings.Split(s, "/") {
		if segment == ".." {
			return "", fmt.Errorf("%w: parent segment in %q", ErrInvalidPath, rel)
		}
	}
	s = path.Clean(s)
	if s == "." || s == ".." || strings.HasPrefix(s, "../") {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	return s, nil
}

func under(rel, base string) bool {
	return rel == base || strings.HasPrefix(rel, base+"/")
}

// scan snapshots the current root. Each file is read once and re-stat'ed; a
// file that changes during the read is retried and then fails the snapshot.
func (s *Store) scan(ctx context.Context) ([]Entry, int64, error) {
	entries := make([]Entry, 0, 64)
	total := int64(0)
	if err := s.walk(ctx, ".", &entries, &total); err != nil {
		return nil, 0, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, total, nil
}

func (s *Store) walk(ctx context.Context, dir string, entries *[]Entry, total *int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := s.root.Open(dir)
	if err != nil {
		return fmt.Errorf("history: open %s: %w", dir, err)
	}
	children, readErr := f.ReadDir(-1)
	closeErr := f.Close()
	if readErr != nil {
		return fmt.Errorf("history: read %s: %w", dir, readErr)
	}
	if closeErr != nil {
		return fmt.Errorf("history: close %s: %w", dir, closeErr)
	}
	for _, child := range children {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel := child.Name()
		if dir != "." {
			rel = path.Join(dir, child.Name())
		}
		// Backslashes are path separators in Kasane's cross-platform path
		// model. Skip such names rather than create a manifest that cannot be
		// loaded back.
		if clean, err := cleanRel(rel); err != nil || clean != rel {
			continue
		}
		typ := child.Type()
		if typ&fs.ModeSymlink != 0 {
			continue
		}
		info, err := child.Info()
		if err != nil {
			return fmt.Errorf("history: stat %s: %w", rel, err)
		}
		if info.IsDir() {
			if s.filter != nil && !s.filter(rel, true) {
				continue
			}
			if !utf8.ValidString(rel) {
				return fmt.Errorf("%w: non-UTF-8 name %q", ErrInvalidPath, rel)
			}
			*entries = append(*entries, Entry{
				Path: rel, Kind: EntryDir, Mode: info.Mode(), ModTime: info.ModTime(),
			})
			if err := s.walk(ctx, rel, entries, total); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if s.filter != nil && !s.filter(rel, false) {
			continue
		}
		if !utf8.ValidString(rel) {
			return fmt.Errorf("%w: non-UTF-8 name %q", ErrInvalidPath, rel)
		}
		entry, err := s.storeFile(ctx, rel)
		if err != nil {
			return err
		}
		*entries = append(*entries, entry)
		*total += entry.Size
	}
	return nil
}

func (s *Store) storeFile(ctx context.Context, rel string) (Entry, error) {
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return Entry{}, err
		}
		before, err := s.root.Lstat(rel)
		if err != nil {
			return Entry{}, fmt.Errorf("%w: %s disappeared", ErrSourceChanged, rel)
		}
		if !before.Mode().IsRegular() {
			return Entry{}, fmt.Errorf("%w: %s changed type", ErrSourceChanged, rel)
		}
		f, err := s.root.Open(rel)
		if err != nil {
			return Entry{}, fmt.Errorf("%w: %s: %v", ErrSourceChanged, rel, err)
		}
		tmp, err := os.CreateTemp(s.blobDir, ".tmp-*")
		if err != nil {
			_ = f.Close()
			return Entry{}, err
		}
		tmpName := tmp.Name()
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(tmp, h), f)
		closeReadErr := f.Close()
		if copyErr == nil && closeReadErr != nil {
			copyErr = closeReadErr
		}
		if copyErr == nil {
			copyErr = tmp.Sync()
		}
		if closeErr := tmp.Close(); copyErr == nil && closeErr != nil {
			copyErr = closeErr
		}
		if copyErr != nil {
			_ = os.Remove(tmpName)
			return Entry{}, fmt.Errorf("history: read %s: %w", rel, copyErr)
		}
		after, statErr := s.root.Lstat(rel)
		if statErr != nil || !os.SameFile(before, after) ||
			before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) ||
			n != before.Size() {
			_ = os.Remove(tmpName)
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				return Entry{}, fmt.Errorf("history: re-stat %s: %w", rel, statErr)
			}
			continue
		}
		id := hex.EncodeToString(h.Sum(nil))
		if err := s.commitBlob(tmpName, id); err != nil {
			_ = os.Remove(tmpName)
			return Entry{}, fmt.Errorf("history: store %s: %w", rel, err)
		}
		return Entry{
			Path: rel, Kind: EntryFile, Size: n, Mode: before.Mode(),
			ModTime: before.ModTime(), BlobID: id,
		}, nil
	}
	return Entry{}, fmt.Errorf("%w: %s kept changing", ErrSourceChanged, rel)
}

// currentEntry observes one current path without following symlinks. Files
// are re-stat'ed after hashing; a changing file fails rather than producing a
// stale preview.
func (s *Store) currentEntry(rel string) (*Entry, error) {
	for attempt := 0; attempt < 3; attempt++ {
		before, err := s.root.Lstat(rel)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("history: stat %s: %w", rel, err)
		}
		entry := &Entry{Path: rel, Mode: before.Mode(), ModTime: before.ModTime()}
		switch {
		case before.IsDir():
			entry.Kind = EntryDir
			return entry, nil
		case before.Mode().IsRegular():
			entry.Kind = EntryFile
			entry.Size = before.Size()
			id, n, err := s.hashFile(rel)
			if err != nil {
				return nil, err
			}
			after, statErr := s.root.Lstat(rel)
			if statErr != nil || !os.SameFile(before, after) ||
				before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) ||
				n != before.Size() {
				continue
			}
			entry.BlobID = id
			return entry, nil
		default:
			entry.Kind = EntryOther
			return entry, nil
		}
	}
	return nil, fmt.Errorf("%w: %s kept changing", ErrSourceChanged, rel)
}

func (s *Store) hashFile(rel string) (string, int64, error) {
	f, err := s.root.Open(rel)
	if err != nil {
		return "", 0, fmt.Errorf("history: open %s: %w", rel, err)
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, fmt.Errorf("history: hash %s: %w", rel, err)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// walkCurrent lists current entries under dir, using the same filter as
// snapshots. It is used to show files that a folder restore will leave alone.
func (s *Store) walkCurrent(ctx context.Context, dir string, fn func(Entry) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := s.root.Open(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("history: open %s: %w", dir, err)
	}
	children, readErr := f.ReadDir(-1)
	_ = f.Close()
	if readErr != nil {
		return fmt.Errorf("history: read %s: %w", dir, readErr)
	}
	for _, child := range children {
		rel := child.Name()
		if dir != "." {
			rel = path.Join(dir, child.Name())
		}
		if clean, err := cleanRel(rel); err != nil || clean != rel {
			continue
		}
		typ := child.Type()
		if typ&fs.ModeSymlink != 0 {
			continue
		}
		info, err := child.Info()
		if err != nil {
			return fmt.Errorf("history: stat %s: %w", rel, err)
		}
		if info.IsDir() {
			if s.filter != nil && !s.filter(rel, true) {
				continue
			}
			if err := fn(Entry{Path: rel, Kind: EntryDir, Mode: info.Mode(), ModTime: info.ModTime()}); err != nil {
				return err
			}
			if err := s.walkCurrent(ctx, rel, fn); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if s.filter != nil && !s.filter(rel, false) {
			continue
		}
		id, _, err := s.hashFile(rel)
		if err != nil {
			return err
		}
		if err := fn(Entry{
			Path: rel, Kind: EntryFile, Size: info.Size(), Mode: info.Mode(),
			ModTime: info.ModTime(), BlobID: id,
		}); err != nil {
			return err
		}
	}
	return nil
}
