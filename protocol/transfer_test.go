package protocol

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// script plays the server: in is what it sends, out records the client. The
// position of each wait is recorded, too.
type script struct {
	in, out bytes.Buffer
	waits   []int // how much was read before each wait
	size    int
}

func (s *script) Write(b []byte) (int, error) { return s.out.Write(b) }
func (s *script) Read(b []byte) (int, error)  { return s.in.Read(b) }
func (s *script) ReadAll(b []byte) error {
	if s.in.Len() < len(b) {
		return ErrNoResponse
	}
	s.in.Read(b)
	return nil
}
func (s *script) Close() error { return nil }
func (s *script) GetBusy() (bool, error) {
	s.waits = append(s.waits, s.size-s.in.Len())
	return false, nil
}

// message builds bytes from words (int), longs (uint32), strings and blocks.
func message(items ...any) []byte {
	var b []byte
	for _, item := range items {
		switch v := item.(type) {
		case int:
			b = binary.BigEndian.AppendUint16(b, uint16(v))
		case uint32:
			b = binary.BigEndian.AppendUint32(b, v)
		case string: // the sender of a string writes the length and the text
			b = binary.BigEndian.AppendUint16(b, uint16(len(v)+1))
			b = append(append(b, v...), 0)
		case []byte:
			b = append(b, v...)
		default:
			panic(fmt.Sprintf("%T", item))
		}
	}
	return b
}

func connect(server ...any) (*PacketConn, *script) {
	s := &script{}
	s.in.Write(message(server...))
	s.size = s.in.Len()
	return NewPacketConn(s), s
}

func (s *script) check(t *testing.T, client ...any) {
	t.Helper()
	if want := message(client...); !bytes.Equal(s.out.Bytes(), want) {
		t.Errorf("the client sent\n%x, want\n%x", s.out.Bytes(), want)
	}
	if s.in.Len() != 0 {
		t.Errorf("the client did not read %d bytes: %x", s.in.Len(), s.in.Bytes())
	}
}

func params() *Parameters { return &Parameters{BlockSizeKB: 1, OverOlder: 'R', OverNewer: 'R'} }

// echo is the answer to the length of a string.
func echo(s string) int { return len(s) + 1 }

// offer is what the server sends before the content of a file.
func offer(name string, size, time, mode uint32) []byte {
	return message(M_PUT, name, size, time, mode)
}

func skippedFiles(err error) []string {
	var skipped *SkippedError
	if errors.As(err, &skipped) {
		return skipped.Files
	}
	return nil
}

func TestReceiveFile(t *testing.T) {
	dir := t.TempDir()
	first, second := bytes.Repeat([]byte("x"), 1024), []byte("end")
	p, s := connect(echo("A"), M_PSTART, offer("A", 1027, 1000, 0400),
		uint32(1024), first, uint32(3), second, 0, M_PEND)
	par := params()
	par.KeepTimestamp = true
	if err := p.ReceiveFile(dir, "A", par, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	s.check(t, M_GETDEL, "A", echo("A"), M_OK, uint32(1024), M_OK, uint32(3), M_OK, reactionIgnore)
	// before M_PUT, each length, the status and M_PEND
	head := 4 + len(offer("A", 0, 0, 0))
	if want := []int{4, head, head + 1028, head + 1035, head + 1037}; !reflect.DeepEqual(s.waits, want) {
		t.Errorf("waited at %v, want %v", s.waits, want)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "A"))
	if !bytes.Equal(data, append(first, second...)) {
		t.Errorf("received %d bytes", len(data))
	}
	stat, _ := os.Stat(filepath.Join(dir, "A"))
	if stat.ModTime().Unix() != 1000 {
		t.Errorf("time %v", stat.ModTime())
	}
	if runtime.GOOS != "windows" && stat.Mode().Perm()&0200 == 0 {
		t.Error("attributes are kept although it is off")
	}
}

func TestReceiveChecksum(t *testing.T) {
	block := []byte("hello")
	good := crc32.ChecksumIEEE(block)
	par := params()
	par.Checksum = true
	p, s := connect(echo("A"), M_PSTART, offer("A", 5, 0, 0), uint32(5), block, good+1, block, good, 0, M_PEND)
	if err := p.ReceiveFile(t.TempDir(), "A", par, false, nil, nil); err != nil {
		t.Error(err)
	}
	s.check(t, M_GET, "A", echo("A"), M_OK, uint32(5), M_REPEAT, M_OK, reactionIgnore)

	bad := message(block, good+1)
	p, s = connect(echo("A"), M_PSTART, offer("A", 5, 0, 0), uint32(5), bad, bad, bad, bad, statusCRC)
	if err := p.ReceiveFile(t.TempDir(), "A", par, false, nil, nil); err == nil {
		t.Error("no error")
	}
	s.check(t, M_GET, "A", echo("A"), M_OK, uint32(5), M_REPEAT, M_REPEAT, M_REPEAT, M_REPEAT, reactionQuit)
}

func TestReceiveKeepAttribs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no permissions")
	}
	dir := t.TempDir()
	par := params()
	par.KeepAttribs = true
	// the upper word has the DOS attributes since 4.3.4
	p, _ := connect(echo("A"), M_PSTART, offer("A", 0, 0, 0x00F18000|0640), 0, M_PEND)
	if err := p.ReceiveFile(dir, "A", par, false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if stat, _ := os.Stat(filepath.Join(dir, "A")); stat.Mode() != 0640 {
		t.Errorf("mode %v", stat.Mode())
	}
}

func TestReceiveCannotCreate(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "A"), 0755) // a directory is in the way
	p, s := connect(echo("A"), M_PSTART, offer("A", 5, 0, 0), statusUnwritable)
	if err := p.ReceiveFile(dir, "A", params(), true, nil, nil); err == nil || skippedFiles(err) != nil {
		t.Errorf("got %v", err)
	}
	s.check(t, M_GETDEL, "A", echo("A"), M_ERR, reactionQuit)
}

func TestReceiveDiskFull(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("no /dev/full")
	}
	dir := t.TempDir()
	os.Symlink("/dev/full", filepath.Join(dir, "A"))
	p, s := connect(echo("A"), M_PSTART, offer("A", 5, 0, 0), uint32(5), []byte("hello"), statusUnwritable)
	if err := p.ReceiveFile(dir, "A", params(), true, nil, nil); err == nil {
		t.Error("no error")
	}
	s.check(t, M_GETDEL, "A", echo("A"), M_OK, uint32(5), M_FULL, reactionQuit)
}

type badClose struct{ bytes.Buffer }

func (*badClose) Close() error { return errors.New("disk full") }

// The end of a file is confirmed after it was really written. When moving, the
// server deletes its file then.
func TestReceiveCloseFails(t *testing.T) {
	p, s := connect(uint32(5), []byte("hello"))
	failure, err := (&receiver{p: p, params: params()}).blocks(&badClose{}, 5)
	if failure == nil || err != nil {
		t.Errorf("failure %v, err %v", failure, err)
	}
	s.check(t, uint32(5), M_FULL)
}

func TestReceiveCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, s := connect(echo("A"), M_PSTART, offer("A", 2000, 0, 0), uint32(1024), make([]byte, 1024), 1)
	p.Ctx = ctx
	if err := p.ReceiveFile(t.TempDir(), "A", params(), false, nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	s.check(t, M_GET, "A", echo("A"), M_OK, uint32(1024), M_INT, reactionQuit)
}

// Problems of the server are reported at the end, the rest is received.
func TestReceiveDirWithProblems(t *testing.T) {
	dir := t.TempDir()
	p, s := connect(echo("D"), M_PSTART, M_MD, "D/",
		statusUnreadable, // cannot be opened or a too long path, no other status
		offer("D/LOCKED", 5, 0, 0), uint32(0), statusUnreadable,
		M_MD, "D/SUB/", offer("D/SUB/B", 2, 0, 0), uint32(2), []byte("ok"), statusUndeletable,
		M_PEND)
	p.Features = FEATURE_MKDIR_STATUS
	err := p.ReceiveDir(dir, "D", params(), true, nil, nil)
	if got := skippedFiles(err); len(got) != 3 || !strings.HasPrefix(got[1], "D/LOCKED") || !strings.HasPrefix(got[2], "D/SUB/B") {
		t.Errorf("got %v", err)
	}
	s.check(t, M_GETDEL, "D", echo("D/"), M_OK, reactionIgnore,
		echo("D/LOCKED"), M_OK, uint32(0), reactionIgnore,
		echo("D/SUB/"), M_OK, echo("D/SUB/B"), M_OK, uint32(2), M_OK, reactionIgnore)
	if data, _ := os.ReadFile(filepath.Join(dir, "D", "SUB", "B")); string(data) != "ok" {
		t.Errorf("B: %q", data)
	}
}

func TestReceiveSkips(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "A")
	os.WriteFile(path, []byte("mine"), 0644)
	par := params()
	par.OverNewer = 'A'
	p, s := connect(echo("A"), M_PSTART, offer("A", 5, 0xFFFFFFF0, 0), statusSkipped, M_PEND) // 1969
	if err := p.ReceiveFile(dir, "A", par, true, nil, nil); err != nil {
		t.Error(err)
	}
	s.check(t, M_GETDEL, "A", echo("A"), M_OSKIP, reactionIgnore)
	if data, _ := os.ReadFile(path); string(data) != "mine" {
		t.Errorf("overwritten: %q", data)
	}

	p, s = connect(echo("B"), M_PSTART, M_PEND)
	if err := p.ReceiveFile(dir, "B", par, false, nil, nil); len(skippedFiles(err)) != 1 {
		t.Errorf("nothing was sent: %v", err)
	}
	s.check(t, M_GET, "B")
}

func TestDelete(t *testing.T) {
	var names []string
	p, s := connect(echo("D"), M_DELINFO, "D/A", 0, statusUnreadable, M_DELINFO, "D/B", statusUndeletable, M_PEND)
	err := p.Delete("D", func(name string) { names = append(names, name) })
	if got := skippedFiles(err); len(got) != 2 || !strings.HasPrefix(got[1], "D/B") {
		t.Errorf("got %v", err)
	}
	s.check(t, M_DEL, "D", echo("D/A"), reactionIgnore, reactionIgnore, echo("D/B"), reactionIgnore)
	if !reflect.DeepEqual(names, []string{"D/A", "D/B"}) {
		t.Errorf("names %v", names)
	}

	p, _ = connect(echo("D"), M_PUT)
	if err := p.Delete("D", nil); err == nil {
		t.Error("a file was accepted while deleting")
	}
}

func TestSlowDirectoryCommands(t *testing.T) {
	p, s := connect(echo("A:/"), M_OK, "A:/")
	if ok, path, err := p.ChangeDir("A:/"); !ok || path != "A:/" || err != nil {
		t.Errorf("got %v %q %v", ok, path, err)
	}
	s.check(t, M_CD, "A:/", echo("A:/"))
	if !reflect.DeepEqual(s.waits, []int{2}) {
		t.Errorf("M_CD waited at %v", s.waits)
	}
	p, s = connect(echo("NEW"), M_ERR)
	if err := p.MkDir("NEW"); err == nil {
		t.Error("no error")
	}
	s.check(t, M_MD, "NEW")
	if !reflect.DeepEqual(s.waits, []int{2}) {
		t.Errorf("M_MD waited at %v", s.waits)
	}
}

func TestListDrives(t *testing.T) {
	line := func(name string) string { return fmt.Sprintf("%-100s     <DIR> 2026/12/31 12:00\n", name) }
	p, s := connect(line("a:/") + line("c:/"))
	drives, err := p.ListDrives()
	want := []DirEntry{{Name: "a:/", IsDir: true}, {Name: "c:/", IsDir: true}}
	if err != nil || !reflect.DeepEqual(drives, want) {
		t.Errorf("got %v, %v", drives, err)
	}
	s.check(t, M_DRV, echo(line("a:/")+line("c:/")))
	if !reflect.DeepEqual(s.waits, []int{0}) {
		t.Errorf("waited at %v", s.waits)
	}
}

func writeFile(t *testing.T, path, data string, mod time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestSendFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "A")
	writeFile(t, path, "hello", time.Unix(-1000, 0))
	stat, _ := os.Stat(path)
	p, s := connect(echo("A"), M_OK, uint32(5), M_OK)
	if ok, err := p.SendFile(path, "A", params(), false, nil, nil); !ok || err != nil {
		t.Errorf("got %v %v", ok, err)
	}
	s.check(t, M_PSTART, M_PUT, "A", uint32(5), uint32(0), uint32(stat.Mode().Perm()), uint32(5), []byte("hello"), M_PEND)
}

// A file that cannot be read to the end is reported to the server with zero.
func TestSendFileBecomesShorter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "A")
	writeFile(t, path, "hello", time.Unix(1000, 0))
	stat, _ := os.Stat(path)
	p, s := connect(echo("A"), M_OK, uint32(0))
	shorten := func(string, int64) { os.Truncate(path, 0) }
	if ok, err := p.SendFile(path, "A", params(), false, shorten, nil); ok || err == nil {
		t.Errorf("got %v %v", ok, err)
	}
	s.check(t, M_PSTART, M_PUT, "A", uint32(5), uint32(1000), uint32(stat.Mode().Perm()), uint32(0), M_PEND)
}

func TestTooLongPaths(t *testing.T) {
	long := strings.Repeat("d", maxPathLen+1)
	p, s := connect()
	p.ChangeDir(long)
	p.MkDir(long)
	p.Delete(long, nil)
	p.GetFilesInfo(long, false)
	p.ReceiveFile(t.TempDir(), long, params(), false, nil, nil)
	p.SendFile("x", long, params(), false, nil, nil)
	p.SendDir("x", long, params(), false, nil, nil)
	s.check(t) // nothing at all

	dir := t.TempDir()
	name := strings.Repeat("n", 60)
	remote := strings.Repeat("r", maxPathLen-60) // + slash + name is one too many
	writeFile(t, filepath.Join(dir, name), "x", time.Unix(0, 0))
	writeFile(t, filepath.Join(dir, "z"), "", time.Unix(0, 0))
	stat, _ := os.Stat(filepath.Join(dir, "z"))
	p, s = connect(echo(remote), echo(remote+"/z"), M_OK)
	ok, err := p.SendDir(dir, remote, params(), false, nil, nil)
	if ok || len(skippedFiles(err)) != 1 {
		t.Errorf("got %v %v", ok, err)
	}
	s.check(t, M_PSTART, M_MD, remote, M_PUT, remote+"/z", uint32(0), uint32(0), uint32(stat.Mode().Perm()), M_PEND)
}

func TestDirectoryLinesLimit(t *testing.T) {
	p, s := connect()
	par := params()
	par.DirbufLines = 10000
	if err := SendParameters(p, par); err != nil {
		t.Fatal(err)
	}
	s.check(t, M_PARS, int(PackParameters(par)), uint32(1024), 511, int('R')<<8|int('R'))
}
