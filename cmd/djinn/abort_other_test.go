//go:build !linux

package main

// setTestAbort does nothing: the test of a djinn up that aborts runs on Linux only.
func setTestAbort() {}
