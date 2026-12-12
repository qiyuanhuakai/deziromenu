//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

func configureDaemonCmd(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
