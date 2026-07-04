package ui

import (
	"log"
	"os"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/joy/parcp-go/config"
	"github.com/joy/parcp-go/protocol"
)

type AppState struct {
	a         fyne.App
	w         fyne.Window
	left      *FilePanel
	right     *FilePanel
	active    int // 0=left, 1=right
	conn      *protocol.PacketConn
	transport protocol.Transport
	cfg       *config.Config
	connInfo  string
	sink      *keySink
}

type keySink struct {
	widget.BaseWidget
	handler func(*fyne.KeyEvent)
}

func (k *keySink) FocusGained() {}
func (k *keySink) FocusLost()   {}
func (k *keySink) TypedRune(r rune) {
	if k.handler != nil {
		switch {
		case r >= '5' && r <= '8':
			names := map[rune]fyne.KeyName{'5': fyne.KeyF5, '6': fyne.KeyF6, '7': fyne.KeyF7, '8': fyne.KeyF8}
			k.handler(&fyne.KeyEvent{Name: names[r]})
		case r == '/':
			k.handler(&fyne.KeyEvent{Name: fyne.KeySlash})
		case r == '~':
			k.handler(&fyne.KeyEvent{Name: "~"})
		case r == '+':
			k.handler(&fyne.KeyEvent{Name: fyne.KeyPlus})
		case r == '-':
			k.handler(&fyne.KeyEvent{Name: fyne.KeyMinus})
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
	}

	state.left.onEnterDir = func(path string) {
		state.left.SetPath(path)
		state.refreshPanel(0)
	}
	state.right.onEnterDir = func(path string) {
		if state.conn != nil {
			state.remoteListDir(path)
		}
	}
	state.left.onRefresh = func() { state.refreshPanel(0) }
	state.right.onRefresh = func() { state.refreshPanel(1) }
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

	state.sink = &keySink{handler: state.keyHandler}
	state.w.Canvas().SetOnTypedKey(state.keyHandler)
	state.w.Canvas().SetOnTypedRune(func(r rune) {
		switch {
		case r >= '5' && r <= '8':
			names := map[rune]fyne.KeyName{'5': fyne.KeyF5, '6': fyne.KeyF6, '7': fyne.KeyF7, '8': fyne.KeyF8}
			state.keyHandler(&fyne.KeyEvent{Name: names[r]})
		case r == '/':
			state.keyHandler(&fyne.KeyEvent{Name: fyne.KeySlash})
		case r == '~':
			state.keyHandler(&fyne.KeyEvent{Name: "~"})
		case r == '+':
			state.keyHandler(&fyne.KeyEvent{Name: fyne.KeyPlus})
		case r == '-':
			state.keyHandler(&fyne.KeyEvent{Name: fyne.KeyMinus})
		}
	})
	state.registerShortcuts()
	w.SetOnDropped(state.onDrop)

	return state
}

// KeyboardSink returns the hidden widget used to capture all keyboard (incl. Tab).
// It is placed inside the window content so it can be focused without Fyne errors.
func (s *AppState) KeyboardSink() fyne.Focusable {
	return s.sink
}

func MakeMenu(s *AppState) *fyne.MainMenu {
	fileMenu := fyne.NewMenu("File",
		fyne.NewMenuItem("Properties...", s.showPropertiesDialog),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Connect USB...", s.showConnectDialog),
		fyne.NewMenuItem("Disconnect", s.disconnect),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Refresh\tCtrl+R", s.refresh),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Quit\tCtrl+Q", func() { s.w.Close() }),
	)
	transferMenu := fyne.NewMenu("Transfer",
		fyne.NewMenuItem("Copy to other panel\tF5", s.copyActiveToOther),
		fyne.NewMenuItem("Move to other panel\tF6", s.moveActiveToOther),
		fyne.NewMenuItem("Make directory\tF7", s.mkdirInActive),
		fyne.NewMenuItem("Delete\tF8", s.deleteSelected),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Select All\tCtrl+A", func() { s.activePanel().SelectAll() }),
		fyne.NewMenuItem("Invert Selection\t*", func() { s.activePanel().InvertSelection() }),
	)
	helpMenu := fyne.NewMenu("Help",
		fyne.NewMenuItem("About PARCP...", nil),
	)
	return fyne.NewMainMenu(fileMenu, transferMenu, helpMenu)
}

func (s *AppState) Content() fyne.CanvasObject {
	split := container.NewHSplit(s.left, s.right)
	split.SetOffset(0.5)

	btnBar := container.NewHBox(
		widget.NewButtonWithIcon("Connect", theme.ComputerIcon(), s.showConnectDialog),
		widget.NewButtonWithIcon("Disconnect", theme.CancelIcon(), s.disconnect),
		widget.NewButtonWithIcon("Upload", theme.UploadIcon(), s.uploadFiles),
		widget.NewButtonWithIcon("Copy", theme.ContentCopyIcon(), s.copyActiveToOther),
		widget.NewButtonWithIcon("Delete", theme.DeleteIcon(), s.deleteSelected),
		widget.NewButtonWithIcon("Refresh", theme.ViewRefreshIcon(), s.refresh),
		widget.NewButtonWithIcon("Settings", theme.SettingsIcon(), s.showPropertiesDialog),

		widget.NewLabel(s.connInfo),
	)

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

func (s *AppState) registerShortcuts() {
	canv := s.w.Canvas()
	canv.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyF5}, func(shortcut fyne.Shortcut) {
		s.copyActiveToOther()
	})
	canv.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyF6}, func(shortcut fyne.Shortcut) {
		s.moveActiveToOther()
	})
	canv.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyF7}, func(shortcut fyne.Shortcut) {
		s.mkdirInActive()
	})
	canv.AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyF8}, func(shortcut fyne.Shortcut) {
		s.deleteSelected()
	})
}
