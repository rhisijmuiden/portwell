//go:build windows

package vfs

import "golang.org/x/sys/windows"

// Free reports the free and total space of the disk holding the folder.
func (l *localFs) Free() (free, total int64, err error) {
	p, err := windows.UTF16PtrFromString(l.dir)
	if err != nil {
		return 0, 0, err
	}
	var avail, tot, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &tot, &totalFree); err != nil {
		return 0, 0, err
	}
	return int64(avail), int64(tot), nil
}
