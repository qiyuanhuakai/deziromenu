//go:build windows

package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func configureDetachedDaemonCmd(cmd *exec.Cmd) {
	// Do NOT combine DETACHED_PROCESS with CREATE_NO_WINDOW: per Win32 CreateProcess docs,
	// Windows ignores CREATE_NO_WINDOW when combined with DETACHED_PROCESS or CREATE_NEW_CONSOLE.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
}
