//go:build windows

package main

import (
	"os"
	"syscall"
)

func init() {
	// Ensure console is available for terminal I/O on double-click launch.
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	attachConsole := kernel32.NewProc("AttachConsole")
	allocConsole := kernel32.NewProc("AllocConsole")

	// Try to attach to the parent process's console first (works when launched
	// from cmd.exe / PowerShell / Windows Terminal). ATTACH_PARENT_PROCESS = ^uint32(0)
	r, _, _ := attachConsole.Call(^uintptr(0))
	if r == 0 {
		allocConsole.Call()
	}

	conin, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err == nil {
		os.Stdin = conin
	}
	conout, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err == nil {
		os.Stdout = conout
		os.Stderr = conout
	}
}
