package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

// questionShown is for the tests.
var questionShown = func() {}

// overwriteAsker returns a function that asks the user about existing files
// during one operation. It remembers the answers "all".
func (s *AppState) overwriteAsker(ctx context.Context, dlg *TransferDialog) func(protocol.OverwriteQuestion) protocol.OverwriteAnswer {
	var all *protocol.OverwriteAnswer
	return func(q protocol.OverwriteQuestion) protocol.OverwriteAnswer {
		if ctx.Err() != nil {
			return protocol.OverwriteQuit
		}
		if all != nil {
			return *all
		}
		asked := time.Now()
		answer, forAll := s.askOverwrite(ctx, q)
		dlg.Paused(time.Since(asked))
		if forAll {
			all = &answer
		}
		if answer == protocol.OverwriteQuit {
			dlg.cancel()
		}
		return answer
	}
}

// askOverwrite waits for the answer, or for the end of ctx, which is the same
// as Cancel. It must not be called from the event handlers.
func (s *AppState) askOverwrite(ctx context.Context, q protocol.OverwriteQuestion) (answer protocol.OverwriteAnswer, forAll bool) {
	type reply struct {
		answer protocol.OverwriteAnswer
		forAll bool
	}
	replies := make(chan reply, 1)
	button := func(label string, r reply) *widget.Button {
		return widget.NewButton(label, func() {
			select {
			case replies <- r:
			default: // answered already
			}
		})
	}
	cancel := button("Cancel", reply{protocol.OverwriteQuit, false})
	skip := button("Skip", reply{protocol.OverwriteSkip, false})
	skip.Importance = widget.HighImportance // Enter must not destroy anything
	question := dialog.NewCustomWithoutButtons("File exists", widget.NewLabel(s.overwriteText(q)), s.w)
	question.SetButtons([]fyne.CanvasObject{
		cancel,
		skip,
		button("Skip all", reply{protocol.OverwriteSkip, true}),
		button("Overwrite", reply{protocol.OverwriteYes, false}),
		button("Overwrite all", reply{protocol.OverwriteYes, true}),
	})

	canvas := s.w.Canvas()
	oldHandler := canvas.OnTypedKey()
	canvas.SetOnTypedKey(func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyReturn, fyne.KeyEnter:
			skip.OnTapped()
		case fyne.KeyEscape:
			cancel.OnTapped()
		}
	})
	question.Show()
	questionShown()
	defer func() {
		question.Hide()
		canvas.SetOnTypedKey(oldHandler)
	}()

	select {
	case r := <-replies:
		return r.answer, r.forAll
	case <-ctx.Done():
		return protocol.OverwriteQuit, false
	}
}

func (s *AppState) overwriteText(q protocol.OverwriteQuestion) string {
	const layout = "2006/01/02 15:04"
	where := "on this computer"
	oldInfo := ""
	if q.Upload {
		where = "on the server"
		// the server does not describe the file, but it may be in the panel
		for _, e := range s.right.entries {
			if !e.IsDir && strings.EqualFold(e.Name, q.Name) {
				oldInfo = formatSize(e.Size) + ", " + e.Date
			}
		}
	} else {
		oldInfo = formatSize(q.OldSize) + ", " + q.OldTime.Format(layout)
	}
	text := fmt.Sprintf("%s\n\nalready exists %s. Do you want to overwrite it?\n", shortenName(q.Name, maxDisplayName), where)
	if oldInfo != "" {
		text += "\nExisting file: " + oldInfo
	}
	return text + "\nNew file: " + formatSize(q.NewSize) + ", " + q.NewTime.Format(layout)
}
