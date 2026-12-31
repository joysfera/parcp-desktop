package ui

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"

	"github.com/joysfera/parcp-desktop/protocol"
)

func press(st *AppState, k fyne.KeyName) { st.keyHandler(&fyne.KeyEvent{Name: k}) }

func idleOp(t *testing.T, st *AppState) {
	t.Helper()
	wait(t, "the end of the operation", run(func() {
		for st.busy() {
			time.Sleep(time.Millisecond)
		}
	}))
}

func (s *server) drives() {
	s.t.Helper()
	s.expect("M_DRV", protocol.M_DRV)
	list := ""
	for _, name := range []string{"a:/", "c:/", "d:/"} {
		list += fmt.Sprintf("%-100s     <DIR> 2026/12/31 12:00\n", name)
	}
	s.putStr(list)
}

func names(p *FilePanel) (list []string) {
	for _, e := range p.displayed {
		list = append(list, e.Name)
	}
	return list
}

func TestRemoteDrives(t *testing.T) {
	st, srv, _ := setup(t)
	st.right.SetEntries("C:/", nil)
	st.setActivePanel(1)

	done := run(srv.drives)
	press(st, fyne.KeyReturn) // on ".."
	wait(t, "M_DRV", done)
	idleOp(t, st)
	if got := fmt.Sprint(names(st.right)); got != "[a:/ c:/ d:/]" {
		t.Errorf("listed %s", got)
	}
	if e := st.right.CursorEntry(); e == nil || e.Name != "c:/" {
		t.Errorf("cursor on %v", e)
	}
	if got := st.right.footerLabel.Text; got != "3 drives" {
		t.Errorf("footer %q", got)
	}

	done = run(srv.drives)
	wait(t, "refresh", run(func() { st.refreshPanel(1) }))
	wait(t, "M_DRV", done)

	// a drive without a disk
	done = run(func() {
		srv.expect("M_CD", protocol.M_CD)
		if got := srv.str(); got != "a:/" {
			t.Errorf("opened %q", got)
		}
		srv.putWord(protocol.M_ERR)
		srv.putStr("BAD DIRECTORY")
	})
	press(st, fyne.KeyHome)
	press(st, fyne.KeyReturn)
	wait(t, "refusal", done)
	idleOp(t, st)
	if got := st.right.CurrentPath(); got != drivesPath || st.w.Canvas().Overlays().Top() == nil {
		t.Errorf("shows %s", got)
	}

	done = run(func() {
		srv.cd("d:/")
		srv.expect("M_DIR", protocol.M_DIR)
		srv.str()
		srv.word()
		srv.putStr("0 bytes in 0 files\n")
	})
	press(st, fyne.KeyEnd)
	press(st, fyne.KeyReturn)
	wait(t, "d:/", done)
	idleOp(t, st)
	if got := st.right.CurrentPath(); got != "d:/" {
		t.Errorf("shows %s", got)
	}
}

// Nothing answers here, so any command sent to the server would block.
func TestNoFileOperationsInDrives(t *testing.T) {
	st, _, _ := setup(t)
	st.cfg.Confirm.Copy, st.cfg.Confirm.Move, st.cfg.Confirm.Delete = false, false, false
	drive := []protocol.DirEntry{{Name: "c:/", IsDir: true}}
	file := []protocol.DirEntry{{Name: "FILE", Size: 1}}
	try := func(what string, f func()) {
		t.Helper()
		wait(t, what, run(f))
		top := st.w.Canvas().Overlays().Top()
		if st.busy() || top == nil {
			t.Fatalf("%s was not refused", what)
		}
		st.w.Canvas().Overlays().Remove(top)
	}
	for active := 0; active < 2; active++ {
		st.setActivePanel(active)
		for drives := 0; drives < 2; drives++ {
			for i, p := range []*FilePanel{st.left, st.right} {
				if i == drives {
					p.SetEntries(drivesPath, drive)
				} else {
					p.SetEntries("/dir", file)
				}
				p.CursorToLast()
			}
			at := fmt.Sprintf(" with panel %d active and drives in %d", active, drives)
			try("copy"+at, st.copyActiveToOther)
			try("move"+at, st.moveActiveToOther)
			if drives == active {
				try("delete"+at, st.deleteSelected)
				try("mkdir"+at, st.mkdirInActive)
			}
			if drives == 1 {
				try("upload"+at, st.uploadFiles)
				try("drop"+at, func() { st.uploadPaths([]string{"x"}, st.transferParams()) })
			}
			if drives == 1 && active == 1 {
				try("download"+at, st.downloadSelected)
			}
		}
	}
}

func TestLocalDrives(t *testing.T) {
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	missing := filepath.Join(t.TempDir(), "missing")
	if len(listLocalDrives()) == 0 { // not on Windows
		localDrives = func() []string { return []string{missing, root} }
		defer func() { localDrives = listLocalDrives }()
	}
	st, _, _ := setup(t)
	st.left.onEnterDir(root)
	press(st, fyne.KeyBackspace)
	if got := st.left.CurrentPath(); got != drivesPath {
		t.Fatalf("shows %s", got)
	}
	t.Log(names(st.left))
	if e := st.left.CursorEntry(); e == nil || e.Name != root {
		t.Errorf("cursor on %v, not on %s", e, root)
	}
	press(st, fyne.KeyReturn)
	if got := st.left.CurrentPath(); got != root || len(st.left.displayed) < 2 {
		t.Errorf("shows %s", got)
	}
	if st.w.Canvas().Overlays().Top() != nil {
		t.Error("unexpected message")
	}
	// a drive without a disk
	st.left.onEnterDir(missing)
	if got := st.left.CurrentPath(); got != root || st.w.Canvas().Overlays().Top() == nil {
		t.Errorf("shows %s", got)
	}
}

func TestNoLocalDrives(t *testing.T) {
	localDrives = func() []string { return nil }
	defer func() { localDrives = listLocalDrives }()
	if parent, _ := localSplit("/"); parent != filepath.Dir("/") {
		t.Errorf("above the root is %s", parent)
	}
}
