package main

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// uiSignals is the state the view follows. The engine keeps its own state in
// the app fields; publish copies the visible parts into these signals, and
// the view rebuilds only the regions that read them.
type uiSignals struct {
	page, footer *ui.Signal[uint64]
	nav          *ui.Signal[appScreen]
	theme        *ui.Signal[string]

	connectOpen    *ui.Signal[bool]
	folderOpen     *ui.Signal[bool]
	addPairOpen    *ui.Signal[bool]
	settingsOpen   *ui.Signal[bool]
	confirmOpen    *ui.Signal[bool]
	restoreOpen    *ui.Signal[bool]
	previewOpen    *ui.Signal[bool]
	dragOver       *ui.Signal[bool]
	addPairName    *ui.Signal[string]
	newFolder      *ui.Signal[string]
	folderAccounts *ui.Signal[[]string]
}

func newUISignals() *uiSignals {
	return &uiSignals{
		page:           ui.NewSignal(uint64(0)),
		footer:         ui.NewSignal(uint64(0)),
		nav:            ui.NewSignal(screenOverview),
		theme:          ui.NewSignal("system"),
		connectOpen:    ui.NewSignal(false),
		folderOpen:     ui.NewSignal(false),
		addPairOpen:    ui.NewSignal(false),
		settingsOpen:   ui.NewSignal(false),
		confirmOpen:    ui.NewSignal(false),
		restoreOpen:    ui.NewSignal(false),
		previewOpen:    ui.NewSignal(false),
		dragOver:       ui.NewSignal(false),
		addPairName:    ui.NewSignal(""),
		newFolder:      ui.NewSignal("Kasane"),
		folderAccounts: ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
	}
}

// syncUI publishes the current app state to the view. It runs on the UI
// thread, from publish or a handler.
func (a *app) syncUI() {
	if a.ui == nil {
		return
	}
	a.ui.page.Set(a.ui.page.Peek() + 1)
	a.ui.footer.Set(a.ui.footer.Peek() + 1)
	a.ui.nav.Set(a.screen)
	a.ui.theme.Set(a.theme)
	a.ui.connectOpen.Set(a.connectOpen || a.connectBusy)
	a.ui.folderOpen.Set(a.folder.open)
	a.ui.addPairOpen.Set(a.addPair.open || (a.addPair.busy && a.addPair.path != ""))
	a.ui.settingsOpen.Set(a.browser.settings)
	a.ui.confirmOpen.Set(a.confirmDisconnect)
	a.ui.restoreOpen.Set(a.hist.restoreOpen)
	a.ui.previewOpen.Set(a.preview.open)
}
