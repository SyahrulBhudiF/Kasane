package main

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *app) updateBanner(c *ui.Context, t palette) {
	up := a.update.available
	if up == nil || a.update.dismissed {
		return
	}
	statusCard(c, t, toneNeutral, "↑", "Kasane "+up.Version+" is available",
		"Install it now, or choose Later and install it from Settings.", func() {
			if ui.PrimaryButton(c, "Install and restart").Disabled(a.update.installing || a.folder.busy() || a.folder.open || a.addPair.busy).Clicked() {
				a.installUpdate()
			}
			if ui.Button(c, "Later").Clicked() {
				a.update.dismissed = true
			}
		})
}

func (a *app) updateSettings(c *ui.Context, t palette) {
	version := mygo.App.Version()
	if version == "" {
		version = "development"
	}
	sectionTitle(c, t, "Updates")
	listCard(c, t, func() {
		listRow(c, t, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.gapS).Children(func() {
				ui.Text(c, "Kasane "+version).Grow(1).FontSize(t.body).Bold().TextColor(t.ink)
				if a.update.available != nil {
					statusPill(c, t, toneNeutral, "Update ready")
				}
			})
			if !a.update.enabled {
				helperText(c, t, "This build doesn’t install updates itself. Use your package manager or download the latest release.")
				return
			}
			switch {
			case a.update.installing:
				progressRow(c, t, "Installing the update…")
				ui.Progress(c, a.update.progress).FillWidth().Label("Update progress")
			case a.update.checking:
				progressRow(c, t, "Checking GitHub Releases…")
			case a.update.available != nil:
				up := a.update.available
				helperText(c, t, fmt.Sprintf("Version %s is ready to install. Kasane restarts after it replaces the current version.", up.Version))
				if up.Notes != "" {
					ui.Text(c, up.Notes).FontSize(t.small).TextColor(t.muted).Wrap().MaxLines(6)
				}
				actionRow(c, t, func() {
					if ui.PrimaryButton(c, "Install and restart").Disabled(a.folder.busy() || a.folder.open || a.addPair.busy).Clicked() {
						a.installUpdate()
					}
				})
			default:
				helperText(c, t, "Kasane checks GitHub Releases at launch. You can also check now.")
				if ui.Button(c, "Check for updates").AlignSelf(ui.Start).Clicked() {
					a.checkForUpdatesNow()
				}
			}
			if a.update.err != "" {
				errorBanner(c, t, a.update.err)
			}
		})
	})
}
