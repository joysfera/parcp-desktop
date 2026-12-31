package ui

import (
	"path/filepath"
	"strings"
)

// Paths on the server always use slashes, no matter what system this program
// runs on, so the functions of path/filepath must not be used for them. The
// path/filepath functions would also turn "A:/" into "A:" or ".".

// remoteSlashes converts C:\DIR of a Windows server like PARCP does.
// Elsewhere a backslash may be a part of a name.
func remoteSlashes(p string) string {
	if len(p) >= 3 && p[1] == ':' && p[2] == '\\' {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

// drivesPath is shown instead of a path when a panel lists the drives, which is
// the parent of the root directories. It must never be sent to the server.
const drivesPath = "List of drives"

// localDrives returns the drives of this computer, none if it has no drives.
var localDrives = listLocalDrives

// remoteSplit returns the parent directory of dir and the name of dir in it.
// The root ("/" or "A:/") is in the list of drives.
func remoteSplit(dir string) (parent, name string) {
	if dir == drivesPath {
		return drivesPath, ""
	}
	dir = remoteSlashes(dir)
	trimmed := strings.TrimRight(dir, "/")
	i := strings.LastIndexByte(trimmed, '/')
	if i < 0 {
		return drivesPath, dir
	}
	parent, name = trimmed[:i], trimmed[i+1:]
	if parent == "" || strings.HasSuffix(parent, ":") {
		parent += "/"
	}
	return parent, name
}

// localSplit is remoteSplit for the directories of this computer.
func localSplit(dir string) (parent, name string) {
	if dir == drivesPath {
		return drivesPath, ""
	}
	parent = filepath.Dir(dir)
	if root := filepath.Clean(dir); parent == root && len(localDrives()) > 0 {
		return drivesPath, root
	}
	return parent, filepath.Base(dir)
}

// split returns the parent directory of the one in the panel and its name there.
func (p *FilePanel) split() (parent, name string) {
	if p.remote {
		return remoteSplit(p.path)
	}
	return localSplit(p.path)
}

// parentPath returns the directory above the one in the panel.
func (p *FilePanel) parentPath() string {
	parent, _ := p.split()
	return parent
}

// childPath returns the path of a directory listed in the panel.
func (p *FilePanel) childPath(name string) string {
	if name == ".." {
		return p.parentPath()
	}
	if p.path == drivesPath {
		return name
	}
	if p.remote {
		return strings.TrimRight(remoteSlashes(p.path), "/") + "/" + name
	}
	return filepath.Join(p.path, name)
}
