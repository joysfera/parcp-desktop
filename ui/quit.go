package ui

import (
	"fmt"
	"log"
	"time"

	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

// windowTitle is the title while not connected, the same as main sets.
const windowTitle = "PARCP Desktop — USB File Transfer"

// forceQuitDelay keeps a double click or key auto-repeat from counting as the
// second quit request that abandons a transfer.
const forceQuitDelay = 2 * time.Second

// quit is the single way out of the application while connected. M_LQUIT is
// a command, so the server only understands it between operations: a running
// transfer is interrupted first and M_LQUIT follows when it has wound down.
// Asking again while waiting quits at once, in case the server is gone.
func (s *AppState) quit() {
	if !s.isQuitting() && !s.confirmLosingEdits() {
		return
	}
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
	if s.conn != nil {
		if err := s.disconnect(protocol.M_LQUIT); err != nil {
			log.Printf("quit: %v", err)
		}
	}
	s.a.Quit()
}

// disconnect says goodbye with M_QUIT or M_LQUIT and closes the connection.
func (s *AppState) disconnect(command uint16) error {
	err := s.conn.WriteWord(command)
	s.transport.Close()
	s.transport = nil
	s.conn = nil
	return err
}

// disconnectUSB frees the adapter and leaves the server waiting for another
// connection.
func (s *AppState) disconnectUSB() {
	if !s.canUseRemote() {
		return
	}
	err := s.disconnect(protocol.M_LQUIT)
	s.showDisconnected()
	if err != nil {
		dialog.ShowError(fmt.Errorf("disconnect failed: %w", err), s.w)
	}
}

// stopServer ends the server and disconnects, but the application stays open.
func (s *AppState) stopServer() {
	if !s.canUseRemote() {
		return
	}
	s.showConfirm("Stop PARCP server",
		"Stop the PARCP server and disconnect?\nTo connect again, it has to be started on the other computer.",
		func() {
			if !s.canUseRemote() {
				return
			}
			err := s.disconnect(protocol.M_QUIT)
			s.showDisconnected()
			if err != nil {
				dialog.ShowError(fmt.Errorf("stop server failed: %w", err), s.w)
			}
		})
}

// showDisconnected returns the window to the state before connecting.
func (s *AppState) showDisconnected() {
	if len(s.allEdits()) == 0 {
		s.w.SetCloseIntercept(nil)
	}
	s.w.SetTitle(windowTitle)
	s.updateButtonStates()
	s.right.Clear()
}
