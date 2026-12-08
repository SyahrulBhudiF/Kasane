package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

const (
	maxAddFiles = 50
	maxAddBytes = 250 << 20
)

func (a *app) chooseFilesToAdd() {
	b := &a.browser
	if b.root == "" || b.adding || a.folder.busy() {
		return
	}
	parent := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: parent, Title: "Add files to this folder", ButtonLabel: "Add files", Multiple: true,
		})
		if err != nil {
			a.logError("add-files", err)
			a.publish(func() { b.addErr = "Couldn’t open the file picker." })
			return
		}
		if len(paths) > 0 {
			a.publish(func() { a.addFilesToFolder(paths) })
		}
	}()
}

// addFilesToFolder copies files into the folder currently shown by the
// browser. Copying stays off the UI thread; the watcher uploads the result.
func (a *app) addFilesToFolder(paths []string) {
	b := &a.browser
	if b.root == "" || b.adding || len(paths) == 0 {
		return
	}
	root, rel := b.root, b.rel
	b.adding, b.addErr = true, ""
	go func() {
		added, err := copyFilesToFolder(root, rel, paths)
		a.publish(func() {
			b.adding = false
			if err != nil {
				b.addErr = err.Error()
				a.logErrorText("add-files", err.Error())
			}
			if added > 0 {
				a.recordActivity(fmt.Sprintf("Added %d %s to %s.", added, plural(added, "file", "files"), folderDisplayName(root)))
			}
			if b.root == root && b.rel == rel {
				a.readFolder(rel)
			}
		})
	}()
}

func copyFilesToFolder(root, rel string, paths []string) (int, error) {
	if len(paths) > maxAddFiles {
		return 0, fmt.Errorf("Add at most %d files at once.", maxAddFiles)
	}
	var total int64
	for _, source := range paths {
		if info, err := os.Lstat(source); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	if total > maxAddBytes {
		return 0, fmt.Errorf("These files are larger than 250 MB. Add fewer files at once.")
	}
	dir := filepath.Join(root, rel)
	added := 0
	var problems []string
	for _, source := range paths {
		info, err := os.Lstat(source)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			problems = append(problems, filepath.Base(source)+": only regular files can be added")
			continue
		}
		name := filepath.Base(source)
		if !storage.ValidName(name) {
			problems = append(problems, name+": this name can’t be synced")
			continue
		}
		destination := filepath.Join(dir, name)
		if samePath(source, destination) {
			continue
		}
		if _, err := os.Lstat(destination); err == nil {
			name = uniqueFileName(dir, name)
			destination = filepath.Join(dir, name)
		}
		if err := copyFileAtomic(source, destination, info.Mode().Perm()); err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		added++
	}
	if len(problems) > 0 {
		if len(problems) > 3 {
			problems = problems[:3]
		}
		return added, errors.New("Some files weren’t added: " + strings.Join(problems, "; "))
	}
	return added, nil
}

func copyFileAtomic(source, destination string, mode fs.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	dir := filepath.Dir(destination)
	tmp, err := os.CreateTemp(dir, ".kasane-download-add-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode.Perm()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, destination)
}

func uniqueFileName(dir, name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 2; i < 1000; i++ {
		candidate := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if _, err := os.Lstat(filepath.Join(dir, candidate)); errors.Is(err, fs.ErrNotExist) {
			return candidate
		}
	}
	return fmt.Sprintf("%s-%d%s", stem, os.Getpid(), ext)
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	return errA == nil && errB == nil && filepath.Clean(aa) == filepath.Clean(bb)
}
