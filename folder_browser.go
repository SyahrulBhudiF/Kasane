package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type folderEntry struct {
	name    string
	sortKey string
	detail  string
	dir     bool
}

type folderBrowser struct {
	root, rel string
	pair      *folderPair
	entries   []folderEntry
	loading   bool
	err       string
	request   uint64
	page      int
	list      bool
	settings  bool
	adding    bool
	addErr    string
}

func (a *app) browseFolder(path string, pair *folderPair) {
	a.screen = screenFolders
	a.browser.root, a.browser.pair = path, pair
	a.readFolder(".")
}

func (a *app) closeBrowser() {
	b := &a.browser
	*b = folderBrowser{list: b.list, request: b.request + 1}
	a.postSyncUI()
}

func (a *app) readFolder(rel string) {
	b := &a.browser
	b.request++
	b.rel, b.page, b.loading, b.entries, b.err = rel, 0, true, nil, ""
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
			if entry.IsDir() {
				detail = "Folder"
			} else if ext := filepath.Ext(name); len(ext) > 1 && len(ext) <= 7 && ext != name {
				detail = strings.ToUpper(ext[1:]) + " file"
			}
			items = append(items, folderEntry{name: name, sortKey: strings.ToLower(name), detail: detail, dir: entry.IsDir()})
		}
	}
	sortFolderEntries(items)
	return items, nil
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
