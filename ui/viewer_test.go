package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"

	"github.com/joysfera/parcp-desktop/protocol"
)

func TestTextLines(t *testing.T) {
	for in, want := range map[string][]string{
		"":                   {""},
		"a\r\nb\r\n":         {"a", "b"},
		"a\nb":               {"a", "b"},
		"a\rb\r":             {"a", "b"},
		"a\r\n\r\nb\r\n\x1a": {"a", "", "b"},
		"1\t2\n12345678\t9":  {"1       2", "12345678        9"},
		"\x1bE\x07":          {"·E·"},
	} {
		if got := textLines(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestWrapLines(t *testing.T) {
	got := wrapLines([]string{"", "abc", "abcdefg", "žluťoučký"}, 3)
	want := []string{"", "abc", "abc", "def", "g", "žlu", "ťou", "čký"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDecodeText(t *testing.T) {
	if len(atariST) != 128 {
		t.Fatalf("%d characters in the Atari set", len(atariST))
	}
	if got := decodeText([]byte("A\x80\x9e\xe3\xff"), true); got != "AÇßπ¯" {
		t.Errorf("Atari: %q", got)
	}
	if got := decodeText([]byte("č\xff"), false); got != "č\uFFFD" {
		t.Errorf("UTF-8: %q", got)
	}
}

func TestLooksBinary(t *testing.T) {
	for in, want := range map[string]bool{
		"":                             false,
		"Hello\tworld\r\n\x1a":         false,
		"\x60\x1a\x00\x00":             true, // a GEMDOS program
		"M\x81sli \x84hnlich\r\n":      false,
		strings.Repeat("\x01\x02a", 9): true,
	} {
		if looksBinary([]byte(in)) != want {
			t.Errorf("%q: want %v", in, want)
		}
	}
}

func TestHexRow(t *testing.T) {
	data := []byte("0123456789abcdef\x00\x80z")
	if n := hexRowCount(data); n != 2 {
		t.Fatalf("%d rows", n)
	}
	want := []string{
		"00000000  30 31 32 33 34 35 36 37  38 39 61 62 63 64 65 66  0123456789abcdef",
		"00000010  00 80 7a " + strings.Repeat(" ", 41) + ".Çz",
	}
	for i, w := range want {
		if got := hexRow(data, i, true); got != w {
			t.Errorf("row %d:\n%q\n%q", i, got, w)
		}
	}
	if hexRowCount(nil) != 0 {
		t.Error("empty data have rows")
	}
}

func TestSplitCommand(t *testing.T) {
	got := splitCommand(`"/opt/my viewer/run"  -a "b c" ""`)
	want := []string{"/opt/my viewer/run", "-a", "b c", ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestFileViewer(t *testing.T) {
	st, _, _ := setup(t)
	v := st.newFileViewer("A.TXT", "", []byte(strings.Repeat("0123456789", 30)+"\r\n\x80\r\n"))
	defer v.win.Close()
	v.win.Resize(fyne.NewSize(700, 300))
	if v.hex || !v.atari {
		t.Errorf("hex %v, atari %v", v.hex, v.atari)
	}
	if v.cols < 60 || v.row(0) != strings.Repeat("0123456789", 30)[:v.cols] {
		t.Errorf("not wrapped to the window: %d columns, %q", v.cols, v.row(0))
	}
	if got := v.row(v.rowCount() - 1); got != "Ç" {
		t.Errorf("last row %q", got)
	}
	v.charsetSelect.SetSelected(charsetUTF8)
	if got := v.row(v.rowCount() - 1); got != "\uFFFD" {
		t.Errorf("last row in UTF-8 %q", got)
	}
	v.modeSelect.SetSelected(modeHex)
	if !strings.HasPrefix(v.row(1), "00000010  36 37") {
		t.Errorf("hex row %q", v.row(1))
	}
	for _, k := range []fyne.KeyName{fyne.KeyEnd, fyne.KeyPageUp, fyne.KeyHome, fyne.KeyUp, fyne.KeyDown} {
		v.typedKey(&fyne.KeyEvent{Name: k})
	}
	empty := st.newFileViewer("EMPTY", "", nil)
	empty.modeSelect.SetSelected(modeHex)
	empty.win.Close()
}

// The remote file goes to the external viewer, with the same protocol as any
// other download, and is removed at the end.
func TestViewRemoteFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	st, srv, _ := setup(t)
	out := filepath.Join(t.TempDir(), "out")
	script := filepath.Join(t.TempDir(), "my viewer")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$1\" > '"+out+".tmp'\ncat \"$1\" >> '"+out+".tmp'\nmv '"+out+".tmp' '"+out+"'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	st.cfg.External.ViewerPath = script
	st.cfg.External.TempPath = t.TempDir()
	st.right.SetEntries("/C", []protocol.DirEntry{{Name: "A.TXT", Size: 5}})
	st.setActivePanel(1)
	st.right.SetCursorByName("A.TXT")
	done := run(func() {
		srv.expect("M_GET", protocol.M_GET)
		if name := srv.str(); name != "A.TXT" {
			t.Errorf("asked for %q", name)
		}
		srv.putWord(protocol.M_PSTART)
		srv.putWord(protocol.M_PUT)
		srv.putStr("A.TXT")
		srv.putLong(5) // size
		srv.putLong(0) // time
		srv.putLong(0) // mode
		srv.expect("overwrite", protocol.M_OK)
		srv.putLong(5)
		srv.long()
		srv.w.Write([]byte("hello"))
		if st.transferParams().Checksum {
			srv.putLong(0x3610a686) // CRC32 of hello
		}
		srv.expect("M_OK", protocol.M_OK)
		srv.putWord(0) // status
		srv.expect("reaction", 1)
		srv.putWord(protocol.M_PEND)
	})
	st.viewFile()
	wait(t, "server", done)
	var got []byte
	for i := 0; i < 500 && got == nil; i++ {
		time.Sleep(10 * time.Millisecond)
		got, _ = os.ReadFile(out)
	}
	path, content, _ := strings.Cut(string(got), "\n")
	if content != "hello" || filepath.Base(path) != "A.TXT" {
		t.Errorf("the viewer got %q", got)
	}
	st.Cleanup()
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("the temporary directory is still there: %v", err)
	}
}
