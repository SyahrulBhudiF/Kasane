package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/pdfium"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

type previewKind uint8

const (
	previewText previewKind = iota
	previewImage
	previewPDF
	previewOther
)

const (
	maxPreviewText  = 1 << 20
	maxPreviewImage = 20 << 20
	maxPreviewPDF   = 100 << 20
)

type filePreview struct {
	open          bool
	loading       bool
	saving        bool
	deleting      bool
	confirmDelete bool
	renaming      bool
	renamingBusy  bool
	root, rel     string
	name, path    string
	nameSig       *ui.Signal[string]
	kind          previewKind
	content       string
	draftSig      *ui.Signal[string]
	image         *ui.Bitmap
	imageW        float32
	imageH        float32
	size          int64
	modTime       time.Time
	err, notice   string
	request       uint64
}

func (a *app) openFilePreview(name string) {
	b := &a.browser
	if b.root == "" || b.adding {
		return
	}
	path := filepath.Join(b.root, b.rel, name)
	p := &a.preview
	request := p.request + 1
	*p = filePreview{open: true, loading: true, root: b.root, rel: b.rel, name: name, path: path, request: request,
		nameSig: ui.NewSignal(""), draftSig: ui.NewSignal("")}
	a.postSyncUI()
	go func() {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			if err != nil {
				a.logError("preview", err)
			}
			a.publish(func() {
				if p.request == request {
					p.loading, p.err = false, "Couldn’t open this file."
				}
			})
			return
		}
		kind := previewOther
		var content, draft string
		var image *ui.Bitmap
		var width, height float32
		previewErr := ""
		switch {
		case info.Size() <= maxPreviewText && textFile(path):
			data, readErr := os.ReadFile(path)
			if readErr == nil && utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
				kind, content, draft = previewText, string(data), string(data)
			}
		case info.Size() <= maxPreviewImage && imageFile(name):
			data, readErr := os.ReadFile(path)
			if readErr == nil {
				// The preview is at most 360 points tall. Decoding a phone
				// photo at full resolution would keep tens of megabytes for
				// pixels that are never drawn.
				if decoded, decodeErr := ui.DecodeBitmapScaled(data, 1280); decodeErr == nil {
					kind, image = previewImage, decoded
					width, height = ui.ImageSize(decoded)
				}
			}
		case info.Size() <= maxPreviewPDF && strings.EqualFold(filepath.Ext(name), ".pdf"):
			data, readErr := os.ReadFile(path)
			if readErr == nil {
				if decoded, renderErr := pdfium.RenderFirstPage(data, 1280); renderErr == nil {
					kind, image = previewPDF, ui.NewBitmap(decoded)
					width, height = ui.ImageSize(image)
				} else {
					previewErr = "PDF preview couldn’t be rendered. Open it in your default app instead."
					a.logError("pdf preview", renderErr)
				}
			}
		}
		a.publish(func() {
			if p.request != request {
				return
			}
			p.loading, p.kind, p.content = false, kind, content
			p.draftSig.Set(draft)
			p.image, p.imageW, p.imageH = image, width, height
			p.size, p.modTime = info.Size(), info.ModTime()
			p.err = previewErr
		})
	}()
}

func (a *app) closeFilePreview() {
	p := &a.preview
	*p = filePreview{request: p.request + 1}
}

func (a *app) beginRenamePreview() {
	p := &a.preview
	if !p.open || p.renamingBusy || p.saving || p.deleting {
		return
	}
	p.renaming, p.renamingBusy, p.err = true, false, ""
	p.nameSig.Set(p.name)
}

func (a *app) renameFilePreview() {
	p := &a.preview
	if !p.open || !p.renaming || p.renamingBusy || p.saving || p.deleting {
		return
	}
	name := strings.TrimSpace(p.nameSig.Get())
	if name == p.name {
		p.renaming = false
		return
	}
	if name == "" || !storage.ValidName(name) || filepath.Base(name) != name {
		p.err = "Choose a file name without slashes or unsupported characters."
		return
	}
	destination := filepath.Join(filepath.Dir(p.path), name)
	if _, err := os.Lstat(destination); err == nil {
		p.err = "A file with this name already exists."
		return
	}
	if _, _, _, ok := a.previewPairConfig(p.root); ok {
		a.renameRemotePreview(p, name, destination)
		return
	}
	a.renameLocalPreview(p, name, destination)
}

func (a *app) renameLocalPreview(p *filePreview, name, destination string) {
	if err := os.Rename(p.path, destination); err != nil {
		p.err = "Couldn’t rename this file. Check that it is still writable."
		a.logErrorText("rename", p.err)
		return
	}
	a.applyRenamedPreview(p, p.name, name, destination, false)
}

func (a *app) applyRenamedPreview(p *filePreview, old, name, destination string, remote bool) {
	p.name, p.path, p.renaming, p.renamingBusy = name, destination, false, false
	p.nameSig.Set(name)
	p.err = ""
	if remote {
		p.notice = "Renamed here and in Google Drive."
	} else {
		p.notice = "Renamed on this device."
	}
	a.recordActivity("Renamed " + old + " to " + name + ".")
	if p.root == a.browser.root && p.rel == a.browser.rel {
		a.readFolder(p.rel)
	}
}

func (a *app) saveFilePreview() {
	p := &a.preview
	draft := p.draftSig.Get()
	if !p.open || p.loading || p.saving || p.kind != previewText || draft == p.content {
		return
	}
	info, err := os.Stat(p.path)
	if err != nil {
		p.err = "This file is no longer available."
		return
	}
	if info.Size() != p.size || !info.ModTime().Equal(p.modTime) {
		p.err = "This file changed on disk. Close and reopen it before saving."
		return
	}
	p.saving, p.err, p.notice = true, "", ""
	path, mode := p.path, info.Mode().Perm()
	go func() {
		err := writeTextAtomic(path, []byte(draft), mode)
		a.publish(func() {
			if !p.open || p.path != path {
				return
			}
			p.saving = false
			if err != nil {
				p.err = "Couldn’t save this file. Check that it is still writable."
				a.logError("save", err)
				return
			}
			if info, statErr := os.Stat(path); statErr == nil {
				p.size, p.modTime = info.Size(), info.ModTime()
			}
			p.content = draft
			p.notice = "Saved on this device. Existing Drive copies are not replaced automatically."
			if p.root == a.browser.root && p.rel == a.browser.rel {
				a.readFolder(p.rel)
			}
		})
	}()
}

func (a *app) deleteFilePreview() {
	p := &a.preview
	if !p.open || p.deleting {
		return
	}
	path, name, root, rel := p.path, p.name, p.root, p.rel
	p.deleting, p.err = true, ""
	go func() {
		err := mygo.Shell.TrashItem(path)
		a.publish(func() {
			if !p.open || p.path != path {
				return
			}
			p.deleting, p.confirmDelete = false, false
			if err != nil {
				p.err = "Couldn’t move this file to Trash. Delete it in your file manager instead."
				a.logError("trash", err)
				return
			}
			a.recordActivity("Moved " + name + " to Trash. The Drive copy was left untouched.")
			a.closeFilePreview()
			if a.browser.root == root && a.browser.rel == rel {
				a.readFolder(rel)
			}
		})
	}()
}

func textFile(path string) bool {
	if strings.EqualFold(filepath.Ext(path), ".pdf") {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4096))
	return err == nil && utf8.Valid(data) && !bytes.ContainsRune(data, 0)
}

func imageFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	default:
		return false
	}
}

func writeTextAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".kasane-download-edit-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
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
	return os.Rename(name, path)
}
