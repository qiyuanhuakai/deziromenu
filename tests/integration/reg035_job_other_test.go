//go:build !windows

package integration_test

import "testing"

func verifyLiveJobObjectKillsDaemon(t *testing.T) {
	t.Helper()
	t.Log("Skipping Win32 Job Object live daemon process test on non-Windows host (static daemon_windows.go & main.go checks still enforced)")
}
