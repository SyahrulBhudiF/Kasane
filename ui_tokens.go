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
	lightAccentText    = ui.Hex("#ffffff")
	darkAccentText     = ui.Hex("#1b1412")

	lightBg         = ui.Hex("#f8f6f3")
	lightSidebar    = ui.Hex("#efece8")
	lightCard       = ui.Hex("#ffffff")
	lightIconBg     = ui.Hex("#ffffff88")
	lightBorder     = ui.Hex("#e2ddd7")
	lightInk        = ui.Hex("#292724")
	lightMuted      = ui.Hex("#655e57")
	lightAccentSoft = ui.Hex("#eedbd5")
	lightSuccessBg  = ui.Hex("#e8eee4")
	lightSuccessInk = ui.Hex("#476240")
	lightWarningBg  = ui.Hex("#f4ebdb")
	lightWarningInk = ui.Hex("#775520")
	lightDangerBg   = ui.Hex("#f7e7e4")
	lightDangerInk  = ui.Hex("#8b3a30")

	darkBg         = ui.Hex("#171514")
	darkSidebar    = ui.Hex("#1f1c1a")
	darkCard       = ui.Hex("#262220")
	darkIconBg     = ui.Hex("#ffffff14")
	darkBorder     = ui.Hex("#3b3430")
	darkInk        = ui.Hex("#f4eeea")
	darkMuted      = ui.Hex("#b8aaa2")
	darkAccentSoft = ui.Hex("#3a2623")
	darkSuccessBg  = ui.Hex("#1f2b20")
	darkSuccessInk = ui.Hex("#b6d4ae")
	darkWarningBg  = ui.Hex("#2e2718")
	darkWarningInk = ui.Hex("#e8c37c")
	darkDangerBg   = ui.Hex("#331f1c")
	darkDangerInk  = ui.Hex("#f0a89f")
)

// applyTheme keeps native controls on the same warm accent as the screens.
// It copies the system theme so its dark/light and platform metrics remain.
// The app owns the destination so a frame installs its theme without
// allocating a new one each time.
func (a *app) applyTheme(c *ui.Context) { applyThemeTo(c, &a.themeFrame) }

func applyThemeTo(c *ui.Context, next *ui.Theme) {
	base := c.Theme()
	t := tokens(c)
	accent, hover, pressed, accentText := lightAccent, lightAccentHover, lightAccentPressed, lightAccentText
	if base.Dark {
		accent, hover, pressed, accentText = darkAccent, darkAccentHover, darkAccentPressed, darkAccentText
	}
	*next = *base
	next.Background, next.Surface, next.Border = t.bg, t.card, t.border
	next.SurfaceHover, next.SurfacePressed = t.sidebar, t.accentSoft
	next.Text, next.TextMuted = t.ink, t.muted
	next.Success, next.Warning, next.Danger = t.successInk, t.warningInk, t.dangerInk
	next.Radius, next.Spacing, next.FontSize = t.radius, 4, t.body
	next.Accent, next.AccentHover, next.AccentPressed = accent, hover, pressed
	next.AccentText, next.InactiveAccent = accentText, accent
	next.Focus = accent
	c.SetTheme(next)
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

var (
	lightPalette = palette{
		bg: lightBg, sidebar: lightSidebar, card: lightCard,
		iconBg: lightIconBg, border: lightBorder,
		ink: lightInk, muted: lightMuted,
		accent: lightAccent, accentSoft: lightAccentSoft,
		successBg: lightSuccessBg, successInk: lightSuccessInk,
		warningBg: lightWarningBg, warningInk: lightWarningInk,
		dangerBg: lightDangerBg, dangerInk: lightDangerInk,
		radius: 8, pagePaddingX: 32, pagePaddingY: 24,
		headerSize: 28, subtitleSize: 14, sectionSize: 16, body: 14,
		small: 13, micro: 12, gapS: 8, gapM: 16, gapL: 24,
	}
	darkPalette = palette{
		bg: darkBg, sidebar: darkSidebar, card: darkCard,
		iconBg: darkIconBg, border: darkBorder,
		ink: darkInk, muted: darkMuted,
		accent: darkAccent, accentSoft: darkAccentSoft,
		successBg: darkSuccessBg, successInk: darkSuccessInk,
		warningBg: darkWarningBg, warningInk: darkWarningInk,
		dangerBg: darkDangerBg, dangerInk: darkDangerInk,
		radius: 8, pagePaddingX: 32, pagePaddingY: 24,
		headerSize: 28, subtitleSize: 14, sectionSize: 16, body: 14,
		small: 13, micro: 12, gapS: 8, gapM: 16, gapL: 24,
	}
)

func tokens(c *ui.Context) palette {
	th := c.Theme()
	t := lightPalette
	if th.Dark {
		t = darkPalette
	}
	t.focus = th.Focus
	return t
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
