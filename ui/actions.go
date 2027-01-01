package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

func init() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	log.SetPrefix("parcp-desktop: ")
}

// showConfirm shows a confirmation dialog that responds to Enter (Yes) and Escape (No).
func (s *AppState) showConfirm(title, message string, okFn func()) {
	oldHandler := s.w.Canvas().OnTypedKey()
	s.w.Canvas().Focus(nil)

	dlg := dialog.NewConfirm(title, message, func(ok bool) {
		s.w.Canvas().SetOnTypedKey(oldHandler)
		s.w.Canvas().Focus(s.sink)
		if ok {
			okFn()
		}
	}, s.w)

	s.w.Canvas().SetOnTypedKey(func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyReturn, fyne.KeyEnter:
			s.w.Canvas().SetOnTypedKey(oldHandler)
			s.w.Canvas().Focus(s.sink)
			dlg.Hide()
			okFn()
		case fyne.KeyEscape:
			s.w.Canvas().SetOnTypedKey(oldHandler)
			s.w.Canvas().Focus(s.sink)
			dlg.Hide()
		}
	})

	dlg.Show()
}

func (s *AppState) showConnectDialog() {
	if s.busy() {
		return // connecting already
	}
	devices := protocol.EnumerateUSB()
	if len(devices) == 0 {
		log.Printf("no USB devices found")
		dialog.ShowInformation("No Device", "No PARCP USB adapter found.\nMake sure it's plugged in.", s.w)
		return
	}

	if len(devices) == 1 {
		d := devices[0]
		serial := "unknown"
		if d.SerialNumber != "" {
			serial = d.SerialNumber
		}
		log.Printf("single device found, connecting directly: %s path=%s serial=%s", d.Product, d.Path, serial)
		s.doConnect(0)
		return
	}

	var items []string
	for i, d := range devices {
		serial := "unknown"
		if d.SerialNumber != "" {
			serial = d.SerialNumber
		}
		log.Printf("found device %d: %s path=%s serial=%s", i, d.Product, d.Path, serial)
		items = append(items, fmt.Sprintf("%d: %s (%s)", i, d.Product, serial))
	}

	sel := widget.NewSelect(items, func(s2 string) {})
	dialog.ShowCustomConfirm("Select PARCP Device", "Connect", "Cancel", sel, func(ok bool) {
		if !ok || sel.SelectedIndex() < 0 {
			log.Printf("connect cancelled")
			return
		}
		log.Printf("user selected device %d", sel.SelectedIndex())
		s.doConnect(sel.SelectedIndex())
	}, s.w)
}

const startServerHint = "Start the PARCP Server on the other computer (usually an Atari) first.\n" +
	"It has to be running and waiting before PARCP Desktop can connect."

var errServerNotStarted = errors.New("The PARCP Server has not been started yet, or the cable is not connected.\n\n" + startServerHint)

// connectingDelay keeps the instructions from flashing when there is no server.
const connectingDelay = 100 * time.Millisecond

// handshake shows what the user has to do while it waits for the server:
// if the server stops responding half way, it may never end.
func (s *AppState) handshake(conn *protocol.PacketConn) error {
	hide := showLater(connectingDelay, widget.NewModalPopUp(container.NewPadded(
		widget.NewLabel("Connecting to the PARCP Server...\n\n"+startServerHint)), s.w.Canvas()))
	defer hide()
	err := protocol.ClientHandshake(conn)
	if errors.Is(err, protocol.ErrServerNotReady) {
		return errServerNotStarted
	}
	if err != nil {
		return fmt.Errorf("The PARCP Server does not respond properly.\n\n%s\n\nDetails: %w", startServerHint, err)
	}
	return nil
}

// AutoConnect tries to connect once, after the start of the application. It is
// silent if the adapter or the server is not ready.
func (s *AppState) AutoConnect() {
	index := autoDevice(protocol.EnumerateUSB(), s.cfg.Connection.DefaultSerial)
	if index < 0 {
		log.Printf("auto-connect: no adapter to use")
		return
	}
	s.connect(true, func() (protocol.Transport, error) { return protocol.OpenUSB(index) })
}

// autoDevice returns the index of the adapter to use without asking, or -1.
// Of more adapters just the one from the configuration can be used: another
// one may belong to a server running on this computer.
func autoDevice(devices []protocol.DeviceInfo, serial string) int {
	if serial == "" && len(devices) == 1 {
		return 0
	}
	for i, d := range devices {
		if serial != "" && d.SerialNumber == serial {
			return i
		}
	}
	return -1
}

func (s *AppState) doConnect(index int) {
	s.connect(false, func() (protocol.Transport, error) { return protocol.OpenUSB(index) })
	if s.sink != nil {
		s.w.Canvas().Focus(s.sink) // the button that had the focus may be hidden now
	}
}

// connect is an operation like those in remoteop.go, so nothing else can use
// the connection until it is ready and quitting waits for it.
func (s *AppState) connect(auto bool, open func() (protocol.Transport, error)) {
	s.opMu.Lock()
	if s.op != nil || s.conn != nil || !s.quitSince.IsZero() {
		s.opMu.Unlock()
		return
	}
	op := &remoteOp{cancel: func() {}, done: make(chan struct{})}
	s.op = op
	s.opMu.Unlock()
	defer func() {
		s.opMu.Lock()
		s.op = nil
		s.opMu.Unlock()
		close(op.done)
	}()

	transport, err := open()
	if err != nil {
		log.Printf("USB open failed: %v", err)
		if !auto {
			dialog.ShowError(fmt.Errorf("USB connect failed: %w", err), s.w)
		}
		return
	}
	conn := protocol.NewPacketConn(transport)
	if err := s.handshake(conn); err != nil {
		log.Printf("handshake failed: %v", err)
		transport.Close()
		if !auto || err != errServerNotStarted {
			dialog.ShowError(err, s.w)
		}
		return
	}
	log.Printf("handshake OK")

	features, err := protocol.ExchangeFeaturesClient(conn)
	if err != nil {
		log.Printf("exchange features: %v", err)
		transport.Close()
		dialog.ShowError(fmt.Errorf("ExchangeFeatures failed: %w", err), s.w)
		return
	}
	conn.Features = features
	log.Printf("exchange features OK: 0x%08x (longlong=%v)", features, protocol.HasLongLong(features))

	params := s.transferParams()
	log.Printf("sending parameters (blockSize=%dKB checksum=%v over=%c/%c subdir=%v)", params.BlockSizeKB, params.Checksum, params.OverOlder, params.OverNewer, params.SendSubdir)
	if err := protocol.SendParameters(conn, params); err != nil {
		log.Printf("send params: %v", err)
	}

	s.transport = transport
	s.conn = conn
	s.w.SetTitle("PARCP Desktop — Connected")
	// Only while connected: Fyne queues the intercept behind other UI events,
	// so during a stuck handshake it would make the window impossible to close.
	s.w.SetCloseIntercept(s.quit)
	s.updateButtonStates()

	// Get the actual remote starting path verbatim from the server using M_PWD.
	// Do not issue M_CD here; just learn where we are and list it.
	if pwd, err := conn.PWD(); err == nil {
		log.Printf("initial remote PWD: %s", pwd)
		s.right.SetPath(pwd)
	} else {
		log.Printf("initial remote PWD failed: %v", err)
	}
	if !s.isQuitting() {
		s.refreshPanel(1)
	}
}

func (s *AppState) copyActiveToOther() {
	active := s.activePanel()
	if !s.canUseRemote() || s.inDrives(s.left, s.right) {
		return
	}
	entries := active.SelectedEntries()
	if len(entries) == 0 {
		if cur := active.CursorEntry(); cur != nil && cur.Name != ".." {
			entries = append(entries, *cur)
		}
	}
	if len(entries) == 0 {
		return
	}

	params := s.transferParams()
	totalBytes := int64(-1)
	var totalFiles int
	var msg string
	if !active.remote || params.CheckInfo {
		totalBytes, totalFiles, _ = s.collectInfo(active, entries, params, true)
		msg = fmt.Sprintf("Copy %d files? (total size %s)", totalFiles, formatSize(totalBytes))
	} else {
		msg = "Copy file(s)?"
	}
	if s.cfg.Confirm.Copy {
		s.showConfirm("Copy", msg, func() { s.doCopyEntries(active, entries, totalBytes) })
		return
	}
	s.doCopyEntries(active, entries, totalBytes)
}

// getLocalFilesInfo recursively counts files in a local path. It does not
// follow links, so it is for deleting. See also protocol.LocalDirInfo.
// Matches C's process_files_rec with PROCESS_INFO (parcp.c:1827-1970).
func getLocalFilesInfo(root string) (files int, bytes int64, folders int) {
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() == "." || d.Name() == ".." {
			return nil
		}
		if path == root {
			return nil // don't count root directory itself
		}
		if d.IsDir() {
			folders++
			return nil
		}
		info, err := d.Info()
		if err == nil {
			bytes += info.Size()
			files++
		}
		return nil
	})
	return
}

// collectInfo pre-counts entries and sends totals to the server.
// Matches C's zjistit_kompletni_info + send_collected_info (shell.c:853-864, parcp.c:1508-1516).
// For local source always pre-counts; for remote source only when params.CheckInfo is set.
// Links to local directories are followed only if followLinks is set.
func (s *AppState) collectInfo(active *FilePanel, entries []protocol.DirEntry, params *protocol.Parameters, followLinks bool) (totalBytes int64, totalFiles int, totalFolders int) {
	if active.remote && !params.CheckInfo {
		return 0, 0, 0
	}
	if active.remote {
		ctx, cancel := context.WithCancel(context.Background())
		dlg := NewTransferDialog(s.w, "Collecting info", "", cancel)
		dlg.SetBarsVisible(false)
		dlg.Show()
		ch := make(chan struct{})
		go func() {
			for _, e := range entries {
				if ctx.Err() != nil { break }
				dlg.SetFileName(e.Name)
				if e.IsDir {
					f, b, dirs, _ := s.conn.GetFilesInfo(e.Name, params.ArchiveMode)
					totalFiles += f; totalBytes += b; totalFolders += dirs
				} else {
					totalFiles++; totalBytes += e.Size
				}
			}
			close(ch)
		}()
		<-ch
		dlg.Hide()
		if ctx.Err() != nil { return 0, 0, 0 }
	} else {
		for _, e := range entries {
			if e.IsDir {
				count := getLocalFilesInfo
				if followLinks {
					count = protocol.LocalDirInfo
				}
				f, b, dirs := count(filepath.Join(active.CurrentPath(), e.Name))
				totalFiles += f; totalBytes += b; totalFolders += dirs
			} else {
				totalFiles++; totalBytes += e.Size
			}
		}
	}
	if s.conn != nil {
		s.conn.SendCollectedInfo(totalFiles, totalBytes, totalFolders)
	}
	return
}

// sendPath uploads a local file or directory into the current remote directory.
// When moving, what was sent is deleted.
func sendPath(conn *protocol.PacketConn, path string, isDir bool, params *protocol.Parameters, move bool, dlg *TransferDialog) (transferred bool, err error) {
	name := filepath.Base(path)
	onOpen := func(name string, size int64) { dlg.SetFileName(name) }
	if isDir {
		transferred, err = conn.SendDir(path, name, params, move, onOpen, dlg.Update)
	} else {
		transferred, err = conn.SendFile(path, name, params, move, onOpen, dlg.Update)
	}
	if err != nil {
		err = fmt.Errorf("upload %s failed: %w", name, err)
	}
	return transferred, err
}

// receiveEntry downloads a remote file or directory into the local directory.
func receiveEntry(conn *protocol.PacketConn, e protocol.DirEntry, localTarget string, params *protocol.Parameters, move bool, dlg *TransferDialog) (err error) {
	onOpen := func(name string, size int64) { dlg.SetFileName(name) }
	if e.IsDir {
		err = conn.ReceiveDir(localTarget, e.Name, params, move, onOpen, dlg.Update)
	} else {
		err = conn.ReceiveFile(localTarget, e.Name, params, move, onOpen, dlg.Update)
	}
	if err != nil {
		err = fmt.Errorf("download %s failed: %w", e.Name, err)
	}
	return err
}

// doEntries handles the actual transfer loop for copying or moving. Negative
// totalBytes means that the entries have not been counted yet.
// Matches C's process_entries(okno, kopirovat/presouvat) (shell.c:787-851).
func (s *AppState) doEntries(active *FilePanel, entries []protocol.DirEntry, params *protocol.Parameters, title string, move bool, totalBytes int64, localTarget string) {
	if !s.canUseRemote() {
		return
	}
	if totalBytes < 0 {
		totalBytes, _, _ = s.collectInfo(active, entries, params, true)
	}
	localDir := active.CurrentPath()
	after := func() {
		s.refreshPanel(0)
		s.refreshPanel(1)
	}
	s.runRemoteOp(title, "", after, func(ctx context.Context, conn *protocol.PacketConn, dlg *TransferDialog) error {
		dlg.SetTotalBytes(totalBytes)
		params.AskOverwrite = s.overwriteAsker(ctx, dlg)
		var skipped protocol.SkippedError
		for _, e := range entries {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if active.remote {
				if err := skipped.Collect(receiveEntry(conn, e, localTarget, params, move, dlg)); err != nil {
					return err
				}
				continue
			}
			localPath := filepath.Join(localDir, e.Name)
			_, err := sendPath(conn, localPath, e.IsDir, params, move, dlg)
			if err := skipped.Collect(err); err != nil {
				return err
			}
		}
		return skipped.Err()
	})
}

func (s *AppState) doCopyEntries(active *FilePanel, entries []protocol.DirEntry, totalBytes int64) {
	s.doEntries(active, entries, s.transferParams(), "Copying", false, totalBytes, s.left.CurrentPath())
}

func (s *AppState) doMoveEntries(active *FilePanel, entries []protocol.DirEntry, params *protocol.Parameters, totalBytes int64) {
	s.doEntries(active, entries, params, "Moving", true, totalBytes, s.left.CurrentPath())
}

// uploadPaths uploads local files and directories from anywhere.
func (s *AppState) uploadPaths(paths []string, params *protocol.Parameters) {
	if s.inDrives(s.right) {
		return
	}
	after := func() { s.refreshPanel(1) }
	s.runRemoteOp("Uploading", "", after, func(ctx context.Context, conn *protocol.PacketConn, dlg *TransferDialog) error {
		isDir := make([]bool, len(paths))
		var totalBytes int64
		for i, path := range paths {
			info, err := os.Stat(path)
			if err != nil {
				continue // sending it reports the error
			}
			if isDir[i] = info.IsDir(); isDir[i] {
				_, b, _ := protocol.LocalDirInfo(path)
				totalBytes += b
			} else {
				totalBytes += info.Size()
			}
		}
		dlg.SetTotalBytes(totalBytes)
		params.AskOverwrite = s.overwriteAsker(ctx, dlg)
		var skipped protocol.SkippedError
		for i, path := range paths {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_, err := sendPath(conn, path, isDir[i], params, false, dlg)
			if err := skipped.Collect(err); err != nil {
				return err
			}
		}
		return skipped.Err()
	})
}

func (s *AppState) moveActiveToOther() {
	active := s.activePanel()
	if !s.canUseRemote() || s.inDrives(s.left, s.right) {
		return
	}
	entries := active.SelectedEntries()
	if len(entries) == 0 {
		if cur := active.CursorEntry(); cur != nil && cur.Name != ".." {
			entries = append(entries, *cur)
		}
	}
	if len(entries) == 0 {
		return
	}
	params := s.transferParams()
	totalBytes := int64(-1)
	var totalFiles int
	var msg string
	if !active.remote || params.CheckInfo {
		totalBytes, totalFiles, _ = s.collectInfo(active, entries, params, true)
		msg = fmt.Sprintf("Move %d files? (total size %s)", totalFiles, formatSize(totalBytes))
	} else {
		msg = "Move file(s)?"
	}
	if s.cfg.Confirm.Move {
		s.showConfirm("Move", msg, func() {
			s.doMoveEntries(active, entries, params, totalBytes)
		})
		return
	}
	s.doMoveEntries(active, entries, params, totalBytes)
}

func (s *AppState) mkdirInActive() {
	active := s.activePanel()
	if active.remote && !s.canUseRemote() || s.inDrives(active) {
		return
	}
	e := widget.NewEntry()
	e.SetPlaceHolder("name")

	doMkdir := func(name string) {
		if name == "" {
			return
		}
		if active.remote {
			after := func() {
				s.refreshPanel(1)
				active.SetCursorByName(name)
			}
			s.runShortOp("Creating directory", after, func(conn *protocol.PacketConn) error {
				return conn.MkDir(name)
			})
			return
		}
		_ = os.Mkdir(filepath.Join(active.CurrentPath(), name), 0755)
		s.refreshPanel(s.active)
		active.SetCursorByName(name)
	}

	content := container.NewVBox(widget.NewLabel("New directory name"), e)
	dlg := dialog.NewCustomConfirm("MkDir", "Create", "Cancel", content, func(ok bool) {
		if !ok {
			return
		}
		doMkdir(e.Text)
	}, s.w)

	e.OnSubmitted = func(s string) {
		doMkdir(s)
		dlg.Hide()
	}

	dlg.Show()
	s.w.Canvas().Focus(e)
}


func (s *AppState) uploadFiles() {
	if !s.canUseRemote() || s.inDrives(s.right) {
		return
	}
	dlg := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil || reader == nil {
			return
		}
		s.uploadPaths([]string{reader.URI().Path()}, s.transferParams())
	}, s.w)
	dlg.Show()
}

func (s *AppState) downloadSelected() {
	if !s.canUseRemote() {
		return
	}
	active := s.activePanel()
	if !active.remote || s.inDrives(active) {
		return
	}
	entries := active.SelectedEntries()
	if len(entries) == 0 {
		if cur := active.CursorEntry(); cur != nil && cur.Name != ".." {
			entries = append(entries, *cur)
		}
	}
	if len(entries) == 0 {
		return
	}
	params := s.transferParams()
	dlg := dialog.NewFolderOpen(func(uri fyne.ListableURI, err error) {
		if err != nil || uri == nil {
			return
		}
		totalBytes, _, _ := s.collectInfo(active, entries, params, true)
		s.doEntries(active, entries, params, "Downloading", false, totalBytes, uri.Path())
	}, s.w)
	dlg.Show()
}

func (s *AppState) deleteSelected() {
	active := s.activePanel()
	// counting local files uses the connection as well, if there is one
	if (active.remote || s.conn != nil) && !s.canUseRemote() || s.inDrives(active) {
		return
	}
	entries := active.SelectedEntries()
	if len(entries) == 0 {
		if cur := active.CursorEntry(); cur != nil && cur.Name != ".." {
			entries = append(entries, *cur)
		}
	}
	if len(entries) == 0 {
		return
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	confirmMsg := "Delete file(s)?"
	_, totalFiles, totalFolders := s.collectInfo(active, entries, &protocol.Parameters{
		CheckInfo:   s.cfg.Transfer.CheckInfo,
		ArchiveMode: false,
	}, false)
	if totalFiles > 0 || totalFolders > 0 {
		confirmMsg = fmt.Sprintf("Delete %d files in %d folders?", totalFiles, totalFolders)
	}
	doDelete := func() { s.doDeleteSelected(active, names) }
	if s.cfg.Confirm.Delete {
		s.showConfirm("Confirm Delete", confirmMsg, doDelete)
		return
	}
	doDelete()
}

func (s *AppState) doDeleteSelected(active *FilePanel, names []string) {
	if !active.remote {
		for _, name := range names {
			p := filepath.Join(active.CurrentPath(), name)
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				_ = os.RemoveAll(p)
			} else {
				_ = os.Remove(p)
			}
		}
		s.refreshPanel(s.active)
		return
	}
	after := func() { s.refreshPanel(1) }
	s.runRemoteOp("Deleting", fmt.Sprintf("%d file(s)", len(names)), after, func(ctx context.Context, conn *protocol.PacketConn, dlg *TransferDialog) error {
		dlg.SetBarsVisible(false)
		var skipped protocol.SkippedError
		for _, name := range names {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := skipped.Collect(conn.Delete(name, dlg.SetFileName)); err != nil {
				return fmt.Errorf("delete %s failed: %w", name, err)
			}
		}
		return skipped.Err()
	})
}

func (s *AppState) refresh() {
	if s.busy() {
		return // Ctrl+R works even while the progress dialog is open
	}
	s.refreshPanel(0)
	s.refreshPanel(1)
}

// inDrives tells the user that the operation is not possible if any of the
// panels shows the list of drives, which is not a directory.
func (s *AppState) inDrives(panels ...*FilePanel) bool {
	for _, p := range panels {
		if p.CurrentPath() == drivesPath {
			dialog.ShowInformation("List of drives", "Open one of the drives first.", s.w)
			return true
		}
	}
	return false
}

func (s *AppState) enterLocalDir(path string) {
	entries, err := ListLocalDir(path)
	if err != nil {
		dialog.ShowError(err, s.w)
		return
	}
	parent, name := s.left.split()
	s.left.SetEntries(path, entries)
	if parent == path {
		s.left.SetCursorByName(name)
	}
}

// listRemote lists the current directory of the server or its drives.
func listRemote(conn *protocol.PacketConn, path string) ([]protocol.DirEntry, string, error) {
	if path == drivesPath {
		entries, err := conn.ListDrives()
		return entries, "", err
	}
	return conn.ListDir(path)
}

// enterRemoteDir changes the directory of the server and shows it.
func (s *AppState) enterRemoteDir(path string) {
	if s.conn == nil || s.busy() {
		return
	}
	parent, name := s.right.split()
	s.runShortOp("Opening directory", func() {}, func(conn *protocol.PacketConn) error {
		newPath := path
		if path != drivesPath {
			var ok bool
			var err error
			if ok, newPath, err = conn.ChangeDir(path); err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("the server cannot open %s", path)
			}
		}
		entries, summary, err := listRemote(conn, newPath)
		if err != nil {
			return err
		}
		s.right.SetEntries(newPath, entries)
		s.right.SetRemoteSummary(summary)
		if parent == path {
			s.right.SetCursorByName(name)
		}
		return nil
	})
}

func (s *AppState) setActivePanel(idx int) {
	s.active = idx
	s.left.SetActive(idx == 0)
	s.right.SetActive(idx == 1)
	s.left.showCursor = (idx == 0)
	s.right.showCursor = (idx == 1)
	s.left.updateRows()
	s.right.updateRows()
	if s.sink != nil {
		s.w.Canvas().Focus(s.sink)
	}
}

func (s *AppState) activePanel() *FilePanel {
	if s.active == 0 {
		return s.left
	}
	return s.right
}

func (s *AppState) transferParams() *protocol.Parameters {
	overOlder := s.cfg.Transfer.OverOlder
	overNewer := s.cfg.Transfer.OverNewer
	if overOlder == 0 {
		overOlder = 'R'
	}
	if overNewer == 0 {
		overNewer = 'A'
	}
	return &protocol.Parameters{
		CaseSensitive: s.cfg.Transfer.CaseSensitive,
		ShowHidden:    s.cfg.UI.ShowHidden,
		SendSubdir:    s.cfg.Transfer.SendSubdir,
		KeepTimestamp: s.cfg.Transfer.KeepTimestamp,
		Checksum:      s.cfg.Transfer.Checksum,
		KeepAttribs:   s.cfg.Transfer.KeepAttribs,
		ArchiveMode:   s.cfg.Transfer.ArchiveMode,
		PreserveCase:  s.cfg.UI.PreserveCase,
		CheckInfo:     s.cfg.Transfer.CheckInfo,
		DirbufLines:   s.cfg.Transfer.DirbufLines,
		BlockSizeKB:   s.cfg.Transfer.BlockSizeKB,
		OverOlder:     overOlder,
		OverNewer:     overNewer,
	}
}

func (s *AppState) keyHandler(ev *fyne.KeyEvent) {
	active := s.activePanel()
	switch ev.Name {
	case fyne.KeyTab:
		s.setActivePanel(1 - s.active)
	case fyne.KeyUp:
		active.CursorUp()
	case fyne.KeyDown:
		active.CursorDown()
	case fyne.KeyLeft:
		parent := active.parentPath()
		if active.onEnterDir != nil {
			active.onEnterDir(parent)
		}
	case fyne.KeyRight:
		active.ActivateCurrent()
	case fyne.KeyPageUp:
		active.PageUp()
	case fyne.KeyPageDown:
		active.PageDown()
	case fyne.KeySpace:
		active.ToggleSelect()
	case fyne.KeyReturn:
		active.ActivateCurrent()
	case fyne.KeyBackspace:
		parent := active.parentPath()
		if active.onEnterDir != nil {
			active.onEnterDir(parent)
		}
	case fyne.KeySlash, "~":
		target := "/"
		if ev.Name == "~" {
			home, err := os.UserHomeDir()
			if err == nil {
				target = home
			}
		}
		if active.onEnterDir != nil {
			active.onEnterDir(target)
		}
	case fyne.KeyHome:
		active.CursorToFirst()
	case fyne.KeyEnd:
		active.CursorToLast()
	case fyne.KeyEscape:
		s.clearSearch()
		s.lastTyped = time.Time{}
		s.refresh()
	case fyne.KeyInsert:
		active.ToggleSelect()
	case fyne.KeyPlus:
		active.SelectAll()
	case fyne.KeyMinus:
		active.SelectNone()
	case fyne.KeyAsterisk:
		active.InvertSelection()
	case fyne.KeyF3:
		s.viewFile()
	case fyne.KeyF4:
		s.editFile()
	case fyne.KeyF5:
		s.copyActiveToOther()
	case fyne.KeyF6:
		s.moveActiveToOther()
	case fyne.KeyF7:
		s.mkdirInActive()
	case fyne.KeyF8:
		s.deleteSelected()
	case fyne.KeyF9:
		s.showSettingsDialog()
	case fyne.KeyF10:
		s.quit()
	}
}

func (s *AppState) onDrop(pos fyne.Position, uris []fyne.URI) {
	var paths []string
	for _, uri := range uris {
		paths = append(paths, uri.Path())
	}
	s.uploadPaths(paths, s.transferParams())
}
