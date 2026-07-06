package ui

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/joy/parcp-go/protocol"
)

func init() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	log.SetPrefix("parcp: ")
}

func (s *AppState) showConnectDialog() {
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

func (s *AppState) doConnect(index int) {
	log.Printf("opening USB device %d", index)
	transport, err := protocol.OpenUSB(index)
	if err != nil {
		log.Printf("USB open failed: %v", err)
		dialog.ShowError(fmt.Errorf("USB connect failed: %w", err), s.w)
		return
	}
	log.Printf("USB device opened OK")
	s.transport = transport
	s.conn = protocol.NewPacketConn(transport)

	log.Printf("starting handshake")
	if err := protocol.ClientHandshake(s.conn); err != nil {
		log.Printf("handshake failed: %v", err)
		s.transport.Close()
		s.transport = nil
		s.conn = nil
		dialog.ShowError(fmt.Errorf("Handshake failed: %w", err), s.w)
		return
	}
	log.Printf("handshake OK")

	features, err := protocol.ExchangeFeaturesClient(s.conn)
	if err != nil {
		log.Printf("exchange features: %v", err)
		dialog.ShowError(fmt.Errorf("ExchangeFeatures failed: %w", err), s.w)
		s.transport.Close()
		s.transport = nil
		s.conn = nil
		return
	}
	s.conn.Features = features
	log.Printf("exchange features OK: 0x%08x (longlong=%v)", features, protocol.HasLongLong(features))

	params := s.transferParams()
	// ensure block/checksum/keep come from cfg even if transferParams had defaults
	if s.cfg.Transfer.BlockSizeKB != 0 {
		params.BlockSizeKB = s.cfg.Transfer.BlockSizeKB
	}
	if params.OverOlder == 0 {
		params.OverOlder = 'R'
	}
	if params.OverNewer == 0 {
		params.OverNewer = 'A'
	}
	params.SendSubdir = true   // C default _send_subdir=TRUE; required so server recurses into dirs on M_DEL (remote folder delete)

	log.Printf("sending parameters (blockSize=%dKB checksum=%v over=%c/%c subdir=%v)", params.BlockSizeKB, params.Checksum, params.OverOlder, params.OverNewer, params.SendSubdir)
	if err := protocol.SendParameters(s.conn, params); err != nil {
		log.Printf("send params: %v", err)
	}

	s.w.SetTitle("PARCP — Connected")
	s.connInfo = fmt.Sprintf("Connected: 0x%04x:0x%04x", protocol.VENDOR_ID, protocol.PRODUCT_ID)

	// Get the actual remote starting path verbatim from the server using M_PWD.
	// Do not issue M_CD here; just learn where we are and list it.
	if pwd, err := s.conn.PWD(); err == nil {
		log.Printf("initial remote PWD: %s", pwd)
		s.right.SetPath(pwd)
	} else {
		log.Printf("initial remote PWD failed: %v", err)
	}
	s.refreshPanel(1)
}

func (s *AppState) disconnect() {
	if s.transport != nil {
		s.conn.WriteWord(protocol.M_QUIT)
		s.transport.Close()
		s.transport = nil
		s.conn = nil
	}
	s.connInfo = "Disconnected"
	s.w.SetTitle("PARCP — USB File Transfer")
}

func (s *AppState) copyActiveToOther() {
	active := s.activePanel()
	if s.conn == nil && active.remote {
		dialog.ShowInformation("No Connection", "Not connected to a server.", s.w)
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

	if s.cfg.Confirm.Copy {
		var total int64
		cnt := 0
		for _, e := range entries {
			if e.Name != ".." {
				total += e.Size
				cnt++
			}
		}
		msg := fmt.Sprintf("Copy %d items?", cnt)
		if total > 0 {
			msg = fmt.Sprintf("Copy %d items? (total size %s)", cnt, formatSize(total))
		}
		dialog.ShowConfirm("Copy", msg, func(ok bool) {
			if ok {
				s.doCopyEntries(active, entries)
			}
		}, s.w)
		return
	}
	s.doCopyEntries(active, entries)
}

// getLocalFilesInfo recursively counts files in a local path.
// Matches C's process_files_rec with PROCESS_INFO (parcp.c:1827-1970).
func getLocalFilesInfo(root string, archMode bool) (files int, bytes int64, folders int) {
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

func (s *AppState) doCopyEntries(active *FilePanel, entries []protocol.DirEntry) {
	srcIsRemote := active.remote
	if srcIsRemote && s.conn == nil {
		return
	}
	params := s.transferParams()

	// === Collect info (like zjistit_kompletni_info in shell.c:853-864) ===
	var totalBytes int64
	var totalFiles, totalFolders int
	// Always pre-count for local source (cheap); for remote source only when CheckInfo is set.
	if !srcIsRemote || params.CheckInfo {
		for _, e := range entries {
			if e.IsDir {
				if srcIsRemote {
					f, b, dirs, _ := s.conn.GetFilesInfo(e.Name, params.ArchiveMode)
					totalFiles += f
					totalBytes += b
					totalFolders += dirs
				} else {
					f, b, dirs := getLocalFilesInfo(filepath.Join(active.CurrentPath(), e.Name), params.ArchiveMode)
					totalFiles += f
					totalBytes += b
					totalFolders += dirs
				}
			} else {
				totalFiles++
				totalBytes += e.Size
			}
		}
		if s.conn != nil {
			s.conn.SendCollectedInfo(totalFiles, totalBytes, totalFolders)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	dlg := NewTransferDialog(s.w, "Copying...", cancel)
	dlg.SetTotalBytes(totalBytes)
	dlg.Show()
	s.conn.Ctx = ctx

	go func() {
		defer func() {
			dlg.Hide()
			s.conn.Ctx = nil
			s.refresh()
		}()

		for _, e := range entries {
			if ctx.Err() != nil { return }
			dlg.SetFileName(e.Name)
			if e.IsDir {
				if srcIsRemote {
					if err := s.conn.ReceiveDir(s.left.CurrentPath(), e.Name, params, false, dlg.Update); err != nil {
						dialog.ShowError(fmt.Errorf("download dir %s failed: %w", e.Name, err), s.w)
						return
					}
				} else {
					if _, err := s.conn.SendDir(filepath.Join(active.CurrentPath(), e.Name), e.Name, params, dlg.Update); err != nil {
						dialog.ShowError(fmt.Errorf("upload dir %s failed: %w", e.Name, err), s.w)
						return
					}
				}
				continue
			}
			if srcIsRemote {
				if err := s.conn.ReceiveFile(s.left.CurrentPath(), e.Name, params, false, dlg.Update); err != nil {
					dialog.ShowError(fmt.Errorf("download %s failed: %w", e.Name, err), s.w)
					return
				}
			} else {
				if _, err := s.conn.SendFile(filepath.Join(active.CurrentPath(), e.Name), e.Name, params, dlg.Update); err != nil {
					dialog.ShowError(fmt.Errorf("upload %s failed: %w", e.Name, err), s.w)
					return
				}
			}
		}
	}()
}

func (s *AppState) uploadFile(localPath, remoteName string, params *protocol.Parameters) {
	if s.conn == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	dlg := NewTransferDialog(s.w, remoteName, cancel)
	dlg.Show()
	s.conn.Ctx = ctx
	go func() {
		defer func() {
			dlg.Hide()
			s.conn.Ctx = nil
			s.refreshPanel(1)
		}()
		if _, err := s.conn.SendFile(localPath, remoteName, params, dlg.Update); err != nil {
			dialog.ShowError(fmt.Errorf("upload %s failed: %w", remoteName, err), s.w)
		}
	}()
}

func (s *AppState) moveActiveToOther() {
	active := s.activePanel()
	if s.conn == nil && active.remote {
		dialog.ShowInformation("No Connection", "Not connected to a server.", s.w)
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

	if s.cfg.Confirm.Move {
		var total int64
		cnt := 0
		for _, e := range entries {
			if e.Name != ".." {
				total += e.Size
				cnt++
			}
		}
		msg := fmt.Sprintf("Move %d items?", cnt)
		if total > 0 {
			msg = fmt.Sprintf("Move %d items? (total size %s)", cnt, formatSize(total))
		}
		dialog.ShowConfirm("Move", msg, func(ok bool) {
			if ok {
				s.doMoveEntries(active, entries)
			}
		}, s.w)
		return
	}
	s.doMoveEntries(active, entries)
}

func (s *AppState) doMoveEntries(active *FilePanel, entries []protocol.DirEntry) {
	srcIsRemote := active.remote
	if srcIsRemote && s.conn == nil {
		return
	}
	params := s.transferParams()

	ctx, cancel := context.WithCancel(context.Background())
	dlg := NewTransferDialog(s.w, "Moving...", cancel)
	dlg.Show()
	s.conn.Ctx = ctx

	go func() {
		defer func() {
			dlg.Hide()
			s.conn.Ctx = nil
			s.refresh()
		}()

		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			if e.IsDir {
				if srcIsRemote {
					if err := s.conn.ReceiveDir(s.left.CurrentPath(), e.Name, params, true, dlg.Update); err != nil {
						dialog.ShowError(fmt.Errorf("download dir %s failed: %w", e.Name, err), s.w)
						return
					}
				} else {
					src := filepath.Join(active.CurrentPath(), e.Name)
					if _, err := s.conn.SendDir(src, e.Name, params, dlg.Update); err != nil {
						dialog.ShowError(fmt.Errorf("upload dir %s failed: %w", e.Name, err), s.w)
						return
					}
					_ = os.Remove(src)
				}
				continue
			}
			if srcIsRemote {
				if err := s.conn.ReceiveFile(s.left.CurrentPath(), e.Name, params, true, dlg.Update); err != nil {
					dialog.ShowError(fmt.Errorf("download %s failed: %w", e.Name, err), s.w)
					return
				}
			} else {
				transferred, err := s.conn.SendFile(filepath.Join(active.CurrentPath(), e.Name), e.Name, params, dlg.Update)
				if err != nil {
					dialog.ShowError(fmt.Errorf("upload %s failed: %w", e.Name, err), s.w)
					return
				}
				if transferred {
					_ = os.Remove(filepath.Join(active.CurrentPath(), e.Name))
				}
			}
		}
	}()
}

func (s *AppState) downloadFile(name string, params *protocol.Parameters) {
	if s.conn == nil {
		return
	}
	localDir := s.cfg.Download.DefaultFolder
	if s.cfg.Download.AlwaysAsk {
		dlg := dialog.NewFolderOpen(func(uri fyne.ListableURI, err error) {
			if err != nil || uri == nil {
				return
			}
			localDir = uri.Path()
			s.doDownload(name, localDir, params, false)
		}, s.w)
		dlg.Show()
		return
	}
	s.doDownload(name, localDir, params, false)
}

// downloadTo downloads a remote file directly into the given localDir.
// Used for two-panel copy (F5) so we take the destination from the other panel's CWD
// without showing any file/folder picker dialogs.
func (s *AppState) downloadTo(localDir, name string, params *protocol.Parameters, move bool) {
	if s.conn == nil {
		return
	}
	s.doDownload(name, localDir, params, move)
}

func (s *AppState) uploadDir(localPath, remoteName string, params *protocol.Parameters) {
	if s.conn == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	dlg := NewTransferDialog(s.w, remoteName+"/", cancel)
	dlg.Show()
	s.conn.Ctx = ctx
	go func() {
		defer func() {
			dlg.Hide()
			s.conn.Ctx = nil
			s.refreshPanel(1)
		}()
		if _, err := s.conn.SendDir(localPath, remoteName, params, dlg.Update); err != nil {
			dialog.ShowError(fmt.Errorf("upload dir %s failed: %w", remoteName, err), s.w)
		}
	}()
}

func (s *AppState) mkdirInActive() {
	active := s.activePanel()
	e := widget.NewEntry()
	e.SetPlaceHolder("name")
	content := container.NewVBox(widget.NewLabel("New directory name"), e)
	dlg := dialog.NewCustomConfirm("MkDir", "Create", "Cancel", content, func(ok bool) {
		if !ok {
			return
		}
		name := e.Text
		if name == "" {
			return
		}
		if active.remote && s.conn != nil {
			_ = s.conn.MkDir(name)
		} else {
			_ = os.Mkdir(filepath.Join(active.CurrentPath(), name), 0755)
		}
		s.refreshPanel(s.active)
		// try to position cursor on the new name (best effort)
		for i, en := range active.displayed {
			if en.Name == name {
				active.cursor = i
				active.updateRows()
				break
			}
		}
	}, s.w)
	dlg.Show()
}

func (s *AppState) downloadDir(localDir, name string, params *protocol.Parameters, move bool) {
	if s.conn == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	dlg := NewTransferDialog(s.w, name+"/", cancel)
	dlg.Show()
	s.conn.Ctx = ctx
	go func() {
		defer func() {
			dlg.Hide()
			s.conn.Ctx = nil
		}()
		if err := s.conn.ReceiveDir(localDir, name, params, move, dlg.Update); err != nil {
			dialog.ShowError(fmt.Errorf("download dir %s failed: %w", name, err), s.w)
		}
	}()
}

func (s *AppState) doDownload(name, localDir string, params *protocol.Parameters, move bool) {
	if s.conn == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	dlg := NewTransferDialog(s.w, name, cancel)
	dlg.Show()
	s.conn.Ctx = ctx
	go func() {
		defer func() {
			dlg.Hide()
			s.conn.Ctx = nil
		}()
		if err := s.conn.ReceiveFile(localDir, name, params, move, dlg.Update); err != nil {
			dialog.ShowError(fmt.Errorf("download %s failed: %w", name, err), s.w)
		}
	}()
}

func (s *AppState) uploadFiles() {
	if s.conn == nil {
		dialog.ShowInformation("No Connection", "Not connected to a server.", s.w)
		return
	}
	dlg := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil || reader == nil {
			return
		}
		localPath := reader.URI().Path()
		params := s.transferParams()
		s.uploadFile(localPath, filepath.Base(localPath), params)
	}, s.w)
	dlg.Show()
}

func (s *AppState) deleteSelected() {
	active := s.activePanel()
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

	confirmMsg := fmt.Sprintf("Delete %d file(s)?", len(names))
	if s.cfg.Confirm.Delete {
		dialog.ShowConfirm("Confirm Delete", confirmMsg, func(ok bool) {
			if ok {
				s.doDeleteSelected(active, names)
			}
		}, s.w)
		return
	}
	s.doDeleteSelected(active, names)
}

func (s *AppState) doDeleteSelected(active *FilePanel, names []string) {
	delRemote := active.remote
	if delRemote && s.conn != nil {
		n, err := s.conn.DeleteFiles(names, false)
		if err != nil {
			dialog.ShowError(fmt.Errorf("delete failed: %w", err), s.w)
		}
		_ = n
	} else {
		for _, name := range names {
			p := filepath.Join(active.CurrentPath(), name)
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				_ = os.RemoveAll(p)
			} else {
				_ = os.Remove(p)
			}
		}
	}
	s.refreshPanel(s.active)
}

func (s *AppState) refresh() {
	s.refreshPanel(0)
	s.refreshPanel(1)
}

func (s *AppState) remoteListDir(path string) {
	if s.conn == nil {
		return
	}
	ok, newPath, err := s.conn.ChangeDir(path)
	if err != nil {
		return
	}
	if !ok {
		return
	}
	entries, summary, err := s.conn.ListDir(newPath)
	if err != nil {
		return
	}
	s.right.SetEntries(newPath, entries)
	s.right.SetRemoteSummary(summary)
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
		SendSubdir:    true,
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
		parent := filepath.Dir(active.CurrentPath())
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
		parent := filepath.Dir(active.CurrentPath())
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
		s.refresh()
	case fyne.KeyInsert:
		active.ToggleSelect()
	case fyne.KeyPlus:
		active.SelectAll()
	case fyne.KeyMinus:
		active.SelectNone()
	case fyne.KeyAsterisk:
		active.InvertSelection()
	case fyne.KeyF5:
		s.copyActiveToOther()
	case fyne.KeyF6:
		s.moveActiveToOther()
	case fyne.KeyF7:
		s.mkdirInActive()
	case fyne.KeyF8:
		s.deleteSelected()
	}
}

func (s *AppState) onDrop(pos fyne.Position, uris []fyne.URI) {
	if s.conn == nil {
		dialog.ShowInformation("No Connection", "Connect to a server first.", s.w)
		return
	}
	params := s.transferParams()
	ctx, cancel := context.WithCancel(context.Background())
	dlg := NewTransferDialog(s.w, fmt.Sprintf("Uploading %d files", len(uris)), cancel)
	dlg.Show()
	s.conn.Ctx = ctx
	go func() {
		defer func() {
			dlg.Hide()
			s.conn.Ctx = nil
			s.refreshPanel(1)
		}()
		for _, uri := range uris {
			if ctx.Err() != nil {
				return
			}
			if _, err := s.conn.SendFile(uri.Path(), filepath.Base(uri.Path()), params, dlg.Update); err != nil {
				dialog.ShowError(fmt.Errorf("upload %s failed: %w", filepath.Base(uri.Path()), err), s.w)
				return
			}
		}
	}()
}
