package ui

import (
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/config"
	"github.com/joysfera/parcp-desktop/protocol"
)

type AppState struct {
	a            fyne.App
	w            fyne.Window
	left         *FilePanel
	right        *FilePanel
	active       int // 0=left, 1=right
	conn         *protocol.PacketConn
	transport    protocol.Transport
	cfg          *config.Config
	sink         *keySink
	searchBuffer string
	searchTimer  *time.Timer

	opMu      sync.Mutex // guards op and quitSince
	op        *remoteOp  // running background operation, or nil
	quitSince time.Time  // when quitting started, zero if it has not

	tempDirs []string      // removed at the end, guarded by opMu
	edits    []*remoteEdit // remote files in an editor, guarded by opMu
	watching bool          // edits are being checked, guarded by opMu

	discardEdits bool // the user agreed to lose changes
	askingQuit   bool // the question about it is open

	menu        *fyne.MainMenu
	menuConnect *fyne.MenuItem
	menuDisconn *fyne.MenuItem
	menuStop    *fyne.MenuItem
	menuCopy    *fyne.MenuItem
	menuMove    *fyne.MenuItem

	btnConnect  *widget.Button
	btnUpload   *widget.Button
	btnDownload *widget.Button
	btnCopy     *widget.Button
	btnMove     *widget.Button
}

type keySink struct {
	widget.BaseWidget
	handler       func(*fyne.KeyEvent)
	typeAhead     func(rune)
}

func (k *keySink) FocusGained() {}
func (k *keySink) FocusLost()   {}
func (k *keySink) TypedRune(r rune) {
	switch {
	case r >= '5' && r <= '8':
		if k.handler == nil {
			return
		}
		names := map[rune]fyne.KeyName{'5': fyne.KeyF5, '6': fyne.KeyF6, '7': fyne.KeyF7, '8': fyne.KeyF8}
		k.handler(&fyne.KeyEvent{Name: names[r]})
	case r == '~':
		if k.handler == nil {
			return
		}
		k.handler(&fyne.KeyEvent{Name: "~"})
	case r == '/':
		// handled by TypedKey → keyHandler(KeySlash)
	default:
		if k.typeAhead != nil {
			k.typeAhead(r)
		}
	}
}
func (k *keySink) TypedKey(ev *fyne.KeyEvent) {
	if k.handler != nil {
		k.handler(ev)
	}
}
func (k *keySink) AcceptsTab() bool { return true }
func (k *keySink) MinSize() fyne.Size { return fyne.NewSize(0, 0) }

type keySinkRenderer struct{}

func (r *keySinkRenderer) Layout(size fyne.Size)                        {}
func (r *keySinkRenderer) MinSize() fyne.Size                           { return fyne.NewSize(0, 0) }
func (r *keySinkRenderer) Refresh()                                     {}
func (r *keySinkRenderer) Objects() []fyne.CanvasObject                 { return nil }
func (r *keySinkRenderer) Destroy()                                     {}

func (k *keySink) CreateRenderer() fyne.WidgetRenderer { return &keySinkRenderer{} }

func NewApp(a fyne.App, w fyne.Window) *AppState {
	cfg, err := config.Load()
	if err != nil {
		log.Printf("config load: %v", err)
		cfg = config.Default()
	}

	state := &AppState{
		a:      a,
		w:      w,
		cfg:    cfg,
		active: 0,
	}

	state.left = NewFilePanel(false)
	state.right = NewFilePanel(true)

	// apply config UI settings to both panels
	for _, p := range []*FilePanel{state.left, state.right} {
		p.sortBy = sortModeFromConfig(cfg.UI.SortMode)
		p.sortAsc = !cfg.UI.SortReverse
		p.showSize = cfg.UI.ShowSize
		p.showDate = cfg.UI.ShowDate
		p.showTime = cfg.UI.ShowTime
		p.sortCase = cfg.UI.SortCase
	}

	state.left.onEnterDir = func(path string) {
		curr := state.left.CurrentPath()
		state.left.SetPath(path)
		state.refreshPanel(0)
		if filepath.Dir(curr) == path {
			state.left.SetCursorByName(filepath.Base(curr))
		}
	}
	state.right.onEnterDir = func(path string) {
		if state.conn != nil && !state.busy() {
			curr := state.right.CurrentPath()
			state.remoteListDir(path)
			if filepath.Dir(curr) == path {
				state.right.SetCursorByName(filepath.Base(curr))
			}
		}
	}
	state.left.onActivate = func() { state.setActivePanel(0) }
	state.right.onActivate = func() { state.setActivePanel(1) }
	state.left.onFocusRequested = func() { state.setActivePanel(0) }
	state.right.onFocusRequested = func() { state.setActivePanel(1) }

	cwd, err := os.Getwd()
	if err == nil {
		state.left.SetPath(cwd)
		state.refreshPanel(0)
	}

	// Visual state only. Do not focus yet — content/menu not attached.
	state.active = 0
	state.left.SetActive(true)
	state.right.SetActive(false)
	state.left.showCursor = true
	state.right.showCursor = false
	state.left.updateRows()
	state.right.updateRows()

	state.sink = &keySink{
		handler:   state.keyHandler,
		typeAhead: state.handleTypeAhead,
	}
	state.searchTimer = time.AfterFunc(time.Hour, state.clearSearch)
	state.searchTimer.Stop()

	w.Canvas().AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl}, func(_ fyne.Shortcut) { state.refresh() })
	w.Canvas().AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyQ, Modifier: fyne.KeyModifierControl}, func(_ fyne.Shortcut) { state.quit() })
	w.Canvas().AddShortcut(&fyne.ShortcutSelectAll{}, func(_ fyne.Shortcut) { state.activePanel().SelectAll() })

	w.SetOnDropped(state.onDrop)

	return state
}

// KeyboardSink returns the hidden widget used to capture all keyboard (incl. Tab).
// It is placed inside the window content so it can be focused without Fyne errors.
func (s *AppState) KeyboardSink() fyne.Focusable {
	return s.sink
}

func MakeMenu(s *AppState) *fyne.MainMenu {
	quitItem := fyne.NewMenuItem("Quit\tCtrl+Q", s.quit)
	quitItem.IsQuit = true // otherwise Fyne appends its own Quit item
	s.menuConnect = fyne.NewMenuItem("Connect USB…", s.showConnectDialog)
	s.menuDisconn = fyne.NewMenuItem("Disconnect USB", s.disconnectUSB)
	s.menuStop = fyne.NewMenuItem("Stop PARCP server…", s.stopServer)
	s.menuCopy = fyne.NewMenuItem("Copy to other panel\tF5", s.copyActiveToOther)
	s.menuMove = fyne.NewMenuItem("Move to other panel\tF6", s.moveActiveToOther)
	fileMenu := fyne.NewMenu("File",
		fyne.NewMenuItem("Settings…", s.showSettingsDialog),
		fyne.NewMenuItemSeparator(),
		s.menuConnect,
		s.menuDisconn,
		s.menuStop,
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Refresh\tCtrl+R", s.refresh),
		fyne.NewMenuItemSeparator(),
		quitItem,
	)
	transferMenu := fyne.NewMenu("Transfer",
		fyne.NewMenuItem("View file\tF3", s.viewFile),
		fyne.NewMenuItem("Edit file\tF4", s.editFile),
		fyne.NewMenuItemSeparator(),
		s.menuCopy,
		s.menuMove,
		fyne.NewMenuItem("Make directory\tF7", s.mkdirInActive),
		fyne.NewMenuItem("Delete\tF8", s.deleteSelected),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Select All\tCtrl+A", func() { s.activePanel().SelectAll() }),
		fyne.NewMenuItem("Invert Selection\t*", func() { s.activePanel().InvertSelection() }),
	)
	helpMenu := fyne.NewMenu("Help",
		fyne.NewMenuItem("About PARCP Desktop", s.showAboutDialog),
	)
	s.menu = fyne.NewMainMenu(fileMenu, transferMenu, helpMenu)
	s.updateMenuStates()
	return s.menu
}

func (s *AppState) Content() fyne.CanvasObject {
	split := container.NewHSplit(s.left, s.right)
	split.SetOffset(0.5)

	s.btnConnect = widget.NewButtonWithIcon("Connect", theme.ComputerIcon(), s.showConnectDialog)
	s.btnUpload = widget.NewButtonWithIcon("Upload", theme.UploadIcon(), s.uploadFiles)
	s.btnDownload = widget.NewButtonWithIcon("Download", theme.DownloadIcon(), s.downloadSelected)
	s.btnCopy = widget.NewButtonWithIcon("Copy", theme.ContentCopyIcon(), s.copyActiveToOther)
	s.btnMove = widget.NewButtonWithIcon("Move", theme.ContentCutIcon(), s.moveActiveToOther)

	btnBar := container.NewHBox(
		s.btnConnect,
		widget.NewButtonWithIcon("Refresh", theme.ViewRefreshIcon(), s.refresh),
		s.btnUpload,
		s.btnDownload,
		s.btnCopy,
		s.btnMove,
		widget.NewButtonWithIcon("MkDir", theme.FolderNewIcon(), s.mkdirInActive),
		widget.NewButtonWithIcon("Delete", theme.DeleteIcon(), s.deleteSelected),
		widget.NewButtonWithIcon("Settings", theme.SettingsIcon(), s.showSettingsDialog),
		widget.NewButtonWithIcon("Quit", theme.CancelIcon(), s.quit),
	)

	s.updateButtonStates()

	realUI := container.NewBorder(nil, btnBar, nil, nil, split)
	if s.sink == nil {
		return realUI
	}
	// Embed sink with zero size so it is in the content tree (focusable for Tab grab)
	// without affecting layout at all. Buttons stay at bottom, panels fill as before.
	return container.New(&keySinkLayout{}, realUI, s.sink)
}

type keySinkLayout struct{}

func (l *keySinkLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) == 0 {
		return
	}
	// First child (real UI) gets full size
	objects[0].Resize(size)
	objects[0].Move(fyne.NewPos(0, 0))
	// Any extra children (the sink) forced to zero size at origin
	for i := 1; i < len(objects); i++ {
		objects[i].Resize(fyne.NewSize(0, 0))
		objects[i].Move(fyne.NewPos(0, 0))
	}
}

func (l *keySinkLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if len(objects) == 0 {
		return fyne.NewSize(0, 0)
	}
	return objects[0].MinSize()
}

func (s *AppState) refreshPanel(idx int) {
	panel := s.left
	if idx == 1 {
		panel = s.right
	}
	if !panel.remote {
		entries, err := ListLocalDir(panel.CurrentPath())
		if err != nil {
			return
		}
		panel.SetEntries(panel.CurrentPath(), entries)
	} else if s.conn != nil {
		entries, summary, err := s.conn.ListDir(panel.CurrentPath())
		if err != nil {
			return
		}
		panel.SetEntries(panel.CurrentPath(), entries)
		panel.SetRemoteSummary(summary)
	}
}

func (s *AppState) clearSearch() {
	s.searchBuffer = ""
	s.searchTimer.Stop()
}

func (s *AppState) handleTypeAhead(r rune) {
	s.searchTimer.Stop()
	active := s.activePanel()
	s.searchBuffer += string(r)
	idx := active.LocateEntry(s.searchBuffer, s.cfg.Transfer.CaseSensitive)
	if idx >= 0 {
		active.cursor = idx
		active.updateRows()
		active.scrollToCursor()
	} else {
		s.searchBuffer = s.searchBuffer[:len(s.searchBuffer)-1]
	}
	s.searchTimer.Reset(1500 * time.Millisecond)
}

// updateMenuStates grays out what cannot be used, like updateButtonStates.
func (s *AppState) updateMenuStates() {
	if s.menu == nil {
		return
	}
	on := s.conn != nil
	s.menuConnect.Disabled = on
	s.menuDisconn.Disabled = !on
	s.menuStop.Disabled = !on
	s.menuCopy.Disabled = !on
	s.menuMove.Disabled = !on
	s.menu.Refresh()
}

func (s *AppState) updateButtonStates() {
	s.updateMenuStates()
	on := s.conn != nil
	if on {
		s.btnConnect.Disable()
		s.btnUpload.Enable()
		s.btnDownload.Enable()
		s.btnCopy.Enable()
		s.btnMove.Enable()
	} else {
		s.btnConnect.Enable()
		s.btnUpload.Disable()
		s.btnDownload.Disable()
		s.btnCopy.Disable()
		s.btnMove.Disable()
	}
}
