package ui

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"

	"github.com/joysfera/parcp-desktop/protocol"
)

// quitApp reports Quit calls; the Fyne test app ignores them.
type quitApp struct {
	fyne.App
	quit chan struct{}
}

func (a *quitApp) Quit() { a.quit <- struct{}{} }

// pipeTransport connects the client to a scripted server.
type pipeTransport struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (p *pipeTransport) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *pipeTransport) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *pipeTransport) ReadAll(b []byte) error      { _, err := io.ReadFull(p.r, b); return err }
func (p *pipeTransport) Close() error                { return p.w.Close() }

type server struct {
	t *testing.T
	r *io.PipeReader
	w *io.PipeWriter
}

func (s *server) read(n int) []byte {
	b := make([]byte, n)
	if _, err := io.ReadFull(s.r, b); err != nil {
		s.t.Errorf("server read: %v", err)
	}
	return b
}
func (s *server) word() uint16     { return binary.BigEndian.Uint16(s.read(2)) }
func (s *server) long() uint32     { return binary.BigEndian.Uint32(s.read(4)) }
func (s *server) putWord(v uint16) { s.w.Write(binary.BigEndian.AppendUint16(nil, v)) }
func (s *server) putLong(v uint32) { s.w.Write(binary.BigEndian.AppendUint32(nil, v)) }
func (s *server) str() string {
	n := s.word()
	s.putWord(n)
	return string(s.read(int(n))[:n-1])
}
func (s *server) putStr(v string) {
	s.putWord(uint16(len(v) + 1))
	s.word()
	s.w.Write(append([]byte(v), 0))
}
func (s *server) expect(what string, want uint16) {
	s.t.Helper()
	if got := s.word(); got != want {
		s.t.Errorf("%s: got 0x%04x, want 0x%04x", what, got, want)
	}
}

// expectQuit checks that M_LQUIT is the last thing the client sends.
func (s *server) expectQuit() {
	s.t.Helper()
	s.expect("M_LQUIT", protocol.M_LQUIT)
	if n, err := s.r.Read(make([]byte, 1)); err != io.EOF {
		s.t.Errorf("after M_LQUIT: got %d bytes, err %v, want EOF", n, err)
	}
}

func setup(t *testing.T) (*AppState, *server, *quitApp) {
	t.Setenv("HOME", t.TempDir())
	a := &quitApp{test.NewApp(), make(chan struct{}, 1)}
	st := NewApp(a, a.NewWindow("test"))
	st.w.SetContent(st.Content())
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	tr := &pipeTransport{cr, cw}
	st.transport = tr
	st.conn = protocol.NewPacketConn(tr)
	return st, &server{t, sr, sw}, a
}

func wait(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timeout waiting for %s", what)
	}
}

func run(f func()) <-chan struct{} {
	ch := make(chan struct{})
	go func() { defer close(ch); f() }()
	return ch
}

func testParams() *protocol.Parameters {
	return &protocol.Parameters{BlockSizeKB: 1, OverOlder: 'R', OverNewer: 'R'}
}

func TestQuitIdle(t *testing.T) {
	st, srv, a := setup(t)
	done := run(srv.expectQuit)
	st.quit()
	wait(t, "server", done)
	wait(t, "exit", a.quit)
}

func TestQuitDuringUpload(t *testing.T) {
	st, srv, a := setup(t)
	path := filepath.Join(t.TempDir(), "FILE.BIN")
	if err := os.WriteFile(path, make([]byte, 5000), 0644); err != nil {
		t.Fatal(err)
	}
	done := run(func() {
		srv.expect("M_PSTART", protocol.M_PSTART)
		srv.expect("M_PUT", protocol.M_PUT)
		srv.str()
		srv.read(4 + 4 + 4) // size, time, mode
		srv.putWord(protocol.M_OK)
		n := srv.long()
		srv.putLong(n)
		srv.read(int(n))
		st.quit() // in the middle of the block exchange
		st.quit() // a double click must not abandon the transfer
		srv.putWord(protocol.M_OK)
		if v := srv.long(); v != 0xFFFFFFFF {
			t.Errorf("block length: got 0x%x, want the interrupt mark", v)
		}
		srv.putLong(0xFFFFFFFF)
		srv.expect("M_PEND", protocol.M_PEND)
		srv.expectQuit()
	})
	st.uploadPaths([]string{path}, testParams())
	wait(t, "server", done)
	wait(t, "exit", a.quit)
}

func TestQuitDuringDownload(t *testing.T) {
	st, srv, a := setup(t)
	done := run(func() {
		srv.expect("M_GET", protocol.M_GET)
		srv.str()
		srv.putWord(protocol.M_PSTART)
		srv.putWord(protocol.M_PUT)
		srv.putStr("FILE.BIN")
		srv.putLong(5000) // size
		srv.putLong(0)    // time
		srv.putLong(0)    // mode
		srv.expect("overwrite", protocol.M_OK)
		srv.putLong(1024)
		srv.long()
		st.quit()
		srv.w.Write(make([]byte, 1024))
		srv.expect("M_INT", protocol.M_INT)
		srv.putWord(1) // status
		srv.expect("reaction", 0)
		srv.expectQuit()
	})
	st.doEntries(st.right, []protocol.DirEntry{{Name: "FILE.BIN", Size: 5000}},
		testParams(), "Copying", false, 5000, t.TempDir())
	wait(t, "server", done)
	wait(t, "exit", a.quit)
}

// stuck is an operation that ignores being cancelled.
func stuck(t *testing.T) func(context.Context, *protocol.PacketConn, *TransferDialog) error {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return func(context.Context, *protocol.PacketConn, *TransferDialog) error {
		<-release
		return nil
	}
}

func TestSecondQuitForcesExit(t *testing.T) {
	st, _, a := setup(t)
	st.runRemoteOp("Stuck", "", func() {}, stuck(t))
	st.quit()
	select {
	case <-a.quit:
		t.Fatal("exited without waiting for the operation")
	default:
	}
	st.opMu.Lock()
	st.quitSince = time.Now().Add(-forceQuitDelay)
	st.opMu.Unlock()
	st.quit()
	wait(t, "forced exit", a.quit)
}

func TestSingleQuitMenuItem(t *testing.T) {
	st, _, _ := setup(t)
	items := MakeMenu(st).Items[0].Items
	n := 0
	for _, it := range items {
		if it.IsQuit {
			n++
		}
	}
	if n != 1 || !items[len(items)-1].IsQuit {
		t.Errorf("want exactly one quit item, at the end; got %d", n)
	}
}

// Nothing may use the connection while an operation runs. Any write would
// block here, because nobody reads the server side of the pipe.
func TestBusyConnectionIsLeftAlone(t *testing.T) {
	st, _, _ := setup(t)
	st.runRemoteOp("Stuck", "", func() {}, stuck(t))
	first := st.op
	wait(t, "refused actions", run(func() {
		st.refresh()
		st.right.onEnterDir("/")
		st.onDrop(fyne.Position{}, []fyne.URI{storage.NewFileURI("/etc/hostname")})
		st.setActivePanel(1)
		st.mkdirInActive()
		st.deleteSelected()
	}))
	if st.op != first {
		t.Error("another operation has replaced the running one")
	}
}

func TestCopyWithoutConnection(t *testing.T) {
	st, _, _ := setup(t)
	st.conn, st.transport = nil, nil
	st.doCopyEntries(st.left, []protocol.DirEntry{{Name: "FILE.BIN", Size: 1}}, 1)
	st.copyActiveToOther()
	if st.op != nil {
		t.Error("an operation has started without a connection")
	}
}

func TestStopServer(t *testing.T) {
	st, srv, a := setup(t)
	MakeMenu(st)
	st.updateButtonStates()
	if !st.menuConnect.Disabled || st.menuStop.Disabled || st.menuCopy.Disabled {
		t.Error("the menu does not show the connected state")
	}
	st.right.SetEntries("/C", []protocol.DirEntry{{Name: "A"}, {Name: "B"}})
	st.right.SelectAll()
	done := run(func() {
		srv.expect("M_QUIT", protocol.M_QUIT)
		if n, err := srv.r.Read(make([]byte, 1)); err != io.EOF {
			t.Errorf("after M_QUIT: got %d bytes, err %v, want EOF", n, err)
		}
	})
	st.stopServer()
	if st.conn == nil {
		t.Fatal("disconnected without asking")
	}
	st.w.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyReturn})
	wait(t, "server", done)
	if st.conn != nil || st.transport != nil || st.busy() {
		t.Error("still connected")
	}
	if !st.btnConnect.Visible() || !st.btnCopy.Disabled() || !st.menuUpload.Disabled {
		t.Error("the buttons do not show the disconnected state")
	}
	if st.menuConnect.Disabled || !st.menuStop.Disabled || !st.menuCopy.Disabled {
		t.Error("the menu does not show the disconnected state")
	}
	if n := len(st.right.SelectedEntries()); n != 0 || len(st.right.displayed) != 0 {
		t.Errorf("server panel is not empty: %d entries, %d selected", len(st.right.displayed), n)
	}
	if len(a.quit) != 0 {
		t.Error("the application has quit")
	}
}

func TestHandshakeAdvisesToStartServer(t *testing.T) {
	st, srv, _ := setup(t)
	overlays := st.w.Canvas().Overlays()
	done := run(func() {
		srv.expect("HI_SERVER", protocol.HI_SERVER)
		if overlays.Top() == nil {
			t.Error("no instructions while connecting")
		}
		srv.putWord(0)
	})
	err := st.handshake(st.conn)
	wait(t, "server", done)
	if err == nil || !strings.Contains(err.Error(), startServerHint) {
		t.Errorf("the error does not tell what to do: %v", err)
	}
	if overlays.Top() != nil {
		t.Error("the instructions are still shown")
	}
}

// signalTransport adds the signals of the USB adapter and logs their use.
type signalTransport struct {
	*pipeTransport
	ready bool
	log   []string
}

func (s *signalTransport) SetModeInput()  { s.log = append(s.log, "input") }
func (s *signalTransport) SetStrobeHigh() { s.log = append(s.log, "high") }
func (s *signalTransport) SetStrobeLow()  { s.log = append(s.log, "low") }
func (s *signalTransport) GetBusy() (bool, error) {
	s.log = append(s.log, "ready?")
	return s.ready, nil
}
func (s *signalTransport) Write(b []byte) (int, error) {
	s.log = append(s.log, "write")
	return s.pipeTransport.Write(b)
}

func TestHandshakeWithoutServer(t *testing.T) {
	st, _, _ := setup(t)
	tr := &signalTransport{pipeTransport: st.transport.(*pipeTransport)}
	st.conn.T = tr
	var err error
	wait(t, "refusal", run(func() { err = st.handshake(st.conn) }))
	if err == nil || !strings.Contains(err.Error(), "has not been started yet") {
		t.Errorf("unexpected error: %v", err)
	}
	if got := strings.Join(tr.log, " "); got != "input high ready?" {
		t.Errorf("signals: %s", got)
	}
}

func TestHandshakeWithServer(t *testing.T) {
	st, srv, _ := setup(t)
	tr := &signalTransport{pipeTransport: st.transport.(*pipeTransport), ready: true}
	st.conn.T = tr
	done := run(func() {
		srv.expect("HI_SERVER", protocol.HI_SERVER)
		srv.putWord(protocol.HI_CLIENT)
		srv.expect("version", protocol.PROTOKOL_VAL)
		srv.putWord(protocol.M_OK)
	})
	if err := st.handshake(st.conn); err != nil {
		t.Error(err)
	}
	wait(t, "server", done)
	if got := strings.Join(tr.log, " "); got != "input high ready? write write" {
		t.Errorf("signals: %s", got)
	}
}

func TestQuitWithoutConnection(t *testing.T) {
	st, _, a := setup(t)
	st.conn, st.transport = nil, nil
	st.quit()
	wait(t, "exit", a.quit)
}

func TestDisconnectUSB(t *testing.T) {
	st, srv, a := setup(t)
	MakeMenu(st)
	if st.menuDisconn.Disabled {
		t.Error("cannot disconnect while connected")
	}
	done := run(srv.expectQuit)
	st.disconnectUSB()
	wait(t, "server", done)
	if st.conn != nil || st.transport != nil || st.busy() {
		t.Error("still connected")
	}
	if st.menuConnect.Disabled || !st.menuDisconn.Disabled || !st.btnConnect.Visible() {
		t.Error("the disconnected state is not shown")
	}
	if len(a.quit) != 0 {
		t.Error("the application has quit")
	}
}
