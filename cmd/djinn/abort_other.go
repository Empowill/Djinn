//go:build !linux

package main

import "errors"

// armCores asks for no core outside Linux: a macOS core is the size of the address space, several GB.
func armCores() (string, error) { return "", errors.New("cores are asked on Linux only") }

// ownUnit is empty: systemd is Linux's.
func ownUnit() string { return "" }

// journalTail finds nothing: the journal is Linux's.
func journalTail(lastRun) (string, []string) { return "no journal on this system", nil }

// findCore finds none outside Linux.
func findCore(lastRun) (string, string, bool) { return "", "cores are kept on Linux only", false }
