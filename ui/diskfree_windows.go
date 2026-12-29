package ui

import "golang.org/x/sys/windows"

// diskFree returns the bytes available to the user at path, or -1 if unknown.
func diskFree(path string) int64 {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return -1
	}
	var avail uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, nil, nil); err != nil {
		return -1
	}
	return int64(avail)
}
