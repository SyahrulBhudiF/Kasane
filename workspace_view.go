package main

import (
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type appScreen uint8

const (
	screenOverview appScreen = iota
	screenFolders
	screenActivity
	screenHistory
	screenSettings
)

var navigation = [...]struct {
	screen appScreen
	label  string
	icon   lineIcon
}{
	{screenOverview, "Overview", homeIcon},
	{screenFolders, "Folders", folderIcon},
	{screenActivity, "Activity", activityIcon},
	{screenHistory, "History", historyIcon},
	{screenSettings, "Settings", settingsIcon},
}

func (a *app) workspace(c *ui.Context, t palette) {
	ui.Column(c).Fill().Background(t.bg).Children(func() {
		ui.Row(c).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.sidebar(c, t)
			pageKey := c.Key(a.screen)
			if a.screen == screenFolders {
				pageKey = pageKey.Key(a.browser.root).Key(a.browser.rel).Key(a.browser.page)
			}
			page := ui.Scroll(pageKey).Grow(1).MinWidth(0)
			if a.screen == screenHistory {
				a.trackHistory(page)
			}
			page.Children(func() {
				ui.Column(c).FillWidth().Padding(t.pagePaddingY, t.pagePaddingX).Gap(t.gapL).Children(func() {
					switch a.screen {
					case screenFolders:
						a.foldersScreen(c, t)
					case screenActivity:
						pageHeader(c, t, "Activity", "Transfers and changes in this Kasane session.")
						a.pendingCard(c, t)
						a.activityList(c, t, len(a.activities))
					case screenHistory:
						a.historyScreen(c, t)
					case screenSettings:
						a.settingsScreen(c, t)
					default:
						a.overview(c, t)
					}
				})
			})
		})
		divider(c, t)
		ui.Row(c).FillWidth().Padding(6, 16).Gap(t.gapS).AlignItems(ui.Center).Children(func() {
			drawIcon(c, cloudIcon)
			ui.Text(c, "Google Drive").FontSize(t.micro).TextColor(t.ink)
			statusPill(c, t, a.storageTone(), a.storageStatus())
			if a.status == statusConnected && a.synced.path != "" {
				ui.Spacer(c)
				tone, label := a.folderStatus()
				statusPill(c, t, tone, label)
			}
		})
	})
}

func (a *app) sidebar(c *ui.Context, t palette) {
	w, _ := c.Size()
	width := float32(184)
	if w < 840 {
		width = 152
	}
	ui.Column(c).Width(width).Shrink(0).Background(t.sidebar).Padding(20, 12).Gap(t.gapL).Children(func() {
		ui.Row(c).Gap(t.gapS).AlignItems(ui.Center).Children(func() {
			ui.Image(c, brandMark).Size(36, 36).Shrink(0)
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "Kasane").FontSize(20).Bold().TextColor(t.ink)
				ui.Text(c, "重ね").FontSize(t.micro).TextColor(t.muted)
			})
		})
		ui.Column(c).Gap(4).Children(func() {
			for _, item := range navigation {
				if sidebarItem(c.Key(item.screen), t, item.icon, item.label, a.screen == item.screen) {
					a.navigate(item.screen)
				}
			}
		})
	})
}

func (a *app) navigate(target appScreen) {
	if a.screen == target {
		return
	}
	a.screen = target
	if target == screenSettings {
		a.checkForUpdates()
	}
	if target == screenHistory {
		a.loadHistory()
	}
}

func (a *app) onboarding(c *ui.Context, t palette) {
	pageHeader(c, t, "Welcome to Kasane", "A place for every file.")
	listCard(c, t, func() {
		ui.Row(c).FillWidth().Padding(24).Gap(t.gapL).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.gapM).Children(func() {
				sectionTitle(c, t, "Set up your first folder")
				ui.Text(c, "Sign in with Google, then choose a folder. Add photos or files to that folder and Kasane will sync them for you.").
					FontSize(t.body).TextColor(t.muted).Wrap()
				if ui.PrimaryButton(c, "Connect Google Drive").AlignSelf(ui.Start).Clicked() {
					a.openConnect()
				}
			})
			w, _ := c.Size()
			if w >= 840 {
				ui.Image(c, landscape).Size(232, 130).Shrink(0)
			}
		})
	})
}

func (a *app) folderStatus() (statusTone, string) {
	if a.status != statusConnected {
		return a.storageTone(), a.storageStatus()
	}
	switch {
	case a.paused:
		return toneWarning, "Paused"
	case a.folder.progress.Paused || a.pending.Paused:
		return toneWarning, "Paused"
	case a.synced.disabled:
		return toneNeutral, "Sync off"
	case a.folder.applying:
		return toneNeutral, "Transferring"
	case a.pending.Blocked > 0 || a.pending.Err != "" || a.auto.phase == autoSyncAttention:
		return toneDanger, "Needs attention"
	case a.auto.phase == autoSyncOffline:
		return toneWarning, "Waiting to sync"
	case a.pending.Count > 0:
		return toneWarning, "Transfers pending"
	case a.synced.pairID != "" && !a.matchesDriveFolder():
		return toneWarning, "Choose folder again"
	case a.auto.phase == autoSyncUpToDate:
		return toneSuccess, "Up to date"
	case a.auto.running:
		return toneNeutral, "Checking files…"
	default:
		return toneNeutral, "Idle"
	}
}

func (a *app) foldersScreen(c *ui.Context, t palette) {
	if a.browser.root != "" {
		a.folderContents(c, t)
	} else {
		a.folderLibrary(c, t)
	}
}

func (a *app) drivePairID() string {
	c := &a.drivePair
	if c.id != "" && c.provider == a.cfg.Provider && c.rootID == a.cfg.RootID && c.path == a.synced.path {
		return c.id
	}
	id := syncPairID(a.cfg.Provider, a.cfg.RootID, a.synced.path)
	*c = pairIDCache{provider: a.cfg.Provider, rootID: a.cfg.RootID, path: a.synced.path, id: id}
	return id
}

func (a *app) matchesDriveFolder() bool {
	return a.status == statusConnected && a.synced.pairID != "" && a.synced.pairID == a.drivePairID()
}

func (a *app) openFolderButton(c *ui.Context) {
	if ui.PrimaryButton(c, "Open folder").Clicked() {
		a.browseFolder(a.synced.path, nil)
	}
}

func (a *app) openLocalFolder(path string) {
	err := mygo.Shell.OpenPath(path)
	a.publish(func() {
		a.openFolderErr = ""
		if err != nil {
			a.openFolderErr = "Couldn’t open this folder. Check that it still exists and try again."
		}
	})
}

func folderDisplayName(path string) string {
	if name := filepath.Base(path); name != "." && name != string(filepath.Separator) {
		return name
	}
	return "Your folder"
}

func (a *app) settingsScreen(c *ui.Context, t palette) {
	pageHeader(c, t, "Settings", "Manage your Google Drive connection and app information.")
	sectionTitle(c, t, "Account")
	a.storageCard(c, t)
	sectionTitle(c, t, "Appearance")
	listCard(c, t, func() {
		listRow(c, t, func() {
			helperText(c, t, "Choose how Kasane looks. System follows your desktop.")
			before := a.theme
			ui.RadioGroup(c, func() {
				ui.Radio(c, &a.theme, "system", "System")
				ui.Radio(c, &a.theme, "light", "Light")
				ui.Radio(c, &a.theme, "dark", "Dark")
			})
			if a.theme != before {
				a.setTheme(a.theme)
			}
			if a.themeErr != "" {
				errorBanner(c, t, a.themeErr)
			}
		})
	})
	sectionTitle(c, t, "Synchronization")
	listCard(c, t, func() {
		listRow(c, t, func() {
			if a.tray != nil {
				helperText(c, t, "Use the Kasane tray icon to reopen the window, sync now, pause, or quit.")
			} else {
				helperText(c, t, "The tray is unavailable on this desktop. Keep Kasane running to sync files.")
			}
			actionRow(c, t, func() {
				if ui.Button(c, "Sync now").Disabled(a.paused || !a.matchesDriveFolder()).Clicked() {
					a.syncNow()
				}
				if ui.Button(c, a.pauseLabel()).Disabled(!a.matchesDriveFolder() || a.folder.busy()).Clicked() {
					go a.publish(a.toggleSyncPaused)
				}
				if a.tray != nil && ui.Button(c, "Hide to tray").Clicked() {
					a.win.Hide()
				}
			})
		})
	})
	a.updateSettings(c, t)
	sectionTitle(c, t, "Diagnostics")
	listCard(c, t, func() {
		listRow(c, t, func() {
			helperText(c, t, "Copy a support summary without file contents or Google credentials.")
			actionRow(c, t, func() {
				if ui.Button(c, "Copy diagnostics").Clicked() {
					c.WriteClipboard(a.diagnostics())
				}
				if ui.Button(c, "Download log").Clicked() {
					a.downloadLog()
				}
			})
			if a.logNotice != "" {
				helperText(c, t, a.logNotice)
			}
			if a.logErr != "" {
				errorBanner(c, t, a.logErr)
			}
		})
	})
}
