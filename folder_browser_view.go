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

type folderAccountGroup struct {
	id      string
	label   string
	account *driveAccount
}

func (a *app) folderAccountGroups() []folderAccountGroup {
	seen := make(map[string]bool)
	var groups []folderAccountGroup
	for _, acct := range a.manager.list() {
		groups = append(groups, folderAccountGroup{id: acct.cfg.ID, label: a.accountLabel(acct.cfg.ID), account: acct})
		seen[acct.cfg.ID] = true
	}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		groups = append(groups, folderAccountGroup{id: id, label: "Disconnected account"})
	}
	if a.synced.path != "" {
		id := a.synced.accountID
		if id == "" {
			if primary := a.primaryAccount(); primary != nil {
				id = primary.cfg.ID
			}
		}
		add(id)
	}
	for _, pair := range a.extraPairs {
		id := pair.root.AccountID
		if id == "" {
			if primary := a.primaryAccount(); primary != nil {
				id = primary.cfg.ID
			}
		}
		add(id)
	}
	labelCounts := make(map[string]int, len(groups))
	for _, g := range groups {
		labelCounts[g.label]++
	}
	labelIndex := make(map[string]int, len(groups))
	for i := range groups {
		if labelCounts[groups[i].label] > 1 {
			labelIndex[groups[i].label]++
			groups[i].label = fmt.Sprintf("%s (%d)", groups[i].label, labelIndex[groups[i].label])
		}
	}
	return groups
}

type folderLibraryGroup struct {
	group   folderAccountGroup
	entries []folderEntry
}

// folderLibraryGroups builds the account groups and their folder entries in
// one pass. Selected accounts' entries reach the virtualized grid/list.
func (a *app) folderLibraryGroups() []folderLibraryGroup {
	groups := a.folderAccountGroups()
	byAccount := make(map[string][]folderEntry, len(groups))
	if a.synced.path != "" {
		primaryID := a.synced.accountID
		if primaryID == "" {
			if primary := a.primaryAccount(); primary != nil {
				primaryID = primary.cfg.ID
			}
		}
		name := folderDisplayName(a.synced.path)
		detail := "On this device"
		if acct, ok := a.accountForPrimaryFolder(); ok {
			detail = a.folderAccountDetail(acct.cfg.ID, name, acct.cfg.RootName)
		} else if a.showAccountAttribution() && primaryID != "" {
			detail = a.accountLabel(primaryID)
		}
		byAccount[primaryID] = append(byAccount[primaryID], folderEntry{name: name, path: a.synced.path, detail: detail, dir: true})
	}
	for _, pair := range a.extraPairs {
		pairID := pair.root.AccountID
		if pairID == "" {
			if primary := a.primaryAccount(); primary != nil {
				pairID = primary.cfg.ID
			}
		}
		name := folderDisplayName(pair.root.Path)
		byAccount[pairID] = append(byAccount[pairID], folderEntry{name: name, path: pair.root.Path, detail: a.folderAccountDetail(pair.root.AccountID, name, pair.root.RemoteName), dir: true})
	}
	out := make([]folderLibraryGroup, len(groups))
	for i, g := range groups {
		out[i] = folderLibraryGroup{group: g, entries: byAccount[g.id]}
	}
	return out
}

func selectedFolderGroups(groups []folderLibraryGroup, selected []string) []folderLibraryGroup {
	if len(selected) == 0 {
		return groups
	}
	wanted := make(map[string]bool, len(selected))
	for _, label := range selected {
		wanted[label] = true
	}
	out := make([]folderLibraryGroup, 0, len(groups))
	for _, g := range groups {
		if wanted[g.group.label] {
			out = append(out, g)
		}
	}
	return out
}

func (a *app) addFolderAccountFor(groups []folderLibraryGroup) string {
	for _, g := range groups {
		if acct := a.accountByID(g.group.id); acct != nil && a.accountStatus(acct) == statusConnected {
			return acct.cfg.ID
		}
	}
	if len(groups) > 0 {
		return groups[0].group.id
	}
	return a.preferredExtraAccountID()
}

func (a *app) folderLibraryKey() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%t|%t|%t|", a.addPair.busy, a.addPair.open, a.folder.busy() || a.folder.open)
	for _, acct := range a.manager.list() {
		fmt.Fprintf(&b, "a:%s:%s:%d;", acct.cfg.ID, a.accountLabel(acct.cfg.ID), a.accountStatus(acct))
	}
	fmt.Fprintf(&b, "s:%s:%s:%s:%s;", a.synced.path, a.synced.pairID, a.synced.accountID, a.synced.remoteID)
	for _, pair := range a.extraPairs {
		fmt.Fprintf(&b, "p:%s:%s:%s:%s:%s;", pair.root.Path, pair.root.ID, pair.root.AccountID, pair.root.RemoteID, pair.root.RemoteName)
	}
	return b.String()
}

func (a *app) folderLibrary(t palette) {
	pageHeader(t, "Folders", "Open a synced folder to see the files on this device.")
	groups := a.folderLibraryGroups()
	if a.synced.path == "" && len(a.extraPairs) == 0 {
		if a.hasConnectedAccount() {
			a.folderCard(t)
		} else {
			emptyState(t, "No synced folders yet", "Connect Google Drive on Overview to choose your first folder.")
		}
		return
	}
	if len(groups) > 1 {
		labels := make([]string, len(groups))
		for i, g := range groups {
			labels[i] = g.group.label
		}
		c := ui.Current()
		ui.DynamicOn(func() bool { return c.Size().Get().Width >= 940 }, func(sideBySide bool) {
			field := func(grow bool) {
				field := ui.TokenField(a.ui.folderAccounts, labels)
				field.Label("Google Drive accounts")
				field.Placeholder("Search accounts…")
				if grow {
					field.Style(s.Grow(1), s.MinWidth(0))
				} else {
					field.Style(s.Width(s.Fill), s.MinWidth(0))
				}
			}
			button := func() {
				ui.Dynamic(func() {
					selected := a.ui.folderAccounts.Get()
					visible := selectedFolderGroups(groups, selected)
					a.addFolderButtonFor(a.addFolderAccountFor(visible))
				})
			}
			if sideBySide {
				ui.Row().Style(s.Width(s.Fill), s.Gap(t.gapS), s.Align(s.Center)).Children(func() {
					field(true)
					button()
				})
			} else {
				ui.Column().Style(s.Width(s.Fill), s.Gap(t.gapS)).Children(func() {
					field(false)
					button()
				})
			}
		})
	} else if a.matchesDriveFolder() {
		a.addFolderButtonFor(a.addFolderAccountFor(groups))
	}
	ui.Dynamic(func() {
		selected := a.ui.folderAccounts.Get()
		visible := selectedFolderGroups(groups, selected)
		defaultAccount := a.addFolderAccountFor(visible)
		if acct := a.accountByID(defaultAccount); acct == nil {
			if len(groups) > 1 || a.matchesDriveFolder() {
				helperText(t, "Choose a connected account to add a folder.")
			}
		} else if a.accountStatus(acct) != statusConnected {
			helperText(t, "Reconnect "+a.accountLabel(acct.cfg.ID)+" to add a folder.")
		}
		var entries []folderEntry
		for _, g := range visible {
			entries = append(entries, g.entries...)
		}
		toolbar := "Synced folders"
		if len(selected) > 0 {
			toolbar = fmt.Sprintf("Synced folders · %d of %d accounts", len(visible), len(groups))
		}
		a.browserToolbar(t, toolbar)
		if len(entries) == 0 {
			emptyState(t, "No folders to show", "Select another Google Drive account or clear the filter to see synced folders.")
			return
		}
		a.browserVirtualItems(t, entries, true, func(entry folderEntry) {
			if entry.path == a.synced.path {
				a.browseFolder(entry.path, nil)
				return
			}
			for _, pair := range a.extraPairs {
				if entry.path == pair.root.Path {
					a.browseFolder(entry.path, pair)
					return
				}
			}
		})
	})
}

func driveFolderLabel(local, remote string) string {
	if remote == "" || local == remote {
		return "Google Drive"
	}
	return "Google Drive / " + remote
}

func (a *app) folderContents(t palette) {
	c := ui.Current()
	ui.DynamicOn(func() bool {
		a.ui.page.Get()
		return a.preview.open && c.Size().Get().Width < 900
	}, func(immersive bool) {
		if !immersive {
			ui.Dynamic(func() {
				a.ui.page.Get()
				a.folderContentsHeader(t)
			})
			a.browserSearchBar(t)
		}
		ui.Dynamic(func() {
			a.ui.page.Get()
			b := &a.browser
			if b.loading {
				helperText(t, "Reading folder…")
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
			if immersive {
				return
			}
			visible := a.visibleEntries()
			label := fmt.Sprintf("%d %s", len(visible), plural(len(visible), "item", "items"))
			if len(visible) != len(b.entries) {
				label = fmt.Sprintf("%d of %d items", len(visible), len(b.entries))
			}
			a.browserToolbar(t, label)
		})
		a.folderContentsBody(t)
	})
}

func (a *app) folderContentsHeader(t palette) {
	b := &a.browser
	ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
		ui.Button("All folders").OnClick(func() {
			a.closeBrowser()
			a.postSyncUI()
		})
		if b.root != "" && b.rel != "." {
			ui.Button("Up").Label("Up one level").Tooltip("Up one level").OnClick(func() {
				a.readFolder(filepath.Dir(b.rel))
			})
		}
		ui.Spacer()
		ui.Button("Refresh").Disabled(b.loading).OnClick(func() { a.readFolder(b.rel) })
		ui.Button("Folder settings").OnClick(func() {
			b.settings = true
			a.postSyncUI()
		})
		ui.PrimaryButton("Add file here").Disabled(b.adding).OnClick(func() { a.chooseFilesToAdd() })
	})
	name := folderDisplayName(b.root)
	title, location := name, "Files on this device"
	if b.rel != "." {
		title = filepath.Base(b.rel)
		location = name + "  ›  " + strings.Join(strings.Split(filepath.ToSlash(b.rel), "/"), "  ›  ")
	}
	pageHeader(t, title, location)
}

func (a *app) folderContentsBody(t palette) {
	b := &a.browser
	c := ui.Current()
	type folderBodyKey struct {
		wide, preview bool
	}
	ui.DynamicOn(func() folderBodyKey {
		a.ui.page.Get()
		return folderBodyKey{wide: c.Size().Get().Width >= 900, preview: a.preview.open}
	}, func(key folderBodyKey) {
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Stretch), s.Gap(t.gapM)).Children(func() {
			if !key.wide && key.preview {
				a.filePreviewPanelDynamic(t, false)
				return
			}
			ui.Dynamic(func() {
				a.ui.page.Get()
				if b.err != "" {
					return
				}
				visible := a.visibleEntries()
				a.folderDropZone(t, func() {
					switch {
					case len(b.entries) == 0:
						a.dropCard(t)
					case len(visible) == 0:
						helperText(t, "No files match your search or filters.")
					default:
						a.browserVirtualItems(t, visible, false, func(entry folderEntry) {
							if entry.dir {
								a.readFolder(filepath.Join(b.rel, entry.name))
							} else {
								a.openFilePreview(entry.name)
							}
						})
					}
				})
			})
			if key.wide && key.preview {
				ui.Box().Style(s.Width(1), s.NoShrink(true), s.Background(t.border))
				a.filePreviewPanelDynamic(t, true)
			}
		})
	})
}

func (a *app) browserSearchBar(t palette) {
	b := &a.browser
	if b.querySig == nil {
		b.querySig = ui.NewSignal("")
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(t.gapS), s.Align(s.Center)).Children(func() {
		ui.TextInput(b.querySig).Placeholder("Search files").Label("Search files").Style(s.Grow(1), s.MinWidth(0)).OnChange(func() {
			b.query = b.querySig.Get()
			b.resetScroll()
			a.postSyncUI()
		})
		ui.DynamicOn(func() string { a.ui.page.Get(); return filterName("Kind", b.kind != "", kindLabel(b.kind)) }, func(label string) {
			ui.PopoverMenuButton(label, func(m *ui.Menu) {
				m.Item("Any kind").Checked(b.kind == "").OnClick(func() {
					b.kind = ""
					b.resetScroll()
					a.postSyncUI()
				})
				for _, kind := range []string{"image", "video", "audio", "document", "archive", "other"} {
					kind := kind
					m.Item(kindLabel(kind)).Checked(b.kind == kind).OnClick(func() {
						b.kind = kind
						b.resetScroll()
						a.postSyncUI()
					})
				}
			})
		})
		ui.DynamicOn(func() string {
			a.ui.page.Get()
			extLabel := ""
			if len(b.exts) == 1 {
				extLabel = "." + b.exts[0]
			} else if len(b.exts) > 1 {
				extLabel = fmt.Sprintf("%d types", len(b.exts))
			}
			return filterName("Extension", len(b.exts) > 0, extLabel)
		}, func(label string) {
			ui.PopoverMenuButton(label, func(m *ui.Menu) {
				m.Item("Any extension").Checked(len(b.exts) == 0).OnClick(func() {
					b.exts = nil
					b.resetScroll()
					a.postSyncUI()
				})
				for _, ext := range folderExtensions(b.entries) {
					ext := ext
					m.Item("." + ext).Checked(slices.Contains(b.exts, ext)).OnClick(func() {
						if slices.Contains(b.exts, ext) {
							b.exts = slices.DeleteFunc(b.exts, func(value string) bool { return value == ext })
						} else {
							b.exts = append(b.exts, ext)
						}
						b.resetScroll()
						a.postSyncUI()
					})
				}
			})
		})
		ui.DynamicOn(func() string { a.ui.page.Get(); return filterName("Size", b.size != "", sizeLabel(b.size)) }, func(label string) {
			ui.PopoverMenuButton(label, func(m *ui.Menu) {
				for _, option := range []struct{ value, label string }{
					{"", "Any size"}, {"small", "Under 1 MB"}, {"medium", "1–100 MB"}, {"large", "Over 100 MB"},
				} {
					option := option
					m.Item(option.label).Checked(b.size == option.value).OnClick(func() {
						b.size = option.value
						b.resetScroll()
						a.postSyncUI()
					})
				}
			})
		})
		ui.DynamicOn(func() string {
			a.ui.page.Get()
			return filterName("Modified", b.modified != "", modifiedLabel(b.modified))
		}, func(label string) {
			ui.PopoverMenuButton(label, func(m *ui.Menu) {
				for _, option := range []struct{ value, label string }{
					{"", "Any time"}, {"today", "Today"}, {"week", "Last 7 days"}, {"month", "Last 30 days"}, {"year", "This year"},
				} {
					option := option
					m.Item(option.label).Checked(b.modified == option.value).OnClick(func() {
						b.modified = option.value
						b.resetScroll()
						a.postSyncUI()
					})
				}
			})
		})
	})
}

func filterName(label string, active bool, detail string) string {
	if active && detail != "" {
		return detail
	}
	return label
}

func sizeLabel(value string) string {
	switch value {
	case "small":
		return "< 1 MB"
	case "medium":
		return "1–100 MB"
	case "large":
		return "> 100 MB"
	default:
		return ""
	}
}

func modifiedLabel(value string) string {
	switch value {
	case "today":
		return "Today"
	case "week":
		return "7 days"
	case "month":
		return "30 days"
	case "year":
		return "This year"
	default:
		return ""
	}
}

func (a *app) folderDropZone(t palette, children func()) {
	zone := ui.Column().Key("folder-drop").Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(t.gapM),
		s.Dynamic(func() s.Attr {
			if a.ui.dragOver.Get() {
				return s.Background(t.accentSoft)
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
			s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Radius(t.radius),
			s.Direction(s.Vertical), s.Align(s.Center), s.Justify(s.Center), s.Gap(t.gapS),
			s.Hover(s.Background(t.accentSoft)),
			s.Dynamic(func() s.Attr {
				if a.ui.dragOver.Get() {
					return s.Background(t.accentSoft)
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
		helperText(t, label)
		ui.Spacer()
		b := &a.browser
		if b.root != "" && (b.query != "" || b.kind != "" || len(b.exts) > 0 || b.size != "" || b.modified != "") {
			ui.Button("Clear").OnClick(func() {
				b.resetFilters()
				a.postSyncUI()
			})
		}
		ui.Row().Style(s.Gap(3)).Children(func() {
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

func (a *app) browserVirtualItems(t palette, entries []folderEntry, library bool, onOpen func(folderEntry)) {
	key := func(entry folderEntry) string {
		if library {
			return entry.path
		}
		return entry.name
	}
	style := []s.Attr{s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(0, 12, 0, 0)}
	cell := func(entry folderEntry, _ ui.ListRow) {
		a.browserItem(t, entry, library, func() { onOpen(entry) })
	}
	if a.browser.list {
		if a.browser.listScroll == nil {
			a.browser.listScroll = ui.NewScrollState()
		}
		ui.List(entries, key, cell).Style(style...).RowHeight(44).Label("Files in list").KeepScrollbars(true).TrackScroll(a.browser.listScroll)
		return
	}
	if a.browser.gridScroll == nil {
		a.browser.gridScroll = ui.NewScrollState()
	}
	width := float32(126)
	if library {
		width = 168
	}
	ui.GridView(entries, key, cell).CellSize(width, 132).Style(append(style, s.Gap(t.gapS))...).Label("Files in grid").KeepScrollbars(true).TrackScroll(a.browser.gridScroll)
}

func (a *app) acceptFileDrops(el ui.Element) {
	el.OnFileDragOver(func(over bool) { a.ui.dragOver.Set(over) })
	el.OnFileDrop(func(files []string) {
		a.ui.dragOver.Set(false)
		a.addFilesToFolder(files)
	})
}

func (a *app) browserItem(t palette, entry folderEntry, library bool, onClick func()) {
	name, detail, folder := entry.name, entry.detail, entry.dir
	list := a.browser.list
	row := ui.ButtonBase().Role(ui.RoleButton).Label(name).FocusRing(true).FocusRingColor(t.focus)
	style := []s.Attr{
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Radius(t.radius), s.Padding(6), s.Gap(4),
		s.Hover(s.Background(t.accentSoft)),
	}
	if list {
		style = append(style, s.Direction(s.Horizontal), s.Padding(0, 8), s.Gap(t.gapS), s.Align(s.Center), s.Justify(s.Start))
	} else {
		style = append(style, s.Direction(s.Vertical), s.Align(s.Center), s.Justify(s.Start))
	}
	if !library && a.preview.open && a.preview.name == name {
		style = append(style, s.Background(t.accentSoft))
	}
	row.Style(style...).Tooltip(name).OnClick(onClick)
	if !library {
		a.acceptFileDrops(row)
	}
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
				ui.Image(bitmap).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(70), s.NoShrink(true), s.Radius(t.radius))
				thumbnail = true
			}
		}
		if !thumbnail {
			height := float32(70)
			if list {
				height = size
			}
			ui.Row().Style(s.Height(height), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Image(icon).Style(s.Width(size), s.Height(size), s.NoShrink(true))
			})
		}
		labelStyle := []s.Attr{s.FontSize(t.body), s.FontWeight(s.Bold), s.TextColor(t.ink), s.MinWidth(0), s.Ellipsis("…")}
		metaStyle := []s.Attr{s.FontSize(t.micro), s.TextColor(t.muted), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")}
		if list {
			labelStyle = append(labelStyle, s.Grow(1), s.SingleLine(true))
			metaStyle = append(metaStyle, s.MaxWidth(s.Percent(40)))
		} else {
			labelStyle = append(labelStyle, s.FontSize(t.small), s.Width(s.Fill), s.SingleLine(true), s.TextAlign(s.Center))
			metaStyle = append(metaStyle, s.Width(s.Fill), s.TextAlign(s.Center))
		}
		ui.Text(name).Style(labelStyle...)
		ui.Text(detail).Tooltip(detail).Style(metaStyle...)
	})
}

type folderSettingsState struct {
	pair                          *folderPair
	path                          string
	linked                        bool
	remoteID, remoteName, account string
	direction                     ksync.Direction
	disabled                      bool
	include, exclude              string
}

func (a *app) folderSettingsState() folderSettingsState {
	b := &a.browser
	pair, path := b.pair, b.root
	linked, remoteID, remoteName, accountID := false, "", "", ""
	direction := a.synced.direction
	disabled := a.synced.disabled
	if a.synced.path == path {
		linked, remoteID, remoteName, accountID = a.matchesDriveFolder(), a.cfg.RootID, a.cfg.RootName, a.synced.accountID
		if acct, ok := a.accountForPrimaryFolder(); ok {
			accountID, remoteName = acct.cfg.ID, acct.cfg.RootName
			if a.synced.remoteID != "" {
				remoteID = a.synced.remoteID
			} else {
				remoteID = acct.cfg.RootID
			}
		}
	}
	if pair != nil {
		linked, remoteID, remoteName, accountID = a.pairConnected(pair), pair.root.RemoteID, pair.root.RemoteName, pair.root.AccountID
		direction = pair.root.Direction
		disabled = pair.root.Disabled
	}
	include, exclude := a.synced.include, a.synced.exclude
	if pair != nil {
		include = strings.Join(pair.root.Rules.Include, "\n")
		exclude = strings.Join(pair.root.Rules.Exclude, "\n")
	}
	return folderSettingsState{
		pair: pair, path: path, linked: linked, remoteID: remoteID, remoteName: remoteName,
		account: accountID, direction: direction, disabled: disabled, include: include, exclude: exclude,
	}
}

func (a *app) folderSettingsStatus(s folderSettingsState) (statusTone, string) {
	if s.pair != nil {
		return a.extraPairStatus(s.pair)
	}
	if a.synced.path == s.path {
		return a.folderStatus()
	}
	return toneNeutral, "On this device"
}

func (a *app) folderSettingsKey() string {
	s := a.folderSettingsState()
	account := ""
	if s.linked {
		account = a.folderAccountDetail(s.account, "", s.remoteName)
	} else if s.account != "" && a.showAccountAttribution() {
		account = a.accountLabel(s.account)
	}
	return fmt.Sprintf("%s|%t|%s|%s|%s|%v|%t|%s|%s|%s|%s|%t|%t|%t|%t|%s|%t|%t|%s",
		s.path, s.linked, s.remoteID, s.remoteName, s.account, s.direction, s.disabled,
		s.include, s.exclude, a.directionErr, a.openFolderErr, a.folder.busy(), a.folder.open,
		a.manualPreview, a.browser.settings, account, a.status == statusConnected,
		a.canReviewChanges(s.pair), a.syncErr)
}

func (a *app) folderSettings(t palette) {
	c := ui.Current()
	b := &a.browser
	state := a.folderSettingsState()
	pair, path := state.pair, state.path
	linked, remoteID, remoteName, accountID := state.linked, state.remoteID, state.remoteName, state.account
	direction, disabled := state.direction, state.disabled
	include, exclude := state.include, state.exclude
	ui.Column().Style(s.Width(460), s.Gap(t.gapM)).Children(func() {
		modalHeader(t, "Folder settings", folderDisplayName(path))
		ui.Row().Style(s.Align(s.Center), s.Gap(t.gapS)).Children(func() {
			ui.DynamicOn(func() string {
				a.ui.page.Get()
				tone, status := a.folderSettingsStatus(state)
				return fmt.Sprintf("%d|%s", tone, status)
			}, func(_ string) {
				tone, status := a.folderSettingsStatus(state)
				statusPill(t, tone, status)
			})
			if linked {
				helperText(t, a.folderAccountDetail(accountID, "", remoteName))
			} else if accountID != "" && a.showAccountAttribution() {
				helperText(t, a.accountLabel(accountID))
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
