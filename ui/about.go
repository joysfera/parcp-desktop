package ui

import (
	"net/url"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// Version is set by the build script.
var Version = "development build"

const websiteURL = "https://joy.sophics.cz/parcp/"

func (s *AppState) showAboutDialog() {
	center := func(text string, bold bool) *widget.Label {
		return widget.NewLabelWithStyle(text, fyne.TextAlignCenter, fyne.TextStyle{Bold: bold})
	}
	website, _ := url.Parse(websiteURL)
	content := container.NewVBox(
		center("PARCP Desktop", true),
		center("Version: "+Version, false),
		center("Copies files between this computer and another one that runs\n"+
			"the PARCP Server (usually an Atari), using the PARCP USB adapter.", false),
		center("Written by Petr Stehlík", false),
		widget.NewHyperlinkWithStyle(websiteURL, website, fyne.TextAlignCenter, fyne.TextStyle{}),
	)
	dialog.NewCustom("About PARCP Desktop", "Close", content, s.w).Show()
}
