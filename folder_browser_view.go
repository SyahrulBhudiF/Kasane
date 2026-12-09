package main

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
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
			a.browserItem(t, folderEntry{name: folderDisplayName(path), detail: detail, dir: true}, func() {
				a.browseFolder(path, nil)
			})
		}
		for _, pair := range a.extraPairs {
			pair := pair
			name := folderDisplayName(pair.root.Path)
			a.browserItem(t, folderEntry{name: name, detail: driveFolderLabel(name, pair.root.RemoteName), dir: true}, func() {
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
	visible, ok := a.folderContentsHeader(t)
	if !ok {
		return
	}
	a.folderContentsBody(t, visible, a.preview.open)
}

func (a *app) folderContentsHeader(t palette) ([]folderEntry, bool) {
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
		return nil, false
	}
	name := folderDisplayName(b.root)
	title, location := name, "Files on this device"
	if b.rel != "." {
		title = filepath.Base(b.rel)
		location = name + "  ›  " + strings.Join(strings.Split(filepath.ToSlash(b.rel), "/"), "  ›  ")
	}
	pageHeader(t, title, location)
	a.browserSearchBar(t)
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
		return nil, false
	}
	if b.adding {
		progressRow(t, "Adding files…")
	}
	if b.addErr != "" {
		errorBanner(t, b.addErr)
	}
	visible := a.visibleEntries()
	label := fmt.Sprintf("%d %s", len(visible), plural(len(visible), "item", "items"))
	if len(visible) != len(b.entries) {
		label = fmt.Sprintf("%d of %d items", len(visible), len(b.entries))
	}
	a.browserToolbar(t, label)
	return visible, true
}

func (a *app) folderContentsBody(t palette, visible []folderEntry, withPreview bool) {
	b := &a.browser
	showHint := len(b.entries) > 0 && len(visible) > 0
	if showHint {
		helperText(t, "Drop files here to add them to this folder.")
	}
	content := func() {
		if len(b.entries) == 0 {
			a.dropCard(t)
			return
		}
		if len(visible) == 0 {
			helperText(t, "No files match this search.")
			ui.Button("Clear filters").OnClick(func() {
				b.resetFilters()
				a.postSyncUI()
			})
			return
		}
		start := b.page * folderPageSize
		end := min(start+folderPageSize, len(visible))
		a.folderDropZone(t, func() {
			ui.Show(a.ui.dragOver, func() { a.dropCard(t) })
			a.browserItems(t, false, func() {
				for _, entry := range visible[start:end] {
					entry := entry
					a.browserItem(t, entry, func() {
						if entry.dir {
							a.readFolder(filepath.Join(b.rel, entry.name))
						} else {
							a.openFilePreview(entry.name)
						}
					})
				}
			})
			if len(visible) > folderPageSize {
				actionRow(t, func() {
					ui.Button("Previous").Disabled(start == 0).OnClick(func() {
						b.page--
						a.postSyncUI()
					})
					helperText(t, fmt.Sprintf("%d–%d of %d", start+1, end, len(visible)))
					ui.Button("Next").Disabled(end == len(visible)).OnClick(func() {
						b.page++
						a.postSyncUI()
					})
				})
			}
		})
	}
	if !withPreview {
		content()
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(t.gapL)).Children(func() {
		ui.Box().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(sidePreviewHeight()), s.Padding(t.gapM),
			s.Background(t.card), s.Radius(t.radius), s.BorderWidth(1), s.BorderColor(t.border)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(t.gapM)).Children(content)
		})
		a.filePreviewPanel(t)
	})
}

func (a *app) browserSearchBar(t palette) {
	b := &a.browser
	if b.querySig == nil {
		b.querySig = ui.NewSignal("")
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(t.gapS), s.Align(s.Center)).Children(func() {
		ui.TextInput(b.querySig).Label("Search files").Style(s.Grow(1)).OnChange(func() {
			b.query = b.querySig.Get()
			b.page = 0
			a.postSyncUI()
		})
		ui.PopoverMenuButton(filterName("Kind", b.kind != "", kindLabel(b.kind)), func(m *ui.Menu) {
			m.Item("Any kind").Checked(b.kind == "").OnClick(func() {
				b.kind, b.page = "", 0
				a.postSyncUI()
			})
			for _, kind := range []string{"image", "video", "audio", "document", "archive", "other"} {
				kind := kind
				m.Item(kindLabel(kind)).Checked(b.kind == kind).OnClick(func() {
					b.kind, b.page = kind, 0
					a.postSyncUI()
				})
			}
		})
		extensions := folderExtensions(b.entries)
		ui.PopoverMenuButton(filterName("Extension", len(b.exts) > 0, strings.Join(b.exts, ", ")), func(m *ui.Menu) {
			m.Item("Any extension").Checked(len(b.exts) == 0).OnClick(func() {
				b.exts, b.page = nil, 0
				a.postSyncUI()
			})
			for _, ext := range extensions {
				ext := ext
				m.Item("." + ext).Checked(slices.Contains(b.exts, ext)).OnClick(func() {
					if slices.Contains(b.exts, ext) {
						b.exts = slices.DeleteFunc(b.exts, func(value string) bool { return value == ext })
					} else {
						b.exts = append(b.exts, ext)
					}
					b.page = 0
					a.postSyncUI()
				})
			}
		})
		ui.PopoverMenuButton(filterName("Size", b.size != "", sizeLabel(b.size)), func(m *ui.Menu) {
			for _, option := range []struct{ value, label string }{
				{"", "Any size"}, {"small", "Under 1 MB"}, {"medium", "1–100 MB"}, {"large", "Over 100 MB"},
			} {
				option := option
				m.Item(option.label).Checked(b.size == option.value).OnClick(func() {
					b.size, b.page = option.value, 0
					a.postSyncUI()
				})
			}
		})
		ui.PopoverMenuButton(filterName("Modified", b.modified != "", modifiedLabel(b.modified)), func(m *ui.Menu) {
			for _, option := range []struct{ value, label string }{
				{"", "Any time"}, {"today", "Today"}, {"week", "Last 7 days"}, {"month", "Last 30 days"}, {"year", "This year"},
			} {
				option := option
				m.Item(option.label).Checked(b.modified == option.value).OnClick(func() {
					b.modified, b.page = option.value, 0
					a.postSyncUI()
				})
			}
		})
		if b.query != "" || b.kind != "" || len(b.exts) > 0 || b.size != "" || b.modified != "" {
			ui.Button("Clear").OnClick(func() {
				b.resetFilters()
				a.postSyncUI()
			})
		}
	})
}

func filterName(label string, active bool, detail string) string {
	if active && detail != "" {
		return label + ": " + detail
	}
	return label
}

func sizeLabel(value string) string {
	switch value {
	case "small":
		return "Under 1 MB"
	case "medium":
		return "1–100 MB"
	case "large":
		return "Over 100 MB"
	default:
		return ""
	}
}

func modifiedLabel(value string) string {
	switch value {
	case "today":
		return "Today"
	case "week":
		return "Last 7 days"
	case "month":
		return "Last 30 days"
	case "year":
		return "This year"
	default:
		return ""
	}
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
			w := c.Size().Peek().Width
			if a.preview.open {
				w -= sidePreviewWidth() + 32
			}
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

func (a *app) browserItem(t palette, entry folderEntry, onClick func()) {
	name, detail, folder := entry.name, entry.detail, entry.dir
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
		thumbnail := false
		if !list && !folder {
			path := filepath.Join(a.browser.root, a.browser.rel, name)
			if bitmap := a.thumbnailFor(path, entry.ext, entry.modTime); bitmap != nil {
				ui.Image(bitmap).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(96), s.Radius(t.radius))
				thumbnail = true
			}
		}
		if !thumbnail {
			ui.Image(icon).Style(s.Width(size), s.Height(size), s.NoShrink(true))
		}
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
		include, exclude := a.synced.include, a.synced.exclude
		if pair != nil {
			include = strings.Join(pair.root.Rules.Include, "\n")
			exclude = strings.Join(pair.root.Rules.Exclude, "\n")
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text("Files to sync").Style(s.FontSize(t.body), s.FontWeight(s.Bold), s.TextColor(t.ink))
			helperText(t, rulesSummary(include, exclude))
			ui.Button("Change files to sync").Style(s.Width(s.Fill)).Disabled(a.folder.busy()).OnClick(func() {
				b.settings = false
				a.folder = folderSetup{setup: true, pair: pair, path: path, include: include, exclude: exclude,
					skipSig: ui.NewSignal(include != "" || exclude != "")}
				a.folder.open = true
				a.postSyncUI()
			})
		})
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
				ui.Button("Check files").Style(s.Width(s.Fill)).Disabled(!a.canReviewChanges(pair)).OnClick(func() {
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

func rulesSummary(include, exclude string) string {
	if strings.TrimSpace(include) != "" {
		return "An older “only these files” filter is active. Open it to sync everything."
	}
	rules := ruleLines(exclude)
	switch len(rules) {
	case 0:
		return "Everything in this folder syncs."
	case 1:
		label := rules[0]
		if path, ok := ksync.LiteralPath(label); ok {
			label = path
		}
		return "Skipping " + label + "."
	default:
		return fmt.Sprintf("Skipping %d items.", len(rules))
	}
}
