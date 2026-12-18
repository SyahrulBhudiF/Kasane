package main

import (
	"github.com/egoist/mygo"
)

type trayStatus struct {
	label, pause      string
	canSync, canPause bool
}

func (a *app) installTray() {
	a.tray, _ = mygo.NewTray(mygo.TrayOptions{ID: "kasane", Icon: trayIconPNG, IconIsTemplate: false})
	if a.tray != nil {
		a.refreshTray()
	}
}

func (a *app) pauseLabel() string {
	if a.paused {
		return "Resume sync"
	}
	return "Pause sync"
}

func (a *app) refreshTrayIfAvailable() {
	if a.tray != nil {
		a.refreshTray()
	}
}

func (a *app) refreshTray() {
	a.mu.Lock()
	_, label := a.syncStatus()
	active := a.hasActiveSyncFolder()
	state := trayStatus{label: label, pause: a.pauseLabel(),
		canSync:  active && !a.paused && !a.shuttingDown,
		canPause: active && !a.folder.busy() && !a.shuttingDown}
	changed := a.trayState != state
	a.trayState = state
	a.mu.Unlock()
	if !changed {
		return
	}
	title := "Kasane: " + state.label
	a.tray.SetToolTip(title)
	a.tray.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Label: title, Disabled: true},
		{Label: "Open Kasane", Click: func(*mygo.MenuItem, *mygo.Window) { a.revealWindow() }},
		{Label: "Sync now", Disabled: !state.canSync, Click: func(*mygo.MenuItem, *mygo.Window) { a.publish(a.syncNow) }},
		{Label: state.pause, Disabled: !state.canPause, Click: func(*mygo.MenuItem, *mygo.Window) { a.publish(a.toggleSyncPaused) }},
		{Label: "Settings", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.revealWindow()
			a.publish(func() { a.navigate(screenSettings) })
		}},
		{Label: "Quit Kasane", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	}))
}

func (a *app) revealWindow() {
	a.win.Show()
	a.win.Restore()
	a.win.Focus()
}
