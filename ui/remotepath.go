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

// remoteSplit returns the parent directory of dir and the name of dir in it.
// The root ("/" or "A:/") is its own parent.
func remoteSplit(dir string) (parent, name string) {
	dir = remoteSlashes(dir)
	trimmed := strings.TrimRight(dir, "/")
	i := strings.LastIndexByte(trimmed, '/')
	if i < 0 {
		return dir, ""
	}
	parent, name = trimmed[:i], trimmed[i+1:]
	if parent == "" || strings.HasSuffix(parent, ":") {
		parent += "/"
	}
	return parent, name
}

// parentPath returns the directory above the one in the panel.
func (p *FilePanel) parentPath() string {
	if p.remote {
		parent, _ := remoteSplit(p.path)
		return parent
	}
	return filepath.Dir(p.path)
}

// childPath returns the path of a directory listed in the panel.
func (p *FilePanel) childPath(name string) string {
	if name == ".." {
		return p.parentPath()
	}
	if p.remote {
		return strings.TrimRight(remoteSlashes(p.path), "/") + "/" + name
	}
	return filepath.Join(p.path, name)
}
