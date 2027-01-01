package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"

	"github.com/joysfera/parcp-desktop/ui"
)

func main() {
	a := app.NewWithID("com.parcp.parcp-desktop")
	w := a.NewWindow("PARCP Desktop — USB File Transfer")

	w.Resize(fyne.NewSize(900, 600))
	state := ui.NewApp(a, w)
	w.SetMainMenu(ui.MakeMenu(state))
	w.SetContent(state.Content())
	w.SetMaster() // closing it closes the viewers as well

	w.Show()

	// Focus the sink (the zero-size Tab grabber we embedded in Content())
	// *after* Show(). Calling Focus before the window is visible / content
	// tree is attached produces exactly:
	//   "Failed to focus object which is not part of the canvas’ content..."
	if sink := state.KeyboardSink(); sink != nil {
		w.Canvas().Focus(sink)
	}

	a.Lifecycle().SetOnStarted(func() { go state.AutoConnect() })
	a.Run()
	state.Cleanup()
}
