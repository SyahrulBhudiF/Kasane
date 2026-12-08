package main

import "github.com/egoist/mygo/ui"

var mark = ui.MustParseSVG([]byte(`<svg viewBox="0 0 48 48">
	<path fill="#cf9f94" d="M2 33 24 21 46 33 24 45z"/>
	<path fill="#deb0a4" stroke="#f8f6f3" stroke-width="1" d="M2 24 24 12 46 24 24 36z"/>
	<path fill="#b96d5c" stroke="#f8f6f3" stroke-width="1" d="M2 15 24 3 46 15 24 27z"/>
</svg>`))

var landscape = ui.MustParseSVG([]byte(`<svg viewBox="0 0 256 144">
	<circle cx="169" cy="43" r="25" fill="#dba99b"/>
	<path fill="#d3c9b8" d="M4 122 58 87 87 104 133 50 200 103 222 88 252 122Z"/>
	<path fill="#f5eee4" d="M100 87 133 50 174 83 148 75 143 84 133 72 121 83 116 77Z"/>
	<path fill="#a7ab96" d="M4 122 51 104 92 110 130 122 187 107 225 112 252 122Z"/>
</svg>`))

// Outline icons share geometry across appearances. Text carries the accessible name.
type lineIcon struct{ light, dark *ui.SVG }

func outline(path string) lineIcon {
	svg := func(stroke string) *ui.SVG {
		return ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24"><path fill="none" stroke="` + stroke + `" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" d="` + path + `"/></svg>`))
	}
	return lineIcon{svg("#292724"), svg("#f4eeea")}
}

var (
	homeIcon     = outline("M3 10 12 3l9 7M5 9v11h14V9M10 20v-6h4v6")
	folderIcon   = outline("M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM3 10h18")
	activityIcon = outline("M2 12h5l3-7 4 14 3-7h5")
	historyIcon  = outline("M3 12a9 9 0 1 1 2.6 6.4M3 5v7h7M12 7v5l4 2")
	settingsIcon = outline("M9 3h6l1 3 3 1 2 4-2 3v3l-4 3-3-1-3 1-4-3v-3l-2-3 2-4 3-1zM15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0z")
	cloudIcon    = outline("M6 19a4 4 0 0 1-.5-8 6.5 6.5 0 0 1 12.5-1.5A4.8 4.8 0 1 1 18 19z")
	gridIcon     = outline("M4 4h6v6H4z M14 4h6v6h-6z M4 14h6v6H4z M14 14h6v6h-6z")
	listIcon     = outline("M4 6h2m3 0h11M4 12h2m3 0h11M4 18h2m3 0h11")
)

var folderGlyph = ui.MustParseSVG([]byte(`<svg viewBox="0 0 48 48">
	<path fill="#bd7850" d="M3 13a4 4 0 0 1 4-4h12l5 5h17a4 4 0 0 1 4 4v18H3z"/>
	<path fill="#e7aa66" d="M7 19h34a4 4 0 0 1 4 4v13a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4V23a4 4 0 0 1 4-4z"/>
	<path stroke="#f4c694" stroke-width="1.4" stroke-linecap="round" d="M8 22h32"/>
</svg>`))

var fileGlyph = ui.MustParseSVG([]byte(`<svg viewBox="0 0 48 48">
	<path fill="#e8ded6" stroke="#a89b90" stroke-width="1.3" d="M13 5h15l10 10v24a4 4 0 0 1-4 4H13a4 4 0 0 1-4-4V9a4 4 0 0 1 4-4z"/>
	<path fill="none" stroke="#a89b90" stroke-width="1.3" d="M28 5v10h10M16 24h15M16 31h11"/>
</svg>`))

func viewModeButton(c *ui.Context, t palette, icon lineIcon, label string, selected bool) bool {
	b := ui.ButtonBase(c).Role(ui.RoleButton).Label(label).AccessSelected(selected).Tooltip(label).
		Size(34, 32).Radius(t.radius).Center().FocusRing(true).FocusRingColor(t.focus)
	if selected {
		b.Background(t.accentSoft)
	} else if b.Hovered() {
		b.Background(t.bg)
	}
	b.Children(func() { drawIcon(c, icon) })
	return b.Clicked()
}

func drawIcon(c *ui.Context, icon lineIcon) {
	image := icon.light
	if c.Theme().Dark {
		image = icon.dark
	}
	ui.Image(c, image).Size(17, 17).Shrink(0)
}

func sidebarItem(c *ui.Context, t palette, icon lineIcon, label string, active bool) bool {
	item := ui.ButtonBase(c).FillWidth().Radius(t.radius).Padding(8, 10).Gap(t.gapS).
		Justify(ui.Start).AlignItems(ui.Center).Role(ui.RoleButton).Label(label).AccessSelected(active).
		FocusRing(true).FocusRingColor(t.focus)
	if active {
		item.Background(t.accentSoft)
	} else if item.Hovered() {
		item.Background(t.card)
	}
	item.Children(func() {
		drawIcon(c, icon)
		text := ui.Text(c, label).FontSize(t.small).TextColor(t.ink)
		if active {
			text.Bold()
		}
	})
	return item.Clicked()
}

func statusPill(c *ui.Context, t palette, tone statusTone, label string) {
	bg, ink := t.toneColors(tone)
	ui.Row(c).Radius(12).Padding(4, 8).AlignItems(ui.Center).Gap(6).Background(bg).Shrink(0).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(ink)
		ui.Text(c, label).FontSize(t.micro).TextColor(ink).SingleLine()
	})
}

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
	ui.Row(c).FillWidth().Radius(t.radius).Border(1, t.border).Padding(t.gapM).Gap(t.gapM).AlignItems(ui.Start).Background(bg).Children(func() {
		if symbol != "" {
			iconCircle(c, t, iconInk, symbol)
		}
		ui.Column(c).Grow(1).Gap(6).Children(func() {
			ui.Text(c, title).FontSize(t.sectionSize).Bold().TextColor(t.ink).Wrap()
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
		listCard(c, t, func() {
			listRow(c, t, func() {
				ui.Text(c, description).FontSize(15).TextColor(t.muted).Wrap()
			})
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

func versionSummary(c *ui.Context, t palette, label, detail string) {
	ui.Column(c).Basis(0).Grow(1).Gap(4).Padding(8).Radius(t.radius).Background(t.bg).Children(func() {
		ui.Text(c, label).FontSize(t.small).Bold().TextColor(t.ink).Wrap()
		helperText(c, t, detail)
	})
}

func listCard(c *ui.Context, t palette, children func()) {
	ui.Column(c).FillWidth().Radius(t.radius).Border(1, t.border).Background(t.card).Children(children)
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
	statusCard(c, t, toneSuccess, "✓", "Synced folder", path, actions)
}

func progressRow(c *ui.Context, t palette, label string) {
	ui.Row(c).Gap(t.gapS).AlignItems(ui.Center).Children(func() {
		ui.Spinner(c).Width(18).Height(18)
		ui.Text(c, label).FontSize(t.body).TextColor(t.muted).Wrap()
	})
}
