package main

import (
	"net/url"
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
			page := ui.Scroll(c.Key(a.screen)).Grow(1).MinWidth(0)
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
			ui.Image(c, mark).Size(36, 36).Shrink(0)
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
	pageHeader(c, t, "Folders", "Choose where to put files and how each folder syncs.")
	if a.matchesDriveFolder() {
		a.addFolderButton(c)
	}
	if a.synced.path == "" {
		if a.status == statusConnected {
			a.folderCard(c, t)
		} else {
			emptyState(c, t, "Synced folders", "Connect Google Drive on Overview to choose your first folder.")
		}
		for _, pair := range a.extraPairs {
			a.extraPairCard(c.Key(pair.root.ID), t, pair, true)
		}
		return
	}
	path := a.synced.path
	linked := a.matchesDriveFolder()
	listCard(c, t, func() {
		listRow(c, t, func() {
			ui.Row(c).FillWidth().Gap(t.gapS).AlignItems(ui.Center).Children(func() {
				drawIcon(c, folderIcon)
				ui.Text(c, folderDisplayName(path)).Grow(1).FontSize(t.sectionSize).Bold().TextColor(t.ink).Wrap()
				tone, label := a.folderStatus()
				statusPill(c, t, tone, label)
			})
			if linked {
				helperText(c, t, "Google Drive / "+a.cfg.RootName)
			}
			actionRow(c, t, func() {
				a.openFolderButton(c)
				if linked && ui.Button(c, "Open in Drive").Clicked() {
					c.OpenURL("https://drive.google.com/drive/folders/" + url.PathEscape(a.cfg.RootID))
				}
				if ui.Button(c, "History for this folder").Clicked() {
					a.showPairHistory(nil)
				}
			})
			if a.status == statusConnected {
				actionRow(c, t, func() {
					if a.manualPreview {
						if ui.Button(c, "Review again").Disabled(a.folder.busy() || !linked).Clicked() {
							a.reviewSavedFolder()
						}
					} else {
						a.autoReviewActions(c)
					}
					if ui.Button(c, "Change folder").Disabled(a.folder.busy()).Clicked() {
						a.chooseLocalFolder()
					}
				})
			}
			if linked && !a.manualPreview {
				direction := a.synced.direction
				if directionPicker(c, t, &direction, a.folder.busy() || a.folder.open) {
					a.changeDirection(direction, nil)
				}
			}
		})
	})
	if a.openFolderErr != "" {
		errorBanner(c, t, a.openFolderErr)
	}
	for _, pair := range a.extraPairs {
		a.extraPairCard(c.Key(pair.root.ID), t, pair, true)
	}
	if a.directionErr != "" {
		errorBanner(c, t, a.directionErr)
	}
}

func (a *app) matchesDriveFolder() bool {
	return a.status == statusConnected && a.synced.pairID != "" &&
		a.synced.pairID == syncPairID(a.cfg.Provider, a.cfg.RootID, a.synced.path)
}

func (a *app) openFolderButton(c *ui.Context) {
	if ui.PrimaryButton(c, "Open folder").Clicked() {
		go a.openLocalFolder(a.synced.path)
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
	sectionTitle(c, t, "Diagnostics")
	listCard(c, t, func() {
		listRow(c, t, func() {
			helperText(c, t, "Copy a support summary without file contents or Google credentials.")
			if ui.Button(c, "Copy diagnostics").AlignSelf(ui.Start).Clicked() {
				c.WriteClipboard(a.diagnostics())
			}
		})
	})
}
