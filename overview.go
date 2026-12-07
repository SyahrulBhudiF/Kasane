package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

var (
	background = ui.Hex("#fbf8f7")
	sidebar    = ui.Hex("#f2ecea")
	ink        = ui.Hex("#21201e")
	muted      = ui.Hex("#625b57")
	border     = ui.Hex("#e5ddda")
	accent     = ui.Hex("#873f35")
	successBg  = ui.Hex("#e9eee6")
	successInk = ui.Hex("#455844")
	warningBg  = ui.Hex("#f7efe1")
	warningInk = ui.Hex("#7a5a22")
	dangerBg   = ui.Hex("#f7e7e4")
	dangerInk  = ui.Hex("#8b3a30")
	mark       = ui.MustParseSVG([]byte(`<svg viewBox="0 0 48 48">
		<path fill="#bf7164" d="M3 33l21-12 21 12-21 12z"/>
		<path fill="#e7afa4" d="M3 24l21-12 21 12-21 12z"/>
		<path fill="#a75246" d="M3 16l21-12 21 12v3L24 31 3 19z"/>
		<path fill="#d18375" d="M3 16 24 4l21 12-21 12z"/>
	</svg>`))
)

func (a *app) view(c *ui.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
	ui.Row(c).Fill().AlignItems(ui.Stretch).Background(background).Children(func() {
		a.sidebar(c)
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(34, 32).Gap(24).Children(func() {
				ui.Column(c).Gap(5).Children(func() {
					ui.Text(c, "Overview").FontSize(36).Bold().TextColor(ink)
					ui.Text(c, "A local-first workspace for your files.").FontSize(17).TextColor(muted)
				})

				a.storageCard(c)
				a.folderCard(c)
				a.activitySection(c)
				ui.Text(c, "LOCAL FIRST").FontSize(12).Bold().TextColor(accent)
			})
		})
	})
}

func (a *app) sidebar(c *ui.Context) {
	ui.Column(c).Width(206).Shrink(0).Background(sidebar).Padding(28, 20).Gap(28).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Image(c, mark).Width(40).Height(40)
			ui.Text(c, "Kasane").FontSize(26).Bold().TextColor(ink)
		})
		a.navItem(c, "Overview", screenOverview)
		a.navItem(c, "History", screenHistory)
		storage := ui.ButtonBase(c).FillWidth().Radius(12).Padding(12, 16).Gap(10).AlignItems(ui.Center)
		if storage.Clicked() {
			a.openConnect()
		}
		storage.Children(func() {
			ui.Row(c).Width(8).Height(8).Radius(4).Background(a.storageDot())
			ui.Text(c, "Storage").FontSize(15).TextColor(ink)
		})
		ui.Spacer(c)
		ui.Text(c, "Your files, your storage.").FontSize(13).TextColor(muted)
	})
}

func (a *app) navItem(c *ui.Context, label string, target appScreen) {
	active := a.screen == target
	item := ui.ButtonBase(c).FillWidth().Radius(12).Padding(12, 16)
	if active {
		item = item.Background(ui.Hex("#ecd7d2"))
	}
	if item.Clicked() {
		a.navigate(target)
	}
	item.Children(func() {
		text := ui.Text(c, label).FontSize(15).TextColor(ink)
		if active {
			text.Bold().TextColor(accent)
		}
	})
}

func (a *app) navigate(target appScreen) {
	a.screen = target
	if target == screenHistory {
		a.loadHistory()
	}
}

func (a *app) activitySection(c *ui.Context) {
	ui.Column(c).Gap(10).Children(func() {
		ui.Text(c, "Recent Activity").FontSize(19).Bold().TextColor(ink)
		if len(a.activities) == 0 {
			ui.Row(c).FillWidth().Radius(13).Border(1, border).Padding(18).Children(func() {
				ui.Text(c, "No file activity yet.").FontSize(15).TextColor(muted)
			})
			return
		}
		ui.Column(c).FillWidth().Radius(13).Border(1, border).Padding(12, 16).Gap(8).Children(func() {
			start := len(a.activities) - 5
			if start < 0 {
				start = 0
			}
			for i := len(a.activities) - 1; i >= start; i-- {
				act := a.activities[i]
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					ui.Text(c, act.at.Format("15:04")).FontSize(13).TextColor(muted)
					ui.Text(c, act.text).FontSize(14).TextColor(ink).Wrap()
				})
			}
		})
	})
}

func (a *app) storageDot() ui.Color {
	switch a.status {
	case statusConnected:
		return successInk
	case statusConnecting, statusChecking, statusDisconnecting, statusReconnect:
		return warningInk
	case statusFailed:
		return dangerInk
	default:
		return muted
	}
}

func (a *app) storageCard(c *ui.Context) {
	switch a.status {
	case statusConnected:
		card(c, successBg, successInk, "✓", "Google Drive connected", a.cfg.RootName, func() {
			if ui.Button(c, "Manage").Clicked() {
				a.openConnect()
			}
			if ui.Button(c, "Disconnect Google Drive").Disabled(a.folder.busy()).Clicked() {
				a.confirmDisconnect = true
			}
		})
	case statusChecking:
		card(c, warningBg, warningInk, "", "Checking Google Drive…", "Looking for the saved token in your OS keyring.", func() {
			ui.Spinner(c).Width(18).Height(18)
		})
	case statusConnecting:
		card(c, warningBg, warningInk, "", "Connecting Google Drive…", "Kasane is setting up your Drive connection.", func() {
			if ui.Button(c, "Show progress").Clicked() {
				a.connectOpen = true
			}
		})
	case statusDisconnecting:
		card(c, warningBg, warningInk, "", "Disconnecting Google Drive…", "Removing the saved token from your OS keyring.", func() {
			ui.Spinner(c).Width(18).Height(18)
		})
	case statusReconnect:
		card(c, warningBg, warningInk, "!", "Reconnect Google Drive", a.cfg.RootName+" needs authorization again.", func() {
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
		card(c, dangerBg, dangerInk, "!", "Connection needs attention", detail, func() {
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
		bg, iconInk, symbol := ui.Hex("#e9eee6"), successInk, "–"
		if a.err != "" {
			title = "Google Drive disconnected"
			detail = a.err
			bg, iconInk, symbol = dangerBg, dangerInk, "!"
		}
		card(c, bg, iconInk, symbol, title, detail, func() {
			if ui.PrimaryButton(c, "Connect Google Drive").Clicked() {
				a.openConnect()
			}
		})
	}
}

func card(c *ui.Context, bg, iconInk ui.Color, symbol, title, detail string, actions func()) {
	ui.Row(c).FillWidth().Radius(15).Padding(18).Gap(14).AlignItems(ui.Center).Background(bg).Children(func() {
		if symbol != "" {
			ui.Row(c).Width(38).Height(38).Radius(19).Center().Background(ui.Hex("#ffffff88")).Children(func() {
				ui.Text(c, symbol).FontSize(21).Bold().TextColor(iconInk)
			})
		}
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(19).Bold().TextColor(ink)
			if detail != "" {
				ui.Text(c, detail).FontSize(14).TextColor(muted).Wrap()
			}
		})
		if actions != nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(actions)
		}
	})
}

func (a *app) connectModal(c *ui.Context) {
	if a.status == statusConnected && !a.connectBusy {
		a.connectedModal(c)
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
		ui.Column(c).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(24).Bold().TextColor(ink)
			ui.Text(c, detail).FontSize(14).TextColor(muted).Wrap()
		})

		if a.err != "" {
			ui.Row(c).FillWidth().Radius(10).Padding(12).Background(dangerBg).Children(func() {
				ui.Text(c, a.err).FontSize(13).TextColor(dangerInk).Wrap()
			})
		}

		if !configured {
			ui.Text(c, "Google sign-in isn’t configured in this build.").FontSize(13).TextColor(muted).Wrap()
		}

		if a.connectBusy {
			progress := "Complete sign-in in your browser, then return here."
			if a.signIn != nil {
				progress = "Opening your Google Drive folder…"
			}
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).Width(18).Height(18)
				ui.Text(c, progress).FontSize(13).TextColor(muted).Wrap()
			})
		}

		var folderName string
		if a.signIn != nil {
			a.driveFolders(c, a.signIn.folders)
			ui.Text(c, "Create a new folder").FontSize(13).Bold().TextColor(ink)
			ui.TextInput(c, &a.folderName).Label("New folder name").FillWidth().Disabled(a.connectBusy)
			folderName = strings.TrimSpace(a.folderName)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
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
		ui.Text(c, "Kasane doesn’t request access to your whole Drive. It saves your token in the OS keyring only after you connect a folder.").
			FontSize(12).TextColor(muted).Wrap()
	})
}

func (a *app) driveFolders(c *ui.Context, folders []storage.Root) {
	if len(folders) == 0 {
		ui.Text(c, "No Kasane folders found in this Google account.").FontSize(13).TextColor(muted).Wrap()
		return
	}
	ui.Text(c, "Existing Kasane folders").FontSize(13).Bold().TextColor(ink)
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

func emptySection(c *ui.Context, title, description string) {
	ui.Column(c).Gap(10).Children(func() {
		ui.Text(c, title).FontSize(19).Bold().TextColor(ink)
		ui.Row(c).FillWidth().Radius(13).Border(1, border).Padding(18).Children(func() {
			ui.Text(c, description).FontSize(15).TextColor(muted)
		})
	})
}

func (a *app) connectedModal(c *ui.Context) {
	ui.Column(c).Width(460).Gap(12).Children(func() {
		ui.Text(c, "Google Drive").FontSize(24).Bold().TextColor(ink)
		ui.Text(c, "Connected to "+a.cfg.RootName).FontSize(15).TextColor(muted).Wrap()
		ui.Row(c).FillWidth().Radius(12).Padding(14).Background(successBg).Children(func() {
			ui.Text(c, "✓  Token stored in the OS keyring").FontSize(14).TextColor(successInk)
		})
		ui.Row(c).Gap(8).Children(func() {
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
