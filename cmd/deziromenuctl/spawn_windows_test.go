//go:build windows

package main

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConfigureDetachedDaemonCmdNoConsoleWindow(t *testing.T) {
	cmd := exec.Command("deziromenud.exe", "serve", "--foreground")
	configureDetachedDaemonCmd(cmd)

	if cmd.SysProcAttr == nil {
		t.Fatal("expected non-nil SysProcAttr")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Error("expected HideWindow=true to suppress any console window flash")
	}
	flags := cmd.SysProcAttr.CreationFlags
	if flags&windows.CREATE_NO_WINDOW == 0 {
		t.Errorf("expected CREATE_NO_WINDOW in CreationFlags, got 0x%x", flags)
	}
	if flags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
		t.Errorf("expected CREATE_NEW_PROCESS_GROUP in CreationFlags, got 0x%x", flags)
	}
	if flags&windows.DETACHED_PROCESS != 0 {
		t.Errorf("DETACHED_PROCESS must not be combined with CREATE_NO_WINDOW (Win32 ignores CREATE_NO_WINDOW), got 0x%x", flags)
	}
}
