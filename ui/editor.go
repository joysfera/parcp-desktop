package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2/dialog"

	"github.com/joysfera/parcp-desktop/protocol"
)

// editPollInterval is how often the files being edited are checked for changes.
const editPollInterval = time.Second

// remoteEdit is a remote file opened in an editor. The editor works with a
// temporary copy. It is not possible to wait until the editor ends, many of
// them just pass the file to a running instance, so the copy is watched.
type remoteEdit struct {
	dir, name string    // on the server
	path      string    // the temporary copy
	serverMod time.Time // the time of the file on the server
	last      fileStamp // the version at the last check

	mu     sync.Mutex
	seen   fileStamp // the last version that has been dealt with
	server []byte    // the content on the server, as far as we know
}

func (e *remoteEdit) isSeen(stamp fileStamp) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seen == stamp
}

func (e *remoteEdit) setSeen(stamp fileStamp) {
	e.mu.Lock()
	e.seen = stamp
	e.mu.Unlock()
}

func (e *remoteEdit) serverData() []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.server
}

func (e *remoteEdit) setServerData(data []byte) {
	e.mu.Lock()
	e.server = data
	e.mu.Unlock()
}

type fileStamp struct {
	mod  time.Time
	size int64
}

func stampOf(path string) (fileStamp, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return fileStamp{}, err
	}
	return fileStamp{fi.ModTime(), fi.Size()}, nil
}

func (e *remoteEdit) remotePath() string {
	return strings.TrimRight(e.dir, `/\`) + "/" + e.name
}

// changed returns the edited content if it differs from the server's one.
func (e *remoteEdit) changed() ([]byte, bool) {
	data, err := os.ReadFile(e.path)
	return data, err == nil && !bytes.Equal(data, e.serverData())
}

// editFile opens the file under the cursor in the editor (F4).
func (s *AppState) editFile() {
	active := s.activePanel()
	entry := active.CursorEntry()
	if entry == nil || entry.IsDir {
		return
	}
	if !active.remote {
		s.startEditor(filepath.Join(active.CurrentPath(), entry.Name))
		return
	}
	if !s.canUseRemote() {
		return
	}
	e, dir := *entry, active.CurrentPath()
	if old := s.findEdit(dir, e.Name); old != nil {
		if _, dirty := old.changed(); dirty {
			s.startEditor(old.path) // do not lose what has not been uploaded
			return
		}
		s.forgetEdit(old)
	}
	tmp, err := s.newTempDir()
	if err != nil {
		dialog.ShowError(fmt.Errorf("cannot create a temporary directory: %w", err), s.w)
		return
	}
	edit := &remoteEdit{dir: dir, name: e.Name, path: filepath.Join(tmp, e.Name)}
	ok := false
	after := func() {
		if ok {
			s.addEdit(edit)
			s.startEditor(edit.path)
		}
	}
	s.runRemoteOp("Reading", e.Name, after, func(ctx context.Context, conn *protocol.PacketConn, dlg *TransferDialog) error {
		dlg.SetTotalBytes(e.Size)
		params := s.transferParams()
		params.KeepTimestamp = true // sendEdit needs the time of the server's file
		if err := receiveEntry(conn, e, tmp, params, false, dlg); err != nil {
			return err
		}
		data, err := os.ReadFile(edit.path)
		if err != nil {
			return err
		}
		edit.setServerData(data)
		stamp, err := stampOf(edit.path)
		if err != nil {
			return err
		}
		edit.setSeen(stamp)
		edit.last = stamp
		edit.serverMod = stamp.mod
		ok = true
		return nil
	})
}

func (s *AppState) startEditor(path string) {
	command := s.cfg.External.EditorPath
	if command == "" {
		command = defaultEditor()
	}
	if command == "" {
		dialog.ShowInformation("No editor", "Set a text editor in Settings, on the External tab.", s.w)
		return
	}
	if err := runExternal(command, path); err != nil {
		dialog.ShowError(fmt.Errorf("cannot start the editor: %w", err), s.w)
	}
}

// defaultEditor finds a plain text editor. The program associated with text
// files is not used, because it may be anything.
func defaultEditor() string {
	switch runtime.GOOS {
	case "windows":
		return "notepad.exe"
	case "darwin":
		return "open -e" // TextEdit
	}
	for _, name := range []string{"gnome-text-editor", "gedit", "kate", "kwrite", "xed", "pluma",
		"mousepad", "featherpad", "leafpad", "geany"} {
		if _, err := exec.LookPath(name); err == nil {
			return name
		}
	}
	return ""
}

func (s *AppState) findEdit(dir, name string) *remoteEdit {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	for _, e := range s.edits {
		if e.dir == dir && e.name == name {
			return e
		}
	}
	return nil
}

func (s *AppState) forgetEdit(old *remoteEdit) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	for i, e := range s.edits {
		if e == old {
			s.edits = append(s.edits[:i:i], s.edits[i+1:]...)
			return
		}
	}
}

func (s *AppState) addEdit(e *remoteEdit) {
	s.opMu.Lock()
	s.edits = append(s.edits, e)
	first := !s.watching
	s.watching = true
	s.opMu.Unlock()
	s.w.SetCloseIntercept(s.quit) // it asks about changes that are not uploaded
	if first {
		go func() {
			for !s.isQuitting() {
				time.Sleep(editPollInterval)
				s.checkEdits()
			}
		}()
	}
}

func (s *AppState) allEdits() []*remoteEdit {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return append([]*remoteEdit(nil), s.edits...)
}

// checkEdits offers to upload a file that the editor has saved. It waits until
// the connection is free and no dialog is open.
func (s *AppState) checkEdits() {
	for _, e := range s.allEdits() {
		stamp, err := stampOf(e.path)
		if err != nil {
			continue // some editors replace the file, it will be back
		}
		stable := stamp == e.last
		e.last = stamp
		if e.isSeen(stamp) || !stable {
			continue
		}
		data, changed := e.changed()
		if !changed {
			e.setSeen(stamp)
			continue
		}
		if s.conn == nil || s.busy() || s.w.Canvas().Overlays().Top() != nil {
			continue
		}
		e.setSeen(stamp)
		s.showConfirm("File changed", e.remotePath()+" was changed.\nUpload it to the server?"+changeNote(e.serverData(), data),
			func() {
				if s.busy() || s.conn == nil {
					// Files dropped on the window start a transfer even
					// under a dialog. Ask again when it is over.
					e.setSeen(fileStamp{})
					return
				}
				s.uploadEdit(e, data)
			})
		return
	}
}

// changeNote warns about changes that the user may not have intended.
func changeNote(before, after []byte) string {
	note := ""
	if !utf8.Valid(before) && utf8.Valid(after) {
		note += "\n\nWarning: the special characters are not in the original character set any more."
	}
	if bytes.Contains(before, []byte("\r\n")) && !bytes.Contains(after, []byte("\r\n")) {
		note += "\n\nWarning: the line endings are not CR+LF any more."
	}
	return note
}

var errNotReplaced = errors.New("the server kept its own file. Check the overwriting of files in Settings, on the Transfer tab")

func (s *AppState) uploadEdit(e *remoteEdit, data []byte) {
	after := func() { s.refreshPanel(1) }
	s.runRemoteOp("Writing", e.name, after, func(ctx context.Context, conn *protocol.PacketConn, dlg *TransferDialog) error {
		err := s.sendEdit(conn, e, data, dlg)
		if err != nil {
			return fmt.Errorf("%w.\n\nYour version is still in\n%s\nSave it again to retry", err, e.path)
		}
		return nil
	})
}

func (s *AppState) sendEdit(conn *protocol.PacketConn, e *remoteEdit, data []byte, dlg *TransferDialog) (err error) {
	// Send a copy, the editor may be saving the file again.
	tmp, err := os.MkdirTemp(filepath.Dir(e.path), "upload-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, e.name)
	mode := os.FileMode(0644)
	if fi, err := os.Stat(e.path); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		return err
	}
	// The server compares the times, and its clock may be ahead of ours. The
	// file must not look older than the one it replaces. FAT counts in 2 s.
	params := s.transferParams()
	params.AskOverwrite = func(protocol.OverwriteQuestion) protocol.OverwriteAnswer {
		return protocol.OverwriteYes // the user has agreed to that already
	}
	mod := time.Now().Truncate(time.Second)
	if oldest := e.serverMod.Add(2 * time.Second); mod.Before(oldest) {
		mod = oldest
	}
	if !params.KeepTimestamp {
		// The server gives the file its own time, which we do not know, and
		// uses this one just for the comparison.
		mod = mod.Add(24 * time.Hour)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		return err
	}

	// The user may have gone to another directory in the meantime.
	if current := s.right.CurrentPath(); current != e.dir {
		ok, _, err := conn.ChangeDir(e.dir)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the server cannot open %s", e.dir)
		}
		defer func() {
			if current == drivesPath {
				return // any directory will do, the next one is opened from the list
			}
			if ok, _, cdErr := conn.ChangeDir(current); cdErr != nil || !ok {
				log.Printf("return to %s: %v %v", current, ok, cdErr)
				// the panel must show where the server really is
				if pwd, pwdErr := conn.PWD(); pwdErr == nil {
					s.right.SetPath(pwd)
				}
			}
		}()
	}
	transferred, err := sendPath(conn, path, false, params, false, dlg)
	if err != nil {
		return err
	}
	if !transferred {
		return errNotReplaced
	}
	e.setServerData(data)
	e.serverMod = mod
	return nil
}

// unsavedEdits returns the files that were changed but not uploaded.
func (s *AppState) unsavedEdits() (names []string) {
	for _, e := range s.allEdits() {
		if _, dirty := e.changed(); dirty {
			names = append(names, e.remotePath())
		}
	}
	return names
}

// confirmLosingEdits asks before quitting if there are changes that were not
// uploaded. It returns true if there is nothing to ask about.
func (s *AppState) confirmLosingEdits() bool {
	if s.discardEdits {
		return true
	}
	names := s.unsavedEdits()
	if len(names) == 0 {
		return true
	}
	if s.askingQuit {
		return false
	}
	s.askingQuit = true
	dialog.ShowConfirm("Quit", "These files were changed but not uploaded to the server:\n\n"+
		strings.Join(names, "\n")+"\n\nQuit and lose the changes?", func(ok bool) {
		s.askingQuit = false
		if ok {
			s.discardEdits = true
			s.quit()
		}
	}, s.w)
	return false
}
