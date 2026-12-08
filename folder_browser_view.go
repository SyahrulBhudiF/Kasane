package main

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

const folderPageSize = 48

func (a *app) folderLibrary(t palette) {
	pageHeader(t, "Folders", "Open a synced folder to see the files on this device.")
	if a.matchesDriveFolder() {
		a.addFolderButton()
	}
	if a.synced.path == "" && len(a.extraPairs) == 0 {
		if a.status == statusConnected {
			a.folderCard(t)
		} else {
			emptyState(t, "No synced folders yet", "Connect Google Drive on Overview to choose your first folder.")
		}
		return
	}
	a.browserToolbar(t, "Synced folders")
	a.browserItems(t, true, func() {
		if path := a.synced.path; path != "" {
			detail := "On this device"
			if a.matchesDriveFolder() {
				detail = driveFolderLabel(folderDisplayName(path), a.cfg.RootName)
			}
			a.browserItem(t, folderDisplayName(path), detail, true, func() {
				a.browseFolder(path, nil)
			})
		}
		for _, pair := range a.extraPairs {
			pair := pair
			name := folderDisplayName(pair.root.Path)
			a.browserItem(t, name, driveFolderLabel(name, pair.root.RemoteName), true, func() {
				a.browseFolder(pair.root.Path, pair)
			})
		}
	})
}

func driveFolderLabel(local, remote string) string {
	if remote == "" || local == remote {
		return "Google Drive"
	}
	return "Google Drive / " + remote
}

func (a *app) folderContents(t palette) {
	b := &a.browser
	actionRow(t, func() {
		ui.Button("All folders").OnClick(func() {
			a.closeBrowser()
			a.postSyncUI()
		})
		if b.root != "" && b.rel != "." {
			ui.Button("Up one level").OnClick(func() {
				a.readFolder(filepath.Dir(b.rel))
			})
		}
	})
	if b.root == "" {
		return
	}
	name := folderDisplayName(b.root)
	title, location := name, "Files on this device"
	if b.rel != "." {
		title = filepath.Base(b.rel)
		location = name + "  ›  " + strings.Join(strings.Split(filepath.ToSlash(b.rel), "/"), "  ›  ")
	}
	pageHeader(t, title, location)
	actionRow(t, func() {
		ui.Button("Folder settings").OnClick(func() {
			b.settings = true
			a.postSyncUI()
		})
		ui.PrimaryButton("Add file here").Disabled(b.adding).OnClick(func() {
			a.chooseFilesToAdd()
		})
		ui.Button("Refresh").Disabled(b.loading).OnClick(func() {
			a.readFolder(b.rel)
		})
	})
	if b.loading {
		progressRow(t, "Reading folder…")
	}
	if b.err != "" {
		errorBanner(t, b.err)
		return
	}
	if b.adding {
		progressRow(t, "Adding files…")
	}
	if b.addErr != "" {
		errorBanner(t, b.addErr)
	}
	a.browserToolbar(t, fmt.Sprintf("%d %s", len(b.entries), plural(len(b.entries), "item", "items")))
	a.folderDropZone(t, func() {
		if len(b.entries) == 0 {
			a.dropCard(t)
			return
		}
		helperText(t, "Drop files here to add them to this folder.")
		ui.Show(a.ui.dragOver, func() { a.dropCard(t) })
		start := b.page * folderPageSize
		end := min(start+folderPageSize, len(b.entries))
		a.browserItems(t, false, func() {
			for _, entry := range b.entries[start:end] {
				entry := entry
				a.browserItem(t, entry.name, entry.detail, entry.dir, func() {
					if entry.dir {
						a.readFolder(filepath.Join(b.rel, entry.name))
					} else {
						a.openFilePreview(entry.name)
					}
				})
			}
		})
		if len(b.entries) > folderPageSize {
			actionRow(t, func() {
				ui.Button("Previous").Disabled(start == 0).OnClick(func() {
					b.page--
					a.postSyncUI()
				})
				helperText(t, fmt.Sprintf("%d–%d of %d", start+1, end, len(b.entries)))
				ui.Button("Next").Disabled(end == len(b.entries)).OnClick(func() {
					b.page++
					a.postSyncUI()
				})
			})
		}
	})
}

func (a *app) folderDropZone(t palette, children func()) {
	zone := ui.Column().Key("folder-drop").Style(
		s.Width(s.Fill), s.MinHeight(240), s.Gap(t.gapM),
		s.Dynamic(func() s.Attr {
			if a.ui.dragOver.Get() {
				return s.Of(s.Background(t.accentSoft), s.BorderWidth(2), s.BorderColor(t.accent))
			}
			return s.Attr{}
		}))
	zone.OnFileDragOver(func(over bool) { a.ui.dragOver.Set(over) })
	zone.OnFileDrop(func(files []string) {
		a.ui.dragOver.Set(false)
		a.addFilesToFolder(files)
	})
	zone.Children(children)
}

func (a *app) dropCard(t palette) {
	card := ui.ButtonBase().Role(ui.RoleButton).Label("Drop files here, or click to browse").
		FocusRing(true).FocusRingColor(t.focus).
		Style(
			s.Width(s.Fill), s.MinHeight(200), s.Radius(t.radius),
			s.BorderWidth(1), s.BorderColor(t.border), s.BorderStyle(s.Dashed),
			s.Direction(s.Vertical), s.Align(s.Center), s.Justify(s.Center), s.Gap(t.gapS),
			s.Background(t.card), s.Hover(s.Background(t.card)),
			s.Dynamic(func() s.Attr {
				if a.ui.dragOver.Get() {
					return s.Of(s.Background(t.accentSoft), s.BorderWidth(2), s.BorderColor(t.accent))
				}
				return s.Attr{}
			}))
	card.OnFileDragOver(func(over bool) { a.ui.dragOver.Set(over) })
	card.OnFileDrop(func(files []string) {
		a.ui.dragOver.Set(false)
		a.addFilesToFolder(files)
	})
	card.OnClick(func() { a.chooseFilesToAdd() })
	card.Children(func() {
		ui.Row().Style(s.Width(52), s.Height(52), s.Radius(26), s.Align(s.Center), s.Justify(s.Center), s.Background(t.accentSoft)).Children(func() {
			drawIconSized(uploadIcon, t.dark, 24)
		})
		ui.Text("Drop files here, or click to browse").Style(s.FontSize(t.sectionSize), s.FontWeight(s.Bold), s.TextColor(t.ink))
		helperText(t, "Any file · up to 50 files · 250 MB total")
	})
}

func (a *app) browserToolbar(t palette, label string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(t.gapS)).Children(func() {
		sectionTitle(t, label)
		ui.Spacer()
		ui.Row().Style(s.Padding(3), s.Gap(3), s.BorderWidth(1), s.BorderColor(t.border), s.Radius(t.radius), s.Background(t.card)).Children(func() {
			grid := !a.browser.list
			viewModeButton(t, gridIcon, "Grid view", grid, func() {
				a.browser.list = false
				a.postSyncUI()
			})
			viewModeButton(t, listIcon, "List view", !grid, func() {
				a.browser.list = true
				a.postSyncUI()
			})
		})
	})
}

func (a *app) browserItems(t palette, library bool, children func()) {
	c := ui.Current()
	if a.browser.list {
		listCard(t, func() {
			list := ui.Column().Key("list-items").Style(s.Width(s.Fill), s.Padding(4), s.Gap(2)).Children(children)
			a.acceptFileDrops(list)
		})
		return
	}
	tileWidth := float32(170)
	if library {
		tileWidth = 220
	}
	grid := ui.Box().Key("grid-items").Style(
		s.Columns(func() s.TrackList {
			w := c.Size().Get().Width
			columns := max(2, min(6, int((w-244)/tileWidth)))
			return s.Repeat(columns, s.Fr(1))
		}),
		s.Width(s.Fill), s.Gap(t.gapM)).Children(children)
	a.acceptFileDrops(grid)
}

func (a *app) acceptFileDrops(el ui.Element) {
	el.OnFileDragOver(func(over bool) { a.ui.dragOver.Set(over) })
	el.OnFileDrop(func(files []string) {
		a.ui.dragOver.Set(false)
		a.addFilesToFolder(files)
	})
}

func (a *app) browserItem(t palette, name, detail string, folder bool, onClick func()) {
	list := a.browser.list
	var row ui.Element
	if onClick != nil {
		row = ui.ButtonBase().Role(ui.RoleButton).Label(name).FocusRing(true).FocusRingColor(t.focus)
	} else {
		row = ui.Box()
	}
	style := []s.Attr{
		s.Width(s.Fill), s.MinWidth(0), s.Radius(t.radius), s.Padding(12), s.Gap(t.gapS),
		s.Background(t.card), s.Hover(s.Background(t.accentSoft)),
	}
	if list {
		style = append(style, s.Direction(s.Horizontal), s.Padding(8, 12), s.Align(s.Center), s.Justify(s.Start))
	} else {
		style = append(style, s.Direction(s.Vertical), s.MinHeight(124), s.Align(s.Start), s.Justify(s.Center),
			s.BorderWidth(1), s.BorderColor(t.border))
	}
	row.Style(style...).Tooltip(name)
	if onClick != nil {
		row.OnClick(onClick)
	}
	row.OnFileDragOver(func(over bool) { a.ui.dragOver.Set(over) })
	row.OnFileDrop(func(files []string) {
		a.ui.dragOver.Set(false)
		a.addFilesToFolder(files)
	})
	row.Children(func() {
		icon, size := fileGlyph, float32(40)
		if folder {
			icon = brandMark
		}
		if list {
			size = 26
		}
		ui.Image(icon).Style(s.Width(size), s.Height(size), s.NoShrink(true))
		labelStyle := []s.Attr{s.FontSize(t.body), s.FontWeight(s.Bold), s.TextColor(t.ink), s.MinWidth(0), s.Ellipsis("…")}
		metaStyle := []s.Attr{s.FontSize(t.micro), s.TextColor(t.muted), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")}
		if list {
			labelStyle = append(labelStyle, s.Grow(1), s.SingleLine(true))
			metaStyle = append(metaStyle, s.Width(160))
		} else {
			labelStyle = append(labelStyle, s.Width(s.Fill), s.Wrap(true), s.MaxLines(2))
			metaStyle = append(metaStyle, s.Width(s.Fill))
		}
		ui.Text(name).Style(labelStyle...)
		ui.Text(detail).Style(metaStyle...)
	})
}

func (a *app) folderSettings(t palette) {
	c := ui.Current()
	b := &a.browser
	pair, path := b.pair, b.root
	linked, remoteID, remoteName := a.matchesDriveFolder() && a.synced.path == path, a.cfg.RootID, a.cfg.RootName
	direction, tone, status := a.synced.direction, toneNeutral, "On this device"
	if a.synced.path == path {
		tone, status = a.folderStatus()
	}
	if pair != nil {
		linked, remoteID, remoteName = a.pairConnected(pair), pair.root.RemoteID, pair.root.RemoteName
		direction = pair.root.Direction
		tone, status = a.extraPairStatus(pair)
	}
	disabled := a.synced.disabled
	if pair != nil {
		disabled = pair.root.Disabled
	}
	ui.Column().Style(s.Width(460), s.Gap(t.gapM)).Children(func() {
		modalHeader(t, "Folder settings", folderDisplayName(path))
		ui.Row().Style(s.Align(s.Center), s.Gap(t.gapS)).Children(func() {
			statusPill(t, tone, status)
			if linked {
				helperText(t, "Google Drive / "+remoteName)
			}
		})
		if linked && !a.manualPreview {
			directionSig := ui.NewSignal(direction)
			directionPicker(t, directionSig, a.folder.busy() || a.folder.open, func(direction ksync.Direction) {
				a.changeDirection(direction, pair)
			})
		}
		if a.directionErr != "" {
			errorBanner(t, a.directionErr)
		}
		if a.openFolderErr != "" {
			errorBanner(t, a.openFolderErr)
		}
		ui.Box().Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Width(s.Fill), s.Gap(t.gapS)).Children(func() {
			ui.Button("Open in file manager").Style(s.Width(s.Fill)).OnClick(func() {
				go a.openLocalFolder(path)
			})
			if linked {
				ui.Button("Open in Drive").Style(s.Width(s.Fill)).OnClick(func() {
					c.OpenURL("https://drive.google.com/drive/folders/" + url.PathEscape(remoteID))
				})
			}
			ui.Button("Folder history").Style(s.Width(s.Fill)).OnClick(func() {
				b.settings = false
				a.showPairHistory(pair)
			})
			if linked {
				ui.Button("Review changes").Style(s.Width(s.Fill)).Disabled(a.folder.busy() || a.folder.open).OnClick(func() {
					b.settings = false
					if pair != nil {
						a.reviewExtraPair(pair)
					} else {
						a.openManualReview()
					}
				})
			}
			if pair == nil && a.status == statusConnected {
				ui.Button("Change folder").Style(s.Width(s.Fill)).Disabled(a.folder.busy()).OnClick(func() {
					a.closeBrowser()
					a.chooseLocalFolder()
				})
			}
			label := "Turn off sync"
			if disabled {
				label = "Turn on sync"
			}
			ui.Button(label).Style(s.Width(s.Fill)).Disabled(a.folder.busy()).OnClick(func() {
				a.setPairSync(pair, disabled)
			})
			ui.PrimaryButton("Done").Style(s.Width(s.Fill)).OnClick(func() {
				b.settings = false
				a.postSyncUI()
			})
		})
		helperText(t, "Turning sync off keeps the local folder and history. It does not delete files.")
		if a.syncErr != "" {
			errorBanner(t, a.syncErr)
		}
	})
}
