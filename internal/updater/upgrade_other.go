//go:build !windows

package updater

import (
	"context"
	"os/exec"
)

// StopSiblingProcesses is a no-op fallback on non-Windows platforms where package managers
// handle in-place upgrades and engine shutdown is driven via StopEngine IPC.
func StopSiblingProcesses(_ context.Context) error {
	return nil
}

func defaultLaunchInstaller(installerPath string) error {
	cmd := exec.Command("xdg-open", installerPath)
	return cmd.Start()
}
