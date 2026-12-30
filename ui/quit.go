package ui

import (
	"log"
	"time"

	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

// forceQuitDelay keeps a double click or key auto-repeat from counting as the
// second quit request that abandons a transfer.
const forceQuitDelay = 2 * time.Second

// quit is the single way out of the application while connected. M_LQUIT is
// a command, so the server only understands it between operations: a running
// transfer is interrupted first and M_LQUIT follows when it has wound down.
// Asking again while waiting quits at once, in case the server is gone.
func (s *AppState) quit() {
	s.opMu.Lock()
	if !s.quitSince.IsZero() {
		force := time.Since(s.quitSince) >= forceQuitDelay
		s.opMu.Unlock()
		if force {
			log.Printf("quit: not waiting for the transfer any longer")
			s.a.Quit()
		}
		return
	}
	s.quitSince = time.Now()
	op := s.op
	s.opMu.Unlock()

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

// disconnectAndExit leaves the server running: after M_LQUIT it waits for
// another connection, while M_QUIT would end it.
func (s *AppState) disconnectAndExit() {
	if s.transport != nil {
		if err := s.conn.WriteWord(protocol.M_LQUIT); err != nil {
			log.Printf("quit: sending M_LQUIT: %v", err)
		}
		s.transport.Close()
		s.transport = nil
		s.conn = nil
	}
	s.a.Quit()
}
