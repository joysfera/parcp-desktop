package ui

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

// maxViewSize limits how much of a file the internal viewer shows.
const maxViewSize = 8 << 20

// viewFile shows the file under the cursor (F3): in the viewer from the
// settings or, if there is none, in the internal one. A remote file is
// downloaded to a temporary directory first, like the C client does it.
func (s *AppState) viewFile() {
	active := s.activePanel()
	entry := active.CursorEntry()
	if entry == nil || entry.IsDir {
		return
	}
	if !active.remote {
		s.showFile(filepath.Join(active.CurrentPath(), entry.Name), entry.Name)
		return
	}
	if !s.canUseRemote() {
		return
	}
	dir, err := s.newTempDir()
	if err != nil {
		dialog.ShowError(fmt.Errorf("cannot create a temporary directory: %w", err), s.w)
		return
	}
	e := *entry
	ok := false
	after := func() {
		if ok {
			s.showFile(filepath.Join(dir, e.Name), e.Name)
		}
		if !ok || s.cfg.External.ViewerPath == "" {
			os.RemoveAll(dir) // the internal viewer has it in memory
		}
	}
	s.runRemoteOp("Reading", e.Name, after, func(ctx context.Context, conn *protocol.PacketConn, dlg *TransferDialog) error {
		dlg.SetTotalBytes(e.Size)
		err := receiveEntry(conn, e, dir, s.transferParams(), false, dlg)
		ok = err == nil
		return err
	})
}

// newTempDir creates a temporary directory that Cleanup removes.
func (s *AppState) newTempDir() (string, error) {
	dir, err := os.MkdirTemp(s.cfg.External.TempPath, "parcp-desktop-")
	if err == nil {
		s.opMu.Lock()
		s.tempDirs = append(s.tempDirs, dir)
		s.opMu.Unlock()
	}
	return dir, err
}

// Cleanup removes the temporary files. External programs may be using them
// until the application ends. Edited files that were not uploaded are kept,
// unless the user has agreed to lose them.
func (s *AppState) Cleanup() {
	keep := map[string]bool{}
	for _, e := range s.allEdits() {
		if _, dirty := e.changed(); dirty && !s.discardEdits {
			log.Printf("%s was not uploaded, it is still in %s", e.remotePath(), e.path)
			keep[filepath.Dir(e.path)] = true
		}
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	for _, dir := range s.tempDirs {
		if !keep[dir] {
			os.RemoveAll(dir)
		}
	}
	s.tempDirs = nil
}

func (s *AppState) showFile(path, name string) {
	var err error
	if command := s.cfg.External.ViewerPath; command != "" {
		err = runExternal(command, path)
	} else {
		err = s.showInternalViewer(path, name)
	}
	if err != nil {
		dialog.ShowError(fmt.Errorf("view %s failed: %w", name, err), s.w)
	}
}

// runExternal starts a program from the settings with a file. The command is
// a path of a program or a command line with arguments, with quotes if needed.
func runExternal(command, file string) error {
	args := []string{command}
	if _, err := os.Stat(command); err != nil {
		args = splitCommand(command)
	}
	if len(args) == 0 {
		return fmt.Errorf("no program is set")
	}
	if runtime.GOOS == "darwin" && strings.HasSuffix(strings.TrimSuffix(args[0], "/"), ".app") {
		args = append([]string{"open", "-a"}, args...)
	}
	cmd := exec.Command(args[0], append(args[1:], file)...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			log.Printf("%s: %v", args[0], err)
		}
	}()
	return nil
}

func splitCommand(command string) (args []string) {
	var arg strings.Builder
	quoted, started := false, false
	for _, r := range command {
		switch {
		case r == '"':
			quoted = !quoted
			started = true
		case r == ' ' && !quoted:
			if started {
				args = append(args, arg.String())
				arg.Reset()
				started = false
			}
		default:
			arg.WriteRune(r)
			started = true
		}
	}
	if started {
		args = append(args, arg.String())
	}
	return args
}

// denseTheme removes the gaps between the rows of a list.
type denseTheme struct{ fyne.Theme }

func (t denseTheme) Size(n fyne.ThemeSizeName) float32 {
	if n == theme.SizeNamePadding {
		return 0
	}
	return t.Theme.Size(n)
}

type fileViewer struct {
	win   fyne.Window
	data  []byte
	hex   bool
	atari bool
	lines []string // the text before wrapping
	rows  []string // the text as shown
	cols  int
	list  *widget.List

	modeSelect    *widget.Select
	charsetSelect *widget.Select
}

const (
	modeText     = "Text"
	modeHex      = "Hex"
	charsetAtari = "Atari ST"
	charsetUTF8  = "UTF-8"
)

func (s *AppState) showInternalViewer(path, name string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxViewSize))
	if err != nil {
		return err
	}
	info := formatSize(int64(len(data)))
	if fi, err := f.Stat(); err == nil && fi.Size() > int64(len(data)) {
		info = fmt.Sprintf("first %s of %s", info, formatSize(fi.Size()))
	}
	s.newFileViewer(name, info, data).win.Show()
	return nil
}

func (s *AppState) newFileViewer(name, info string, data []byte) *fileViewer {
	v := &fileViewer{
		win:   s.a.NewWindow(name + " — PARCP Desktop"),
		data:  data,
		hex:   looksBinary(data),
		atari: !utf8.Valid(data),
	}
	v.list = widget.NewList(v.rowCount,
		func() fyne.CanvasObject {
			t := canvas.NewText("", theme.ForegroundColor())
			t.TextStyle.Monospace = true
			return t
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			t := o.(*canvas.Text)
			t.Text = v.row(id)
			t.Color = theme.ForegroundColor()
			t.Refresh()
		})
	v.list.HideSeparators = true
	v.list.OnSelected = func(widget.ListItemID) {
		v.list.UnselectAll()
		v.win.Canvas().Unfocus()
	}

	mode, charset := modeText, charsetUTF8
	if v.hex {
		mode = modeHex
	}
	if v.atari {
		charset = charsetAtari
	}
	v.modeSelect = widget.NewSelect([]string{modeText, modeHex}, nil)
	v.modeSelect.SetSelected(mode)
	v.charsetSelect = widget.NewSelect([]string{charsetAtari, charsetUTF8}, nil)
	v.charsetSelect.SetSelected(charset)
	v.modeSelect.OnChanged = func(string) { v.update() }
	v.charsetSelect.OnChanged = func(string) { v.update() }
	v.update()

	bar := container.NewHBox(v.modeSelect, v.charsetSelect, widget.NewLabel(info))
	body := container.NewThemeOverride(container.New(&viewerLayout{v}, v.list), denseTheme{theme.Current()})
	v.win.SetContent(container.NewBorder(bar, nil, nil, nil, body))
	v.win.Canvas().SetOnTypedKey(v.typedKey)
	// 80 columns, or a row of the hex view, have to fit in
	v.win.Resize(fyne.NewSize(82*monoCharSize().Width+30, 600))
	return v
}

func monoCharSize() fyne.Size {
	return fyne.MeasureText("M", theme.TextSize(), fyne.TextStyle{Monospace: true})
}

// viewerLayout wraps the text to the width of the window.
type viewerLayout struct{ v *fileViewer }

func (l *viewerLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(200, 100) }
func (l *viewerLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if size.Width < l.MinSize(nil).Width {
		return // the window is not ready; wrapping to a few columns is expensive
	}
	l.v.wrap(int((size.Width - theme.ScrollBarSize()) / monoCharSize().Width))
	objects[0].Resize(size)
}

// update follows the selected mode and character set.
func (v *fileViewer) update() {
	v.hex = v.modeSelect.Selected == modeHex
	v.atari = v.charsetSelect.Selected == charsetAtari
	v.lines = nil
	if !v.hex {
		v.lines = textLines(decodeText(v.data, v.atari))
	}
	if v.cols > 0 { // otherwise the first layout does it
		cols := v.cols
		v.cols = 0
		v.wrap(cols)
		v.list.ScrollToTop()
	}
	v.win.Canvas().Unfocus()
}

func (v *fileViewer) wrap(cols int) {
	cols = max(cols, 1)
	if cols == v.cols {
		return
	}
	v.cols = cols
	if !v.hex {
		v.rows = wrapLines(v.lines, cols)
	}
	v.list.Refresh()
}

func (v *fileViewer) rowCount() int {
	if v.hex {
		return hexRowCount(v.data)
	}
	return len(v.rows)
}

func (v *fileViewer) row(id int) string {
	if id < 0 || id >= v.rowCount() {
		return ""
	}
	if v.hex {
		return hexRow(v.data, id, v.atari)
	}
	return v.rows[id]
}

func (v *fileViewer) typedKey(ev *fyne.KeyEvent) {
	line := monoCharSize().Height
	page := v.list.Size().Height - line
	switch ev.Name {
	case fyne.KeyEscape, fyne.KeyF3, fyne.KeyF10, fyne.KeyQ:
		v.win.Close()
	case fyne.KeyUp:
		v.scroll(-line)
	case fyne.KeyDown:
		v.scroll(line)
	case fyne.KeyPageUp:
		v.scroll(-page)
	case fyne.KeyPageDown, fyne.KeySpace:
		v.scroll(page)
	case fyne.KeyHome:
		v.list.ScrollToTop()
	case fyne.KeyEnd:
		v.list.ScrollToBottom()
	}
}

func (v *fileViewer) scroll(delta float32) {
	v.list.ScrollToOffset(max(0, v.list.GetScrollOffset()+delta))
}
