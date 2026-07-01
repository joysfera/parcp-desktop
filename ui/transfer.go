package ui

import (
	"context"
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

type TransferDialog struct {
	dialog   *widget.PopUp
	title    *widget.Label
	progress *widget.ProgressBar
	info     *widget.Label
	cancel   context.CancelFunc
}

func NewTransferDialog(parent fyne.Window, filename string, cancel context.CancelFunc) *TransferDialog {
	t := &TransferDialog{
		title:    widget.NewLabel(fmt.Sprintf("Transferring: %s", filename)),
		progress: widget.NewProgressBar(),
		info:     widget.NewLabel("Starting..."),
		cancel:   cancel,
	}
	content := container.NewVBox(
		t.title,
		t.progress,
		t.info,
		container.NewHBox(
			layout.NewSpacer(),
			widget.NewButton("Cancel", func() {
				if t.cancel != nil {
					t.cancel()
				}
			}),
		),
	)
	t.dialog = widget.NewModalPopUp(
		container.NewPadded(content),
		parent.Canvas(),
	)
	t.dialog.Resize(fyne.NewSize(400, 150))
	return t
}

func (t *TransferDialog) Show() {
	t.dialog.Show()
}

func (t *TransferDialog) Hide() {
	t.dialog.Hide()
}

func (t *TransferDialog) Update(done, total int64) {
	if total > 0 {
		t.progress.SetValue(float64(done) / float64(total))
	}
	percent := float64(0)
	if total > 0 {
		percent = float64(done) * 100 / float64(total)
	}
	t.info.SetText(fmt.Sprintf("%s / %s (%.0f%%)", formatSize(done), formatSize(total), percent))
}


