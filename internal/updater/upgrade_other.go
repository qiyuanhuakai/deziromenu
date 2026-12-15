//go:build !windows

package updater

import (
	"context"
	"errors"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"os/exec"
)

func verifyInstaller(path, expectedSHA256 string) (func(), error) {
	return func() {}, VerifyFileSHA256(path, expectedSHA256)
}

func defaultLaunchInstaller(installerPath string) error {
	cmd := exec.Command("xdg-open", installerPath)
	return cmd.Start()
}

func (c *Client) InstallRelease(ctx context.Context, path string, info model.UpdateInfo, hooks UpgradeHooks) error {
	if cmp, err := CompareSemver(c.currentVersion, info.Version); err != nil || cmp >= 0 || !c.allows(info.Version) {
		return errors.New("invalid release version or channel")
	}
	return PrepareAndLaunchUpgrade(ctx, path, info.ExpectedSHA256, hooks)
}
