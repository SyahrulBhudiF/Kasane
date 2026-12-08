package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// componentPreview is a test fixture, not a production window. It renders the
// shared controls in one frame so their labels, states, and theme tokens can be
// reviewed without seeding a real profile.
func componentPreview(c *ui.Context, dark bool, clicked *bool) {
	if dark {
		c.SetTheme(ui.DarkTheme())
	}
	var themeCache ui.Theme
	applyThemeTo(c, &themeCache)
	t := tokens(c)
	ui.Scroll(c).Fill().Background(t.bg).Children(func() {
		ui.Column(c).Padding(24).Gap(16).Children(func() {
			pageHeader(c, t, "Design system", "One vocabulary for every Kasane screen.")
			sidebarItem(c, t, homeIcon, "Overview", true)
			actionRow(c, t, func() {
				viewModeButton(c.Key("grid"), t, gridIcon, "Grid view", true)
				viewModeButton(c.Key("list"), t, listIcon, "List view", false)
			})
			statusPill(c, t, toneSuccess, "Up to date")
			versionSummary(c, t, "On this device", "120 B")
			statusCard(c, t, toneSuccess, "✓", "Connected", "The token is in the OS keyring.", nil)
			statusCard(c, t, toneWarning, "!", "Needs attention", "Reconnect to continue.", func() {
				if ui.Button(c, "Review").Clicked() {
					*clicked = true
				}
			})
			statusCard(c, t, toneDanger, "!", "Offline", "The storage is temporarily unavailable.", nil)
			emptyState(c, t, "Empty state", "Nothing is here yet.")
			errorBanner(c, t, "An actionable error message.")
			helperText(c, t, "Helper copy wraps when a path or instruction is long.")
			sectionTitle(c, t, "List rows")
			listCard(c, t, func() {
				listRow(c, t, func() {
					ui.Text(c, "A list row").FontSize(t.body).TextColor(t.ink)
					helperText(c, t, "Secondary detail")
				})
				divider(c, t)
				listRow(c, t, func() {
					ui.Text(c, "A second row").FontSize(t.body).TextColor(t.ink)
				})
			})
			syncedFolderCard(c, t, "/Users/example/Documents/A very long folder name that should wrap without squeezing the actions", func() {
				if ui.Button(c, "Review again").Clicked() {
					*clicked = true
				}
				ui.Button(c, "Change folder")
			})
			actionRow(c, t, func() {
				if ui.PrimaryButton(c, "Primary").Clicked() {
					*clicked = true
				}
				ui.Button(c, "Secondary")
				ui.Button(c, "Disabled").Disabled(true)
			})
			progressRow(c, t, "Transferring 1 of 2…")
			modalHeader(c, t, "Modal header", "A short explanation.")
		})
	})
}

func TestDesignSystemPreview(t *testing.T) {
	clicked := false
	view := ui.NewTester(func(c *ui.Context) { componentPreview(c, false, &clicked) }, 760, 1400)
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

	dark := ui.NewTester(func(c *ui.Context) { componentPreview(c, true, &clicked) }, 760, 1400)
	if !dark.HasText("Design system") || !dark.HasText("Connected") {
		t.Fatalf("dark preview is incomplete: %q", dark.Texts())
	}
}
