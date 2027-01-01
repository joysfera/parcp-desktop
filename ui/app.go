package ui

import (
	"log"
	"os"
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
	lastTyped    time.Time // also of a letter that no file begins with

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
	menuUpload  *fyne.MenuItem
	menuDownld  *fyne.MenuItem

	btnConnect  *widget.Button
	btnCopy     *widget.Button
	btnMove     *widget.Button
}

type keySink struct {
	widget.BaseWidget
	handler       func(*fyne.KeyEvent)
	typeAhead     func(rune)
	searching     func() bool // the user is typing a file name
}

func (k *keySink) FocusGained() {}
func (k *keySink) FocusLost()   {}

// functionKeys can be used instead of the function keys, like in PARCP.
var functionKeys = map[rune]fyne.KeyName{
	'3': fyne.KeyF3, '4': fyne.KeyF4, '5': fyne.KeyF5, '6': fyne.KeyF6,
	'7': fyne.KeyF7, '8': fyne.KeyF8, '9': fyne.KeyF9, '0': fyne.KeyF10,
}

func (k *keySink) TypedRune(r rune) {
	functionKey := functionKeys[r]
	if k.searching != nil && k.searching() {
		functionKey = "" // a digit in a name, e.g. DISK0, must not quit
	}
	switch {
	case functionKey != "":
		if k.handler != nil {
			k.handler(&fyne.KeyEvent{Name: functionKey})
		}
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

	state.left.onEnterDir = state.enterLocalDir
	state.right.onEnterDir = state.enterRemoteDir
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
		searching: func() bool { return time.Since(state.lastTyped) < searchTimeout },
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
	quitItem := fyne.NewMenuItem("Quit\tF10", s.quit)
	quitItem.IsQuit = true // otherwise Fyne appends its own Quit item
	s.menuConnect = fyne.NewMenuItem("Connect USB…", s.showConnectDialog)
	s.menuDisconn = fyne.NewMenuItem("Disconnect USB", s.disconnectUSB)
	s.menuStop = fyne.NewMenuItem("Stop PARCP server…", s.stopServer)
	s.menuCopy = fyne.NewMenuItem("Copy to other panel\tF5", s.copyActiveToOther)
	s.menuMove = fyne.NewMenuItem("Move to other panel\tF6", s.moveActiveToOther)
	s.menuUpload = fyne.NewMenuItem("Upload a file…", s.uploadFiles)
	s.menuDownld = fyne.NewMenuItem("Download to…", s.downloadSelected)
	fileMenu := fyne.NewMenu("File",
		fyne.NewMenuItem("Settings…\tF9", s.showSettingsDialog),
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
		s.menuUpload,
		s.menuDownld,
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

	// Like in Norton Commander. A clicked button would keep the focus, so that
	// the keys would stop working.
	button := func(label string, icon fyne.Resource, action func()) *widget.Button {
		return widget.NewButtonWithIcon(label, icon, func() {
			if s.sink != nil {
				s.w.Canvas().Focus(s.sink)
			}
			action()
		})
	}
	s.btnCopy = button("F5 Copy", theme.ContentCopyIcon(), s.copyActiveToOther)
	s.btnMove = button("F6 Move", theme.ContentCutIcon(), s.moveActiveToOther)
	btnBar := container.New(barLayout{},
		button("F3 View", theme.VisibilityIcon(), s.viewFile),
		button("F4 Edit", theme.DocumentCreateIcon(), s.editFile),
		s.btnCopy,
		s.btnMove,
		button("F7 MkDir", theme.FolderNewIcon(), s.mkdirInActive),
		button("F8 Delete", theme.DeleteIcon(), s.deleteSelected),
		button("F9 Settings", theme.SettingsIcon(), s.showSettingsDialog),
		button("F10 Quit", theme.CancelIcon(), s.quit),
	)

	s.btnConnect = widget.NewButtonWithIcon("Connect", theme.ComputerIcon(), s.showConnectDialog)
	s.btnConnect.Importance = widget.HighImportance
	s.right.placeholder.Add(s.btnConnect)

	s.updateButtonStates()

	realUI := container.NewBorder(nil, btnBar, nil, nil, split)
	if s.sink == nil {
		return realUI
	}
	// Embed sink with zero size so it is in the content tree (focusable for Tab grab)
	// without affecting layout at all. Buttons stay at bottom, panels fill as before.
	return container.New(&keySinkLayout{}, realUI, s.sink)
}

// barLayout is a row of buttons over the whole width. Each of them gets what it
// needs and an equal part of the rest.
type barLayout struct{}

func (barLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	size := fyne.NewSize(theme.Padding()*float32(len(objects)-1), 0)
	for _, o := range objects {
		size.Width += o.MinSize().Width
		size.Height = max(size.Height, o.MinSize().Height)
	}
	return size
}

func (l barLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	extra := (size.Width - l.MinSize(objects).Width) / float32(len(objects))
	var x float32
	for _, o := range objects {
		width := o.MinSize().Width + extra
		o.Move(fyne.NewPos(x, 0))
		o.Resize(fyne.NewSize(width, size.Height))
		x += width + theme.Padding()
	}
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
		entries, summary, err := listRemote(s.conn, panel.CurrentPath())
		if err != nil {
			return
		}
		panel.SetEntries(panel.CurrentPath(), entries)
		panel.SetRemoteSummary(summary)
	}
}

// searchTimeout is how long after a letter the next one continues the name.
const searchTimeout = 1500 * time.Millisecond

func (s *AppState) clearSearch() {
	s.searchBuffer = ""
	s.searchTimer.Stop()
}

func (s *AppState) handleTypeAhead(r rune) {
	s.lastTyped = time.Now()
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
	s.searchTimer.Reset(searchTimeout)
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
	s.menuUpload.Disabled = !on
	s.menuDownld.Disabled = !on
	s.menu.Refresh()
}

func (s *AppState) updateButtonStates() {
	s.updateMenuStates()
	on := s.conn != nil
	if on {
		s.btnConnect.Hide()
		s.btnCopy.Enable()
		s.btnMove.Enable()
	} else {
		s.btnConnect.Show()
		s.btnCopy.Disable()
		s.btnMove.Disable()
	}
}
