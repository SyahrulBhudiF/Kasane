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
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "Kasane",
			Width:     1000,
			Height:    650,
			MinWidth:  760,
			MinHeight: 580,
			Content:   ui.View(a.view),
		})
		a.win.OnClose(func(e *mygo.CloseEvent) {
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
			mygo.RunOnMain(func() {
				if a.win == nil {
					return
				}
				a.win.Show()
				a.win.Restore()
				a.win.Focus()
			})
		})
		a.start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
