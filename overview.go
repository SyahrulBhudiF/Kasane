package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

var mark = ui.MustParseSVG([]byte(`<svg viewBox="0 0 48 48">
	<path fill="#bf7164" d="M3 33l21-12 21 12-21 12z"/>
	<path fill="#e7afa4" d="M3 24l21-12 21 12-21 12z"/>
	<path fill="#a75246" d="M3 16l21-12 21 12v3L24 31 3 19z"/>
	<path fill="#d18375" d="M3 16 24 4l21 12-21 12z"/>
</svg>`))

func (a *app) view(c *ui.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	applyTheme(c)
	if a.screen == screenHistory {
		a.historyScreen(c)
	} else {
		a.overview(c)
	}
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
}

func (a *app) overview(c *ui.Context) {
	t := tokens(c)
	ui.Row(c).Fill().AlignItems(ui.Stretch).Background(t.bg).Children(func() {
		a.sidebar(c, t)
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(t.pagePaddingX, t.pagePaddingY).Gap(24).Children(func() {
				pageHeader(c, t, "Overview", "A local-first workspace for your files.")
				a.storageCard(c, t)
				a.folderCard(c, t)
				a.pendingCard(c, t)
				a.activitySection(c, t)
				helper := "Keep Kasane open to sync new files. Everything stays on this device and in your Drive."
				if a.manualPreview {
					helper = "Closing Kasane stops sync. Pending transfers are saved and can resume next launch."
				}
				helperText(c, t, helper)
				ui.Text(c, "LOCAL FIRST").FontSize(t.micro).Bold().TextColor(t.accent)
			})
		})
	})
}

func (a *app) sidebar(c *ui.Context, t palette) {
	ui.Column(c).Width(206).Shrink(0).Background(t.sidebar).Padding(28, 20).Gap(20).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Image(c, mark).Width(40).Height(40)
			ui.Text(c, "Kasane").FontSize(26).Bold().TextColor(t.ink)
		})
		a.navItem(c, t, "Overview", screenOverview)
		a.navItem(c, t, "History", screenHistory)
		ui.Column(c).Gap(4).Children(func() {
			storage := ui.ButtonBase(c).FillWidth().Radius(t.radius).Padding(12, 16).Gap(10).AlignItems(ui.Center).
				FocusRing(true).FocusRingColor(t.focus)
			if storage.Clicked() {
				a.openConnect()
			}
			storage.Children(func() {
				ui.Row(c).Width(8).Height(8).Radius(4).Background(a.storageDot(t))
				ui.Text(c, "Storage").FontSize(15).TextColor(t.ink)
			})
			ui.Text(c, a.storageStatus()).FontSize(t.micro).TextColor(t.muted)
		})
		ui.Spacer(c)
		ui.Text(c, "Your files, your storage.").FontSize(t.small).TextColor(t.muted)
	})
}

func (a *app) navItem(c *ui.Context, t palette, label string, target appScreen) {
	active := a.screen == target
	item := ui.ButtonBase(c).FillWidth().Radius(t.radius).Padding(12, 16).
		FocusRing(true).FocusRingColor(t.focus)
	if active {
		item = item.Background(t.accentSoft)
	}
	if item.Clicked() {
		a.navigate(target)
	}
	item.Children(func() {
		text := ui.Text(c, label).FontSize(15).TextColor(t.ink)
		if active {
			text.Bold().TextColor(t.accent)
		}
	})
}

func (a *app) navigate(target appScreen) {
	a.screen = target
	if target == screenHistory {
		a.loadHistory()
	}
}

func (a *app) activitySection(c *ui.Context, t palette) {
	sectionTitle(c, t, "Recent Activity")
	if len(a.activities) == 0 {
		listCard(c, t, func() {
			listRow(c, t, func() {
				ui.Text(c, "No file activity yet.").FontSize(15).TextColor(t.muted)
			})
		})
		return
	}
	listCard(c, t, func() {
		start := len(a.activities) - 5
		if start < 0 {
			start = 0
		}
		for i := len(a.activities) - 1; i >= start; i-- {
			act := a.activities[i]
			listRow(c, t, func() {
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					ui.Text(c, act.at.Format("15:04")).FontSize(t.small).TextColor(t.muted)
					ui.Text(c, act.text).FontSize(t.body).TextColor(t.ink).Wrap()
				})
			})
			if i > start {
				divider(c, t)
			}
		}
	})
}

func (a *app) storageDot(t palette) ui.Color {
	switch a.status {
	case statusConnected:
		return t.successInk
	case statusConnecting, statusChecking, statusDisconnecting, statusReconnect:
		return t.warningInk
	case statusFailed:
		return t.dangerInk
	default:
		return t.muted
	}
}

// storageStatus is the text form of the dot's state. Sync state is never
// communicated by color alone.
func (a *app) storageStatus() string {
	switch a.status {
	case statusConnected:
		return "Connected"
	case statusChecking:
		return "Checking keyring…"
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
			if ui.Button(c, "Manage").Clicked() {
				a.openConnect()
			}
			if ui.Button(c, "Disconnect Google Drive").Disabled(a.folder.busy()).Clicked() {
				a.confirmDisconnect = true
			}
		})
	case statusChecking:
		statusCard(c, t, toneWarning, "", "Checking Google Drive…", "Looking for the saved token in your OS keyring.", func() {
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
		detail := "Connect your own Google Drive. Tokens stay in your OS keyring."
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
	if a.status == statusConnected && !a.connectBusy {
		a.connectedModal(c, t)
		return
	}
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
				if ui.Button(c.Key(folder.ID), label).FillWidth().Disabled(a.connectBusy).Clicked() {
					a.beginConnect(folder.ID, "")
				}
			}
		})
	})
}

func (a *app) connectedModal(c *ui.Context, t palette) {
	ui.Column(c).Width(460).Gap(12).Children(func() {
		modalHeader(c, t, "Google Drive", "Connected to "+a.cfg.RootName)
		statusCard(c, t, toneSuccess, "✓", "Token stored in the OS keyring", "", nil)
		actionRow(c, t, func() {
			if ui.PrimaryButton(c, "Disconnect Google Drive").Clicked() {
				a.confirmDisconnect = true
			}
			if ui.Button(c, "Copy diagnostics").Clicked() {
				c.WriteClipboard(a.diagnostics())
			}
			if ui.Button(c, "Close").Clicked() {
				a.closeConnect()
			}
		})
	})
}
