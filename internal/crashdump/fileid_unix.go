//go:build unix

package crashdump

import (
	"os"
	"syscall"
)

// fileID is the inode of f, to know the file again after a rename; 0 when the system says none.
func fileID(f *os.File) uint64 {
	info, err := f.Stat()
	if err != nil {
		return 0
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}
