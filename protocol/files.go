package protocol

import (
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// maxPathLen is what C allows: MAXPATH includes the terminating zero, a slash
// and a reserve. Longer paths overwrote memory of servers older than 4.3.4 and
// the newer ones refuse them and quit, so they must not be sent.
const maxPathLen = MAXPATH - 3

var errPathTooLong = fmt.Errorf("the path is longer than %d characters", maxPathLen)

// checkPath has to be called before the command that sends the path.
func checkPath(path string) error {
	if len(path) > maxPathLen {
		return fmt.Errorf("%s: %w", path, errPathTooLong)
	}
	return nil
}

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
	if err := checkPath(mask); err != nil {
		return 0, 0, 0, err
	}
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

// ListDrives returns the drives of the server, like "a:/". A Linux server
// returns its mounted file systems. The current directory does not change.
func (p *PacketConn) ListDrives() ([]DirEntry, error) {
	if err := p.WriteWord(M_DRV); err != nil {
		return nil, err
	}
	if err := p.waitBeforeRead(); err != nil {
		return nil, err
	}
	raw, err := p.ReceiveString()
	if err != nil {
		return nil, err
	}
	drives, _ := ParseDirListing(raw)
	if len(drives) == 0 {
		return nil, fmt.Errorf("the server sent no drives")
	}
	for i := range drives {
		drives[i].Date = "" // it is just the current time
	}
	return drives, nil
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
	if err := checkPath(path); err != nil {
		return false, "", err
	}
	if err := p.WriteWord(M_CD); err != nil {
		return false, "", err
	}
	if err := p.SendString(path); err != nil {
		return false, "", err
	}
	// changing the directory can take long on a slow device
	if err := p.waitBeforeRead(); err != nil {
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
	if err := checkPath(name); err != nil {
		return err
	}
	if err := p.WriteWord(M_MD); err != nil {
		return err
	}
	if err := p.SendString(name); err != nil {
		return err
	}
	// creating the directory can take long on a slow device
	if err := p.waitBeforeRead(); err != nil {
		return err
	}
	response, err := p.ReadWord()
	if err != nil {
		return err
	}
	if response != M_OK {
		return fmt.Errorf("the server cannot create directory %s", name)
	}
	return nil
}

// SendFile returns true if the file was sent. When moving, it is then deleted.
func (p *PacketConn) SendFile(localPath, remoteName string, params *Parameters, move bool, onOpen OpenFileFunc, progress ProgressFunc) (bool, error) {
	if err := checkPath(remoteName); err != nil {
		return false, err
	}
	if err := p.WriteWord(M_PSTART); err != nil {
		return false, err
	}
	transferred, err := p.sendOneFile(localPath, remoteName, params, onOpen, progress)
	if move && transferred {
		err = removeLocal(localPath)
	}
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

// sendOneFile returns a SkippedError if the local file cannot be read.
func (p *PacketConn) sendOneFile(localPath, remoteName string, params *Parameters, onOpen OpenFileFunc, progress ProgressFunc) (bool, error) {
	f, stat, err := openLocalFile(localPath)
	if err != nil {
		return false, skippedLocal(localPath, err)
	}
	defer f.Close()

	if err := p.WriteWord(M_PUT); err != nil {
		return false, err
	}
	if err := p.SendString(remoteName); err != nil {
		return false, err
	}
	if err := p.writeFileSize(stat.Size()); err != nil {
		return false, err
	}
	// dates before 1970 are sent as 1970/01/01
	if err := p.WriteLong(uint32(max(0, stat.ModTime().Unix()))); err != nil {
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
		switch params.ask(OverwriteQuestion{Name: remoteName, NewSize: stat.Size(), NewTime: stat.ModTime(), Upload: true}) {
		case OverwriteYes:
			if err := p.WriteWord(M_OK); err != nil {
				return false, err
			}
			// creating the file can take long on a slow device
			if err := p.waitBeforeRead(); err != nil {
				return false, err
			}
			if response, err = p.ReadWord(); err != nil {
				return false, fmt.Errorf("read overwrite response: %w", err)
			}
			if response != M_OK {
				return false, fmt.Errorf("server error receiving file")
			}
		case OverwriteQuit:
			if err := p.WriteWord(M_OQUIT); err != nil {
				return false, err
			}
			return false, context.Canceled
		default:
			return false, p.WriteWord(M_OSKIP)
		}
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
			n, readErr := io.ReadFull(f, buf[:toRead])
			block := buf[:n]

			// Zero tells the server that the file cannot be read any more,
			// e.g. because it has become shorter.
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
			if n == 0 {
				return false, skippedLocal(localPath, fmt.Errorf("it was not sent whole: %w", withoutPath(readErr)))
			}

			acked := false
			for attempt := 0; attempt <= repeatTransfer && !acked; attempt++ {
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

// SendDir returns true if everything was sent, and a SkippedError if some of the
// files could not be read or have too long paths for the server. When moving,
// what was sent is deleted, and so are the directories if nothing is left there.
func (p *PacketConn) SendDir(localDir, remoteName string, params *Parameters, move bool, onOpen OpenFileFunc, progress ProgressFunc) (bool, error) {
	if err := checkPath(remoteName); err != nil {
		return false, err
	}
	if err := p.WriteWord(M_PSTART); err != nil {
		return false, err
	}
	var skipped SkippedError
	info, err := os.Stat(localDir)
	if err != nil {
		p.WriteWord(M_PEND)
		return false, skippedLocal(localDir, err)
	}
	complete, err := p.sendDirRecursive([]localItem{{path: localDir, info: info}}, remoteName, params, move, onOpen, progress, &skipped)
	if err != nil {
		p.WriteWord(M_PEND)
		return false, err
	}
	if err := p.WriteWord(M_PEND); err != nil {
		return false, err
	}
	return complete, skipped.Err()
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

// sendDirRecursive sends the last one of dirs, see readLocalDir. It returns
// true if nothing in it was skipped.
func (p *PacketConn) sendDirRecursive(dirs []localItem, remoteName string, params *Parameters, move bool, onOpen OpenFileFunc, progress ProgressFunc, skipped *SkippedError) (complete bool, err error) {
	dir := dirs[len(dirs)-1].path
	items, err := readLocalDir(dirs)
	if err != nil {
		return false, skipped.Collect(skippedLocal(dir, err))
	}
	if err := p.sendMkdir(remoteName); err != nil {
		return false, err
	}
	// Of a link just the link is deleted, not the files it leads to.
	moveItems := move && !isLink(dir)
	complete = true
	for _, item := range items {
		childRemote := remoteName + "/" + filepath.Base(item.path)
		sent := false
		switch {
		case item.err != nil:
			err = skippedLocal(item.path, item.err)
		case checkPath(childRemote) != nil:
			err = skippedLocal(item.path, errPathTooLong)
		case item.info.IsDir():
			sent, err = p.sendDirRecursive(append(dirs, item), childRemote, params, moveItems, onOpen, progress, skipped)
		default:
			sent, err = p.sendOneFile(item.path, childRemote, params, onOpen, progress)
			if moveItems && sent {
				err = removeLocal(item.path)
			}
		}
		if err != nil || !sent {
			complete = false
		}
		if err := skipped.Collect(err); err != nil {
			return false, err
		}
	}
	if move && complete {
		if err := removeLocal(dir); err != nil {
			return false, skipped.Collect(err)
		}
	}
	return complete, nil
}
