package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.WhenReady(func() {
		configureCrashLog()
		a := newApp(appOptions{})
		a.logInfo("started version=" + mygo.App.Version())
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "Kasane",
			Width:     1000,
			Height:    650,
			MinWidth:  760,
			MinHeight: 580,
			Content:   ui.View(a.view),
		})
		a.applyThemeSource()
		if err := a.win.SetIcon(appIconPNG); err != nil {
			a.logErrorText("window icon", err.Error())
		}
		if err := mygo.App.Dock.SetIcon(appIconPNG); err != nil {
			a.logErrorText("dock icon", err.Error())
		}
		a.win.OnClose(func(e *mygo.CloseEvent) {
			if a.tray != nil && !a.shuttingDown {
				e.PreventDefault()
				a.win.Hide()
				return
			}
			if a.beginShutdown(func() { a.win.Destroy() }) {
				e.PreventDefault()
			}
		})
		a.win.OnClosed(func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.closeFolderSetup()
		})
		mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
			if a.beginShutdown(func() { mygo.App.Quit() }) {
				e.PreventDefault()
			}
		})
		mygo.App.OnSecondInstance(func(args []string, workingDir string) {
			mygo.RunOnMain(a.revealWindow)
		})
		a.installTray()
		a.start()
		a.checkForUpdates()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
