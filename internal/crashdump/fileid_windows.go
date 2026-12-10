package crashdump

import (
	"os"
	"syscall"
)

// fileID is the file index of f on its volume, to know the file again after a rename; 0 when the system says none.
func fileID(f *os.File) uint64 {
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); err != nil {
		return 0
	}
	return uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow)
}
