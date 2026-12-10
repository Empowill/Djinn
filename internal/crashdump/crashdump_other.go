//go:build !linux

package crashdump

import "errors"

// ArmCores asks for no core outside Linux: a macOS core is the size of the address space, several GB.
func ArmCores() (string, error) { return "", errors.New("cores are asked on Linux only") }

// ownUnit is empty: systemd is Linux's.
func ownUnit() string { return "" }

// journalTail finds nothing: the journal is Linux's.
func journalTail(Run) (string, []string) { return "no journal on this system", nil }

// findCore finds none outside Linux.
func findCore(Run) (string, string, bool) { return "", "cores are kept on Linux only", false }
