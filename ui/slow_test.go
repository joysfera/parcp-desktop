package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joysfera/parcp-desktop/protocol"
)

// slowTransport imitates the adapter and a server with a slow disk: reading
// while the server is busy ends with a timeout.
type slowTransport struct {
	*pipeTransport
	busy, unplugged atomic.Bool
}

func (s *slowTransport) GetBusy() (bool, error) {
	if s.unplugged.Load() {
		return false, errors.New("unplugged")
	}
	time.Sleep(time.Millisecond)
	return s.busy.Load(), nil
}

func (s *slowTransport) ReadAll(b []byte) error {
	if s.busy.Load() {
		return protocol.ErrNoResponse
	}
	return s.pipeTransport.ReadAll(b)
}

func setupSlow(t *testing.T) (*AppState, *server, *slowTransport) {
	st, srv, _ := setup(t)
	tr := &slowTransport{pipeTransport: st.transport.(*pipeTransport)}
	st.conn.T = tr
	return st, srv, tr
}

// startSending answers M_GET. The server is busy before the client can go on.
func startSending(srv *server, tr *slowTransport, size uint32) {
	srv.expect("M_GET", protocol.M_GET)
	srv.str()
	srv.putWord(protocol.M_PSTART)
	srv.putWord(protocol.M_PUT)
	srv.putStr("A.TXT")
	srv.putLong(size)
	srv.putLong(0) // time
	srv.putLong(0) // mode
	tr.busy.Store(true)
	srv.expect("overwrite", protocol.M_OK)
}

func receive(st *AppState, dir string) error {
	return st.conn.ReceiveFile(dir, "A.TXT", testParams(), false, nil, nil)
}

func TestDownloadFromSlowDisk(t *testing.T) {
	st, srv, tr := setupSlow(t)
	dir := t.TempDir()
	const size = 2*1024 + 10
	done := run(func() {
		startSending(srv, tr, size)
		for left := size; left > 0; {
			n := min(left, 1024)
			time.Sleep(100 * time.Millisecond) // reading the block
			tr.busy.Store(false)
			srv.putLong(uint32(n))
			if echo := srv.long(); echo != uint32(n) {
				t.Errorf("echo %d, want %d", echo, n)
			}
			srv.w.Write(make([]byte, n))
			if left -= n; left > 0 {
				tr.busy.Store(true)
			}
			srv.expect("block", protocol.M_OK)
		}
		srv.putWord(0) // status
		srv.expect("reaction", 1)
		srv.putWord(protocol.M_PEND)
	})
	if err := receive(st, dir); err != nil {
		t.Fatal(err)
	}
	wait(t, "server", done)
	if data, err := os.ReadFile(filepath.Join(dir, "A.TXT")); err != nil || len(data) != size {
		t.Errorf("received %d bytes, %v", len(data), err)
	}
}

// Cancel during the wait stops the transfer at the end of the block.
func TestCancelWhileDiskIsSlow(t *testing.T) {
	st, srv, tr := setupSlow(t)
	ctx, cancel := context.WithCancel(context.Background())
	st.conn.Ctx = ctx
	done := run(func() {
		startSending(srv, tr, 5000)
		cancel()
		time.Sleep(50 * time.Millisecond)
		tr.busy.Store(false)
		srv.putLong(1024)
		srv.long()
		srv.w.Write(make([]byte, 1024))
		srv.expect("M_INT", protocol.M_INT)
		srv.putWord(1) // status
		srv.expect("reaction", 0)
	})
	if err := receive(st, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	wait(t, "server", done)
}

func TestAdapterUnpluggedWhileWaiting(t *testing.T) {
	st, srv, tr := setupSlow(t)
	go func() {
		startSending(srv, tr, 5000)
		time.Sleep(50 * time.Millisecond)
		tr.unplugged.Store(true)
	}()
	var err error
	wait(t, "the end of waiting", run(func() { err = receive(st, t.TempDir()) }))
	if !errors.Is(err, protocol.ErrAdapterLost) {
		t.Errorf("got %v", err)
	}
}

// A slow command must not block the window, and tells what is going on.
func TestSlowDirectoryChange(t *testing.T) {
	st, srv, tr := setupSlow(t)
	st.right.SetPath("/C/SUB")
	started := make(chan struct{})
	go func() {
		srv.expect("M_CD", protocol.M_CD)
		n := srv.word()
		tr.busy.Store(false)
		srv.putWord(n)
		tr.busy.Store(true)
		srv.read(int(n))
		close(started)
	}()
	wait(t, "the window", run(func() { st.right.onEnterDir("/C") }))
	op := st.op
	wait(t, "M_CD", started)
	time.Sleep(shortOpDelay + 200*time.Millisecond)
	if !st.busy() || st.w.Canvas().Overlays().Top() == nil {
		t.Error("the user is not told about the wait")
	}
	go func() {
		tr.busy.Store(false)
		srv.putWord(protocol.M_OK)
		srv.putStr("/C")
		srv.expect("M_DIR", protocol.M_DIR)
		srv.str()
		srv.word()
		srv.putStr("0 bytes in 0 files\n")
	}()
	wait(t, "the directory", op.done)
	if st.busy() || st.w.Canvas().Overlays().Top() != nil {
		t.Error("still waiting")
	}
	if got := st.right.CurrentPath(); got != "/C" {
		t.Errorf("shows %q", got)
	}
}
