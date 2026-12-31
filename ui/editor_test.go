package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"

	"github.com/joysfera/parcp-desktop/protocol"
)

func setupEdit(t *testing.T) (*AppState, *server, *quitApp, *remoteEdit) {
	st, srv, a := setup(t)
	st.cfg.Transfer.Checksum = false
	st.right.SetPath("/C")
	path := filepath.Join(t.TempDir(), "A.TXT")
	if err := os.WriteFile(path, []byte("old\r\n"), 0644); err != nil {
		t.Fatal(err)
	}
	stamp, _ := stampOf(path)
	e := &remoteEdit{dir: "/C", name: "A.TXT", path: path, serverMod: stamp.mod, last: stamp, seen: stamp}
	e.setServerData([]byte("old\r\n"))
	st.edits = append(st.edits, e)
	return st, srv, a, e
}

func save(t *testing.T, e *remoteEdit, text string) {
	t.Helper()
	if err := os.WriteFile(e.path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func (s *server) cd(want string) {
	s.t.Helper()
	s.expect("M_CD", protocol.M_CD)
	if got := s.str(); got != want {
		s.t.Errorf("M_CD to %q, want %q", got, want)
	}
	s.putWord(protocol.M_OK)
	s.putStr(want)
}

// put answers an upload and returns the content and the time.
func (s *server) put(answer uint16) (string, time.Time) {
	s.t.Helper()
	s.expect("M_PSTART", protocol.M_PSTART)
	s.expect("M_PUT", protocol.M_PUT)
	if name := s.str(); name != "A.TXT" {
		s.t.Errorf("uploaded as %q", name)
	}
	size := s.long()
	mod := time.Unix(int64(s.long()), 0)
	s.long()
	s.putWord(answer)
	data := ""
	if answer == protocol.M_OK {
		n := s.long()
		s.putLong(n)
		data = string(s.read(int(n)))
		if n != size {
			s.t.Errorf("block of %d bytes, size %d", n, size)
		}
		s.putWord(protocol.M_OK)
	}
	s.expect("M_PEND", protocol.M_PEND)
	return data, mod
}

func upload(st *AppState, e *remoteEdit, text string) error {
	return st.sendEdit(st.conn, e, []byte(text), NewTransferDialog(st.w, "Writing", e.name, func() {}))
}

func TestUploadEdit(t *testing.T) {
	st, srv, _, e := setupEdit(t)
	save(t, e, "new\r\n")
	done := run(func() {
		if data, _ := srv.put(protocol.M_OK); data != "new\r\n" {
			t.Errorf("uploaded %q", data)
		}
	})
	if err := upload(st, e, "new\r\n"); err != nil {
		t.Fatal(err)
	}
	wait(t, "server", done)
	if names := st.unsavedEdits(); names != nil {
		t.Errorf("still not uploaded: %v", names)
	}
}

// The file goes where it came from even if the user has left the directory.
func TestUploadEditFromOtherDirectory(t *testing.T) {
	st, srv, _, e := setupEdit(t)
	st.right.SetPath("/D/X")
	done := run(func() {
		srv.cd("/C")
		srv.put(protocol.M_OK)
		srv.cd("/D/X")
	})
	if err := upload(st, e, "new"); err != nil {
		t.Fatal(err)
	}
	wait(t, "server", done)
}

// There is no directory to return to from the list of drives.
func TestUploadEditFromDrives(t *testing.T) {
	st, srv, _, e := setupEdit(t)
	st.right.SetPath(drivesPath)
	done := run(func() {
		srv.cd("/C")
		srv.put(protocol.M_OK)
	})
	wait(t, "upload", run(func() {
		if err := upload(st, e, "new"); err != nil {
			t.Error(err)
		}
	}))
	wait(t, "server", done)
}

// The user has agreed to replacing the file already, so do not ask again.
func TestUploadEditDoesNotAsk(t *testing.T) {
	st, srv, _, e := setupEdit(t)
	done := run(func() {
		srv.expect("M_PSTART", protocol.M_PSTART)
		srv.expect("M_PUT", protocol.M_PUT)
		srv.str()
		srv.long()
		srv.long()
		srv.long()
		srv.putWord(protocol.M_OASK)
		srv.expect("overwrite", protocol.M_OK)
		srv.putWord(protocol.M_ERR) // the rest is in other tests
		srv.expect("M_PEND", protocol.M_PEND)
	})
	upload(st, e, "new")
	wait(t, "server", done)
}

func TestUploadEditSkippedByServer(t *testing.T) {
	st, srv, _, e := setupEdit(t)
	save(t, e, "new")
	done := run(func() { srv.put(protocol.M_OSKIP) })
	if err := upload(st, e, "new"); err != errNotReplaced {
		t.Errorf("got %v", err)
	}
	wait(t, "server", done)
	if len(st.unsavedEdits()) != 1 {
		t.Error("the change is considered uploaded")
	}
}

// The clock of the server may be ahead of ours.
func TestUploadEditTime(t *testing.T) {
	for _, keep := range []bool{true, false} {
		st, srv, _, e := setupEdit(t)
		st.cfg.Transfer.KeepTimestamp = keep
		e.serverMod = time.Now().Add(time.Hour).Truncate(time.Second)
		before := e.serverMod
		done := run(func() {
			_, mod := srv.put(protocol.M_OK)
			if !mod.After(before) {
				t.Errorf("keep %v: sent %v, the server has %v", keep, mod, before)
			}
			if keep && mod.Sub(before) > time.Minute {
				t.Errorf("the file would get a wrong time: %v", mod)
			}
		})
		if err := upload(st, e, "new"); err != nil {
			t.Fatal(err)
		}
		wait(t, "server", done)
	}
}

func TestCheckEdits(t *testing.T) {
	st, _, _, e := setupEdit(t)
	asked := func() bool { return st.w.Canvas().Overlays().Top() != nil }
	st.checkEdits()
	save(t, e, "new version")
	st.checkEdits()
	if asked() {
		t.Error("asked before the file was complete")
	}
	st.checkEdits()
	if !asked() {
		t.Fatal("not asked about a changed file")
	}
	st.w.Canvas().Overlays().Remove(st.w.Canvas().Overlays().Top())
	st.checkEdits()
	if asked() {
		t.Error("asked twice about one change")
	}
	if len(st.unsavedEdits()) != 1 {
		t.Error("a refused upload is forgotten")
	}
}

func TestQuitAsksAboutEdits(t *testing.T) {
	st, srv, a, e := setupEdit(t)
	save(t, e, "new")
	st.quit()
	if st.isQuitting() || st.w.Canvas().Overlays().Top() == nil {
		t.Fatal("quits without asking")
	}
	st.discardEdits = true
	done := run(srv.expectQuit)
	st.quit()
	wait(t, "server", done)
	wait(t, "exit", a.quit)
}

func TestCleanupKeepsEdits(t *testing.T) {
	st, _, _, e := setupEdit(t)
	st.tempDirs = []string{filepath.Dir(e.path)}
	save(t, e, "new")
	st.Cleanup()
	if _, err := os.Stat(e.path); err != nil {
		t.Errorf("changes are lost: %v", err)
	}
	st.tempDirs = []string{filepath.Dir(e.path)}
	st.discardEdits = true
	st.Cleanup()
	if _, err := os.Stat(e.path); err == nil {
		t.Error("not removed")
	}
}

func TestChangeNote(t *testing.T) {
	if n := changeNote([]byte("\x81\r\n"), []byte("\x81x\r\n")); n != "" {
		t.Errorf("unexpected %q", n)
	}
	if n := changeNote([]byte("\x81\r\n"), []byte("ü\n")); !strings.Contains(n, "character set") || !strings.Contains(n, "CR+LF") {
		t.Errorf("got %q", n)
	}
}

// transfer keeps the connection busy until release is closed.
func transfer(st *AppState) (release chan struct{}, done <-chan struct{}) {
	release = make(chan struct{})
	st.runRemoteOp("Copying", "", func() {}, func(context.Context, *protocol.PacketConn, *TransferDialog) error {
		<-release
		return nil
	})
	return release, st.op.done
}

// answerYes confirms the upload and returns what the server has got.
func answerYes(t *testing.T, st *AppState, srv *server) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		data, _ := srv.put(protocol.M_OK)
		got <- data
	}()
	st.w.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyReturn})
	select {
	case data := <-got:
		return data
	case <-time.After(5 * time.Second):
		t.Fatal("not uploaded")
	}
	return ""
}

func TestSaveDuringTransfer(t *testing.T) {
	st, srv, _, e := setupEdit(t)
	release, done := transfer(st)
	progress := st.w.Canvas().Overlays().Top()
	for _, text := range []string{"first", "second one"} {
		save(t, e, text)
		for i := 0; i < 3; i++ {
			st.checkEdits()
		}
	}
	if st.w.Canvas().Overlays().Top() != progress {
		t.Error("asked during the transfer")
	}
	close(release)
	wait(t, "transfer", done)
	st.checkEdits()
	if st.w.Canvas().Overlays().Top() == nil {
		t.Fatal("not asked after the transfer")
	}
	if got := answerYes(t, st, srv); got != "second one" {
		t.Errorf("uploaded %q", got)
	}
}

// Files dropped on the window start a transfer while the question is open.
func TestTransferStartsDuringQuestion(t *testing.T) {
	st, srv, _, e := setupEdit(t)
	save(t, e, "new version")
	st.checkEdits()
	st.checkEdits()
	release, done := transfer(st)
	st.w.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyReturn})
	close(release)
	wait(t, "transfer", done)
	st.checkEdits()
	if st.w.Canvas().Overlays().Top() == nil {
		t.Fatal("not asked again after the transfer")
	}
	if got := answerYes(t, st, srv); got != "new version" {
		t.Errorf("uploaded %q", got)
	}
}
