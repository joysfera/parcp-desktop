package ui

import (
	"context"
	"log"

	"fyne.io/fyne/v2/dialog"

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
	op := &remoteOp{cancel: cancel, done: make(chan struct{})}
	s.opMu.Lock()
	s.op = op
	s.opMu.Unlock()

	conn := s.conn
	conn.Ctx = ctx
	dlg := NewTransferDialog(s.w, title, name, cancel)
	dlg.Show()

	go func() {
		defer cancel()
		err := work(ctx, conn, dlg)
		conn.Ctx = nil
		dlg.Hide()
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
