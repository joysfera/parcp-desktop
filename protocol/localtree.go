package protocol

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// localItem is a file or directory to be sent. Links are followed, like in
// PARCP, so info describes the target. err tells why the item cannot be sent.
type localItem struct {
	path string
	info os.FileInfo
	err  error
}

var errLinkLoop = errors.New("it is a link back to a directory above it")

// readLocalDir returns the content of the last one of dirs, which are the
// directories being processed, each of them inside the previous one.
func readLocalDir(dirs []localItem) ([]localItem, error) {
	dir := dirs[len(dirs)-1]
	entries, err := os.ReadDir(dir.path)
	if err != nil {
		return nil, err
	}
	items := make([]localItem, len(entries))
	for i, ent := range entries {
		item := &items[i]
		item.path = filepath.Join(dir.path, ent.Name())
		if item.info, item.err = os.Stat(item.path); item.err != nil || !item.info.IsDir() {
			continue
		}
		for _, d := range dirs {
			if os.SameFile(d.info, item.info) {
				item.err = errLinkLoop
			}
		}
	}
	return items, nil
}

// LocalDirInfo counts what SendDir would send.
func LocalDirInfo(dir string) (files int, bytes int64, folders int) {
	info, err := os.Stat(dir)
	if err != nil {
		return
	}
	var count func(dirs []localItem)
	count = func(dirs []localItem) {
		items, _ := readLocalDir(dirs)
		for _, item := range items {
			switch {
			case item.err != nil:
			case item.info.IsDir():
				folders++
				count(append(dirs, item))
			default:
				files++
				bytes += item.info.Size()
			}
		}
	}
	count([]localItem{{path: dir, info: info}})
	return
}

// openLocalFile opens a file for sending. Opening a pipe could take forever.
func openLocalFile(path string) (*os.File, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.IsDir() || info.Mode()&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice) != 0 {
		return nil, nil, errors.New("it is not a file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	if info, err = f.Stat(); err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// isLink tells whether a directory is in fact a link to it, or a junction.
func isLink(dir string) bool {
	info, err := os.Lstat(dir)
	return err != nil || !info.Mode().IsDir()
}

// removeLocal deletes what has been moved: a file, a link or an empty directory.
func removeLocal(path string) error {
	if err := os.Remove(path); err != nil {
		return skippedLocal(path, fmt.Errorf("it was sent but cannot be deleted: %w", withoutPath(err)))
	}
	return nil
}

// skippedLocal reports a local file or directory that could not be sent.
func skippedLocal(path string, err error) error {
	var skipped SkippedError
	skipped.add(path, withoutPath(err).Error())
	return &skipped
}

// withoutPath removes the path from an error that is shown next to the path.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}
