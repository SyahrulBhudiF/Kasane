package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestOverviewWithoutStorage(t *testing.T) {
	view := ui.NewTester(overview, 760, 580)
	for _, label := range []string{"No storage connected", "No folders are being watched.", "No file activity yet."} {
		if !view.HasText(label) {
			t.Errorf("empty overview is missing %q; shows %q", label, view.Texts())
		}
	}
}
