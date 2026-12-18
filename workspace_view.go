package main

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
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

func (a *app) workspace() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(func() s.Color { return tokens().bg })).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			ui.Dynamic(func() { a.sidebar(tokens()) })
			page := ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
			page.Children(func() {
				ui.Dynamic(func() {
					screen := a.ui.nav.Get()
					if screen == screenFolders {
						type folderPageKey struct {
							root string
							dark bool
						}
						// Keep the search controls mounted across ordinary page updates.
						ui.DynamicOn(func() folderPageKey {
							a.ui.page.Get()
							return folderPageKey{a.browser.root, tokens().dark}
						}, func(key folderPageKey) {
							t := tokens()
							ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(t.gapM, t.gapL), s.Gap(t.gapS)).Children(func() {
								if key.root == "" {
									ui.DynamicOn(func() string {
										a.ui.page.Get()
										return a.folderLibraryKey()
									}, func(_ string) {
										a.folderLibrary(t)
									})
								} else {
									a.folderContents(t)
								}
							})
						})
						return
					}
					content := func() {
						ui.Dynamic(func() {
							a.ui.page.Get()
							t := tokens()
							contentStyle := []s.Attr{s.Width(s.Fill), s.Padding(t.pagePaddingY, t.pagePaddingX), s.Gap(t.gapL)}
							ui.Column().Style(contentStyle...).Children(func() {
								switch screen {
								case screenActivity:
									pageHeader(t, "Activity", "Recent transfers and changes on this device.")
									if a.activityErr != "" {
										errorBanner(t, a.activityErr)
									}
									a.pendingCard(t)
									a.activityList(t, len(a.activities))
								case screenHistory:
									a.historyScreen(t)
								case screenSettings:
									a.settingsScreen(t)
								default:
									a.overview(t)
								}
							})
						})
					}
					scroll := ui.ScrollView().Style(s.Grow(1), s.MinWidth(0))
					if screen == screenHistory {
						a.trackHistory(scroll)
					}
					scroll.Children(content)
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return tokens().border }))
		ui.Dynamic(func() {
			a.ui.footer.Get()
			t := tokens()
			ui.Row().Style(s.Width(s.Fill), s.Padding(6, 16), s.Gap(t.gapS), s.Align(s.Center)).Children(func() {
				drawIcon(cloudIcon, t.dark)
				driveLabel := "Google Drive"
				if len(a.manager.order) > 1 {
					driveLabel = fmt.Sprintf("Google Drive · %d accounts", len(a.manager.order))
				}
				ui.Text(driveLabel).Style(s.FontSize(t.micro), s.TextColor(t.ink))
				storageTone, storageLabel := a.overallStorageStatus()
				statusPill(t, storageTone, storageLabel)
				if a.hasActiveSyncFolder() || (a.status == statusConnected && a.synced.path != "") {
					ui.Spacer()
					tone, label := a.syncStatus()
					statusPill(t, tone, label)
				}
			})
		})
	})
}

func (a *app) sidebar(t palette) {
	c := ui.Current()
	ui.Column().Style(
		s.Width(func() s.Length {
			if c.Size().Get().Width < 840 {
				return 152
			}
			return 184
		}),
		s.NoShrink(true), s.Background(t.sidebar), s.Padding(20, 12), s.Gap(t.gapL)).Children(func() {
		ui.Row().Style(s.Gap(t.gapS), s.Align(s.Center)).Children(func() {
			ui.Image(brandMark).Style(s.Width(36), s.Height(36), s.NoShrink(true))
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.Text("Kasane").Style(s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(t.ink))
				ui.Text("重ね").Style(s.FontSize(t.micro), s.TextColor(t.muted))
			})
		})
		ui.Dynamic(func() {
			screen := a.ui.nav.Get()
			ui.Column().Style(s.Gap(4)).Children(func() {
				for _, item := range navigation {
					item := item
					sidebarItem(t, item.icon, item.label, screen == item.screen, func() {
						a.navigate(item.screen)
					})
				}
			})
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
	a.postSyncUI()
}

func (a *app) onboarding(t palette) {
	c := ui.Current()
	pageHeader(t, "Welcome to Kasane", "A place for every file.")
	listCard(t, func() {
		// TODO(mygo 1.0): .Gap(t.gapL) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Width(s.Fill), s.Padding(24), s.Gap(t.gapL), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Gap(t.gapM) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(t.gapM)).Children(func() {
				sectionTitle(t, "Set up your first folder")
				// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Sign in with Google, then choose a folder. Add photos or files to that folder and Kasane will sync them for you.").
					Style(s.FontSize(t.body), s.TextColor(t.muted))
				ui.PrimaryButton("Connect Google Drive").Style(s.AlignSelf(s.Start)).OnClick(func() {
					a.openConnect()
				})
			})
			ui.Show(func() bool { return c.Size().Get().Width >= 840 }, func() {
				ui.Image(landscape).Style(s.Width(232), s.Height(130), s.NoShrink(true))
			})
		})
	})
}

func (a *app) showDriveQuota() bool {
	return !a.manualPreview && a.status == statusConnected && !a.paused && !a.synced.disabled &&
		!a.pending.Paused && !a.folder.applying && (a.auto.phase == autoSyncStorageFull ||
		a.auto.progress.Phase != ksync.ProgressTransferring && a.pending.QuotaRetryAt.After(time.Now()))
}

func (a *app) syncStatus() (statusTone, string) {
	tone, label := a.folderStatus()
	if !a.hasConnectedAccount() || a.paused {
		return tone, label
	}
	priority := func(label string) int {
		switch label {
		case driveQuotaTitle:
			return 6
		case "Couldn’t finish syncing", "Drive not connected", "Reconnect needed", "Choose folder again":
			return 5
		case "Different copies found", "Some files weren’t copied", "Waiting to sync", "Transfers pending", "Paused":
			return 4
		case "Transferring":
			return 3
		case "Checking for changes", "Checking files…", "Idle":
			return 2
		case "Up to date":
			return 1
		default:
			return 0
		}
	}
	if a.synced.path == "" {
		tone, label = toneNeutral, "Idle"
	}
	for _, pair := range a.extraPairs {
		if pair.root.Disabled {
			continue
		}
		pairTone, pairLabel := a.extraPairStatus(pair)
		if priority(pairLabel) > priority(label) {
			tone, label = pairTone, pairLabel
		}
	}
	return tone, label
}

func (a *app) folderStatus() (statusTone, string) {
	if a.status != statusConnected {
		return a.storageTone(), a.storageStatus()
	}
	switch {
	case a.paused:
		return toneWarning, "Paused"
	case a.folder.progress.Paused || a.pending.Paused && a.auto.phase != autoSyncSyncing:
		return toneWarning, "Paused"
	case a.synced.disabled:
		return toneNeutral, "Sync off"
	case a.folder.applying:
		return toneNeutral, "Transferring"
	case a.showDriveQuota():
		return toneWarning, driveQuotaTitle
	case a.auto.phase == autoSyncSyncing:
		if a.auto.progress.Phase == ksync.ProgressTransferring {
			return toneNeutral, "Transferring"
		}
		return toneNeutral, "Checking for changes"
	case a.pending.Err != "" || a.auto.phase == autoSyncAttention:
		return toneWarning, "Couldn’t finish syncing"
	case a.auto.phase == autoSyncOffline:
		return toneWarning, "Waiting to sync"
	case a.pending.Count > a.pending.Blocked:
		return toneWarning, "Transfers pending"
	case a.auto.phase == autoSyncDifferentCopies:
		return toneWarning, "Different copies found"
	case a.pending.Blocked > 0 || a.auto.phase == autoSyncUnchangedFiles:
		return toneNeutral, "Some files weren’t copied"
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

func (a *app) drivePairID() string {
	c := &a.drivePair
	if c.id != "" && c.provider == a.cfg.Provider && c.rootID == a.cfg.RootID && c.path == a.synced.path {
		return c.id
	}
	acctID, remoteID := "", a.cfg.RootID
	if acct := a.primaryAccount(); acct != nil {
		acctID, remoteID = acct.cfg.ID, acct.cfg.RootID
	}
	id := syncPairIDForAccount(a.cfg.Provider, acctID, remoteID, a.synced.path)
	*c = pairIDCache{provider: a.cfg.Provider, rootID: a.cfg.RootID, path: a.synced.path, id: id}
	return id
}

func (a *app) matchesDriveFolder() bool {
	_, ok := a.accountForPrimaryFolder()
	return ok
}

func (a *app) openFolderButton() {
	ui.PrimaryButton("Open folder").OnClick(func() {
		a.browseFolder(a.synced.path, nil)
	})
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

func (a *app) settingsScreen(t palette) {
	c := ui.Current()
	pageHeader(t, "Settings", "Manage your Google Drive accounts and app information.")
	accountHeading := "Account"
	if len(a.manager.order) > 1 {
		accountHeading = "Accounts"
	}
	sectionTitle(t, accountHeading)
	a.accountsSection(t)
	sectionTitle(t, "Appearance")
	listCard(t, func() {
		listRow(t, func() {
			helperText(t, "Choose how Kasane looks. System follows your desktop.")
			ui.RadioGroup(func() {
				ui.Radio(a.ui.theme, "system", "System")
				ui.Radio(a.ui.theme, "light", "Light")
				ui.Radio(a.ui.theme, "dark", "Dark")
			})
			if a.themeErr != "" {
				errorBanner(t, a.themeErr)
			}
		})
	})
	sectionTitle(t, "Synchronization")
	listCard(t, func() {
		listRow(t, func() {
			if a.tray != nil {
				helperText(t, "Close this window to keep syncing in the background. Use the Kasane tray icon to reopen or quit.")
			} else {
				helperText(t, "The tray is unavailable on this desktop. Keep Kasane running to sync files.")
			}
			active := a.hasActiveSyncFolder()
			actionRow(t, func() {
				ui.Button("Sync now").Disabled(a.paused || !active).OnClick(func() {
					a.syncNow()
				})
				ui.Button(a.pauseLabel()).Disabled(!active || a.folder.busy()).OnClick(func() {
					go a.publish(a.toggleSyncPaused)
				})
				if a.tray != nil {
					ui.Button("Hide to tray").OnClick(func() { a.win.Hide() })
				}
			})
		})
	})
	a.updateSettings(t)
	sectionTitle(t, "Diagnostics")
	listCard(t, func() {
		listRow(t, func() {
			helperText(t, "Copy a support summary without file contents or Google credentials.")
			actionRow(t, func() {
				ui.Button("Copy diagnostics").OnClick(func() {
					c.WriteClipboard(a.diagnostics())
				})
				ui.Button("Download log").OnClick(func() {
					a.downloadLog()
				})
			})
			if a.logNotice != "" {
				helperText(t, a.logNotice)
			}
			if a.logErr != "" {
				errorBanner(t, a.logErr)
			}
		})
	})
}
