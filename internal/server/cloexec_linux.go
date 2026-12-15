//go:build linux

package server

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// pipesLeak: Wails makes the pipes of wails:// on Linux without FD_CLOEXEC (KeepPipes).
const pipesLeak = true

// markPipes sets FD_CLOEXEC on every pipe of the process that lacks it. Djinn makes none so (Go's os and os/exec
// set it on every descriptor they make), and a pipe handed to a child is set on the child's side: only the pipes of
// wails:// are left. Each descriptor costs one fcntl; the pipes without the flag, one readlink more.
func markPipes() {
	dir, err := os.Open("/proc/self/fd")
	if err != nil {
		return
	}
	names, err := dir.Readdirnames(-1)
	_ = dir.Close()
	if err != nil {
		return
	}
	for _, name := range names {
		fd, err := strconv.Atoi(name)
		if err != nil || fd <= 2 {
			continue
		}
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			continue
		}
		if target, err := os.Readlink("/proc/self/fd/" + name); err != nil || !strings.HasPrefix(target, "pipe:") {
			continue
		}
		_, _ = unix.FcntlInt(uintptr(fd), unix.F_SETFD, flags|unix.FD_CLOEXEC)
	}
}
