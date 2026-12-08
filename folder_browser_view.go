package main

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
)

const folderPageSize = 48

func (a *app) folderLibrary(c *ui.Context, t palette) {
	pageHeader(c, t, "Folders", "Open a synced folder to see the files on this device.")
	if a.matchesDriveFolder() {
		a.addFolderButton(c)
	}
	if a.synced.path == "" && len(a.extraPairs) == 0 {
		if a.status == statusConnected {
			a.folderCard(c, t)
		} else {
			emptyState(c, t, "No synced folders yet", "Connect Google Drive on Overview to choose your first folder.")
		}
		return
	}
	a.browserToolbar(c, t, "Synced folders")
	a.browserItems(c, t, true, func() {
		if path := a.synced.path; path != "" {
			detail := "On this device"
			if a.matchesDriveFolder() {
				detail = driveFolderLabel(folderDisplayName(path), a.cfg.RootName)
			}
			a.browserItem(c.Key(path), t, folderDisplayName(path), detail, true, func() { a.browseFolder(path, nil) })
		}
		for _, pair := range a.extraPairs {
			name := folderDisplayName(pair.root.Path)
			a.browserItem(c.Key(pair.root.ID), t, name, driveFolderLabel(name, pair.root.RemoteName), true,
				func() { a.browseFolder(pair.root.Path, pair) })
		}
	})
}

func driveFolderLabel(local, remote string) string {
	if remote == "" || local == remote {
		return "Google Drive"
	}
	return "Google Drive / " + remote
}

func (a *app) folderContents(c *ui.Context, t palette) {
	b := &a.browser
	actionRow(c, t, func() {
		if ui.Button(c, "All folders").Clicked() {
			a.closeBrowser()
		}
		if b.root != "" && b.rel != "." && ui.Button(c, "Up one level").Clicked() {
			a.readFolder(filepath.Dir(b.rel))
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
	pageHeader(c, t, title, location)
	actionRow(c, t, func() {
		if ui.Button(c, "Folder settings").Clicked() {
			b.settings = true
		}
		if ui.Button(c, "Refresh").Disabled(b.loading).Clicked() {
			a.readFolder(b.rel)
		}
	})
	if b.loading {
		progressRow(c, t, "Reading folder…")
		return
	}
	if b.err != "" {
		errorBanner(c, t, b.err)
		return
	}
	a.browserToolbar(c, t, fmt.Sprintf("%d %s", len(b.entries), plural(len(b.entries), "item", "items")))
	if len(b.entries) == 0 {
		emptyState(c, t, "This folder is empty", "Add files using your file manager, then select Refresh to see them here.")
		return
	}
	start := b.page * folderPageSize
	end := min(start+folderPageSize, len(b.entries))
	a.browserItems(c, t, false, func() {
		for _, entry := range b.entries[start:end] {
			detail := "File"
			var open func()
			if entry.dir {
				detail = "Folder"
				open = func() { a.readFolder(filepath.Join(b.rel, entry.name)) }
			} else if ext := filepath.Ext(entry.name); len(ext) > 1 && len(ext) <= 7 && ext != entry.name {
				detail = strings.ToUpper(ext[1:]) + " file"
			}
			a.browserItem(c.Key(entry.name), t, entry.name, detail, entry.dir, open)
		}
	})
	if len(b.entries) > folderPageSize {
		actionRow(c, t, func() {
			if ui.Button(c, "Previous").Disabled(start == 0).Clicked() {
				b.page--
			}
			helperText(c, t, fmt.Sprintf("%d–%d of %d", start+1, end, len(b.entries)))
			if ui.Button(c, "Next").Disabled(end == len(b.entries)).Clicked() {
				b.page++
			}
		})
	}
}

func (a *app) browserToolbar(c *ui.Context, t palette, label string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.gapS).Children(func() {
		sectionTitle(c, t, label)
		ui.Spacer(c)
		ui.Row(c).Padding(3).Gap(3).Border(1, t.border).Radius(t.radius).Background(t.card).Children(func() {
			grid := !a.browser.list
			if viewModeButton(c.Key("grid"), t, gridIcon, "Grid view", grid) {
				a.browser.list = false
			}
			if viewModeButton(c.Key("list"), t, listIcon, "List view", !grid) {
				a.browser.list = true
			}
		})
	})
}

func (a *app) browserItems(c *ui.Context, t palette, library bool, children func()) {
	if a.browser.list {
		listCard(c, t, func() { ui.Column(c.Key("list-items")).FillWidth().Padding(4).Gap(2).Children(children) })
	} else {
		w, _ := c.Size()
		tileWidth := float32(170)
		if library {
			tileWidth = 220
		}
		columns := max(2, min(6, int((w-244)/tileWidth)))
		ui.Grid(c.Key("grid-items")).Columns(columns).FillWidth().Gap(t.gapM).Children(children)
	}
}

func (a *app) browserItem(c *ui.Context, t palette, name, detail string, folder bool, open func()) {
	list := a.browser.list
	var row ui.Element
	if open != nil {
		row = ui.ButtonBase(c).Role(ui.RoleButton).Label(name).FocusRing(true).FocusRingColor(t.focus)
	} else {
		row = ui.Box(c)
	}
	row.FillWidth().MinWidth(0).Radius(t.radius).Padding(12).Gap(t.gapS).Tooltip(name)
	if list {
		row.Row().Padding(8, 12).AlignItems(ui.Center).Justify(ui.Start)
	} else {
		row.Column().MinHeight(124).AlignItems(ui.Start).Justify(ui.Center).Border(1, t.border)
	}
	if open != nil && row.Hovered() {
		row.Background(t.accentSoft)
	} else {
		row.Background(t.card)
	}
	row.Children(func() {
		icon, size := fileGlyph, float32(40)
		if folder {
			icon = folderGlyph
		}
		if list {
			size = 26
		}
		ui.Image(c, icon).Size(size, size).Shrink(0)
		label := ui.Text(c, name).FontSize(t.body).Bold().TextColor(t.ink).MinWidth(0).Ellipsis("…")
		meta := ui.Text(c, detail).FontSize(t.micro).TextColor(t.muted).MinWidth(0).SingleLine().Ellipsis("…")
		if list {
			label.Grow(1).SingleLine()
			meta.Width(160)
		} else {
			label.FillWidth().Wrap().MaxLines(2)
			meta.FillWidth()
		}
	})
	if open != nil && row.Clicked() {
		open()
	}
}

func (a *app) folderSettings(c *ui.Context, t palette) {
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
	ui.Column(c).Width(460).Gap(t.gapM).Children(func() {
		modalHeader(c, t, "Folder settings", folderDisplayName(path))
		ui.Row(c).AlignItems(ui.Center).Gap(t.gapS).Children(func() {
			statusPill(c, t, tone, status)
			if linked {
				helperText(c, t, "Google Drive / "+remoteName)
			}
		})
		if linked {
			if !a.manualPreview && directionPicker(c, t, &direction, a.folder.busy() || a.folder.open) {
				a.changeDirection(direction, pair)
			}
		}
		if a.directionErr != "" {
			errorBanner(c, t, a.directionErr)
		}
		if a.openFolderErr != "" {
			errorBanner(c, t, a.openFolderErr)
		}
		actionRow(c, t, func() {
			if ui.Button(c, "Open in file manager").Clicked() {
				go a.openLocalFolder(path)
			}
			if linked && ui.Button(c, "Open in Drive").Clicked() {
				c.OpenURL("https://drive.google.com/drive/folders/" + url.PathEscape(remoteID))
			}
			if ui.Button(c, "Folder history").Clicked() {
				b.settings = false
				a.showPairHistory(pair)
			}
		})
		actionRow(c, t, func() {
			if linked && ui.Button(c, "Review changes").Disabled(a.folder.busy() || a.folder.open).Clicked() {
				b.settings = false
				if pair != nil {
					a.reviewExtraPair(pair)
				} else {
					a.openManualReview()
				}
			}
			if pair == nil && a.status == statusConnected && ui.Button(c, "Change folder").Disabled(a.folder.busy()).Clicked() {
				a.closeBrowser()
				a.chooseLocalFolder()
			}
			if ui.Button(c, "Done").Clicked() {
				b.settings = false
			}
		})
	})
}
