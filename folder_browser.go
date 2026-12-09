package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

type folderEntry struct {
	name    string
	sortKey string
	path    string
	detail  string
	dir     bool
	size    int64
	modTime time.Time
	ext     string
	kind    string
}

type folderBrowser struct {
	root, rel  string
	pair       *folderPair
	entries    []folderEntry
	query      string
	querySig   *ui.Signal[string]
	kind       string
	exts       []string
	size       string
	modified   string
	loading    bool
	err        string
	request    uint64
	list       bool
	gridScroll *ui.ScrollState
	listScroll *ui.ScrollState
	settings   bool
	adding     bool
	addErr     string
}

func (a *app) browseFolder(path string, pair *folderPair) {
	a.screen = screenFolders
	a.browser.root, a.browser.pair, a.browser.rel = path, pair, ""
	a.readFolder(".")
}

func (a *app) closeBrowser() {
	b := &a.browser
	*b = folderBrowser{list: b.list, request: b.request + 1}
	a.closeFilePreview()
	a.postSyncUI()
}

func (a *app) readFolder(rel string) {
	b := &a.browser
	changed := b.rel != rel
	b.request++
	b.rel, b.loading, b.err = rel, true, ""
	if b.querySig == nil {
		b.querySig = ui.NewSignal("")
	}
	if changed {
		b.entries = nil
		b.resetFilters()
		if a.preview.open {
			a.closeFilePreview()
		}
	}
	root, request := b.root, b.request
	go func() {
		entries, err := readFolderEntries(root, rel)
		a.publish(func() {
			if b.request != request {
				return
			}
			b.loading, b.entries = false, entries
			if err != nil {
				b.err = "Couldn’t read this folder. Check that it still exists, then try Refresh."
			}
		})
	}()
}

func readFolderEntries(path, rel string) ([]folderEntry, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(rel))
	if err != nil {
		return nil, err
	}
	items := make([]folderEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || entry.Type().IsRegular() {
			name := entry.Name()
			detail := "File"
			ext, kind := "", "other"
			var size int64
			var modTime time.Time
			if entry.IsDir() {
				detail = "Folder"
				kind = "folder"
			} else if ext := filepath.Ext(name); len(ext) > 1 && len(ext) <= 7 && ext != name {
				detail = strings.ToUpper(ext[1:]) + " file"
			}
			if !entry.IsDir() {
				if info, err := entry.Info(); err == nil {
					size, modTime = info.Size(), info.ModTime()
				}
				ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
				kind = fileKind(ext)
			}
			items = append(items, folderEntry{name: name, sortKey: strings.ToLower(name), detail: detail,
				dir: entry.IsDir(), size: size, modTime: modTime, ext: ext, kind: kind})
		}
	}
	sortFolderEntries(items)
	return items, nil
}

func (b *folderBrowser) resetFilters() {
	b.query, b.kind, b.exts, b.size, b.modified = "", "", nil, "", ""
	if b.querySig != nil {
		b.querySig.Set("")
	}
	b.resetScroll()
}

func (b *folderBrowser) resetScroll() {
	if b.gridScroll != nil {
		b.gridScroll.ScrollTo(0, 0)
	}
	if b.listScroll != nil {
		b.listScroll.ScrollTo(0, 0)
	}
}

func (a *app) visibleEntries() []folderEntry {
	b := &a.browser
	query := strings.ToLower(strings.TrimSpace(b.query))
	if query == "" && b.kind == "" && len(b.exts) == 0 && b.size == "" && b.modified == "" {
		return b.entries
	}
	out := make([]folderEntry, 0, len(b.entries))
	for _, entry := range b.entries {
		if query != "" && !strings.Contains(strings.ToLower(entry.name), query) {
			continue
		}
		if !entry.dir {
			if b.kind != "" && entry.kind != b.kind {
				continue
			}
			if len(b.exts) > 0 && !slices.Contains(b.exts, entry.ext) {
				continue
			}
			if !sizeMatches(entry.size, b.size) {
				continue
			}
			if !modifiedMatches(entry.modTime, b.modified) {
				continue
			}
		}
		out = append(out, entry)
	}
	return out
}

func sizeMatches(size int64, filter string) bool {
	switch filter {
	case "small":
		return size < 1<<20
	case "medium":
		return size >= 1<<20 && size <= 100<<20
	case "large":
		return size > 100<<20
	default:
		return true
	}
}

func modifiedMatches(modTime time.Time, filter string) bool {
	if filter == "" || modTime.IsZero() {
		return true
	}
	now := time.Now()
	switch filter {
	case "today":
		y, m, d := now.Date()
		start := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
		return !modTime.Before(start)
	case "week":
		return !modTime.Before(now.Add(-7 * 24 * time.Hour))
	case "month":
		return !modTime.Before(now.Add(-30 * 24 * time.Hour))
	case "year":
		return !modTime.Before(now.Add(-365 * 24 * time.Hour))
	default:
		return true
	}
}

func fileKind(ext string) string {
	switch ext {
	case "jpg", "jpeg", "png", "gif", "webp", "bmp", "tif", "tiff", "heic", "heif", "svg":
		return "image"
	case "mp4", "mov", "mkv", "avi", "webm", "m4v":
		return "video"
	case "mp3", "wav", "flac", "aac", "ogg", "m4a":
		return "audio"
	case "pdf", "doc", "docx", "txt", "md", "rtf", "pages", "ppt", "pptx", "xls", "xlsx", "csv":
		return "document"
	case "zip", "rar", "7z", "tar", "gz", "bz2":
		return "archive"
	default:
		return "other"
	}
}

func kindLabel(kind string) string {
	switch kind {
	case "image":
		return "Images"
	case "video":
		return "Videos"
	case "audio":
		return "Audio"
	case "document":
		return "Documents"
	case "archive":
		return "Archives"
	default:
		return "Other files"
	}
}

func folderExtensions(entries []folderEntry) []string {
	seen := make(map[string]bool)
	var out []string
	for _, entry := range entries {
		if entry.ext != "" && !seen[entry.ext] {
			seen[entry.ext] = true
			out = append(out, entry.ext)
		}
	}
	slices.Sort(out)
	return out
}

func sortFolderEntries(items []folderEntry) {
	slices.SortFunc(items, func(a, b folderEntry) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		if c := strings.Compare(a.sortKey, b.sortKey); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
}
