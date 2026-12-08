package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// componentPreview is a test fixture, not a production window. It renders the
// shared controls in one frame so their labels, states, and theme tokens can be
// reviewed without seeding a real profile.
func componentPreview(dark bool, clicked *bool) {
	c := ui.Current()
	if dark {
		c.SetTheme(ui.DarkTheme())
	}
	var themeCache ui.Theme
	applyThemeTo(&themeCache, dark)
	t := tokens()
	// TODO(mygo 1.0): .Background(t.bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(t.bg)).Children(func() {
		ui.Column().Style(s.Padding(24), s.Gap(16)).Children(func() {
			pageHeader(t, "Design system", "One vocabulary for every Kasane screen.")
			sidebarItem(t, homeIcon, "Overview", true, func() {})
			actionRow(t, func() {
				// TODO(mygo 1.0): viewModeButton no longer takes a context: give the key to the element it makes with .Key
				viewModeButton(t, gridIcon, "Grid view", true, func() {})
				// TODO(mygo 1.0): viewModeButton no longer takes a context: give the key to the element it makes with .Key
				viewModeButton(t, listIcon, "List view", false, func() {})
			})
			statusPill(t, toneSuccess, "Up to date")
			versionSummary(t, "On this device", "120 B")
			statusCard(t, toneSuccess, "✓", "Connected", "The token is in the OS keyring.", nil)
			statusCard(t, toneWarning, "!", "Needs attention", "Reconnect to continue.", func() {
				// TODO(mygo 1.0): this handler changes *clicked, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("Review").OnClick(func() {
					*clicked = true
				})
			})
			statusCard(t, toneDanger, "!", "Offline", "The storage is temporarily unavailable.", nil)
			emptyState(t, "Empty state", "Nothing is here yet.")
			errorBanner(t, "An actionable error message.")
			helperText(t, "Helper copy wraps when a path or instruction is long.")
			sectionTitle(t, "List rows")
			listCard(t, func() {
				listRow(t, func() {
					// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("A list row").Style(s.FontSize(t.body), s.TextColor(t.ink))
					helperText(t, "Secondary detail")
				})
				divider(t)
				listRow(t, func() {
					// TODO(mygo 1.0): .FontSize(t.body) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(t.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("A second row").Style(s.FontSize(t.body), s.TextColor(t.ink))
				})
			})
			syncedFolderCard(t, "/Users/example/Documents/A very long folder name that should wrap without squeezing the actions", func() {
				ui.Button("Review again").OnClick(func() {
					*clicked = true
				})
				ui.Button("Change folder")
			})
			actionRow(t, func() {
				ui.PrimaryButton("Primary").OnClick(func() {
					*clicked = true
				})
				ui.Button("Secondary")
				ui.Button("Disabled").Disabled(true)
			})
			progressRow(t, "Transferring 1 of 2…")
			modalHeader(t, "Modal header", "A short explanation.")
		})
	})
}

func TestDesignSystemPreview(t *testing.T) {
	clicked := false
	view := newTestView(func() { componentPreview(false, &clicked) }, 760, 1400)
	for _, text := range []string{"Design system", "Overview", "Up to date", "On this device", "Connected", "Needs attention", "Offline", "Empty state", "An actionable error message.", "A list row", "A second row", "Primary", "Disabled", "Transferring 1 of 2…", "Modal header"} {
		if !view.HasText(text) {
			t.Fatalf("preview is missing %q: %q", text, view.Texts())
		}
	}
	if err := view.Click("Review"); err != nil {
		t.Fatal(err)
	}
	if !clicked {
		t.Fatal("enabled action did not run")
	}
	clicked = false
	if err := view.Click("Disabled"); err != nil {
		t.Fatal(err)
	}
	if clicked {
		t.Fatal("disabled action ran")
	}
	if err := view.Click("Primary"); err != nil {
		t.Fatal(err)
	}
	if !clicked {
		t.Fatal("primary action did not run")
	}

	dark := newTestView(func() { componentPreview(true, &clicked) }, 760, 1400)
	if !dark.HasText("Design system") || !dark.HasText("Connected") {
		t.Fatalf("dark preview is incomplete: %q", dark.Texts())
	}
}
