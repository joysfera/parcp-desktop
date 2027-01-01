package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

func TestAutoDevice(t *testing.T) {
	a, b := protocol.DeviceInfo{SerialNumber: "A"}, protocol.DeviceInfo{SerialNumber: "B"}
	for _, c := range []struct {
		devices []protocol.DeviceInfo
		serial  string
		want    int
	}{
		{nil, "", -1}, {nil, "A", -1},
		{[]protocol.DeviceInfo{a}, "", 0}, {[]protocol.DeviceInfo{a}, "A", 0}, {[]protocol.DeviceInfo{a}, "B", -1},
		{[]protocol.DeviceInfo{a, b}, "", -1}, {[]protocol.DeviceInfo{a, b}, "B", 1},
	} {
		if got := autoDevice(c.devices, c.serial); got != c.want {
			t.Errorf("%v, serial %q: got %d, want %d", c.devices, c.serial, got, c.want)
		}
	}
}

// setupConnect is setup before connecting.
func setupConnect(t *testing.T, ready bool) (*AppState, *server, *quitApp, *signalTransport) {
	st, srv, a := setup(t)
	tr := &signalTransport{pipeTransport: st.transport.(*pipeTransport), ready: ready}
	st.conn, st.transport = nil, nil
	MakeMenu(st)
	st.updateButtonStates()
	return st, srv, a, tr
}

// An automatic attempt must not bother who has no server ready.
func TestConnectNotReady(t *testing.T) {
	for _, auto := range []bool{true, false} {
		for _, openErr := range []error{nil, errors.New("no access")} {
			st, _, _, tr := setupConnect(t, false)
			wait(t, "connect", run(func() {
				st.connect(auto, func() (protocol.Transport, error) { return tr, openErr })
			}))
			if shown := st.w.Canvas().Overlays().Top() != nil; shown == auto {
				t.Errorf("auto %v, %v: dialog shown: %v", auto, openErr, shown)
			}
			if st.conn != nil || st.transport != nil || st.busy() || !st.btnConnect.Visible() {
				t.Errorf("auto %v, %v: not disconnected", auto, openErr)
			}
			if got := strings.Join(tr.log, " "); openErr == nil && got != "input high ready?" {
				t.Errorf("signals: %s", got)
			}
		}
	}
}

// serveConnect is the server side of connecting. during is called in the middle.
func serveConnect(srv *server, during func()) {
	srv.expect("HI_SERVER", protocol.HI_SERVER)
	srv.putWord(protocol.HI_CLIENT)
	srv.word() // version
	srv.putWord(protocol.M_OK)
	srv.expect("M_EXCHANGE_FEATURES", protocol.M_EXCHANGE_FEATURES)
	srv.long()
	during()
	srv.putLong(0)
	srv.expect("M_PARS", protocol.M_PARS)
	srv.word()
	srv.long()
	srv.word()
	srv.word()
	srv.expect("M_PWD", protocol.M_PWD)
	srv.putStr("/C")
}

func TestAutoConnect(t *testing.T) {
	st, srv, _, tr := setupConnect(t, true)
	done := run(func() {
		serveConnect(srv, func() {
			// nothing else may talk to the server now
			st.showConnectDialog()
			st.connect(false, func() (protocol.Transport, error) {
				t.Error("connecting twice")
				return nil, errors.New("twice")
			})
			st.doCopyEntries(st.left, []protocol.DirEntry{{Name: "A"}}, 0)
			if !st.busy() || st.conn != nil {
				t.Error("the connection can be used before it is ready")
			}
		})
		srv.expect("M_DIR", protocol.M_DIR)
		srv.str()
		srv.word()
		srv.putStr("")
	})
	wait(t, "connect", run(func() {
		st.connect(true, func() (protocol.Transport, error) { return tr.pipeTransport, nil })
	}))
	wait(t, "server", done)
	if st.conn == nil || st.busy() || st.right.CurrentPath() != "/C" {
		t.Errorf("not connected, path %q", st.right.CurrentPath())
	}
	if st.btnConnect.Visible() || st.btnCopy.Disabled() || st.menuUpload.Disabled {
		t.Error("the connected state is not shown")
	}
}

// The server must be told even if the user quits while connecting.
func TestQuitWhileConnecting(t *testing.T) {
	st, srv, a, tr := setupConnect(t, true)
	done := run(func() {
		serveConnect(srv, st.quit)
		srv.expectQuit()
	})
	st.connect(true, func() (protocol.Transport, error) { return tr, nil })
	wait(t, "server", done)
	wait(t, "exit", a.quit)
}

func TestButtonBar(t *testing.T) {
	st, _, _ := setup(t)
	st.updateButtonStates()
	st.w.Resize(fyne.NewSize(900, 600))
	if min := st.w.Content().MinSize(); min.Width > 900 {
		t.Errorf("the window is too wide: %v", min)
	}
	var labels []string
	for _, o := range test.LaidOutObjects(st.w.Content()) {
		if b, ok := o.(*widget.Button); ok && b.Visible() {
			labels = append(labels, b.Text)
		}
	}
	got := strings.Join(labels, ",")
	if got != "F3 View,F4 Edit,F5 Copy,F6 Move,F7 MkDir,F8 Delete,F9 Settings,F10 Quit" {
		t.Errorf("buttons: %s", got)
	}
	// the keys must work after clicking a button
	st.w.Canvas().Focus(st.btnCopy)
	test.Tap(st.btnCopy)
	if st.w.Canvas().Focused() != st.sink {
		t.Error("the button has kept the focus")
	}
}

func TestF9OpensSettings(t *testing.T) {
	st, _, _ := setup(t)
	st.sink.TypedKey(&fyne.KeyEvent{Name: fyne.KeyF9})
	if st.w.Canvas().Overlays().Top() == nil {
		t.Error("no settings")
	}
}

func TestF10Quits(t *testing.T) {
	st, srv, a := setup(t)
	done := run(srv.expectQuit)
	st.sink.TypedKey(&fyne.KeyEvent{Name: fyne.KeyF10})
	wait(t, "server", done)
	wait(t, "exit", a.quit)
}

func TestDigitsAsFunctionKeys(t *testing.T) {
	var got []string
	searching := false
	k := &keySink{
		handler:   func(ev *fyne.KeyEvent) { got = append(got, string(ev.Name)) },
		typeAhead: func(r rune) { got = append(got, string(r)) },
		searching: func() bool { return searching },
	}
	for _, searching = range []bool{false, true} {
		for _, r := range "0123456789" {
			k.TypedRune(r)
		}
	}
	if s := strings.Join(got, " "); s != "F10 1 2 F3 F4 F5 F6 F7 F8 F9 0 1 2 3 4 5 6 7 8 9" {
		t.Errorf("got %s", s)
	}
}

// Typing a file name with a zero must not quit, even if there is no such file.
func TestZeroInFileName(t *testing.T) {
	st, srv, a := setup(t)
	st.left.SetEntries("/", []protocol.DirEntry{{Name: "A"}, {Name: "DISK1"}, {Name: "DISK0"}})
	for _, name := range []string{"DISK0", "X0"} {
		for _, r := range name {
			st.sink.TypedRune(r)
		}
		if st.isQuitting() {
			t.Fatalf("typing %s quits", name)
		}
		if cur := st.left.CursorEntry(); cur == nil || cur.Name != "DISK0" {
			t.Errorf("after %s the cursor is at %v", name, cur)
		}
		st.clearSearch()
	}
	st.lastTyped = time.Now().Add(-searchTimeout)
	done := run(srv.expectQuit)
	st.sink.TypedRune('0')
	wait(t, "server", done)
	wait(t, "exit", a.quit)
}
