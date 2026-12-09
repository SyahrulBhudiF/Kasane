package main

import (
	"fmt"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) updateBanner(t palette) {
	up := a.update.available
	if up == nil || a.update.dismissed {
		return
	}
	statusCard(t, toneNeutral, "↑", "Kasane "+up.Version+" is available",
		"Install it now, or choose Later and install it from Settings.", func() {
			ui.PrimaryButton("Install and restart").Disabled(a.update.installing || a.folder.busy() || a.folder.open || a.addPair.busy).OnClick(func() {
				a.installUpdate()
			})
			// TODO(mygo 1.0): this handler changes a.update.dismissed, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("Later").OnClick(func() {
				a.update.dismissed = true
			})
		})
}

func (a *app) updateSettings(t palette) {
	version := mygo.App.Version()
	if version == "" {
		version = "development"
	}
	sectionTitle(t, "Updates")
	listCard(t, func() {
		listRow(t, func() {
			// TODO(mygo 1.0): .Gap(t.gapS) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(t.gapS)).Children(func() {
				// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				title := "Kasane " + version
				if up := a.update.available; up != nil {
					title = "Update to " + up.Version
				}
				ui.Text(title).Style(s.Grow(1), s.FontSize(t.body), s.FontWeight(s.Bold), s.TextColor(t.ink))
				if a.update.available != nil {
					statusPill(t, toneNeutral, "Update ready")
				}
			})
			if !a.update.enabled {
				helperText(t, "This build doesn’t install updates itself. Use your package manager or download the latest release.")
				return
			}
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case a.update.installing:
				progressRow(t, "Installing the update…")
				ui.ProgressBar(a.update.progress).Style(s.Width(s.Fill)).Label("Update progress")
			case a.update.checking:
				progressRow(t, "Checking GitHub Releases…")
			case a.update.available != nil:
				up := a.update.available
				helperText(t, fmt.Sprintf("Installed version %s. Kasane restarts after installing %s.", version, up.Version))
				if up.Notes != "" {
					// TODO(mygo 1.0): .FontSize(t.small) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(up.Notes).Style(s.FontSize(t.small), s.TextColor(t.muted), s.MaxLines(6))
				}
				actionRow(t, func() {
					ui.PrimaryButton("Install and restart").Disabled(a.folder.busy() || a.folder.open || a.addPair.busy).OnClick(func() {
						a.installUpdate()
					})
				})
			default:
				helperText(t, "Kasane checks GitHub Releases at launch. You can also check now.")
				ui.Button("Check for updates").Style(s.AlignSelf(s.Start)).OnClick(func() {
					a.checkForUpdatesNow()
				})
			}
			if a.update.err != "" {
				errorBanner(t, a.update.err)
			}
		})
	})
}
