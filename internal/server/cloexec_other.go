//go:build !linux

package server

// pipesLeak: only Linux's wails:// answers through a pipe (KeepPipes).
const pipesLeak = false

func markPipes() {}
