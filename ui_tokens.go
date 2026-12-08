package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	// The brand swatch is lighter; button fill needs contrast with white text.
	lightAccent        = s.Hex("#9c4f40")
	lightAccentHover   = s.Hex("#8d4437")
	lightAccentPressed = s.Hex("#7d3b30")
	darkAccent         = s.Hex("#e0a196")
	darkAccentHover    = s.Hex("#e8b3a9")
	darkAccentPressed  = s.Hex("#d18f84")
	lightAccentText    = s.Hex("#ffffff")
	darkAccentText     = s.Hex("#1b1412")

	lightBg         = s.Hex("#f8f6f3")
	lightSidebar    = s.Hex("#efece8")
	lightCard       = s.Hex("#ffffff")
	lightIconBg     = s.Hex("#ffffff88")
	lightBorder     = s.Hex("#e2ddd7")
	lightInk        = s.Hex("#292724")
	lightMuted      = s.Hex("#655e57")
	lightAccentSoft = s.Hex("#eedbd5")
	lightSuccessBg  = s.Hex("#e8eee4")
	lightSuccessInk = s.Hex("#476240")
	lightWarningBg  = s.Hex("#f4ebdb")
	lightWarningInk = s.Hex("#775520")
	lightDangerBg   = s.Hex("#f7e7e4")
	lightDangerInk  = s.Hex("#8b3a30")

	darkBg         = s.Hex("#171514")
	darkSidebar    = s.Hex("#1f1c1a")
	darkCard       = s.Hex("#262220")
	darkIconBg     = s.Hex("#ffffff14")
	darkBorder     = s.Hex("#3b3430")
	darkInk        = s.Hex("#f4eeea")
	darkMuted      = s.Hex("#b8aaa2")
	darkAccentSoft = s.Hex("#3a2623")
	darkSuccessBg  = s.Hex("#1f2b20")
	darkSuccessInk = s.Hex("#b6d4ae")
	darkWarningBg  = s.Hex("#2e2718")
	darkWarningInk = s.Hex("#e8c37c")
	darkDangerBg   = s.Hex("#331f1c")
	darkDangerInk  = s.Hex("#f0a89f")
)

// applyTheme keeps native controls on the same warm accent as the screens.
// It copies the system theme so its dark/light and platform metrics remain.
// The app owns the destination so a frame installs its theme without
// allocating a new one each time.
func (a *app) applyTheme() {
	c := ui.Current()
	dark := a.theme == "dark" || a.theme != "light" && c.Theme().Dark
	applyThemeTo(&a.themeFrame, dark)
}

func applyThemeTo(next *ui.Theme, dark bool) {
	c := ui.Current()
	base := c.Theme()
	t := tokens()
	accent, hover, pressed, accentText := lightAccent, lightAccentHover, lightAccentPressed, lightAccentText
	if dark {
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
	dark                                        bool
	bg, sidebar, card, iconBg                   s.Color
	border, ink, muted, accent, accentSoft      s.Color
	successBg, successInk                       s.Color
	warningBg, warningInk                       s.Color
	dangerBg, dangerInk                         s.Color
	focus                                       s.Color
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

func tokens() palette {
	c := ui.Current()
	th := c.Theme()
	t := lightPalette
	if th.Dark {
		t = darkPalette
	}
	t.dark = th.Dark
	t.focus = s.Palette.Focus
	return t
}

type statusTone uint8

const (
	toneNeutral statusTone = iota
	toneSuccess
	toneWarning
	toneDanger
)

func (t palette) toneColors(tone statusTone) (bg, ink s.Color) {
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
