package ui

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"fyne.io/fyne/v2"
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

	params := protocol.DefaultParameters()
	params.BlockSizeKB = s.cfg.Transfer.BlockSizeKB
	params.Checksum = s.cfg.Transfer.Checksum
	params.KeepTimestamp = s.cfg.Transfer.KeepTimestamp
	params.KeepAttribs = s.cfg.Transfer.KeepAttribs

	log.Printf("sending parameters (blockSize=%dKB checksum=%v)", params.BlockSizeKB, params.Checksum)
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

	srcIsRemote := active.remote
	params := s.transferParams()

	for _, e := range entries {
		if e.IsDir {
			if srcIsRemote {
				destDir := s.left.CurrentPath()
				s.downloadDir(destDir, e.Name, params)
			} else {
				src := filepath.Join(active.CurrentPath(), e.Name)
				s.uploadDir(src, e.Name, params)
			}
			continue
		}
		if srcIsRemote {
			destDir := s.left.CurrentPath()
			s.downloadTo(destDir, e.Name, params)
		} else {
			s.uploadFile(filepath.Join(active.CurrentPath(), e.Name), e.Name, params)
		}
	}
}

func (s *AppState) uploadFile(localPath, remoteName string, params *protocol.Parameters) {
	if s.conn == nil {
		return
	}
	dlg := NewTransferDialog(s.w, remoteName, func() {})
	dlg.Show()
	if err := s.conn.SendFile(localPath, remoteName, params, dlg.Update); err != nil {
		dlg.Hide()
		dialog.ShowError(fmt.Errorf("upload %s failed: %w", remoteName, err), s.w)
		return
	}
	dlg.Hide()
	s.refreshPanel(1)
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
			s.doDownload(name, localDir, params)
		}, s.w)
		dlg.Show()
		return
	}
	s.doDownload(name, localDir, params)
}

// downloadTo downloads a remote file directly into the given localDir.
// Used for two-panel copy (F5) so we take the destination from the other panel's CWD
// without showing any file/folder picker dialogs.
func (s *AppState) downloadTo(localDir, name string, params *protocol.Parameters) {
	if s.conn == nil {
		return
	}
	s.doDownload(name, localDir, params)
}

func (s *AppState) uploadDir(localPath, remoteName string, params *protocol.Parameters) {
	if s.conn == nil {
		return
	}
	dlg := NewTransferDialog(s.w, remoteName+"/", func() {})
	dlg.Show()
	if err := s.conn.SendDir(localPath, remoteName, params, dlg.Update); err != nil {
		dlg.Hide()
		dialog.ShowError(fmt.Errorf("upload dir %s failed: %w", remoteName, err), s.w)
		return
	}
	dlg.Hide()
	s.refreshPanel(1)
}

func (s *AppState) downloadDir(localDir, name string, params *protocol.Parameters) {
	if s.conn == nil {
		return
	}
	dlg := NewTransferDialog(s.w, name+"/", func() {})
	dlg.Show()
	if err := s.conn.ReceiveDir(localDir, name, params, dlg.Update); err != nil {
		dlg.Hide()
		dialog.ShowError(fmt.Errorf("download dir %s failed: %w", name, err), s.w)
		return
	}
	dlg.Hide()
	s.refreshPanel(0)
}

func (s *AppState) doDownload(name, localDir string, params *protocol.Parameters) {
	dlg := NewTransferDialog(s.w, name, func() {})
	dlg.Show()
	if err := s.conn.ReceiveFile(localDir, name, params, dlg.Update); err != nil {
		dlg.Hide()
		dialog.ShowError(fmt.Errorf("download %s failed: %w", name, err), s.w)
		return
	}
	dlg.Hide()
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

	confirm := fmt.Sprintf("Delete %d file(s)?", len(names))
	dialog.ShowConfirm("Confirm Delete", confirm, func(ok bool) {
		if !ok {
			return
		}
		delRemote := active.remote
		if delRemote && s.conn != nil {
			n, err := s.conn.DeleteFiles(names, false)
			if err != nil {
				dialog.ShowError(fmt.Errorf("delete failed: %w", err), s.w)
			}
			_ = n
		} else {
			for _, name := range names {
				os.Remove(filepath.Join(active.CurrentPath(), name))
			}
		}
		s.refreshPanel(s.active)
	}, s.w)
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
	entries, err := s.conn.ListDir(newPath)
	if err != nil {
		return
	}
	s.right.SetEntries(newPath, entries)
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
	return &protocol.Parameters{
		Checksum:      s.cfg.Transfer.Checksum,
		KeepTimestamp: s.cfg.Transfer.KeepTimestamp,
		KeepAttribs:   s.cfg.Transfer.KeepAttribs,
		BlockSizeKB:   s.cfg.Transfer.BlockSizeKB,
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
	case fyne.KeySpace:
		active.ToggleSelect()
	case fyne.KeyReturn:
		active.ActivateCurrent()
	case fyne.KeyBackspace:
		parent := filepath.Dir(active.CurrentPath())
		if active.onEnterDir != nil {
			active.onEnterDir(parent)
		}
	case fyne.KeyEscape:
		s.refresh()
	case fyne.KeyInsert:
		active.ToggleSelect()
	case fyne.KeyPlus:
		active.SelectAll()
	case fyne.KeyMinus:
		active.SelectNone()
	case fyne.KeyAsterisk:
		active.InvertSelection()
	}
}

func (s *AppState) onDrop(pos fyne.Position, uris []fyne.URI) {
	if s.conn == nil {
		dialog.ShowInformation("No Connection", "Connect to a server first.", s.w)
		return
	}
	params := s.transferParams()
	for _, uri := range uris {
		s.uploadFile(uri.Path(), filepath.Base(uri.Path()), params)
	}
	s.refreshPanel(1)
}
