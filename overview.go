package main

import "github.com/egoist/mygo/ui"

var (
	background = ui.Hex("#fbf8f7")
	sidebar    = ui.Hex("#f2ecea")
	ink        = ui.Hex("#21201e")
	muted      = ui.Hex("#625b57")
	border     = ui.Hex("#e5ddda")
	accent     = ui.Hex("#873f35")
	mark       = ui.MustParseSVG([]byte(`<svg viewBox="0 0 48 48">
		<path fill="#bf7164" d="M3 33l21-12 21 12-21 12z"/>
		<path fill="#e7afa4" d="M3 24l21-12 21 12-21 12z"/>
		<path fill="#a75246" d="M3 16l21-12 21 12v3L24 31 3 19z"/>
		<path fill="#d18375" d="M3 16 24 4l21 12-21 12z"/>
	</svg>`))
)

func overview(c *ui.Context) {
	ui.Row(c).Fill().AlignItems(ui.Stretch).Background(background).Children(func() {
		ui.Column(c).Width(206).Shrink(0).Background(sidebar).Padding(28, 20).Gap(32).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Image(c, mark).Width(40).Height(40)
				ui.Text(c, "Kasane").FontSize(26).Bold().TextColor(ink)
			})
			ui.Row(c).FillWidth().Radius(12).Background(ui.Hex("#ecd7d2")).Padding(12, 16).Children(func() {
				ui.Text(c, "Overview").FontSize(15).Bold().TextColor(accent)
			})
			ui.Spacer(c)
			ui.Text(c, "Your files, your storage.").FontSize(13).TextColor(muted)
		})

		ui.Column(c).Grow(1).Padding(34, 32).Gap(24).Children(func() {
			ui.Column(c).Gap(5).Children(func() {
				ui.Text(c, "Overview").FontSize(36).Bold().TextColor(ink)
				ui.Text(c, "A local-first workspace for your files.").FontSize(17).TextColor(muted)
			})

			ui.Row(c).FillWidth().Radius(15).Padding(18).Gap(14).AlignItems(ui.Center).
				Background(ui.Hex("#e9eee6")).Children(func() {
				ui.Row(c).Width(38).Height(38).Radius(19).Center().Background(ui.Hex("#d4dfcf")).Children(func() {
					ui.Text(c, "–").FontSize(23).Bold().TextColor(ui.Hex("#455844"))
				})
				ui.Column(c).Gap(4).Children(func() {
					ui.Text(c, "No storage connected").FontSize(19).Bold().TextColor(ink)
					ui.Text(c, "Cloud connections aren’t available in this starter build.").FontSize(14).TextColor(muted).Wrap()
				})
			})

			emptySection(c, "Synced Folders", "No folders are being watched.")
			emptySection(c, "Recent Activity", "No file activity yet.")
			ui.Spacer(c)
			ui.Text(c, "LOCAL ONLY").FontSize(12).Bold().TextColor(accent)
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
