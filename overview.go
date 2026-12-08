package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

func (a *app) view(c *ui.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.applyTheme(c)
	a.workspace(c, tokens(c))
	ui.Modal(c, &a.connectOpen, func() { a.connectModal(c) })
	if a.connectBusy {
		a.connectOpen = true
	} else if !a.connectOpen && a.signIn != nil {
		a.closeConnect()
	}
	wasOpen := a.folder.open
	ui.Modal(c.Key("folder-setup"), &a.folder.open, func() { a.folderSetupModal(c) })
	if wasOpen && !a.folder.open {
		a.closeFolderSetup()
	}
	ui.Modal(c.Key("add-pair"), &a.addPair.open, func() { a.addPairModal(c, tokens(c)) })
	if a.addPair.busy && a.addPair.path != "" {
		a.addPair.open = true
	}
	ui.Modal(c.Key("folder-settings"), &a.browser.settings, func() { a.folderSettings(c, tokens(c)) })
	if a.confirmDisconnect && !a.disconnectBusy {
		switch ui.AlertDialogWith(c, &a.confirmDisconnect, "Disconnect Google Drive?",
			"Kasane will revoke its saved token and stop using this folder. Files stay in Google Drive, and local files and history stay on this device.",
			ui.AlertButton{Label: "Cancel"},
			ui.AlertButton{Label: "Disconnect", Destructive: true},
		) {
		case 1:
			a.beginDisconnect()
		}
	}
	wasRestore := a.hist.restoreOpen
	ui.Modal(c.Key("restore"), &a.hist.restoreOpen, func() { a.restoreModal(c) })
	if wasRestore && !a.hist.restoreOpen {
		a.cancelRestore()
	}
	wasPreview := a.preview.open
	ui.Modal(c.Key("file-preview"), &a.preview.open, func() { a.filePreviewModal(c, tokens(c)) })
	if wasPreview && !a.preview.open {
		a.closeFilePreview()
	}
}

func (a *app) overview(c *ui.Context, t palette) {
	if a.status == statusDisconnected && a.err == "" && a.synced.path == "" {
		a.onboarding(c, t)
		return
	}
	pageHeader(c, t, "Overview", "See what’s happening with your files.")
	if a.status != statusConnected {
		a.storageCard(c, t)
	}
	if a.status == statusConnected {
		a.folderCard(c, t)
		if a.matchesDriveFolder() {
			a.addFolderButton(c)
		}
	}
	if len(a.extraPairs) > 0 {
		sectionTitle(c, t, "More synced folders")
		for _, pair := range a.extraPairs {
			a.extraPairCard(c.Key(pair.root.ID), t, pair)
		}
	}
	a.updateBanner(c, t)
	a.pendingCard(c, t)
	sectionTitle(c, t, "Recent activity")
	a.activityList(c, t, 5)
	helperText(c, t, "Keep Kasane running to sync files. Your files stay on this device and in Google Drive.")
}

func (a *app) activityList(c *ui.Context, t palette, limit int) {
	if len(a.activities) == 0 {
		listCard(c, t, func() {
			listRow(c, t, func() {
				ui.Text(c, "No file activity yet.").FontSize(15).TextColor(t.muted)
			})
		})
		return
	}
	listCard(c, t, func() {
		start := max(len(a.activities)-limit, 0)
		for i := len(a.activities) - 1; i >= start; i-- {
			act := a.activities[i]
			listRow(c, t, func() {
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					drawIcon(c, activityIcon)
					ui.Text(c, act.text).Grow(1).FontSize(t.body).TextColor(t.ink).Wrap()
					ui.Text(c, act.when).Shrink(0).FontSize(t.small).TextColor(t.muted)
				})
			})
			if i > start {
				divider(c, t)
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
		return "Needs attention"
	default:
		return "Not connected"
	}
}

func (a *app) storageCard(c *ui.Context, t palette) {
	switch a.status {
	case statusConnected:
		statusCard(c, t, toneSuccess, "✓", "Google Drive connected", a.cfg.RootName, func() {
			if ui.Button(c, "Disconnect Google Drive").Disabled(a.folder.busy()).Clicked() {
				a.confirmDisconnect = true
			}
		})
	case statusChecking:
		statusCard(c, t, toneWarning, "", "Checking Google Drive…", "Checking your saved connection.", func() {
			ui.Spinner(c).Width(18).Height(18)
		})
	case statusConnecting:
		statusCard(c, t, toneWarning, "", "Connecting Google Drive…", "Kasane is setting up your Drive connection.", func() {
			if ui.Button(c, "Show progress").Clicked() {
				a.connectOpen = true
			}
		})
	case statusDisconnecting:
		statusCard(c, t, toneWarning, "", "Disconnecting Google Drive…", "Removing the saved token from your OS keyring.", func() {
			ui.Spinner(c).Width(18).Height(18)
		})
	case statusReconnect:
		statusCard(c, t, toneWarning, "!", "Reconnect Google Drive", a.cfg.RootName+" needs authorization again.", func() {
			if ui.PrimaryButton(c, "Reconnect").Clicked() {
				a.openConnect()
			}
			if ui.Button(c, "Disconnect Google Drive").Clicked() {
				a.confirmDisconnect = true
			}
		})
	case statusFailed:
		detail := a.err
		if detail == "" {
			detail = "Kasane could not read the saved connection."
		}
		statusCard(c, t, toneDanger, "!", "Connection needs attention", detail, func() {
			if ui.Button(c, "Open connection settings").Clicked() {
				a.openConnect()
			}
			if a.cfg.RootID != "" && ui.Button(c, "Disconnect Google Drive").Clicked() {
				a.confirmDisconnect = true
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
		statusCard(c, t, tone, "–", title, detail, func() {
			if ui.PrimaryButton(c, "Connect Google Drive").Clicked() {
				a.openConnect()
			}
		})
	}
}

func (a *app) connectModal(c *ui.Context) {
	t := tokens(c)
	oauth := a.connectionOAuth()
	configured := oauth.ClientID != "" && oauth.ClientSecret != ""
	ui.Column(c).Width(500).Gap(12).Children(func() {
		title := "Connect Google Drive"
		detail := "Sign in with Google in your browser, then choose where Kasane should keep your files."
		if a.signIn != nil {
			title = "Choose a Google Drive folder"
			detail = "Use a folder created by Kasane, or create a new folder in My Drive."
		} else if a.cfg.RootID != "" {
			title = "Reconnect Google Drive"
			detail = "Sign in to restore access to your saved folder: " + a.cfg.RootName
		}
		modalHeader(c, t, title, detail)

		if a.err != "" {
			errorBanner(c, t, a.err)
		}
		if !configured {
			helperText(c, t, "Google sign-in isn’t configured in this build.")
		}
		if a.connectBusy {
			progress := "Complete sign-in in your browser, then return here."
			if a.signIn != nil {
				progress = "Opening your Google Drive folder…"
			}
			progressRow(c, t, progress)
		}

		var folderName string
		if a.signIn != nil {
			a.driveFolders(c, t, a.signIn.folders)
			ui.Text(c, "Create a new folder").FontSize(t.small).Bold().TextColor(t.ink)
			ui.TextInput(c, &a.folderName).Label("New folder name").FillWidth().Disabled(a.connectBusy)
			folderName = strings.TrimSpace(a.folderName)
		}
		actionRow(c, t, func() {
			if a.signIn == nil {
				if ui.PrimaryButton(c, "Continue with Google").Disabled(a.connectBusy || !configured).Clicked() {
					a.beginConnect("", "")
				}
			} else if ui.PrimaryButton(c, "Create folder and connect").Disabled(a.connectBusy || !storage.ValidName(folderName)).Clicked() {
				a.beginConnect("", folderName)
			}
			cancelLabel := "Cancel"
			if a.connectBusy {
				cancelLabel = "Cancel connection"
			}
			if ui.Button(c, cancelLabel).Disabled(a.connectBusy && a.signIn != nil).Clicked() {
				a.closeConnect()
			}
		})
		helperText(c, t, "Kasane doesn’t request access to your whole Drive. It saves your token in the OS keyring only after you connect a folder.")
	})
}

func (a *app) driveFolders(c *ui.Context, t palette, folders []storage.Root) {
	driveFolderChoices(c, t, folders, a.connectBusy, func(folder storage.Root) { a.beginConnect(folder.ID, "") })
}

func driveFolderChoices(c *ui.Context, t palette, folders []storage.Root, disabled bool, choose func(storage.Root)) {
	if len(folders) == 0 {
		helperText(c, t, "No Kasane folders found in this Google account.")
		return
	}
	ui.Text(c, "Existing Kasane folders").FontSize(t.small).Bold().TextColor(t.ink)
	names := make(map[string]int)
	for _, folder := range folders {
		names[folder.Name]++
	}
	ui.Scroll(c).FillWidth().MaxHeight(156).Children(func() {
		ui.Column(c).Gap(5).Children(func() {
			for _, folder := range folders {
				label := "Use " + folder.Name
				if names[folder.Name] > 1 {
					label += " (ID: " + string(folder.ID) + ")"
				}
				if ui.Button(c.Key(folder.ID), label).FillWidth().Disabled(disabled).Clicked() {
					choose(folder)
				}
			}
		})
	})
}
