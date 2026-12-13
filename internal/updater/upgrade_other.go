//go:build !windows

package updater

import (
	"os/exec"
)

func verifyInstaller(path, expectedSHA256 string) (func(), error) {
	return func() {}, VerifyFileSHA256(path, expectedSHA256)
}

func defaultLaunchInstaller(installerPath string) error {
	cmd := exec.Command("xdg-open", installerPath)
	return cmd.Start()
}
