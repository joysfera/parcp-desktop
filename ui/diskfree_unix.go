//go:build !windows

package ui

import "syscall"

// diskFree returns the bytes available to the user at path, or -1 if unknown.
func diskFree(path string) int64 {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return -1
	}
	return int64(stat.Bavail) * int64(stat.Bsize)
}
