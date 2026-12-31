package protocol

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (p *PacketConn) writeFileSize(v int64) error {
	if HasLongLong(p.Features) {
		return p.WriteLong64(v)
	}
	return p.WriteLong(uint32(v))
}

func (p *PacketConn) readFileSize() (int64, error) {
	if HasLongLong(p.Features) {
		return p.ReadLong64()
	}
	v, err := p.ReadLong()
	return int64(v), err
}

type DirEntry struct {
	Name  string
	Size  int64
	IsDir bool
	Date  string
}

type ProgressFunc func(bytesDone, bytesTotal int64)

// OpenFileFunc is called when a single file transfer starts (like C's open_copyinfo).
type OpenFileFunc func(name string, size int64)

// DeleteInfoFunc is called with the filename of each individual file the server
// is about to delete (received via M_DELINFO).
type DeleteInfoFunc func(name string)

// GetFilesInfo sends M_GETINFO to the server and reads back recursive
// file/folder/byte counts for the given mask.
// Matches C's get_files_info(remote) (parcp.c:2084-2095).
func (p *PacketConn) GetFilesInfo(mask string, archMode bool) (filesCount int, bytesTotal int64, foldersCount int, err error) {
	if err := p.WriteWord(M_GETINFO); err != nil {
		return 0, 0, 0, err
	}
	var arch uint16
	if archMode {
		arch = 1
	}
	if err := p.WriteWord(arch); err != nil {
		return 0, 0, 0, err
	}
	if err := p.SendString(mask); err != nil {
		return 0, 0, 0, err
	}
	if err := p.waitBeforeRead(); err != nil {
		return 0, 0, 0, err
	}
	if _, err = p.ReadWord(); err != nil { // status (unused)
		return 0, 0, 0, err
	}
	var f, fol uint32
	if f, err = p.ReadLong(); err != nil {
		return 0, 0, 0, err
	}
	if bytesTotal, err = p.readFileSize(); err != nil {
		return 0, 0, 0, err
	}
	if fol, err = p.ReadLong(); err != nil {
		return 0, 0, 0, err
	}
	return int(f), bytesTotal, int(fol), nil
}

// SendCollectedInfo sends g_files/g_bytes/g_folders to the server via M_SENDFILESINFO.
// Matches C's send_collected_info() (parcp.c:1508-1516).
func (p *PacketConn) SendCollectedInfo(filesCount int, bytesTotal int64, foldersCount int) error {
	if p.Features&FEATURE_SENDFILESINFO == 0 {
		return nil
	}
	if err := p.WriteWord(M_SENDFILESINFO); err != nil {
		return err
	}
	if err := p.WriteLong(uint32(filesCount)); err != nil {
		return err
	}
	if err := p.writeFileSize(bytesTotal); err != nil {
		return err
	}
	return p.WriteLong(uint32(foldersCount))
}

func (p *PacketConn) ListDir(path string) ([]DirEntry, string, error) {
	// Obtain remote directory listing using the M_DIR command.
	// We send empty parameters (empty file mask + 0), exactly as the C client
	// does in shell.c:
	//     write_word(M_DIR);
	//     send_string("");   /* filemask */
	//     write_word(0);
	//     wait_before_read();
	//     receive_string(...);
	// The server lists whatever its current working directory is
	// (the CWD is established at connect time or by prior M_CD).
	// We do NOT send the directory path here; the path is only used
	// locally for the UI (SetEntries / path bar) and for logging.
	if err := p.WriteWord(M_DIR); err != nil {
		return nil, "", err
	}
	if err := p.SendString(""); err != nil {
		return nil, "", err
	}
	if err := p.WriteWord(0); err != nil {
		return nil, "", err
	}
	if err := p.waitBeforeRead(); err != nil {
		return nil, "", err
	}
	raw, err := p.ReceiveString()
	if err != nil {
		return nil, "", err
	}
	if len(raw) == 0 {
		return nil, "", nil
	}
	entries, summary := ParseDirListing(raw)
	return entries, summary, nil
}

func ParseDirListing(raw string) ([]DirEntry, string) {
	var entries []DirEntry
	var summary string
	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		// DIRLINELEN includes the trailing newline; split removes it
		if len(line)+1 < DIRLINELEN {
			// short line: summary or "Incomplete..." etc. Keep last non-empty as summary
			if strings.TrimSpace(line) != "" {
				summary = line
			}
			continue
		}
		name := strings.TrimRight(line[:MAXFNAME], " ")
		if name == "" {
			continue
		}
		sizeStr := strings.TrimSpace(line[MAXFNAME : MAXFNAME+10])
		dateStr := strings.TrimSpace(line[MAXFNAME+11 : MAXFNAME+11+16])
		isDir := strings.Contains(sizeStr, "<DIR>")

		var size int64
		if !isDir {
			fmt.Sscanf(sizeStr, "%d", &size)
		}
		entries = append(entries, DirEntry{
			Name:  name,
			Size:  size,
			IsDir: isDir,
			Date:  dateStr,
		})
	}
	return entries, summary
}

func (p *PacketConn) ChangeDir(path string) (bool, string, error) {
	if err := p.WriteWord(M_CD); err != nil {
		return false, "", err
	}
	if err := p.SendString(path); err != nil {
		return false, "", err
	}
	response, err := p.ReadWord()
	if err != nil {
		return false, "", err
	}
	newPath, err := p.ReceiveString()
	if err != nil {
		return false, "", err
	}
	return response == M_OK, newPath, nil
}

func (p *PacketConn) PWD() (string, error) {
	if err := p.WriteWord(M_PWD); err != nil {
		return "", err
	}
	return p.ReceiveString()
}

func (p *PacketConn) MkDir(name string) error {
	if err := p.WriteWord(M_MD); err != nil {
		return err
	}
	if err := p.SendString(name); err != nil {
		return err
	}
	response, err := p.ReadWord()
	if err != nil {
		return err
	}
	if response != M_OK {
		return fmt.Errorf("mkdir failed, response 0x%04x", response)
	}
	return nil
}

func (p *PacketConn) DeleteFiles(files []string, onInfo DeleteInfoFunc) (int, error) {
	count := 0
	for _, f := range files {
		if err := p.WriteWord(M_DEL); err != nil {
			return count, err
		}
		if err := p.SendString(f); err != nil {
			return count, err
		}
		if err := p.deleteReceiverSide(onInfo); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func (p *PacketConn) deleteReceiverSide(onInfo DeleteInfoFunc) error {
	for {
		if err := p.waitBeforeRead(); err != nil {
			return err
		}
		proc, err := p.ReadWord()
		if err != nil {
			return err
		}
		if proc == M_PEND {
			return nil
		}
		if proc == M_DELINFO {
			name, err := p.ReceiveString()
			if err != nil {
				return err
			}
			if onInfo != nil {
				onInfo(name)
			}
		}
		if err := p.waitBeforeRead(); err != nil {
			return err
		}
		status, err := p.ReadWord()
		if err != nil {
			return err
		}
		_ = status
		reaction := uint16(1)
		if p.Ctx != nil && p.Ctx.Err() != nil {
			reaction = 0
		}
		if err := p.WriteWord(reaction); err != nil {
			return err
		}
		if reaction == 0 {
			return fmt.Errorf("delete cancelled")
		}
	}
}

func (p *PacketConn) SendFile(localPath, remoteName string, params *Parameters, onOpen OpenFileFunc, progress ProgressFunc) (bool, error) {
	if err := p.WriteWord(M_PSTART); err != nil {
		return false, err
	}
	transferred, err := p.sendOneFile(localPath, remoteName, params, onOpen, progress)
	if err != nil {
		log.Printf("sendOneFile error: %v — writing M_PEND", err)
		p.WriteWord(M_PEND)
		return false, err
	}
	if err := p.WriteWord(M_PEND); err != nil {
		return false, err
	}
	return transferred, nil
}

func (p *PacketConn) sendOneFile(localPath, remoteName string, params *Parameters, onOpen OpenFileFunc, progress ProgressFunc) (bool, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return false, fmt.Errorf("open local file: %w", err)
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return false, fmt.Errorf("stat local file: %w", err)
	}

	if err := p.WriteWord(M_PUT); err != nil {
		return false, err
	}
	if err := p.SendString(remoteName); err != nil {
		return false, err
	}
	if err := p.writeFileSize(stat.Size()); err != nil {
		return false, err
	}
	if err := p.WriteLong(uint32(stat.ModTime().Unix())); err != nil {
		return false, err
	}
	fileMode := uint32(stat.Mode().Perm()) & 0xffff
	if err := p.WriteLong(fileMode); err != nil {
		return false, err
	}

	if err := p.waitBeforeRead(); err != nil {
		return false, err
	}
	response, err := p.ReadWord()
	if err != nil {
		return false, fmt.Errorf("read overwrite response: %w", err)
	}

	switch response {
	case M_OSKIP:
		return false, nil
	case M_OQUIT:
		return false, fmt.Errorf("transfer cancelled by server")
	case M_ERR:
		return false, fmt.Errorf("server error receiving file")
	case M_OASK:
		// concise: auto-skip on ask (full interactive Ask later)
		if err := p.WriteWord(M_OSKIP); err != nil {
			return false, err
		}
		return false, nil
	case M_OK:
	default:
		return false, fmt.Errorf("unexpected response 0x%04x", response)
	}

	if onOpen != nil {
		onOpen(remoteName, stat.Size())
	}

	if stat.Size() > 0 {
		bufSize := int64(params.BlockSizeKB * KILO)
		buf := make([]byte, bufSize)
		remaining := stat.Size()

		for remaining > 0 {
			// C send_file: break_file_transfer check at top of each block iteration.
			// Write -1 as block length to signal clean abort.
			if p.Ctx != nil {
				if err := p.Ctx.Err(); err != nil {
					log.Println("cancel: B sending -1 block length (top of loop)")
					p.WriteLong(0xFFFFFFFF)
					p.ReadLong()
					return false, err
				}
			}

			toRead := bufSize
			if toRead > remaining {
				toRead = remaining
			}
			n, err := f.Read(buf[:toRead])
			if err != nil && err != io.EOF {
				return false, fmt.Errorf("read local file: %w", err)
			}
			if n == 0 {
				break
			}
			block := buf[:n]

			if err := p.WriteLong(uint32(n)); err != nil {
				return false, err
			}
			echo, err := p.ReadLong()
			if err != nil {
				return false, err
			}
			if int(echo) != n {
				return false, fmt.Errorf("block length echo mismatch: sent %d, got %d", n, echo)
			}

			acked := false
			for attempt := 0; attempt < 4 && !acked; attempt++ {
				if err := p.WriteBlock(block); err != nil {
					return false, err
				}
				if params.Checksum {
					crc := crc32.ChecksumIEEE(block)
					if err := p.WriteLong(crc); err != nil {
						return false, err
					}
				}
				if err := p.waitBeforeRead(); err != nil {
					return false, err
				}
				ack, err := p.ReadWord()
				if err != nil {
					return false, err
				}
				switch ack {
				case M_OK:
					acked = true
				case M_REPEAT:
					continue
				case M_INT:
					return false, fmt.Errorf("transfer interrupted")
				case M_FULL:
					return false, fmt.Errorf("disk full on server")
				default:
					return false, fmt.Errorf("unexpected ack 0x%04x", ack)
				}
			}
			if !acked {
				return false, fmt.Errorf("block transfer failed after retries")
			}

			remaining -= int64(n)
			if progress != nil {
				progress(stat.Size()-remaining, stat.Size())
			}
		}
	}
	return true, nil
}

func (p *PacketConn) SendDir(localDir, remoteName string, params *Parameters, onOpen OpenFileFunc, progress ProgressFunc) (bool, error) {
	if err := p.WriteWord(M_PSTART); err != nil {
		return false, err
	}
	if err := p.sendDirRecursive(localDir, remoteName, params, onOpen, progress); err != nil {
		p.WriteWord(M_PEND)
		return false, err
	}
	if err := p.WriteWord(M_PEND); err != nil {
		return false, err
	}
	return true, nil
}

func (p *PacketConn) sendMkdir(remoteName string) error {
	if err := p.WriteWord(M_MD); err != nil {
		return err
	}
	if err := p.SendString(remoteName); err != nil {
		return err
	}
	if p.Features&FEATURE_MKDIR_STATUS != 0 {
		if err := p.waitBeforeRead(); err != nil {
			return err
		}
		_, _ = p.ReadWord()
	}
	return nil
}

func stripLeadingDir(name, top string) string {
	n := strings.TrimLeft(name, "./\\")
	t := strings.TrimLeft(top, "./\\")
	t = strings.TrimRight(t, "/\\")
	if t == "" {
		return n
	}
	if n == t {
		return ""
	}
	if strings.HasPrefix(n, t+"/") {
		return strings.TrimPrefix(n, t+"/")
	}
	if strings.HasPrefix(n, t+"\\") {
		return strings.TrimPrefix(n, t+"\\")
	}
	return n
}

func (p *PacketConn) sendDirRecursive(localDir, remoteName string, params *Parameters, onOpen OpenFileFunc, progress ProgressFunc) error {
	if err := p.sendMkdir(remoteName); err != nil {
		return err
	}
	entries, err := os.ReadDir(localDir)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		childLocal := filepath.Join(localDir, ent.Name())
		childRemote := filepath.ToSlash(filepath.Join(remoteName, ent.Name()))
		if ent.IsDir() {
			if err := p.sendDirRecursive(childLocal, childRemote, params, onOpen, progress); err != nil {
				return err
			}
		} else {
			if _, err := p.sendOneFile(childLocal, childRemote, params, onOpen, progress); err != nil {
				return err
			}
		}
	}
	return nil
}

// receiveOneFileAfterMput receives a single file's content after the M_PUT word
// has already been read. 'localBase' is the directory for placement.
// If nameOverride is non-empty it is used for the local filename (single-file download).
// If stripPrefix is non-empty, it is stripped from the wire name to compute relative placement (for dir downloads).
func (p *PacketConn) receiveOneFileAfterMput(localBase, nameOverride, stripPrefix string, params *Parameters, onOpen OpenFileFunc, progress ProgressFunc) error {
	recvName, err := p.ReceiveString()
	if err != nil {
		return fmt.Errorf("read file name: %w", err)
	}
	useName := recvName
	if nameOverride != "" {
		useName = nameOverride
	}
	if stripPrefix != "" {
		if s := stripLeadingDir(useName, stripPrefix); s != "" {
			useName = s
		} else {
			useName = filepath.Base(recvName)
		}
	}
	useName = filepath.FromSlash(useName)

	size, err := p.readFileSize()
	if err != nil {
		return fmt.Errorf("read file size: %w", err)
	}

	if onOpen != nil {
		onOpen(recvName, size)
	}

	timestamp, err := p.ReadLong()
	if err != nil {
		return fmt.Errorf("read timestamp: %w", err)
	}
	fileMode, err := p.ReadLong()
	if err != nil {
		return fmt.Errorf("read file mode: %w", err)
	}

	localPath := filepath.Join(localBase, useName)

	// Handle overwrite (C receive_1_file with client == TRUE)
	var overWrite uint16 = M_OK
	if stb, err := os.Stat(localPath); err == nil {
		novejsi := stb.ModTime().Unix() > int64(timestamp)
		if int64(timestamp) == stb.ModTime().Unix() {
			novejsi = stb.Size() >= size
		}
		over := byte(params.OverNewer)
		if !novejsi {
			over = params.OverOlder
		}
		switch over {
		case 'S':
			overWrite = M_OSKIP
		case 'R':
			overWrite = M_OK
		default:
			overWrite = M_OSKIP
		}
	}

	if err := p.WriteWord(overWrite); err != nil {
		return err
	}
	if overWrite != M_OK {
		if err := p.waitBeforeRead(); err != nil {
			return err
		}
		_, _ = p.ReadWord()
		_ = p.WriteWord(1)
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
		return fmt.Errorf("create directories: %w", err)
	}

	f, err := os.Create(localPath)
	if err != nil {
		return fmt.Errorf("create local file: %w", err)
	}
	defer f.Close()

	// receive_file: receive data blocks
	if size > 0 {
		bufSize := int64(params.BlockSizeKB * KILO)
		buf := make([]byte, bufSize)
		remaining := size

		for remaining > 0 {
			// The other side may be reading the block from a slow device
			// (floppy, network drive, disk that has to spin up).
			// C receive_file: wait_before_read_in_transfer() → read_long()
			if err := p.waitBeforeRead(); err != nil {
				return err
			}
			lblock, err := p.ReadLong()
			if err != nil {
				return err
			}
			if err := p.WriteLong(lblock); err != nil {
				return err
			}

			if lblock == 0 {
				return fmt.Errorf("server read error")
			}
			if lblock == 0xFFFFFFFF {
				return fmt.Errorf("transfer interrupted by server")
			}

			toRead := int64(lblock)
			if toRead > bufSize {
				toRead = bufSize
			}
			if toRead > remaining {
				toRead = remaining
			}

			acked := false
			for attempt := 0; attempt < 4 && !acked; attempt++ {
				if err := p.ReadBlock(buf[:toRead]); err != nil {
					return err
				}
				if params.Checksum {
					if err := p.waitBeforeRead(); err != nil {
						return err
					}
					crc, err := p.ReadLong()
					if err != nil {
						return err
					}
					calcCRC := crc32.ChecksumIEEE(buf[:toRead])
					if crc != calcCRC {
						if err := p.WriteWord(M_REPEAT); err != nil {
							return err
						}
						continue
					}
				}
				acked = true
			}
			if !acked {
				return fmt.Errorf("CRC failed after retries")
			}

			n, err := f.Write(buf[:toRead])
			if err != nil {
				return fmt.Errorf("write local file: %w", err)
			}
			remaining -= int64(n)

			// C receive_file: break_file_transfer check after fwrite, before write_word(M_OK).
			// Write M_INT instead of M_OK for clean abort.
			if p.Ctx != nil {
				if err := p.Ctx.Err(); err != nil {
					p.WriteWord(M_INT)
					return err
				}
			}

			if err := p.WriteWord(M_OK); err != nil {
				return err
			}
			if progress != nil {
				progress(size-remaining, size)
			}
		}
	}

	if params.KeepTimestamp && size > 0 {
		os.Chtimes(localPath, time.Unix(int64(timestamp), 0), time.Unix(int64(timestamp), 0))
	}
	if fileMode != 0 {
		f.Chmod(os.FileMode(fileMode))
	}
	f.Close()

	// Status exchange: server's process_files_rec sends status after send_1_file
	// C client: wait_before_read() → read_word() → write_word(reaction)
	if err := p.waitBeforeRead(); err != nil {
		return err
	}
	_, err = p.ReadWord()
	if err != nil {
		return err
	}
	// reaction = 1 (Ignore/continue)
	if err := p.WriteWord(1); err != nil {
		return err
	}

	return nil
}

func (p *PacketConn) ReceiveFile(localDir, remoteName string, params *Parameters, move bool, onOpen OpenFileFunc, progress ProgressFunc) error {
	// C copy_files(FALSE): write M_GET or M_GETDEL + send_string(name) → read M_PSTART
	cw := uint16(M_GET)
	if move {
		cw = uint16(M_GETDEL)
	}
	if err := p.WriteWord(cw); err != nil {
		return err
	}
	if err := p.SendString(remoteName); err != nil {
		return err
	}

	// Server responds with M_PSTART (from copy_files source side)
	// C copy_files(FALSE) does direct read_word() here (no wait_before_read before the M_PSTART response).
	c, err := p.ReadWord()
	if err != nil {
		return err
	}
	if c != M_PSTART {
		return fmt.Errorf("expected M_PSTART, got 0x%04x", c)
	}

	// First command inside process_files_on_receiver_side: wait then read.
	if err := p.waitBeforeRead(); err != nil {
		return err
	}
	c, err = p.ReadWord()
	if err != nil {
		return err
	}
	if c != M_PUT {
		return fmt.Errorf("expected M_PUT, got 0x%04x", c)
	}

	if err := p.receiveOneFileAfterMput(localDir, remoteName, "", params, onOpen, progress); err != nil {
		// On cancel: the server's process_files_rec wrote status and is
		// waiting for our reaction. Do the status exchange to keep in sync.
		if errors.Is(err, context.Canceled) {
			if serr := p.waitBeforeRead(); serr == nil {
				p.ReadWord()
				p.WriteWord(0)
			}
		}
		return err
	}

	// Read M_PEND (single file batch)
	if err := p.waitBeforeRead(); err != nil {
		return err
	}
	c, err = p.ReadWord()
	if err != nil {
		return err
	}
	if c != M_PEND {
		return fmt.Errorf("expected M_PEND, got 0x%04x", c)
	}

	return nil
}

func (p *PacketConn) ReceiveDir(localDir, remoteName string, params *Parameters, move bool, onOpen OpenFileFunc, progress ProgressFunc) error {
	cw := uint16(M_GET)
	if move {
		cw = uint16(M_GETDEL)
	}
	if err := p.WriteWord(cw); err != nil {
		return err
	}
	if err := p.SendString(remoteName); err != nil {
		return err
	}

	// C copy_files(FALSE) does direct read_word() for M_PSTART (no wait_before_read).
	cmd, err := p.ReadWord()
	if err != nil {
		return err
	}
	if cmd != M_PSTART {
		return fmt.Errorf("expected M_PSTART, got 0x%04x", cmd)
	}

	targetBase := filepath.Join(localDir, remoteName)
	if err := os.MkdirAll(targetBase, 0755); err != nil {
		return err
	}

	for {
		if err := p.waitBeforeRead(); err != nil {
			return err
		}
		cmd, err := p.ReadWord()
		if err != nil {
			return err
		}
		switch cmd {
		case M_PEND:
			return nil
		case M_MD:
			dname, err := p.ReceiveString()
			if err != nil {
				return err
			}
			clean := stripLeadingDir(dname, remoteName)
			if clean == "" {
				if p.Features&FEATURE_MKDIR_STATUS != 0 {
					_ = p.WriteWord(M_OK)
				}
				continue
			}
			full := filepath.Join(targetBase, clean)
			full = strings.TrimRight(full, `/\`)
			if err := os.MkdirAll(full, 0755); err != nil {
				if p.Features&FEATURE_MKDIR_STATUS != 0 {
					_ = p.WriteWord(M_ERR)
				}
				continue
			}
			if p.Features&FEATURE_MKDIR_STATUS != 0 {
				_ = p.WriteWord(M_OK)
			}
			continue
		case M_PUT:
			if err := p.receiveOneFileAfterMput(targetBase, "", remoteName, params, onOpen, progress); err != nil {
				if errors.Is(err, context.Canceled) {
					if serr := p.waitBeforeRead(); serr == nil {
						p.ReadWord()
						p.WriteWord(0)
					}
				}
				return err
			}
			continue
		default:
			continue
		}
	}
}
