//go:build linux && cgo

// Package cabort aborts the process in C, as glibc does when it finds its heap corrupted: the test of what djinn up
// leaves after such a crash (W1817) runs it in a djinn up of its own. A test file cannot hold C code itself.
package cabort

// #include <stdlib.h>
import "C"

// Abort calls abort(3) from C.
func Abort() { C.abort() }
