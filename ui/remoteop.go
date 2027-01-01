package ui

import (
	"context"
	"log"
	"time"

	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

// remoteOp is a background operation that is using the connection.
type remoteOp struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// busy tells whether the connection is taken, so that nothing else may use it.
func (s *AppState) busy() bool {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.op != nil || !s.quitSince.IsZero()
}

func (s *AppState) isQuitting() bool {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return !s.quitSince.IsZero()
}

// canUseRemote checks that the connection is there and free, and tells the
// user if it is not.
func (s *AppState) canUseRemote() bool {
	if s.busy() {
		dialog.ShowInformation("Busy", "Wait until the running operation finishes.", s.w)
		return false
	}
	if s.conn == nil {
		dialog.ShowInformation("No Connection", "Not connected to a server.", s.w)
		return false
	}
	return true
}

// runRemoteOp runs work in the background, with a progress dialog whose Cancel
// button cancels ctx. Only one operation can run at a time. Errors are shown
// unless the operation was cancelled. When it is over, after (the refresh of
// the panels) is called, except when quitting.
func (s *AppState) runRemoteOp(title, name string, after func(),
	work func(ctx context.Context, conn *protocol.PacketConn, dlg *TransferDialog) error) {
	if !s.canUseRemote() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	dlg := NewTransferDialog(s.w, title, name, cancel)
	dlg.Show()
	s.startOp(ctx, cancel, title, dlg.Hide, after, func(conn *protocol.PacketConn) error {
		return work(ctx, conn, dlg)
	})
}

// shortOpDelay is how long a short operation runs before the user is told.
const shortOpDelay = 500 * time.Millisecond

// runShortOp is runRemoteOp for a single command, which cannot be cancelled and
// is usually over at once. The server may have to wait for its disk, though.
func (s *AppState) runShortOp(title string, after func(), work func(conn *protocol.PacketConn) error) {
	if !s.canUseRemote() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	hide := showLater(shortOpDelay, widget.NewModalPopUp(widget.NewLabel(title+"..."), s.w.Canvas()))
	s.startOp(ctx, cancel, title, hide, after, work)
}

// showLater shows the popup unless hide is called before the delay is over.
func showLater(delay time.Duration, popup *widget.PopUp) (hide func()) {
	finished, settled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(settled)
		select {
		case <-finished:
		case <-time.After(delay):
			popup.Show()
		}
	}()
	return func() {
		close(finished)
		<-settled
		popup.Hide()
	}
}

// startOp is the common part of the operations. The caller has checked that
// the connection is free. hide removes what the user sees during the work.
func (s *AppState) startOp(ctx context.Context, cancel context.CancelFunc, title string, hide, after func(),
	work func(conn *protocol.PacketConn) error) {
	op := &remoteOp{cancel: cancel, done: make(chan struct{})}
	s.opMu.Lock()
	s.op = op
	s.opMu.Unlock()

	conn := s.conn
	conn.Ctx = ctx
	go func() {
		defer cancel()
		err := work(conn)
		conn.Ctx = nil
		hide()
		if err != nil {
			log.Printf("%s: %v", title, err)
			if ctx.Err() == nil {
				dialog.ShowError(err, s.w)
			}
		}

		if !s.isQuitting() {
			after() // still a part of the operation, it uses the connection
		}

		s.opMu.Lock()
		s.op = nil
		s.opMu.Unlock()
		close(op.done)
	}()
}
