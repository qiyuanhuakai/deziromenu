package platform

import (
	"context"
	"os"
	"runtime"
)

// InstallationContext cancels long-running operations when their own
// installation is replaced. It uses native events, never a polling timer.
func InstallationContext() (context.Context, context.CancelFunc) {
	exe, e := os.Executable()
	if e == nil {
		ctx, stop := watchInstallation(exe)
		// The package manager can race process startup. Check the running
		// inode *after* registering for subsequent directory changes.
		if runtime.GOOS == "linux" {
			running, err := os.Stat("/proc/self/exe")
			current, e := os.Stat(exe)
			if err == nil && (os.IsNotExist(e) || e == nil && !os.SameFile(running, current)) {
				stop()
			}
		}
		return ctx, stop
	}
	return context.WithCancel(context.Background())
}
