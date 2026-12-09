package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func (a *app) filePreviewModal(t palette) {
	p := &a.preview
	// TODO(mygo 1.0): .Gap(t.gapM) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(820), s.MaxWidth(s.Percent(92)), s.Gap(t.gapM)).Children(func() {
		modalHeader(t, p.name, "")
		if p.loading {
			progressRow(t, "Reading file…")
			return
		}
		if p.err != "" {
			errorBanner(t, p.err)
		}
		if p.notice != "" {
			helperText(t, p.notice)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.renaming {
			// TODO(mygo 1.0): .Gap(t.gapS) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Width(s.Fill), s.Gap(t.gapS), s.Align(s.End)).Children(func() {
				ui.TextInput(p.nameSig).Label("File name").Style(s.Width(s.Fill), s.Grow(1)).Disabled(p.renamingBusy)
				ui.PrimaryButton("Save name").Disabled(func() bool {
					return p.renamingBusy || p.saving || p.deleting || strings.TrimSpace(p.nameSig.Get()) == ""
				}).OnClick(func() {
					a.renameFilePreview()
				})
				ui.Button("Cancel").Disabled(p.renamingBusy).OnClick(func() {
					p.renaming = false
					a.postSyncUI()
				})
			})
			if p.renamingBusy {
				progressRow(t, "Renaming the file and its Drive copy…")
			}
		}
		// TODO(mygo 1.0): .Gap(t.gapL) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Width(s.Fill), s.Gap(t.gapL), s.Align(s.Start)).Children(func() {
			// TODO(mygo 1.0): .Gap(t.gapM) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(t.gapM)).Children(func() {
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch p.kind {
				case previewText:
					ui.TextArea(p.draftSig).Label("File contents").Style(s.Width(s.Fill), s.Height(300)).Disabled(p.saving)
					helperText(t, "Saving changes writes the local file. Kasane won’t replace an existing Drive copy automatically.")
				case previewImage:
					if p.image != nil {
						// TODO(mygo 1.0): .Radius(t.radius) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Image(p.image).Fit(ui.Contain).Style(s.MaxWidth(s.Percent(100)), s.MaxHeight(360), s.Radius(t.radius))
					}
				default:
					helperText(t, "Preview isn’t available for this file type. Open it in your default app instead.")
				}
			})
			// TODO(mygo 1.0): .Gap(t.gapS) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Width(230), s.NoShrink(true), s.Gap(t.gapS)).Children(func() {
				property(t, "Name", p.name)
				property(t, "Type", fileTypeLabel(p.name))
				property(t, "Size", formatBytes(p.size))
				if !p.modTime.IsZero() {
					property(t, "Modified", p.modTime.Local().Format("2 Jan 2006, 15:04"))
				}
				property(t, "Folder", folderDisplayName(p.root))
				property(t, "Location", fileLocation(p.rel))
				property(t, "Sync", a.previewSyncLabel(p.root))
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.confirmDelete {
			statusCard(t, toneDanger, "!", "Move this file to Trash?",
				"The Drive copy is left untouched. You can restore the local file from the system Trash.", func() {
					ui.PrimaryButton("Move to Trash").Disabled(p.deleting).OnClick(func() {
						a.deleteFilePreview()
					})
					// TODO(mygo 1.0): this handler changes p.confirmDelete, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button("Cancel").Disabled(p.deleting).OnClick(func() {
						p.confirmDelete = false
					})
				})
		}
		actionRow(t, func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.kind == previewText {
				ui.PrimaryButton("Save changes").Disabled(func() bool {
					return p.renamingBusy || p.saving || p.draftSig.Get() == p.content
				}).OnClick(func() {
					a.saveFilePreview()
				})
				ui.Button("Revert").Disabled(func() bool {
					return p.renamingBusy || p.saving || p.draftSig.Get() == p.content
				}).OnClick(func() {
					p.draftSig.Set(p.content)
				})
			}
			ui.Button("Open in default app").OnClick(func() {
				a.openPreviewFile()
			})
			if !p.renaming {
				ui.Button("Edit name").Disabled(p.renamingBusy || p.saving || p.deleting).OnClick(func() {
					a.beginRenamePreview()
				})
			}
			ui.Button("Move to Trash").Disabled(p.renamingBusy || p.deleting).OnClick(func() {
				p.confirmDelete = true
				a.postSyncUI()
			})
			ui.Button("Close").Disabled(p.renamingBusy).OnClick(func() {
				a.ui.previewOpen.Set(false)
			})
		})
	})
}

func sidePreviewWidth() float32 {
	c := ui.Current()
	return min(float32(360), max(float32(300), c.Size().Peek().Width*0.34))
}

func sidePreviewHeight() float32 {
	c := ui.Current()
	return max(float32(160), c.Size().Peek().Height-410)
}

func (a *app) filePreviewPanel(t palette) {
	p := &a.preview
	panelHeight := sidePreviewHeight()
	ui.ScrollView().Style(s.Width(sidePreviewWidth()), s.NoShrink(true), s.MaxHeight(panelHeight), s.Gap(t.gapM), s.Padding(t.gapM),
		s.Background(t.card), s.Radius(t.radius), s.BorderWidth(1), s.BorderColor(t.border)).
		KeepScrollbars(true).ScrollbarStyle(ui.ScrollbarStyle{Track: t.border, Thumb: t.muted}).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(t.gapS)).Children(func() {
			ui.Text(p.name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(t.sectionSize), s.FontWeight(s.Bold),
				s.TextColor(t.ink), s.Ellipsis("…"))
			ui.Button("Close").OnClick(func() {
				a.closeFilePreview()
				a.postSyncUI()
			})
		})
		if p.loading {
			progressRow(t, "Reading file…")
			return
		}
		if p.err != "" {
			errorBanner(t, p.err)
		}
		if p.notice != "" {
			helperText(t, p.notice)
		}
		if p.renaming {
			ui.TextInput(p.nameSig).Label("File name").Style(s.Width(s.Fill)).Disabled(p.renamingBusy)
			ui.Row().Style(s.Gap(t.gapS)).Children(func() {
				ui.PrimaryButton("Save name").Disabled(func() bool {
					return p.renamingBusy || p.saving || p.deleting || strings.TrimSpace(p.nameSig.Get()) == ""
				}).OnClick(func() {
					a.renameFilePreview()
				})
				ui.Button("Cancel").Disabled(p.renamingBusy).OnClick(func() {
					p.renaming = false
					a.postSyncUI()
				})
			})
			if p.renamingBusy {
				progressRow(t, "Renaming the file and its Drive copy…")
			}
		}
		switch p.kind {
		case previewText:
			ui.TextArea(p.draftSig).Label("File contents").Style(s.Width(s.Fill), s.Height(180)).Disabled(p.saving)
			helperText(t, "Saving changes writes the local file. Kasane won’t replace an existing Drive copy automatically.")
		case previewImage:
			if p.image != nil {
				ui.Image(p.image).Fit(ui.Contain).Style(s.Width(s.Fill), s.MaxHeight(220), s.Radius(t.radius))
			}
		case previewPDF:
			if p.image != nil {
				ui.Image(p.image).Fit(ui.Contain).Style(s.Width(s.Fill), s.MaxHeight(220), s.Radius(t.radius))
				helperText(t, "First page")
			}
		default:
			helperText(t, "Preview isn’t available for this file type. Open it in your default app instead.")
		}
		property(t, "Name", p.name)
		property(t, "Type", fileTypeLabel(p.name))
		property(t, "Size", formatBytes(p.size))
		if !p.modTime.IsZero() {
			property(t, "Modified", p.modTime.Local().Format("2 Jan 2006, 15:04"))
		}
		property(t, "Folder", folderDisplayName(p.root))
		property(t, "Location", fileLocation(p.rel))
		property(t, "Sync", a.previewSyncLabel(p.root))
		if p.confirmDelete {
			statusCard(t, toneDanger, "!", "Move this file to Trash?",
				"The Drive copy is left untouched. You can restore the local file from the system Trash.", func() {
					ui.PrimaryButton("Move to Trash").Disabled(p.deleting).OnClick(func() {
						a.deleteFilePreview()
					})
					ui.Button("Cancel").Disabled(p.deleting).OnClick(func() {
						p.confirmDelete = false
					})
				})
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(t.gapS)).Children(func() {
			if p.kind == previewText {
				ui.Row().Style(s.Gap(t.gapS)).Children(func() {
					ui.PrimaryButton("Save changes").Disabled(func() bool {
						return p.renamingBusy || p.saving || p.draftSig.Get() == p.content
					}).OnClick(func() {
						a.saveFilePreview()
					})
					ui.Button("Revert").Disabled(func() bool {
						return p.renamingBusy || p.saving || p.draftSig.Get() == p.content
					}).OnClick(func() {
						p.draftSig.Set(p.content)
					})
				})
			}
			ui.Button("Open in default app").Style(s.Width(s.Fill)).OnClick(func() {
				a.openPreviewFile()
			})
			if !p.renaming {
				ui.Button("Edit name").Style(s.Width(s.Fill)).Disabled(p.renamingBusy || p.saving || p.deleting).OnClick(func() {
					a.beginRenamePreview()
				})
			}
			ui.Button("Move to Trash").Style(s.Width(s.Fill)).Disabled(p.renamingBusy || p.deleting).OnClick(func() {
				p.confirmDelete = true
				a.postSyncUI()
			})
		})
	})
}

func property(t palette, label, value string) {
	ui.Column().Style(s.Gap(2)).Children(func() {
		// TODO(mygo 1.0): .FontSize(t.micro) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(t.micro), s.TextColor(t.muted))
		// TODO(mygo 1.0): .FontSize(t.small) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(value).Style(s.FontSize(t.small), s.TextColor(t.ink))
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
