package main

import "github.com/egoist/mygo/ui"

var (
	// The brand swatch is lighter; button fill needs contrast with white text.
	lightAccent        = ui.Hex("#9c4f40")
	lightAccentHover   = ui.Hex("#8d4437")
	lightAccentPressed = ui.Hex("#7d3b30")
	darkAccent         = ui.Hex("#e0a196")
	darkAccentHover    = ui.Hex("#e8b3a9")
	darkAccentPressed  = ui.Hex("#d18f84")
)

// applyTheme keeps native controls on the same warm accent as the screens.
// It copies the system theme so its dark/light and platform metrics remain.
func applyTheme(c *ui.Context) {
	th := *c.Theme()
	t := tokens(c)
	th.Background, th.Surface, th.Border = t.bg, t.card, t.border
	th.SurfaceHover, th.SurfacePressed = t.sidebar, t.accentSoft
	th.Text, th.TextMuted = t.ink, t.muted
	th.Success, th.Warning, th.Danger = t.successInk, t.warningInk, t.dangerInk
	th.Radius, th.Spacing, th.FontSize = t.radius, 4, t.body
	if th.Dark {
		th.Accent, th.AccentHover, th.AccentPressed = darkAccent, darkAccentHover, darkAccentPressed
		th.AccentText, th.InactiveAccent = ui.Hex("#1b1412"), darkAccent
		th.Focus = darkAccent
	} else {
		th.Accent, th.AccentHover, th.AccentPressed = lightAccent, lightAccentHover, lightAccentPressed
		th.AccentText, th.InactiveAccent = ui.Hex("#ffffff"), lightAccent
		th.Focus = lightAccent
	}
	c.SetTheme(&th)
}

// palette is the presentation data every screen reads. It follows the system
// appearance through MyGO's Theme; screens never hard-code their own colors.
type palette struct {
	bg, sidebar, card, iconBg                   ui.Color
	border, ink, muted, accent, accentSoft      ui.Color
	successBg, successInk                       ui.Color
	warningBg, warningInk                       ui.Color
	dangerBg, dangerInk                         ui.Color
	focus                                       ui.Color
	radius, pagePaddingX, pagePaddingY          float32
	headerSize, subtitleSize, sectionSize, body float32
	small, micro, gapS, gapM, gapL              float32
}

func tokens(c *ui.Context) palette {
	th := c.Theme()
	if th.Dark {
		return palette{
			bg: ui.Hex("#171514"), sidebar: ui.Hex("#1f1c1a"), card: ui.Hex("#262220"),
			iconBg: ui.Hex("#ffffff14"), border: ui.Hex("#3b3430"),
			ink: ui.Hex("#f4eeea"), muted: ui.Hex("#b8aaa2"),
			accent: darkAccent, accentSoft: ui.Hex("#3a2623"),
			successBg: ui.Hex("#1f2b20"), successInk: ui.Hex("#b6d4ae"),
			warningBg: ui.Hex("#2e2718"), warningInk: ui.Hex("#e8c37c"),
			dangerBg: ui.Hex("#331f1c"), dangerInk: ui.Hex("#f0a89f"),
			focus:  th.Focus,
			radius: 8, pagePaddingX: 32, pagePaddingY: 24,
			headerSize: 28, subtitleSize: 14, sectionSize: 16, body: 14,
			small: 13, micro: 12, gapS: 8, gapM: 16, gapL: 24,
		}
	}
	return palette{
		bg: ui.Hex("#f8f6f3"), sidebar: ui.Hex("#efece8"), card: ui.Hex("#ffffff"),
		iconBg: ui.Hex("#ffffff88"), border: ui.Hex("#e2ddd7"),
		ink: ui.Hex("#292724"), muted: ui.Hex("#655e57"),
		accent: lightAccent, accentSoft: ui.Hex("#eedbd5"),
		successBg: ui.Hex("#e8eee4"), successInk: ui.Hex("#476240"),
		warningBg: ui.Hex("#f4ebdb"), warningInk: ui.Hex("#775520"),
		dangerBg: ui.Hex("#f7e7e4"), dangerInk: ui.Hex("#8b3a30"),
		focus:  th.Focus,
		radius: 8, pagePaddingX: 32, pagePaddingY: 24,
		headerSize: 28, subtitleSize: 14, sectionSize: 16, body: 14,
		small: 13, micro: 12, gapS: 8, gapM: 16, gapL: 24,
	}
}

type statusTone uint8

const (
	toneNeutral statusTone = iota
	toneSuccess
	toneWarning
	toneDanger
)

func (t palette) toneColors(tone statusTone) (bg, ink ui.Color) {
	switch tone {
	case toneSuccess:
		return t.successBg, t.successInk
	case toneWarning:
		return t.warningBg, t.warningInk
	case toneDanger:
		return t.dangerBg, t.dangerInk
	default:
		return t.card, t.muted
	}
}
