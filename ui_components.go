package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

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
	fileIcon     = outline("M6 3h8l4 4v14H6zM14 3v5h4")
	activityIcon = outline("M2 12h5l3-7 4 14 3-7h5")
	historyIcon  = outline("M3 12a9 9 0 1 1 2.6 6.4M3 5v7h7M12 7v5l4 2")
	settingsIcon = outline("M9 3h6l1 3 3 1 2 4-2 3v3l-4 3-3-1-3 1-4-3v-3l-2-3 2-4 3-1zM15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0z")
	cloudIcon    = outline("M6 19a4 4 0 0 1-.5-8 6.5 6.5 0 0 1 12.5-1.5A4.8 4.8 0 1 1 18 19z")
	gridIcon     = outline("M4 4h6v6H4z M14 4h6v6h-6z M4 14h6v6H4z M14 14h6v6h-6z")
	listIcon     = outline("M4 6h2m3 0h11M4 12h2m3 0h11M4 18h2m3 0h11")
	uploadIcon   = outline("M12 16V4m0 0-4 4m4-4 4 4M5 20h14")
)

var fileGlyph = ui.MustParseSVG([]byte(`<svg viewBox="0 0 48 48">
	<path fill="#e8ded6" stroke="#a89b90" stroke-width="1.3" d="M13 5h15l10 10v24a4 4 0 0 1-4 4H13a4 4 0 0 1-4-4V9a4 4 0 0 1 4-4z"/>
	<path fill="none" stroke="#a89b90" stroke-width="1.3" d="M28 5v10h10M16 24h15M16 31h11"/>
</svg>`))

func viewModeButton(t palette, icon lineIcon, label string, selected bool, onClick func()) {
	bg := t.bg
	if selected {
		bg = t.accentSoft
	}
	b := ui.ButtonBase().Role(ui.RoleButton).Label(label).AccessSelected(selected).Tooltip(label).
		Style(s.Width(34), s.Height(32), s.Radius(t.radius), s.Align(s.Center), s.Justify(s.Center),
			s.Background(bg), s.Hover(s.Background(t.bg))).
		FocusRing(true).FocusRingColor(t.focus)
	b.OnClick(onClick)
	b.Children(func() { drawIcon(icon, t.dark) })
}

func drawIcon(icon lineIcon, dark bool) {
	drawIconSized(icon, dark, 17)
}

func drawIconSized(icon lineIcon, dark bool, size float32) {
	image := icon.light
	if dark {
		image = icon.dark
	}
	ui.Image(image).Style(s.Width(size), s.Height(size), s.NoShrink(true))
}

func sidebarItem(t palette, icon lineIcon, label string, active bool, onClick func()) {
	bg := s.Transparent
	if active {
		bg = t.accentSoft
	}
	item := ui.ButtonBase().Style(s.Width(s.Fill), s.Radius(t.radius), s.Padding(8, 10), s.Gap(t.gapS),
		s.Justify(s.Start), s.Align(s.Center), s.Background(bg), s.Hover(s.Background(t.card))).
		Role(ui.RoleButton).Label(label).AccessSelected(active).
		FocusRing(true).FocusRingColor(t.focus)
	item.OnClick(onClick)
	item.Children(func() {
		drawIcon(icon, t.dark)
		weight := s.Regular
		if active {
			weight = s.Bold
		}
		ui.Text(label).Style(s.FontSize(t.small), s.TextColor(t.ink), s.FontWeight(weight))
	})
}

func statusPill(t palette, tone statusTone, label string) {
	bg, ink := t.toneColors(tone)
	ui.Row().Style(s.Radius(12), s.Padding(4, 8), s.Align(s.Center), s.Gap(6), s.Background(bg), s.NoShrink(true)).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(ink))
		ui.Text(label).Style(s.FontSize(t.micro), s.TextColor(ink), s.SingleLine(true))
	})
}

func pageHeader(t palette, title, subtitle string) {
	ui.Column().Style(s.Gap(5)).Children(func() {
		ui.Text(title).Style(s.FontSize(t.headerSize), s.FontWeight(s.Bold), s.TextColor(t.ink))
		ui.Text(subtitle).Style(s.FontSize(t.subtitleSize), s.TextColor(t.muted))
	})
}

func sectionTitle(t palette, title string) {
	ui.Text(title).Style(s.FontSize(t.sectionSize), s.FontWeight(s.Bold), s.TextColor(t.ink))
}

func helperText(t palette, text string) {
	ui.Text(text).Style(s.FontSize(t.small), s.TextColor(t.muted))
}

func errorBanner(t palette, text string) {
	ui.Row().Style(s.Width(s.Fill), s.Radius(t.radius), s.Padding(12), s.Background(t.dangerBg)).Children(func() {
		ui.Text(text).Style(s.FontSize(t.small), s.TextColor(t.dangerInk))
	})
}

func statusCard(t palette, tone statusTone, symbol, title, detail string, actions func()) {
	statusCardWithProgress(t, tone, symbol, title, detail, -1, actions)
}

func statusCardWithProgress(t palette, tone statusTone, symbol, title, detail string, progress float64, actions func()) {
	bg, iconInk := t.toneColors(tone)
	ui.Row().Style(s.Width(s.Fill), s.Radius(t.radius), s.BorderWidth(1), s.BorderColor(t.border),
		s.Padding(t.gapM), s.Gap(t.gapM), s.Align(s.Start), s.Background(bg)).Children(func() {
		if symbol != "" {
			iconCircle(t, iconInk, symbol)
		}
		ui.Column().Style(s.Grow(1), s.Gap(6)).Children(func() {
			ui.Text(title).Style(s.FontSize(t.sectionSize), s.FontWeight(s.Bold), s.TextColor(t.ink))
			if detail != "" {
				ui.Text(detail).Style(s.FontSize(t.body), s.TextColor(t.muted))
			}
			if progress >= 0 {
				ui.ProgressBar(progress).Style(s.Width(s.Fill)).Label("Sync progress")
			}
			if actions != nil {
				ui.Row().Style(s.Gap(t.gapS), s.Align(s.Center)).Children(actions)
			}
		})
	})
}

func emptyState(t palette, title, description string) {
	ui.Column().Style(s.Gap(t.gapM)).Children(func() {
		sectionTitle(t, title)
		listCard(t, func() {
			listRow(t, func() {
				ui.Text(description).Style(s.FontSize(15), s.TextColor(t.muted))
			})
		})
	})
}

func modalHeader(t palette, title, subtitle string) {
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text(title).Style(s.FontSize(24), s.FontWeight(s.Bold), s.TextColor(t.ink))
		if subtitle != "" {
			ui.Text(subtitle).Style(s.FontSize(t.body), s.TextColor(t.muted))
		}
	})
}

func actionRow(t palette, actions func()) {
	ui.Row().Style(s.Gap(t.gapS)).Children(actions)
}

func versionSummary(t palette, label, detail string) {
	ui.Column().Style(s.Basis(0), s.Grow(1), s.Gap(4), s.Padding(8), s.Radius(t.radius), s.Background(t.bg)).Children(func() {
		ui.Text(label).Style(s.FontSize(t.small), s.FontWeight(s.Bold), s.TextColor(t.ink))
		helperText(t, detail)
	})
}

func listCard(t palette, children func()) {
	ui.Column().Style(s.Width(s.Fill), s.Radius(t.radius), s.BorderWidth(1), s.BorderColor(t.border), s.Background(t.card)).Children(children)
}

func listRow(t palette, children func()) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(t.gapS)).Children(children)
}

func divider(t palette) {
	ui.Row().Style(s.Width(s.Fill), s.Height(1), s.Background(t.border))
}

func iconCircle(t palette, ink s.Color, symbol string) {
	ui.Row().Style(s.Width(38), s.Height(38), s.Radius(19), s.Align(s.Center), s.Justify(s.Center), s.Background(t.iconBg)).Children(func() {
		ui.Text(symbol).Style(s.FontSize(21), s.FontWeight(s.Bold), s.TextColor(ink))
	})
}

// syncedFolderCard keeps the full path and its actions on separate lines so a
// long path wraps without squeezing the buttons.
func syncedFolderCard(t palette, path string, actions func()) {
	statusCard(t, toneSuccess, "✓", "Synced folder", path, actions)
}

func progressRow(t palette, label string) {
	ui.Row().Style(s.Gap(t.gapS), s.Align(s.Center)).Children(func() {
		ui.Spinner().Style(s.Width(18), s.Height(18))
		ui.Text(label).Style(s.FontSize(t.body), s.TextColor(t.muted))
	})
}
