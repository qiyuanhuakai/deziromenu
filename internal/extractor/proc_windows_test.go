//go:build windows

package extractor

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConfigureWorkerCmdNoConsoleWindow(t *testing.T) {
	cmd := exec.Command("deziromenu-extractor.exe")
	configureWorkerCmd(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr is nil")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Error("HideWindow must be true to prevent Windows terminal flash")
	}
	wantFlags := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP)
	if cmd.SysProcAttr.CreationFlags&wantFlags != wantFlags {
		t.Errorf("CreationFlags = 0x%X, want bits 0x%X (CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP)",
			cmd.SysProcAttr.CreationFlags, wantFlags)
	}
}
