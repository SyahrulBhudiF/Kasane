package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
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
		a.start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
