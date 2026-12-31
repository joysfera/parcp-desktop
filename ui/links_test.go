package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/joysfera/parcp-desktop/protocol"
)

// A link to a directory can be opened like a directory, but deleting it must
// not touch what is inside.
func TestLinkToDirectory(t *testing.T) {
	st, _, _ := setup(t)
	st.conn = nil
	dir, target := t.TempDir(), t.TempDir()
	file := filepath.Join(target, "FILE")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "LINK")); err != nil {
		t.Skipf("cannot create links: %v", err)
	}
	st.left.onEnterDir(dir)
	st.left.SetCursorByName("LINK")
	e := st.left.CursorEntry()
	if e == nil || e.Name != "LINK" || !e.IsDir {
		t.Fatalf("listed as %v", e)
	}
	entries := []protocol.DirEntry{*e}
	if _, files, _ := st.collectInfo(st.left, entries, testParams(), true); files != 1 {
		t.Errorf("%d files to copy", files)
	}
	if _, files, _ := st.collectInfo(st.left, entries, testParams(), false); files != 0 {
		t.Errorf("%d files to delete", files)
	}
	st.doDeleteSelected(st.left, []string{"LINK"})
	if _, err := os.Lstat(filepath.Join(dir, "LINK")); !os.IsNotExist(err) {
		t.Errorf("the link is still there: %v", err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the target was deleted: %v", err)
	}
}
