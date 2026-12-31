package protocol

import (
	"context"
	"errors"
	"os"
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
	ok, err := p.SendDir(d, "D", params(), false, nil, nil)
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
	_, err := p.SendDir(d, "D", params(), false, nil, nil)
	checkSkipped(t, err, "a-file", "b-dir")
	s.check(t, M_PSTART, M_MD, "D", M_PUT, "D/z", uint32(0), uint32(0), uint32(stat.Mode().Perm()), M_PEND)

	for _, name := range []string{"a-file", "b-dir", "missing"} {
		p, s = connect()
		send := p.SendFile
		if name == "b-dir" {
			send = p.SendDir
		}
		ok, err := send(filepath.Join(d, name), "X", params(), true, nil, nil)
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
	_, err := p.SendDir(d, "D", params(), false, shorten, nil)
	checkSkipped(t, err, "not sent whole")
	s.check(t, M_PSTART, M_MD, "D", M_PUT, "D/a", uint32(5), uint32(0), mode, uint32(0),
		M_PUT, "D/z", uint32(0), uint32(0), mode, M_PEND)
}

// tree lists everything in a directory, without following links.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var names []string
	filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if rel, _ := filepath.Rel(dir, path); rel != "." {
			names = append(names, filepath.ToSlash(rel))
		}
		return nil
	})
	return strings.Join(names, " ")
}

func TestMoveDir(t *testing.T) {
	setup := func() (tmp, d string) {
		tmp = t.TempDir()
		d = mkdir(t, filepath.Join(tmp, "D"))
		mkdir(t, filepath.Join(d, "b"))
		for _, name := range []string{"a", "b/f", "z"} {
			writeFile(t, filepath.Join(d, name), "", time.Unix(0, 0))
		}
		return
	}
	for _, c := range []struct {
		name    string
		a, f, z int
		move    bool
		ok      bool
		left    string
	}{
		{"copy", M_OK, M_OK, M_OK, false, true, "D D/a D/b D/b/f D/z"},
		{"move", M_OK, M_OK, M_OK, true, true, ""},
		{"a file skipped by the server", M_OSKIP, M_OK, M_OK, true, false, "D D/a"},
		{"a file skipped deeper", M_OK, M_OSKIP, M_OK, true, false, "D D/b D/b/f"},
		{"an error of the server", M_OK, M_ERR, M_OK, true, false, "D D/b D/b/f D/z"},
	} {
		tmp, d := setup()
		p, _ := connect(echo("D"), echo("D/a"), c.a, echo("D/b"), echo("D/b/f"), c.f, echo("D/z"), c.z)
		ok, err := p.SendDir(d, "D", params(), c.move, nil, nil)
		if ok != c.ok || (err != nil) != (c.f == M_ERR) {
			t.Errorf("%s: got %v %v", c.name, ok, err)
		}
		if left := tree(t, tmp); left != c.left {
			t.Errorf("%s: left %q, want %q", c.name, left, c.left)
		}
	}

	// Cancelled while the second file is being sent.
	tmp, d := setup()
	writeFile(t, filepath.Join(d, "b", "f"), "hello", time.Unix(0, 0))
	p, _ := connect(echo("D"), echo("D/a"), M_OK, echo("D/b"), echo("D/b/f"), M_OK, uint32(0xFFFFFFFF))
	ctx, cancel := context.WithCancel(context.Background())
	p.Ctx = ctx
	onOpen := func(name string, _ int64) {
		if name == "D/b/f" {
			cancel()
		}
	}
	if _, err := p.SendDir(d, "D", params(), true, onOpen, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if left := tree(t, tmp); left != "D D/b D/b/f D/z" {
		t.Errorf("cancelled: left %q", left)
	}
}

// Moving a link must not delete what it leads to.
func TestMoveDirWithLinks(t *testing.T) {
	tmp := t.TempDir()
	d, other := mkdir(t, filepath.Join(tmp, "D")), mkdir(t, filepath.Join(tmp, "other"))
	writeFile(t, filepath.Join(other, "f"), "", time.Unix(0, 0))
	writeFile(t, filepath.Join(mkdir(t, filepath.Join(other, "sub")), "g"), "", time.Unix(0, 0))
	link(t, other, filepath.Join(d, "dir"))
	link(t, filepath.Join(other, "f"), filepath.Join(d, "file"))
	whole := []any{echo("D"), echo("D/dir"), echo("D/dir/f"), M_OK, echo("D/dir/sub"), echo("D/dir/sub/g"), M_OK, echo("D/file"), M_OK}

	p, _ := connect(whole...)
	if ok, err := p.SendDir(d, "D", params(), true, nil, nil); !ok || err != nil {
		t.Errorf("got %v %v", ok, err)
	}
	if left := tree(t, tmp); left != "other other/f other/sub other/sub/g" {
		t.Errorf("left %q", left)
	}

	// the moved directory itself is a link
	link(t, other, d)
	p, _ = connect(echo("D"), echo("D/f"), M_OK, echo("D/sub"), echo("D/sub/g"), M_OK)
	if ok, err := p.SendDir(d, "D", params(), true, nil, nil); !ok || err != nil {
		t.Errorf("got %v %v", ok, err)
	}
	if left := tree(t, tmp); left != "other other/f other/sub other/sub/g" {
		t.Errorf("left %q", left)
	}
}

func TestMoveCannotDelete(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("permissions do not prevent deleting")
	}
	d := mkdir(t, filepath.Join(t.TempDir(), "D"))
	path := filepath.Join(d, "a")
	writeFile(t, path, "", time.Unix(0, 0))
	os.Chmod(d, 0555)
	defer os.Chmod(d, 0755)
	p, _ := connect(echo("D"), echo("D/a"), M_OK)
	_, err := p.SendDir(d, "D", params(), true, nil, nil)
	checkSkipped(t, err, "cannot be deleted")
	p, _ = connect(echo("a"), M_OK)
	_, err = p.SendFile(path, "a", params(), true, nil, nil)
	checkSkipped(t, err, "cannot be deleted")
}
