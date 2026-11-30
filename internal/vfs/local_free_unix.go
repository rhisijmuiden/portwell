//go:build !windows

package vfs

import "golang.org/x/sys/unix"

// Free reports the free and total space of the disk holding the folder.
func (l *localFs) Free() (free, total int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(l.dir, &st); err != nil {
		return 0, 0, err
	}
	bs := int64(st.Bsize) //nolint:unconvert // Bsize differs per platform
	return int64(st.Bavail) * bs, int64(st.Blocks) * bs, nil
}
