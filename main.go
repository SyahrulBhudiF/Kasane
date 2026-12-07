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
		a.win.OnClosed(func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.closeFolderSetup()
		})
		a.start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
