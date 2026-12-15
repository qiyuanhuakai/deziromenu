package platform

import (
	"context"
	"os"
)

// InstallationContext is used only by long-lived CLI calls (stdio and
// selector). It waits for replacement of this installation without polling.
func InstallationContext() (context.Context, context.CancelFunc) {
	exe, e := os.Executable()
	if e == nil {
		return watchInstallation(exe)
	}
	return context.WithCancel(context.Background())
}
