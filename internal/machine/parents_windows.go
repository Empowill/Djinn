package machine

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// listParents lists the processes with their parents from a snapshot of the system (CreateToolhelp32Snapshot): djinn
// gate share finds there the djinn gate run whose hold it shares (PR #57). Windows keeps the parent's pid of a process
// whose parent ended, which another process may take again; within walks at most 64 parents.
func listParents() ([]proc, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	var procs []proc
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		procs = append(procs, proc{pid: int(e.ProcessID), ppid: int(e.ParentProcessID)})
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return procs, nil
}
