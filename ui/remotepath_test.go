package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"

	"github.com/joysfera/parcp-desktop/protocol"
)

func TestRemotePaths(t *testing.T) {
	for _, c := range []struct{ dir, parent, name, child string }{
		{"/", drivesPath, "/", "/X"},
		{"/tmp", "/", "tmp", "/tmp/X"},
		{"/tmp/parcp", "/tmp", "parcp", "/tmp/parcp/X"},
		{"/tmp/parcp/", "/tmp", "parcp", "/tmp/parcp/X"},
		{`/tmp/a\b`, "/tmp", `a\b`, `/tmp/a\b/X`},
		{"A:/", drivesPath, "A:/", "A:/X"},
		{"A:/GAMES", "A:/", "GAMES", "A:/GAMES/X"},
		{`C:\Users\me`, "C:/Users", "me", "C:/Users/me/X"},
		{`C:\`, drivesPath, "C:/", "C:/X"},
		{drivesPath, drivesPath, "", "X"},
	} {
		if parent, name := remoteSplit(c.dir); parent != c.parent || name != c.name {
			t.Errorf("remoteSplit(%s) = %s, %s", c.dir, parent, name)
		}
		p := &FilePanel{remote: true, path: c.dir}
		if got := p.childPath("X"); got != c.child {
			t.Errorf("X in %s is %s", c.dir, got)
		}
		if got := p.childPath(".."); got != c.parent {
			t.Errorf(".. in %s is %s", c.dir, got)
		}
	}
}

// All ways to open a directory must send the path with slashes.
func TestOpenRemoteDirectory(t *testing.T) {
	st, srv, _ := setup(t)
	open := func(what, want string, ok bool, f func()) {
		t.Helper()
		st.right.SetEntries("/tmp/parcp", []protocol.DirEntry{{Name: "..", IsDir: true}, {Name: "NEW", IsDir: true}})
		st.setActivePanel(1)
		st.right.SetCursorByName("NEW")
		done := run(func() {
			srv.expect("M_CD", protocol.M_CD)
			if got := srv.str(); got != want {
				t.Errorf("%s: sent %s, want %s", what, got, want)
			}
			if !ok {
				srv.putWord(protocol.M_ERR)
				srv.putStr("BAD DIRECTORY")
				return
			}
			srv.putWord(protocol.M_OK)
			srv.putStr(want)
			srv.expect("M_DIR", protocol.M_DIR)
			srv.str()
			srv.word()
			srv.putStr("")
		})
		f()
		wait(t, what, done)
		wait(t, what, run(func() {
			for st.busy() {
				time.Sleep(time.Millisecond)
			}
		}))
	}
	key := func(k fyne.KeyName) func() { return func() { st.keyHandler(&fyne.KeyEvent{Name: k}) } }
	open("Enter", "/tmp/parcp/NEW", true, key(fyne.KeyReturn))
	if got := st.right.CurrentPath(); got != "/tmp/parcp/NEW" {
		t.Errorf("shows %s", got)
	}
	open("double click", "/tmp/parcp/NEW", true, func() { st.right.handleDoubleTap(1) })
	open("double click on ..", "/tmp", true, func() { st.right.handleDoubleTap(0) })
	open("path field", "/tmp", true, func() { st.right.pathEdit.OnSubmitted("/tmp") })
	open("Backspace", "/tmp", true, key(fyne.KeyBackspace))
	if st.w.Canvas().Overlays().Top() != nil {
		t.Error("unexpected message")
	}
	open("refused", "/tmp/parcp/NEW", false, key(fyne.KeyReturn))
	if got := st.right.CurrentPath(); got != "/tmp/parcp" {
		t.Errorf("shows %s", got)
	}
	if st.w.Canvas().Overlays().Top() == nil {
		t.Error("the refusal was not shown")
	}
}
