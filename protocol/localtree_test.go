package protocol

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("cannot create links: %v", err)
	}
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

// checkSkipped wants one problem for each of the names, in this order.
func checkSkipped(t *testing.T, err error, names ...string) {
	t.Helper()
	files := skippedFiles(err)
	if len(files) != len(names) {
		t.Fatalf("got %v, want %v", err, names)
	}
	for i, name := range names {
		if !strings.Contains(files[i], name) || strings.Count(files[i], name) > 1 {
			t.Errorf("got %q, want %s", files[i], name)
		}
	}
}

func TestSendDirWithLinks(t *testing.T) {
	tmp := t.TempDir()
	d, other := mkdir(t, filepath.Join(tmp, "D")), mkdir(t, filepath.Join(tmp, "other"))
	zero := time.Unix(0, 0)
	writeFile(t, filepath.Join(other, "f"), "", zero)
	link(t, d, filepath.Join(other, "g-back"))
	link(t, "nowhere", filepath.Join(d, "a-broken"))
	link(t, other, filepath.Join(d, "b-dir"))
	link(t, filepath.Join(other, "f"), filepath.Join(d, "c-file"))
	link(t, d, filepath.Join(d, "d-loop"))
	writeFile(t, filepath.Join(d, "z"), "", zero)
	stat, _ := os.Stat(filepath.Join(d, "z"))
	mode := uint32(stat.Mode().Perm())

	p, s := connect(echo("D"), echo("D/b-dir"), echo("D/b-dir/f"), M_OK, echo("D/c-file"), M_OK, echo("D/z"), M_OK)
	ok, err := p.SendDir(d, "D", params(), nil, nil)
	if ok {
		t.Error("success, so a moved directory would be deleted")
	}
	checkSkipped(t, err, "a-broken", "g-back", "d-loop")
	s.check(t, M_PSTART, M_MD, "D", M_MD, "D/b-dir",
		M_PUT, "D/b-dir/f", uint32(0), uint32(0), mode,
		M_PUT, "D/c-file", uint32(0), uint32(0), mode,
		M_PUT, "D/z", uint32(0), uint32(0), mode, M_PEND)

	if files, _, folders := LocalDirInfo(d); files != 3 || folders != 1 {
		t.Errorf("counted %d files and %d folders", files, folders)
	}
}

func TestSendDirWithUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("permissions do not prevent reading")
	}
	d := t.TempDir()
	zero := time.Unix(0, 0)
	writeFile(t, filepath.Join(d, "a-file"), "secret", zero)
	os.Chmod(filepath.Join(d, "a-file"), 0)
	os.Chmod(mkdir(t, filepath.Join(d, "b-dir")), 0)
	writeFile(t, filepath.Join(d, "z"), "", zero)
	stat, _ := os.Stat(filepath.Join(d, "z"))
	p, s := connect(echo("D"), echo("D/z"), M_OK)
	_, err := p.SendDir(d, "D", params(), nil, nil)
	checkSkipped(t, err, "a-file", "b-dir")
	s.check(t, M_PSTART, M_MD, "D", M_PUT, "D/z", uint32(0), uint32(0), uint32(stat.Mode().Perm()), M_PEND)

	for _, name := range []string{"a-file", "b-dir", "missing"} {
		p, s = connect()
		send := p.SendFile
		if name == "b-dir" {
			send = p.SendDir
		}
		ok, err := send(filepath.Join(d, name), "X", params(), nil, nil)
		if ok {
			t.Errorf("%s: success", name)
		}
		checkSkipped(t, err, name)
		s.check(t, M_PSTART, M_PEND)
	}
}

// A file that fails in the middle does not stop the others.
func TestSendDirFileBecomesShorter(t *testing.T) {
	d := t.TempDir()
	a := filepath.Join(d, "a")
	writeFile(t, a, "hello", time.Unix(0, 0))
	writeFile(t, filepath.Join(d, "z"), "", time.Unix(0, 0))
	stat, _ := os.Stat(a)
	mode := uint32(stat.Mode().Perm())
	p, s := connect(echo("D"), echo("D/a"), M_OK, uint32(0), echo("D/z"), M_OK)
	shorten := func(string, int64) { os.Truncate(a, 0) }
	_, err := p.SendDir(d, "D", params(), shorten, nil)
	checkSkipped(t, err, "not sent whole")
	s.check(t, M_PSTART, M_MD, "D", M_PUT, "D/a", uint32(5), uint32(0), mode, uint32(0),
		M_PUT, "D/z", uint32(0), uint32(0), mode, M_PEND)
}

// "Documents\My Music" is a junction whose content nobody may list.
func TestSendDirWithJunctions(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only on Windows")
	}
	tmp := t.TempDir()
	d, music := mkdir(t, filepath.Join(tmp, "D")), mkdir(t, filepath.Join(tmp, "Music"))
	writeFile(t, filepath.Join(music, "song"), "", time.Unix(0, 0))
	writeFile(t, filepath.Join(d, "z"), "", time.Unix(0, 0))
	stat, _ := os.Stat(filepath.Join(d, "z"))
	mode := uint32(stat.Mode().Perm())
	command := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	denied := filepath.Join(d, "My-Music")
	command("cmd", "/c", "mklink", "/J", denied, music)
	command("cmd", "/c", "mklink", "/J", filepath.Join(d, "allowed"), music)
	command("icacls", denied, "/deny", "*S-1-1-0:(S,RD)", "/L")
	defer exec.Command("icacls", denied, "/remove:d", "*S-1-1-0", "/L").Run()

	p, s := connect(echo("D"), echo("D/allowed"), echo("D/allowed/song"), M_OK, echo("D/z"), M_OK)
	_, err := p.SendDir(d, "D", params(), nil, nil)
	t.Log(err)
	checkSkipped(t, err, "My-Music")
	s.check(t, M_PSTART, M_MD, "D", M_MD, "D/allowed",
		M_PUT, "D/allowed/song", uint32(0), uint32(0), mode,
		M_PUT, "D/z", uint32(0), uint32(0), mode, M_PEND)
}
