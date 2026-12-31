package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

// watchQuestions returns a channel that tells about each question shown.
func watchQuestions(t *testing.T) <-chan struct{} {
	shown := make(chan struct{})
	questionShown = func() { shown <- struct{}{} }
	t.Cleanup(func() { questionShown = func() {} })
	return shown
}

// asked waits for the question and returns its text and buttons.
func asked(t *testing.T, st *AppState, shown <-chan struct{}) (text string, buttons map[string]*widget.Button) {
	t.Helper()
	wait(t, "the question", shown)
	buttons = map[string]*widget.Button{}
	for _, o := range test.LaidOutObjects(st.w.Canvas().Overlays().Top()) {
		switch w := o.(type) {
		case *widget.Label:
			text += w.Text + "\n"
		case *widget.Button:
			buttons[w.Text] = w
		}
	}
	return text, buttons
}

// startUpload copies four files that the server has already.
func startUpload(t *testing.T) (*AppState, *server, *quitApp, func() string) {
	st, srv, a := setup(t)
	st.cfg.Confirm.Copy = false
	dir := t.TempDir()
	for _, name := range []string{"A", "B", "C", "D"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	st.left.onEnterDir(dir)
	st.left.SelectAll()
	st.right.SetEntries("/C", []protocol.DirEntry{{Name: "a", Size: 2048, Date: "1992/08/21 14:10"}})
	replies := make(chan string, 1)
	go func() {
		got := ""
		for range 4 {
			if srv.word() != protocol.M_PSTART {
				break
			}
			srv.expect("M_PUT", protocol.M_PUT)
			got += srv.str()
			srv.long()
			srv.long()
			srv.long()
			srv.putWord(protocol.M_OASK)
			reply := srv.word()
			switch reply {
			case protocol.M_OK:
				got += "+"
				srv.putWord(protocol.M_OK)
			case protocol.M_OSKIP:
				got += "-"
			case protocol.M_OQUIT:
				got += "!"
			}
			srv.expect("M_PEND", protocol.M_PEND)
			if reply == protocol.M_OQUIT {
				break
			}
		}
		replies <- got
		if srv.word() == protocol.M_DIR { // the refresh at the end
			srv.str()
			srv.word()
			srv.putStr("")
		}
	}()
	st.copyActiveToOther()
	return st, srv, a, func() string {
		t.Helper()
		select {
		case got := <-replies:
			return got
		case <-time.After(10 * time.Second):
			t.Fatal("the transfer hangs")
			return ""
		}
	}
}

func TestAskOverwrite(t *testing.T) {
	shown := watchQuestions(t)
	for _, c := range []struct {
		answers []string
		want    string
	}{
		{[]string{"Overwrite", "Skip", "Overwrite", "Skip"}, "A+B-C+D-"},
		{[]string{"Skip", "Overwrite all"}, "A-B+C+D+"},
		{[]string{"Overwrite", "Skip all"}, "A+B-C-D-"},
		{[]string{"Overwrite", "Cancel"}, "A+B!"},
		{[]string{"key " + string(fyne.KeyReturn), "key " + string(fyne.KeyEscape)}, "A-B!"},
	} {
		st, _, _, replies := startUpload(t)
		handler := st.w.Canvas().OnTypedKey()
		for i, answer := range c.answers {
			name := string(rune('A' + i))
			text, buttons := asked(t, st, shown)
			if !strings.Contains(text, name+"\n\nalready exists on the server") {
				t.Errorf("not a question about %s: %s", name, text)
			}
			if known := strings.Contains(text, "Existing file: 2.0 KB, 1992/08/21 14:10"); known != (name == "A") {
				t.Errorf("question about %s: %s", name, text)
			}
			if key, ok := strings.CutPrefix(answer, "key "); ok {
				st.w.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyName(key)})
			} else {
				test.Tap(buttons[answer])
			}
		}
		if got := replies(); got != c.want {
			t.Errorf("%v: server got %s, want %s", c.answers, got, c.want)
		}
		idleOp(t, st)
		if st.w.Canvas().Overlays().Top() != nil {
			t.Errorf("%v: a dialog is left open", c.answers)
		}
		if (st.w.Canvas().OnTypedKey() == nil) != (handler == nil) {
			t.Errorf("%v: the keys were not restored", c.answers)
		}
	}
}

// Quitting must not wait for the answer.
func TestQuitDuringQuestion(t *testing.T) {
	shown := watchQuestions(t)
	st, _, a, replies := startUpload(t)
	asked(t, st, shown)
	st.quit()
	if got := replies(); got != "A!" {
		t.Errorf("server got %s", got)
	}
	wait(t, "exit", a.quit)
}

// The text of a download has everything the user needs.
func TestOverwriteTextDownload(t *testing.T) {
	st, _, _ := setup(t)
	at := time.Date(2026, 12, 31, 12, 5, 0, 0, time.Local)
	text := st.overwriteText(protocol.OverwriteQuestion{Name: "DIR/A", NewSize: 10, NewTime: at.Add(-time.Hour), OldSize: 20, OldTime: at})
	for _, want := range []string{"DIR/A", "on this computer", "Existing file: 20 B, 2026/12/31 12:05", "New file: 10 B, 2026/12/31 11:05"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is not in %q", want, text)
		}
	}
}

// Moving a folder to the server leaves here just the skipped file.
func TestMoveFolderToServer(t *testing.T) {
	for _, move := range []bool{true, false} {
		st, srv, _ := setup(t)
		dir := t.TempDir()
		os.Mkdir(filepath.Join(dir, "D"), 0755)
		for _, name := range []string{"a", "b"} {
			os.WriteFile(filepath.Join(dir, "D", name), nil, 0644)
		}
		st.left.onEnterDir(dir)
		done := run(func() {
			srv.expect("M_PSTART", protocol.M_PSTART)
			srv.expect("M_MD", protocol.M_MD)
			srv.str()
			for _, reply := range []uint16{protocol.M_OK, protocol.M_OSKIP} {
				srv.expect("M_PUT", protocol.M_PUT)
				srv.str()
				srv.long()
				srv.long()
				srv.long()
				srv.putWord(reply)
			}
			srv.expect("M_PEND", protocol.M_PEND)
			srv.expect("M_DIR", protocol.M_DIR)
			srv.str()
			srv.word()
			srv.putStr("")
		})
		entries := []protocol.DirEntry{{Name: "D", IsDir: true}}
		if move {
			st.doMoveEntries(st.left, entries, st.transferParams(), 0)
		} else {
			st.doCopyEntries(st.left, entries, 0)
		}
		wait(t, "server", done)
		idleOp(t, st)
		_, errA := os.Stat(filepath.Join(dir, "D", "a"))
		_, errB := os.Stat(filepath.Join(dir, "D", "b"))
		if os.IsNotExist(errA) != move || errB != nil {
			t.Errorf("move %v: a: %v, b: %v", move, errA, errB)
		}
	}
}
