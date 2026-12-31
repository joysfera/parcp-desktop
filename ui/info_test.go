package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/joysfera/parcp-desktop/protocol"
)

// question returns the texts of the dialog that is open and closes it.
func question(t *testing.T, st *AppState) string {
	t.Helper()
	top := st.w.Canvas().Overlays().Top()
	if top == nil {
		t.Fatal("no question")
	}
	var texts []string
	for _, o := range test.LaidOutObjects(top) {
		if l, ok := o.(*widget.Label); ok {
			texts = append(texts, l.Text)
		}
	}
	st.w.Canvas().Overlays().Remove(top)
	return strings.Join(texts, "|")
}

// The setting is for slow servers, local files are always counted. Nothing
// answers here, so a command sent to the server would block.
func TestCollectInfoDisabled(t *testing.T) {
	st, _, _ := setup(t)
	st.cfg.Transfer.CheckInfo = false
	st.cfg.Confirm.Copy, st.cfg.Confirm.Move, st.cfg.Confirm.Delete = true, true, true
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "D"), 0755)
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(dir, "D", name), make([]byte, 512), 0644); err != nil {
			t.Fatal(err)
		}
	}
	st.left.onEnterDir(dir)
	st.right.SetEntries("/C", []protocol.DirEntry{{Name: "D", IsDir: true}})
	for i, c := range []struct {
		f             func()
		local, remote string
	}{
		{st.copyActiveToOther, "Copy 2 files? (total size 1.0 KB)", "Copy file(s)?"},
		{st.moveActiveToOther, "Move 2 files? (total size 1.0 KB)", "Move file(s)?"},
		{st.deleteSelected, "Delete 2 files in 0 folders?", "Delete file(s)?"},
	} {
		for active, want := range []string{c.local, c.remote} {
			st.setActivePanel(active)
			st.activePanel().SetCursorByName("D")
			wait(t, want, run(c.f))
			if got := question(t, st); !strings.Contains(got, want) {
				t.Errorf("%d: asked %q, want %q", i, got, want)
			}
		}
	}
}
