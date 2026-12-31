package protocol

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// dropBackupPrivilege makes the access rights valid for an administrator, too.
// The MSYS2 shell, where the tests run, turns the privilege on.
func dropBackupPrivilege(t *testing.T) {
	t.Helper()
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(),
		windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	name, err := windows.UTF16PtrFromString("SeBackupPrivilege")
	if err != nil {
		t.Fatal(err)
	}
	privileges := windows.Tokenprivileges{PrivilegeCount: 1} // no attributes = disabled
	if err := windows.LookupPrivilegeValue(nil, name, &privileges.Privileges[0].Luid); err != nil {
		t.Fatal(err)
	}
	if err := windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// "Documents\My Music" is a junction whose content nobody may list.
func TestSendDirWithJunctions(t *testing.T) {
	dropBackupPrivilege(t)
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
	_, err := p.SendDir(d, "D", params(), true, nil, nil)
	t.Log(err)
	checkSkipped(t, err, "My-Music")
	s.check(t, M_PSTART, M_MD, "D", M_MD, "D/allowed",
		M_PUT, "D/allowed/song", uint32(0), uint32(0), mode,
		M_PUT, "D/z", uint32(0), uint32(0), mode, M_PEND)
	if got := tree(t, tmp); got != "D D/My-Music Music Music/song" {
		t.Errorf("left after moving: %s", got)
	}
}
