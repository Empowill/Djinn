//go:build linux && !cgo

// Package cabort aborts the process in C, as glibc does when it finds its heap corrupted: the test of what djinn up
// leaves after such a crash (W1817) runs it in a djinn up of its own. Without cgo, it sends itself the abort signal.
package cabort

import "syscall"

// Abort sends the process SIGABRT, as abort(3) does.
func Abort() { syscall.Kill(syscall.Getpid(), syscall.SIGABRT) } //nolint:errcheck // The process ends.
