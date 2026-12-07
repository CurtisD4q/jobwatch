//go:build !windows

package jw

import "syscall"

// statSpace is the size of the filesystem path is on and what of it an
// ordinary account may still use, in bytes.
func statSpace(path string) (total, free uint64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil || st.Blocks == 0 {
		return 0, 0, false
	}
	bs := uint64(st.Bsize)
	return uint64(st.Blocks) * bs, uint64(st.Bavail) * bs, true
}
