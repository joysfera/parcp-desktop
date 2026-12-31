package protocol

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Reactions to the status of a file (C q_bugreport).
const (
	reactionQuit   = 0
	reactionIgnore = 1
)

// repeatTransfer is how many times a block with a wrong checksum is repeated.
const repeatTransfer = 3

// year2100 and later are negative times, i.e. before 1970, of old PARCP.
const year2100 = 4102444800

func fileTime(timestamp uint32) time.Time {
	if timestamp >= year2100 {
		timestamp = 0
	}
	return time.Unix(int64(timestamp), 0)
}

// errUnreadable means that the server failed to read its file.
var errUnreadable = errors.New(statusText(statusUnreadable))

// receiver handles what the server sends after M_GET, M_GETDEL and M_DEL.
type receiver struct {
	p        *PacketConn
	base     string // local directory
	single   string // local name if one file is expected, otherwise
	strip    string // the leading directory to strip from the names
	params   *Parameters
	onOpen   OpenFileFunc
	progress ProgressFunc
	onDelete DeleteInfoFunc
	received int // number of files and directories offered by the server
}

// run is C process_files_on_receiver_side(). It returns a SkippedError if only
// some of the files had a problem. Where C asks the user, a problem of the
// server is ignored and a problem on our side (e.g. full disk) ends it all.
func (r *receiver) run() error {
	var skipped SkippedError
	for {
		if err := r.p.waitBeforeRead(); err != nil {
			return err
		}
		process, err := r.p.ReadWord()
		if err != nil {
			return err
		}
		name := "a file"
		var failure error
		if r.params == nil && (process == M_MD || process == M_PUT) {
			return fmt.Errorf("unexpected command 0x%04x while deleting", process)
		}
		switch process {
		case M_PEND:
			return skipped.Err()
		case M_MD:
			if err := r.directory(); err != nil {
				return err
			}
			continue
		case M_PUT:
			if name, failure, err = r.file(); err != nil {
				return err
			}
		case M_DELINFO:
			if name, err = r.p.ReceiveString(); err != nil {
				return err
			}
			if r.onDelete != nil {
				r.onDelete(name)
			}
		case statusUnreadable:
			// The file could not be opened or its path is too long. This is
			// the status already, no other one follows.
			r.received++
		default:
			return fmt.Errorf("unexpected command 0x%04x from the server", process)
		}

		status := process
		if process != statusUnreadable {
			if err := r.p.waitBeforeRead(); err != nil {
				return err
			}
			if status, err = r.p.ReadWord(); err != nil {
				return err
			}
		}

		if failure == nil && r.p.Ctx != nil {
			failure = r.p.Ctx.Err()
		}
		if failure == nil && status == statusQuit {
			failure = errors.New("transfer interrupted by the server")
		}
		if failure != nil && failure != errUnreadable {
			// The server does not send M_PEND after this.
			if err := r.p.WriteWord(reactionQuit); err != nil {
				return err
			}
			return failure
		}
		if status != 0 && status != statusSkipped {
			skipped.add(name, statusText(status))
		}
		if err := r.p.WriteWord(reactionIgnore); err != nil {
			return err
		}
	}
}

// directory handles M_MD.
func (r *receiver) directory() error {
	name, err := r.p.ReceiveString()
	if err != nil {
		return err
	}
	r.received++
	path := filepath.Join(r.base, filepath.FromSlash(stripLeadingDir(name, r.strip)))
	status := uint16(M_OK)
	if err := os.MkdirAll(path, 0755); err != nil {
		status = M_ERR // creating the files in it will fail and end the transfer
	}
	if r.p.Features&FEATURE_MKDIR_STATUS != 0 {
		return r.p.WriteWord(status)
	}
	return nil
}

// localPath returns where to store a file, or "" if it is not wanted.
func (r *receiver) localPath(name string) string {
	if r.single != "" {
		if r.received > 1 {
			return "" // a name that differs just in the case of letters
		}
		return filepath.Join(r.base, r.single)
	}
	local := stripLeadingDir(name, r.strip)
	if local == "" {
		local = filepath.Base(name)
	}
	return filepath.Join(r.base, filepath.FromSlash(local))
}

// overwrite decides about a file that may exist already.
func (r *receiver) overwrite(name, path string, size int64, modTime time.Time) OverwriteAnswer {
	stat, err := os.Stat(path)
	if err != nil {
		return OverwriteYes
	}
	old, timestamp := stat.ModTime().Unix(), modTime.Unix()
	over := r.params.OverOlder
	if old > timestamp || old == timestamp && stat.Size() >= size {
		over = r.params.OverNewer
	}
	switch over {
	case 'R':
		return OverwriteYes
	case 'S':
		return OverwriteSkip
	}
	return r.params.ask(OverwriteQuestion{Name: name, NewSize: size, NewTime: modTime,
		OldSize: stat.Size(), OldTime: stat.ModTime()})
}

// file is C receive_1_file(). After a failure both sides are still in step and
// the status follows. After err the connection cannot be used.
func (r *receiver) file() (name string, failure, err error) {
	if name, err = r.p.ReceiveString(); err != nil {
		return name, nil, fmt.Errorf("read file name: %w", err)
	}
	size, err := r.p.readFileSize()
	if err != nil {
		return name, nil, fmt.Errorf("read file size: %w", err)
	}
	timestamp, err := r.p.ReadLong()
	if err != nil {
		return name, nil, fmt.Errorf("read timestamp: %w", err)
	}
	mode, err := r.p.ReadLong()
	if err != nil {
		return name, nil, fmt.Errorf("read file mode: %w", err)
	}
	r.received++

	modTime := fileTime(timestamp)
	path := r.localPath(name)
	if path == "" {
		return name, nil, r.p.WriteWord(M_OSKIP)
	}
	switch r.overwrite(name, path, size, modTime) {
	case OverwriteSkip:
		return name, nil, r.p.WriteWord(M_OSKIP)
	case OverwriteQuit:
		return name, context.Canceled, r.p.WriteWord(M_OQUIT)
	}
	f, failure := createFile(path)
	if failure != nil {
		return name, failure, r.p.WriteWord(M_ERR)
	}
	defer f.Close()
	if r.onOpen != nil {
		r.onOpen(name, size)
	}
	if err := r.p.WriteWord(M_OK); err != nil {
		return name, nil, err
	}
	if size > 0 {
		if failure, err = r.blocks(f, size); failure != nil || err != nil {
			return name, failure, err
		}
	}
	f.Close()

	if r.params.KeepTimestamp {
		os.Chtimes(path, modTime, modTime)
	}
	if perm := os.FileMode(mode) & os.ModePerm; r.params.KeepAttribs && perm != 0 {
		os.Chmod(path, perm)
	}
	return name, nil, nil
}

func createFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, fmt.Errorf("create directories: %w", err)
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("create local file: %w", err)
	}
	return f, nil
}

// localFile is where the blocks are written to.
type localFile interface {
	Write([]byte) (int, error)
	Close() error
}

// blocks is C receive_file(). The file is closed before the last block is
// confirmed: that may report a full disk as well, and when moving, the server
// deletes its file after the confirmation.
func (r *receiver) blocks(f localFile, size int64) (failure, err error) {
	p := r.p
	buf := make([]byte, int64(r.params.BlockSizeKB)*KILO)
	for remaining := size; remaining > 0; {
		// The other side may be reading the block from a slow device
		// (floppy, network drive, disk that has to spin up).
		if err := p.waitBeforeRead(); err != nil {
			return nil, err
		}
		length, err := p.ReadLong()
		if err != nil {
			return nil, err
		}
		if err := p.WriteLong(length); err != nil {
			return nil, err
		}
		switch {
		case length == 0:
			return errUnreadable, nil
		case length == 0xFFFFFFFF:
			return errors.New("transfer interrupted by the server"), nil
		case int64(length) > min(int64(len(buf)), remaining):
			return nil, fmt.Errorf("communication error: block of %d bytes", length)
		}
		block := buf[:length]
		if failure, err := r.block(block); failure != nil || err != nil {
			return failure, err
		}

		if _, err := f.Write(block); err != nil {
			return fmt.Errorf("write local file: %w", err), p.WriteWord(M_FULL)
		}
		if p.Ctx != nil && p.Ctx.Err() != nil {
			return p.Ctx.Err(), p.WriteWord(M_INT)
		}
		remaining -= int64(length)
		if remaining == 0 {
			if err := f.Close(); err != nil {
				return fmt.Errorf("write local file: %w", err), p.WriteWord(M_FULL)
			}
		}
		if err := p.WriteWord(M_OK); err != nil {
			return nil, err
		}
		if r.progress != nil {
			r.progress(size-remaining, size)
		}
	}
	return nil, nil
}

// block reads one block, repeatedly if its checksum is wrong.
func (r *receiver) block(block []byte) (failure, err error) {
	for attempt := 0; attempt <= repeatTransfer; attempt++ {
		if err := r.p.ReadBlock(block); err != nil {
			return nil, err
		}
		if !r.params.Checksum {
			return nil, nil
		}
		if err := r.p.waitBeforeRead(); err != nil {
			return nil, err
		}
		crc, err := r.p.ReadLong()
		if err != nil {
			return nil, err
		}
		if crc == crc32.ChecksumIEEE(block) {
			return nil, nil
		}
		if err := r.p.WriteWord(M_REPEAT); err != nil {
			return nil, err
		}
	}
	return errors.New("CRC failed after retries"), nil
}

// get is C copy_files() with the source on the server.
func (r *receiver) get(remoteName string, move bool) error {
	command := uint16(M_GET)
	if move {
		command = M_GETDEL
	}
	if err := checkPath(remoteName); err != nil {
		return err
	}
	if err := r.p.WriteWord(command); err != nil {
		return err
	}
	if err := r.p.SendString(remoteName); err != nil {
		return err
	}
	// C reads M_PSTART directly, without wait_before_read()
	response, err := r.p.ReadWord()
	if err != nil {
		return err
	}
	if response != M_PSTART {
		return fmt.Errorf("expected M_PSTART, got 0x%04x", response)
	}
	if err := r.run(); err != nil {
		return err
	}
	if r.received == 0 {
		var skipped SkippedError
		skipped.add(remoteName, "the server did not send it")
		return &skipped
	}
	return nil
}

func (p *PacketConn) ReceiveFile(localDir, remoteName string, params *Parameters, move bool, onOpen OpenFileFunc, progress ProgressFunc) error {
	r := &receiver{p: p, base: localDir, single: remoteName, params: params, onOpen: onOpen, progress: progress}
	return r.get(remoteName, move)
}

func (p *PacketConn) ReceiveDir(localDir, remoteName string, params *Parameters, move bool, onOpen OpenFileFunc, progress ProgressFunc) error {
	base := filepath.Join(localDir, remoteName)
	if err := os.MkdirAll(base, 0755); err != nil {
		return err
	}
	r := &receiver{p: p, base: base, strip: remoteName, params: params, onOpen: onOpen, progress: progress}
	return r.get(remoteName, move)
}

// Delete deletes a file or a directory on the server.
func (p *PacketConn) Delete(name string, onInfo DeleteInfoFunc) error {
	if err := checkPath(name); err != nil {
		return err
	}
	if err := p.WriteWord(M_DEL); err != nil {
		return err
	}
	if err := p.SendString(name); err != nil {
		return err
	}
	return (&receiver{p: p, onDelete: onInfo}).run()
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
