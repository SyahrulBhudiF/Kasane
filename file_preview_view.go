package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func (a *app) filePreviewModal(c *ui.Context, t palette) {
	p := &a.preview
	ui.Column(c).Width(820).MaxWidthPercent(92).Gap(t.gapM).Children(func() {
		modalHeader(c, t, p.name, "")
		if p.loading {
			progressRow(c, t, "Reading file…")
			return
		}
		if p.err != "" {
			errorBanner(c, t, p.err)
		}
		if p.notice != "" {
			helperText(c, t, p.notice)
		}
		if p.renaming {
			ui.Row(c).FillWidth().Gap(t.gapS).AlignItems(ui.End).Children(func() {
				ui.TextInput(c, &p.newName).Label("File name").FillWidth().Grow(1).Disabled(p.renamingBusy)
				if ui.PrimaryButton(c, "Save name").Disabled(p.renamingBusy || p.saving || p.deleting || strings.TrimSpace(p.newName) == "").Clicked() {
					a.renameFilePreview()
				}
				if ui.Button(c, "Cancel").Disabled(p.renamingBusy).Clicked() {
					p.renaming = false
				}
			})
			if p.renamingBusy {
				progressRow(c, t, "Renaming the file and its Drive copy…")
			}
		}
		ui.Row(c).FillWidth().Gap(t.gapL).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.gapM).Children(func() {
				switch p.kind {
				case previewText:
					ui.TextArea(c, &p.draft).Label("File contents").FillWidth().Height(300).Disabled(p.saving)
					helperText(c, t, "Saving changes writes the local file. Kasane won’t replace an existing Drive copy automatically.")
				case previewImage:
					if p.image != nil {
						ui.Image(c, p.image).MaxWidthPercent(100).MaxHeight(360).Fit(ui.Contain).Radius(t.radius)
					}
				default:
					helperText(c, t, "Preview isn’t available for this file type. Open it in your default app instead.")
				}
			})
			ui.Column(c).Width(230).Shrink(0).Gap(t.gapS).Children(func() {
				property(c, t, "Name", p.name)
				property(c, t, "Type", fileTypeLabel(p.name))
				property(c, t, "Size", formatBytes(p.size))
				if !p.modTime.IsZero() {
					property(c, t, "Modified", p.modTime.Local().Format("2 Jan 2006, 15:04"))
				}
				property(c, t, "Folder", folderDisplayName(p.root))
				property(c, t, "Location", fileLocation(p.rel))
				property(c, t, "Sync", a.previewSyncLabel(p.root))
			})
		})
		if p.confirmDelete {
			statusCard(c, t, toneDanger, "!", "Move this file to Trash?",
				"The Drive copy is left untouched. You can restore the local file from the system Trash.", func() {
					if ui.PrimaryButton(c, "Move to Trash").Disabled(p.deleting).Clicked() {
						a.deleteFilePreview()
					}
					if ui.Button(c, "Cancel").Disabled(p.deleting).Clicked() {
						p.confirmDelete = false
					}
				})
		}
		actionRow(c, t, func() {
			if p.kind == previewText {
				if ui.PrimaryButton(c, "Save changes").Disabled(p.renamingBusy || p.saving || p.draft == p.content).Clicked() {
					a.saveFilePreview()
				}
				if ui.Button(c, "Revert").Disabled(p.renamingBusy || p.saving || p.draft == p.content).Clicked() {
					p.draft = p.content
				}
			}
			if ui.Button(c, "Open in default app").Clicked() {
				a.openPreviewFile()
			}
			if !p.renaming && ui.Button(c, "Edit name").Disabled(p.renamingBusy || p.saving || p.deleting).Clicked() {
				a.beginRenamePreview()
			}
			if ui.Button(c, "Move to Trash").Disabled(p.renamingBusy || p.deleting).Clicked() {
				p.confirmDelete = true
			}
			if ui.Button(c, "Close").Disabled(p.renamingBusy).Clicked() {
				p.open = false
			}
		})
	})
}

func property(c *ui.Context, t palette, label, value string) {
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, label).FontSize(t.micro).TextColor(t.muted)
		ui.Text(c, value).FontSize(t.small).TextColor(t.ink).Wrap()
	})
}

func fileTypeLabel(name string) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if ext == "" {
		return "File"
	}
	return strings.ToUpper(ext) + " file"
}

func fileLocation(rel string) string {
	if rel == "." || rel == "" {
		return "Root"
	}
	return filepath.ToSlash(rel)
}

func (a *app) previewSyncLabel(root string) string {
	if a.synced.path == root && a.matchesDriveFolder() {
		if a.synced.disabled {
			return "Sync off"
		}
		return directionLabel(a.synced.direction)
	}
	for _, pair := range a.extraPairs {
		if pair.root.Path == root && a.pairConnected(pair) {
			if pair.root.Disabled {
				return "Sync off"
			}
			return directionLabel(pair.root.Direction)
		}
	}
	return "Local file"
}

func directionLabel(direction ksync.Direction) string {
	switch direction {
	case ksync.UploadOnly:
		return "Computer to Google Drive"
	case ksync.DownloadOnly:
		return "Google Drive to computer"
	default:
		return "Both ways"
	}
}

func (a *app) openPreviewFile() {
	p := &a.preview
	if p.path == "" {
		return
	}
	path := p.path
	go func() {
		err := mygo.Shell.OpenPath(path)
		a.publish(func() {
			if p.open && p.path == path && err != nil {
				p.err = fmt.Sprintf("Couldn’t open %s in its default app.", p.name)
			}
		})
	}()
}
