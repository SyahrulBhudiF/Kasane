package main

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

func (a *app) view() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.uiCtx.Store(ui.Current())
	a.applyTheme()
	a.workspace()

	ui.Dialog(a.ui.connectOpen, func(panel ui.Element) {
		ui.Dynamic(func() {
			a.ui.page.Get()
			a.connectModal()
		})
	})
	ui.Dialog(a.ui.folderOpen, func(panel ui.Element) {
		ui.DynamicOn(func() string {
			a.ui.page.Get()
			return a.folderSetupKey()
		}, func(_ string) {
			a.folderSetupModal()
		})
	})
	ui.Dialog(a.ui.addPairOpen, func(panel ui.Element) {
		ui.DynamicOn(func() string {
			a.ui.page.Get()
			return a.addPairKey()
		}, func(_ string) {
			a.addPairModal(tokens())
		})
	})
	ui.Dialog(a.ui.settingsOpen, func(panel ui.Element) {
		ui.DynamicOn(func() string {
			a.ui.page.Get()
			return a.folderSettingsKey()
		}, func(_ string) {
			a.folderSettings(tokens())
		})
	})
	ui.Dialog(a.ui.confirmOpen, func(panel ui.Element) {
		ui.Dynamic(func() {
			a.ui.page.Get()
			a.disconnectModal(tokens())
		})
	})
	ui.Dialog(a.ui.restoreOpen, func(panel ui.Element) {
		ui.DynamicOn(func() string {
			a.ui.page.Get()
			return a.restoreModalKey()
		}, func(_ string) {
			a.restoreModal()
		})
	})
	a.watchDialogs()
	ui.Watch(a.ui.theme.Get, func(theme, prev string) {
		if theme != prev && theme != a.theme {
			a.setTheme(theme)
		}
	})
	ui.Current().Post(a.syncUI)
}

func (a *app) watchDialogs() {
	ui.Watch(a.ui.connectOpen.Get, func(open, prev bool) {
		if prev && !open && a.connectOpen {
			if !a.connectBusy {
				a.closeConnect()
			}
		}
	})
	ui.Watch(a.ui.folderOpen.Get, func(open, prev bool) {
		if prev && !open && a.folder.open {
			a.closeFolderSetup()
		}
	})
	ui.Watch(a.ui.addPairOpen.Get, func(open, prev bool) {
		if prev && !open && a.addPair.open {
			a.addPair.open = false
		}
	})
	ui.Watch(a.ui.settingsOpen.Get, func(open, prev bool) {
		if prev && !open && a.browser.settings {
			a.browser.settings = false
		}
	})
	ui.Watch(a.ui.confirmOpen.Get, func(open, prev bool) {
		if prev && !open && a.confirmDisconnect {
			a.confirmDisconnect = false
		}
	})
	ui.Watch(a.ui.restoreOpen.Get, func(open, prev bool) {
		if prev && !open && a.hist.restoreOpen {
			a.cancelRestore()
		}
	})
}

func (a *app) overview(t palette) {
	if len(a.manager.order) == 0 && a.status == statusDisconnected && a.err == "" && a.synced.path == "" {
		a.onboarding(t)
		return
	}
	pageHeader(t, "Overview", "See what’s happening with your files.")
	if !a.hasConnectedAccount() {
		a.storageCard(t)
	}
	if a.hasConnectedAccount() {
		if a.status == statusConnected || a.synced.path != "" {
			a.folderCard(t)
		}
		if a.matchesDriveFolder() || len(a.manager.order) > 1 {
			a.addFolderButton()
		}
	}
	if len(a.extraPairs) > 0 {
		sectionTitle(t, "More synced folders")
		var healthy []*folderPair
		for _, pair := range a.extraPairs {
			if pair.auto.phase == autoSyncUpToDate && a.pairConnected(pair) {
				healthy = append(healthy, pair)
				continue
			}
			// TODO(mygo 1.0): extraPairCard no longer takes a context: give the key to the element it makes with .Key
			a.extraPairCard(t, pair)
		}
		if len(healthy) > 0 {
			a.healthyFoldersCard(t, healthy)
		}
	}
	a.updateBanner(t)
	a.pendingCard(t)
	sectionTitle(t, "Recent activity")
	a.activityList(t, 5)
	helperText(t, "Keep Kasane running to sync files. Your files stay on this device and in Google Drive.")
}

func (a *app) healthyFoldersCard(t palette, pairs []*folderPair) {
	label := fmt.Sprintf("%d other folders are up to date", len(pairs))
	if len(pairs) == 1 {
		label = "1 other folder is up to date"
	}
	listCard(t, func() {
		listRow(t, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(t.gapS), s.Align(s.Center)).Children(func() {
				drawIcon(folderIcon, t.dark)
				ui.Text(label).Style(s.Grow(1), s.FontSize(t.body), s.FontWeight(s.Bold), s.TextColor(t.ink))
				statusPill(t, toneSuccess, "Up to date")
			})
			helperText(t, "Open Folders to see each one.")
			ui.Button("View folders").Style(s.AlignSelf(s.Start)).OnClick(func() {
				a.navigate(screenFolders)
			})
		})
	})
}

func (a *app) activityList(t palette, limit int) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(a.activities) == 0 {
		listCard(t, func() {
			listRow(t, func() {
				// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("No file activity yet.").Style(s.FontSize(15), s.TextColor(t.muted))
			})
		})
		return
	}
	listCard(t, func() {
		start := max(len(a.activities)-limit, 0)
		now := time.Now()
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i := len(a.activities) - 1; i >= start; i-- {
			act := a.activities[i]
			at := act.At.Local()
			layout := "15:04"
			if at.Year() != now.Year() {
				layout = "2 Jan 2006, 15:04"
			} else if at.YearDay() != now.YearDay() {
				layout = "2 Jan, 15:04"
			}
			listRow(t, func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					drawIcon(activityIcon, t.dark)
					// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(act.Text).Style(s.Grow(1), s.FontSize(t.body), s.TextColor(t.ink))
					// TODO(mygo 1.0): .FontSize(t.small) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(at.Format(layout)).Style(s.NoShrink(true), s.FontSize(t.small), s.TextColor(t.muted))
				})
			})
			if i > start {
				divider(t)
			}
		}
	})
}

func (a *app) storageTone() statusTone {
	switch a.status {
	case statusConnected:
		return toneSuccess
	case statusConnecting, statusChecking, statusDisconnecting, statusReconnect:
		return toneWarning
	case statusFailed:
		return toneDanger
	default:
		return toneNeutral
	}
}

func (a *app) storageStatus() string {
	switch a.status {
	case statusConnected:
		return "Connected"
	case statusChecking:
		return "Checking connection…"
	case statusConnecting:
		return "Connecting…"
	case statusDisconnecting:
		return "Disconnecting…"
	case statusReconnect:
		return "Reconnect needed"
	case statusFailed:
		return "Connection problem"
	default:
		return "Not connected"
	}
}

func (a *app) disconnectModal(t palette) {
	target := a.accountByID(a.disconnectTargetID)
	title := "Disconnect Google Drive?"
	body := "Kasane will revoke its saved token and stop using this folder. Files stay in Google Drive, and local files and history stay on this device."
	if len(a.manager.order) > 1 && target != nil {
		title = "Disconnect " + target.cfg.label() + "?"
		body = "Kasane will revoke this account’s saved token and stop syncing its folders. Other connected accounts, files in Google Drive, and local files and history stay untouched."
	}
	ui.Column().Style(s.Width(440), s.Gap(t.gapM)).Children(func() {
		modalHeader(t, title, body)
		actionRow(t, func() {
			ui.Button("Cancel").OnClick(func() {
				a.confirmDisconnect = false
				a.disconnectTargetID = ""
				a.ui.confirmOpen.Set(false)
			})
			ui.PrimaryButton("Disconnect").OnClick(func() {
				a.confirmDisconnect = false
				a.ui.confirmOpen.Set(false)
				a.beginDisconnect()
			})
		})
	})
}

func (a *app) accountsSection(t palette) {
	accounts := a.manager.list()
	if len(accounts) <= 1 {
		a.storageCard(t)
		if len(accounts) == 1 && a.oauth.ClientID != "" && a.oauth.ClientSecret != "" {
			ui.Button("Add Google Drive account").Style(s.AlignSelf(s.Start)).
				Disabled(a.connectBusy || a.disconnectBusy || a.folder.busy()).OnClick(func() {
				a.openAddAccount()
			})
		}
		return
	}
	for _, acct := range accounts {
		a.accountCard(t, acct)
	}
	if a.oauth.ClientID != "" && a.oauth.ClientSecret != "" {
		ui.Button("Add Google Drive account").Style(s.AlignSelf(s.Start)).
			Disabled(a.connectBusy || a.disconnectBusy || a.folder.busy()).OnClick(func() {
			a.openAddAccount()
		})
	}
}

func (a *app) accountCard(t palette, acct *driveAccount) {
	st := a.accountStatus(acct)
	label := a.accountLabel(acct.cfg.ID)
	detail := acct.cfg.RootName
	if acct.cfg.Email != "" && acct.cfg.RootName != "" && acct.cfg.Email != acct.cfg.RootName {
		detail = "Default folder: " + acct.cfg.RootName
	}
	switch st {
	case statusConnected:
		statusCard(t, toneSuccess, "✓", label, detail, func() {
			ui.Button("Disconnect").Key("disconnect-" + acct.cfg.ID).Disabled(a.folder.busy() || a.disconnectBusy).OnClick(func() {
				a.requestDisconnectAccount(acct.cfg.ID)
			})
		})
	case statusChecking:
		statusCard(t, toneWarning, "", label, "Checking your saved connection…", func() {
			ui.Spinner().Style(s.Width(18), s.Height(18))
		})
	case statusConnecting:
		statusCard(t, toneWarning, "", label, "Connecting Google Drive…", func() {
			ui.Button("Show progress").Key("progress-" + acct.cfg.ID).OnClick(func() {
				a.connectOpen = true
				a.ui.connectOpen.Set(true)
			})
		})
	case statusDisconnecting:
		statusCard(t, toneWarning, "", label, "Removing the saved token from your OS keyring…", func() {
			ui.Spinner().Style(s.Width(18), s.Height(18))
		})
	case statusReconnect:
		msg := acct.cfg.RootName + " needs authorization again."
		if acct.err != "" {
			msg = acct.err
		}
		statusCard(t, toneWarning, "!", label+" · Reconnect needed", msg, func() {
			ui.PrimaryButton("Reconnect").Key("reconnect-" + acct.cfg.ID).Disabled(a.connectBusy || a.disconnectBusy).OnClick(func() {
				a.openReconnectAccount(acct.cfg.ID)
			})
			ui.Button("Disconnect").Key("disconnect-" + acct.cfg.ID).Disabled(a.folder.busy() || a.disconnectBusy).OnClick(func() {
				a.requestDisconnectAccount(acct.cfg.ID)
			})
		})
	default:
		msg := acct.err
		if msg == "" {
			msg = "Kasane could not read the saved connection."
		}
		statusCard(t, toneDanger, "!", label+" · Connection problem", msg, func() {
			ui.Button("Reconnect").Key("reconnect-" + acct.cfg.ID).Disabled(a.connectBusy || a.disconnectBusy).OnClick(func() {
				a.openReconnectAccount(acct.cfg.ID)
			})
			ui.Button("Disconnect").Key("disconnect-" + acct.cfg.ID).Disabled(a.folder.busy() || a.disconnectBusy).OnClick(func() {
				a.requestDisconnectAccount(acct.cfg.ID)
			})
		})
	}
}

func (a *app) storageCard(t palette) {
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	primary := a.primaryAccount()
	primaryID := ""
	detailName := a.cfg.RootName
	if primary != nil {
		primaryID = primary.cfg.ID
		if primary.cfg.Email != "" && primary.cfg.RootName != "" {
			detailName = primary.cfg.Email + " · " + primary.cfg.RootName
		} else if primary.cfg.Email != "" {
			detailName = primary.cfg.Email
		}
	}
	switch a.status {
	case statusConnected:
		statusCard(t, toneSuccess, "✓", "Google Drive connected", detailName, func() {
			ui.Button("Disconnect Google Drive").Disabled(a.folder.busy()).OnClick(func() {
				a.requestDisconnectAccount(primaryID)
			})
		})
	case statusChecking:
		statusCard(t, toneWarning, "", "Checking Google Drive…", "Checking your saved connection.", func() {
			ui.Spinner().Style(s.Width(18), s.Height(18))
		})
	case statusConnecting:
		statusCard(t, toneWarning, "", "Connecting Google Drive…", "Kasane is setting up your Drive connection.", func() {
			ui.Button("Show progress").OnClick(func() {
				a.connectOpen = true
			})
		})
	case statusDisconnecting:
		statusCard(t, toneWarning, "", "Disconnecting Google Drive…", "Removing the saved token from your OS keyring.", func() {
			ui.Spinner().Style(s.Width(18), s.Height(18))
		})
	case statusReconnect:
		statusCard(t, toneWarning, "!", "Reconnect Google Drive", a.cfg.RootName+" needs authorization again.", func() {
			ui.PrimaryButton("Reconnect").OnClick(func() {
				a.openReconnectAccount(primaryID)
			})
			ui.Button("Disconnect Google Drive").OnClick(func() {
				a.requestDisconnectAccount(primaryID)
			})
		})
	case statusFailed:
		detail := a.err
		if detail == "" {
			detail = "Kasane could not read the saved connection."
		}
		statusCard(t, toneDanger, "!", "Couldn’t open your saved connection", detail, func() {
			ui.Button("Open connection settings").OnClick(func() {
				a.openReconnectAccount(primaryID)
			})
			if a.cfg.RootID != "" {
				ui.Button("Disconnect Google Drive").OnClick(func() {
					a.requestDisconnectAccount(primaryID)
				})
			}
		})
	default:
		title := "No storage connected"
		detail := "Connect Google Drive to sync files from this device."
		tone := toneNeutral
		if a.err != "" {
			title = "Google Drive disconnected"
			detail = a.err
			tone = toneDanger
		}
		statusCard(t, tone, "–", title, detail, func() {
			ui.PrimaryButton("Connect Google Drive").OnClick(func() {
				a.openConnect()
			})
		})
	}
}

func (a *app) connectModal() {
	t := tokens()
	var target *driveAccount
	if !a.connectAdding {
		if a.connectTargetID != "" {
			target = a.accountByID(a.connectTargetID)
		} else {
			target = a.primaryAccount()
		}
	}
	oauth := a.connectionOAuth()
	if target != nil {
		oauth = a.oauthForAccount(target)
	}
	configured := oauth.ClientID != "" && oauth.ClientSecret != ""
	ui.Column().Style(s.Width(500), s.Gap(12)).Children(func() {
		title := "Connect Google Drive"
		detail := "Sign in with Google in your browser, then choose where Kasane should keep your files."
		if a.signIn != nil {
			title = "Choose a Google Drive folder"
			detail = "Use a folder created by Kasane, or create a new folder in My Drive."
			if a.signIn.account.Email != "" {
				detail = "Signed in as " + a.signIn.account.Email + ". " + detail
			}
		} else if a.connectAdding {
			title = "Add Google Drive account"
			detail = "Sign in with another Google account in your browser, then choose a folder for it."
		} else if target != nil && target.cfg.RootID != "" {
			title = "Reconnect Google Drive"
			if target.cfg.Email != "" {
				detail = "Sign in as " + target.cfg.Email + " to restore access to your saved folder: " + target.cfg.RootName
			} else {
				detail = "Sign in to restore access to your saved folder: " + target.cfg.RootName
			}
		}
		modalHeader(t, title, detail)

		errText := a.connectErr
		if errText == "" && !a.connectAdding {
			if target != nil {
				errText = target.err
			} else {
				errText = a.err
			}
		}
		if errText != "" {
			errorBanner(t, errText)
		}
		if !configured {
			helperText(t, "Google sign-in isn’t configured in this build.")
		}
		if a.connectBusy {
			progress := "Complete sign-in in your browser, then return here."
			if a.signIn != nil {
				progress = "Opening your Google Drive folder…"
			}
			progressRow(t, progress)
		}

		if a.signIn != nil {
			a.driveFolders(t, a.signIn.folders)
			ui.Text("Create a new folder").Style(s.FontSize(t.small), s.FontWeight(s.Bold), s.TextColor(t.ink))
			ui.TextInput(a.ui.newFolder).Label("New folder name").Style(s.Width(s.Fill)).Disabled(a.connectBusy)
		}
		actionRow(t, func() {
			if a.signIn == nil {
				ui.PrimaryButton("Continue with Google").Disabled(a.connectBusy || !configured).OnClick(func() {
					a.beginConnect("", "")
				})
			} else {
				ui.PrimaryButton("Create folder and connect").Disabled(func() bool {
					return a.connectBusy || !storage.ValidName(strings.TrimSpace(a.ui.newFolder.Get()))
				}).OnClick(func() {
					a.beginConnect("", strings.TrimSpace(a.ui.newFolder.Get()))
				})
			}
			cancelLabel := "Cancel"
			if a.connectBusy {
				cancelLabel = "Cancel connection"
			}
			ui.Button(cancelLabel).Disabled(a.connectBusy && a.signIn != nil).OnClick(func() {
				a.closeConnect()
			})
		})
		helperText(t, "Kasane doesn’t request access to your whole Drive. It saves your token in the OS keyring only after you connect a folder.")
	})
}

func (a *app) driveFolders(t palette, folders []storage.Root) {
	driveFolderChoices(t, folders, a.connectBusy, func(folder storage.Root) { a.beginConnect(folder.ID, "") })
}

func driveFolderChoices(t palette, folders []storage.Root, disabled bool, choose func(storage.Root)) {
	if len(folders) == 0 {
		helperText(t, "No Kasane folders found in this Google account.")
		return
	}
	// TODO(mygo 1.0): .FontSize(t.small) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text("Existing Kasane folders").Style(s.FontSize(t.small), s.FontWeight(s.Bold), s.TextColor(t.ink))
	names := make(map[string]int)
	for _, folder := range folders {
		names[folder.Name]++
	}
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(156)).Children(func() {
		ui.Column().Style(s.Gap(5)).Children(func() {
			for _, folder := range folders {
				label := "Use " + folder.Name
				if names[folder.Name] > 1 {
					label += " (ID: " + string(folder.ID) + ")"
				}
				ui.Button(label).Key(folder.ID).Style(s.Width(s.Fill)).Disabled(disabled).OnClick(func() {
					choose(folder)
				})
			}
		})
	})
}
