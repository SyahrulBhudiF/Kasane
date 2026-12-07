package main

import "github.com/egoist/mygo/ui"

func pageHeader(c *ui.Context, t palette, title, subtitle string) {
	ui.Column(c).Gap(5).Children(func() {
		ui.Text(c, title).FontSize(t.headerSize).Bold().TextColor(t.ink)
		ui.Text(c, subtitle).FontSize(t.subtitleSize).TextColor(t.muted).Wrap()
	})
}

func sectionTitle(c *ui.Context, t palette, title string) {
	ui.Text(c, title).FontSize(t.sectionSize).Bold().TextColor(t.ink)
}

func helperText(c *ui.Context, t palette, text string) {
	ui.Text(c, text).FontSize(t.small).TextColor(t.muted).Wrap()
}

func errorBanner(c *ui.Context, t palette, text string) {
	ui.Row(c).FillWidth().Radius(t.radius).Padding(12).Background(t.dangerBg).Children(func() {
		ui.Text(c, text).FontSize(t.small).TextColor(t.dangerInk).Wrap()
	})
}

func statusCard(c *ui.Context, t palette, tone statusTone, symbol, title, detail string, actions func()) {
	bg, iconInk := t.toneColors(tone)
	ui.Row(c).FillWidth().Radius(15).Padding(18).Gap(14).AlignItems(ui.Center).Background(bg).Children(func() {
		if symbol != "" {
			iconCircle(c, t, iconInk, symbol)
		}
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(19).Bold().TextColor(t.ink).Wrap()
			if detail != "" {
				ui.Text(c, detail).FontSize(t.body).TextColor(t.muted).Wrap()
			}
			if actions != nil {
				ui.Row(c).Gap(t.gapS).AlignItems(ui.Center).Children(actions)
			}
		})
	})
}

func emptyState(c *ui.Context, t palette, title, description string) {
	ui.Column(c).Gap(t.gapM).Children(func() {
		sectionTitle(c, t, title)
		ui.Row(c).FillWidth().Radius(13).Border(1, t.border).Padding(18).Children(func() {
			ui.Text(c, description).FontSize(15).TextColor(t.muted).Wrap()
		})
	})
}

func modalHeader(c *ui.Context, t palette, title, subtitle string) {
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, title).FontSize(24).Bold().TextColor(t.ink).Wrap()
		if subtitle != "" {
			ui.Text(c, subtitle).FontSize(t.body).TextColor(t.muted).Wrap()
		}
	})
}

func actionRow(c *ui.Context, t palette, actions func()) {
	ui.Row(c).Gap(t.gapS).Children(actions)
}

func listCard(c *ui.Context, t palette, children func()) {
	ui.Column(c).FillWidth().Radius(13).Border(1, t.border).Children(children)
}

func listRow(c *ui.Context, t palette, children func()) {
	ui.Column(c).FillWidth().Padding(12, 16).Gap(t.gapS).Children(children)
}

func divider(c *ui.Context, t palette) {
	ui.Row(c).FillWidth().Height(1).Background(t.border)
}

func iconCircle(c *ui.Context, t palette, ink ui.Color, symbol string) {
	ui.Row(c).Width(38).Height(38).Radius(19).Center().Background(t.iconBg).Children(func() {
		ui.Text(c, symbol).FontSize(21).Bold().TextColor(ink)
	})
}

// syncedFolderCard keeps the full path and its actions on separate lines so a
// long path wraps without squeezing the buttons.
func syncedFolderCard(c *ui.Context, t palette, path string, actions func()) {
	ui.Row(c).FillWidth().Radius(15).Padding(18).Gap(t.gapM).Background(t.successBg).Children(func() {
		iconCircle(c, t, t.successInk, "✓")
		ui.Column(c).Grow(1).Gap(t.gapS).Children(func() {
			ui.Text(c, "Synced folder").FontSize(19).Bold().TextColor(t.ink)
			ui.Text(c, path).FontSize(t.body).TextColor(t.muted).Wrap()
			actionRow(c, t, actions)
		})
	})
}

func progressRow(c *ui.Context, t palette, label string) {
	ui.Row(c).Gap(t.gapS).AlignItems(ui.Center).Children(func() {
		ui.Spinner(c).Width(18).Height(18)
		ui.Text(c, label).FontSize(t.body).TextColor(t.muted).Wrap()
	})
}
