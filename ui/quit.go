package ui

import (
	"context"
	"log"
	"time"

	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

// forceQuitDelay keeps a double click or key auto-repeat from counting as the
// second quit request that abandons a transfer.
const forceQuitDelay = 2 * time.Second

// remoteOp is a background operation that is using the connection.
type remoteOp struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// beginOp registers a background operation so that quit can interrupt it and
// wait for it. The operation must call the returned function when it has
// finished with the connection completely.
func (s *AppState) beginOp(cancel context.CancelFunc) (end func()) {
	op := &remoteOp{cancel: cancel, done: make(chan struct{})}
	s.quitMu.Lock()
	s.op = op
	quitting := !s.quitSince.IsZero()
	s.quitMu.Unlock()
	if quitting {
		cancel()
	}
	return func() {
		s.quitMu.Lock()
		if s.op == op {
			s.op = nil
		}
		s.quitMu.Unlock()
		close(op.done)
	}
}

func (s *AppState) isQuitting() bool {
	s.quitMu.Lock()
	defer s.quitMu.Unlock()
	return !s.quitSince.IsZero()
}

// quit is the single way out of the application while connected. M_QUIT is
// a command, so the server only understands it between operations: a running
// transfer is interrupted first and M_QUIT follows when it has wound down.
// Asking again while waiting quits at once, in case the server is gone.
func (s *AppState) quit() {
	s.quitMu.Lock()
	if !s.quitSince.IsZero() {
		force := time.Since(s.quitSince) >= forceQuitDelay
		s.quitMu.Unlock()
		if force {
			log.Printf("quit: not waiting for the transfer any longer")
			s.a.Quit()
		}
		return
	}
	s.quitSince = time.Now()
	op := s.op
	s.quitMu.Unlock()

	if op == nil {
		s.disconnectAndExit()
		return
	}

	log.Printf("quit: interrupting the running operation")
	op.cancel()
	widget.NewModalPopUp(widget.NewLabel(
		"Interrupting the transfer...\n\nTo quit without waiting, close the window again."),
		s.w.Canvas()).Show()
	// Wait in the background so that the window keeps handling events.
	go func() {
		<-op.done
		s.disconnectAndExit()
	}()
}

func (s *AppState) disconnectAndExit() {
	if s.transport != nil {
		if err := s.conn.WriteWord(protocol.M_QUIT); err != nil {
			log.Printf("quit: sending M_QUIT: %v", err)
		}
		s.transport.Close()
		s.transport = nil
		s.conn = nil
	}
	s.a.Quit()
}
