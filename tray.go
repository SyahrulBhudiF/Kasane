package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"github.com/egoist/mygo"
)

type trayStatus struct {
	label, pause      string
	canSync, canPause bool
}

func (a *app) installTray() {
	icon := image.NewRGBA(image.Rect(0, 0, 32, 32))
	ink := image.NewUniform(color.Black)
	// Two overlapping sheets, with a transparent gap between them.
	draw.Draw(icon, image.Rect(4, 4, 22, 8), ink, image.Point{}, draw.Src)
	draw.Draw(icon, image.Rect(4, 8, 8, 22), ink, image.Point{}, draw.Src)
	draw.Draw(icon, image.Rect(11, 11, 28, 28), ink, image.Point{}, draw.Src)
	var data bytes.Buffer
	if png.Encode(&data, icon) != nil {
		return
	}
	a.tray, _ = mygo.NewTray(mygo.TrayOptions{ID: "kasane", Icon: data.Bytes(), IconIsTemplate: true})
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
	_, label := a.folderStatus()
	if a.matchesDriveFolder() && !a.paused {
		for _, pair := range a.extraPairs {
			if a.pairConnected(pair) && pair.auto.phase == autoSyncAttention {
				label = "Needs attention"
				break
			}
		}
	}
	state := trayStatus{label: label, pause: a.pauseLabel(),
		canSync:  a.matchesDriveFolder() && !a.paused && !a.shuttingDown,
		canPause: a.matchesDriveFolder() && !a.folder.busy() && !a.shuttingDown}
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
