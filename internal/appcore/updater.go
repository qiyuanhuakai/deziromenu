package appcore

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (c *Core) handleCheckUpdatesLocked(manual bool) error {
	if c.updater == nil {
		return nil
	}
	if c.vm.UpdateStatus.State == model.UpdateStateChecking ||
		c.vm.UpdateStatus.State == model.UpdateStateDownloading ||
		c.vm.UpdateStatus.State == model.UpdateStateVerifying ||
		c.vm.UpdateStatus.State == model.UpdateStateInstalling {
		return nil
	}

	c.vm.UpdateStatus.State = model.UpdateStateChecking
	c.vm.UpdateStatus.Error = ""
	c.vm.UpdateStatus.ProgressPct = 0

	channel := c.config.AutoUpdate.Channel
	skipped := c.config.AutoUpdate.SkippedVersion
	if manual {
		// Manual user check should still reveal a newer release even if previously skipped.
		skipped = ""
	}
	ctx := c.loopCtx
	go func() {
		chkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		info, hasUpdate, err := c.updater.Check(chkCtx, skipped)
		now := c.opts.Now().UTC()
		c.emitInternal(internalEvent{
			kind:            evUpdateChecked,
			updateInfo:      info,
			updateAvailable: hasUpdate,
			updateChannel:   channel,
			updateCheckedAt: now,
			err:             err,
		})
	}()
	return nil
}

func (c *Core) handleUpdateCheckedLocked(ev internalEvent) {
	if ev.updateChannel != c.config.AutoUpdate.Channel {
		return
	}
	ts := ev.updateCheckedAt
	c.vm.UpdateStatus.LastCheckedAt = &ts
	if ev.err != nil {
		c.vm.UpdateStatus.State = model.UpdateStateError
		c.vm.UpdateStatus.Error = ev.err.Error()
		c.setToastLocked("error", i18n.Tf(c.vm.ActiveLocale, "update.check_failed", ev.err.Error()))
		return
	}
	if !ev.updateAvailable || ev.updateInfo == nil {
		c.vm.UpdateStatus.State = model.UpdateStateUpToDate
		c.vm.UpdateStatus.Available = nil
		c.vm.UpdateStatus.Error = ""
		return
	}
	cp := *ev.updateInfo
	c.vm.UpdateStatus.State = model.UpdateStateAvailable
	c.vm.UpdateStatus.Available = &cp
	c.vm.UpdateStatus.Error = ""
}

func (c *Core) handleInstallUpdateLocked() error {
	if c.updater == nil {
		return model.NewError(model.ErrActionUnsupported, "updater not configured")
	}
	switch c.vm.UpdateStatus.State {
	case model.UpdateStateVerifying, model.UpdateStateDownloading, model.UpdateStateInstalling:
		return nil
	}
	avail := c.vm.UpdateStatus.Available
	if avail == nil {
		return model.NewError(model.ErrNotFound, "no update available to install")
	}

	// Arch uses a package helper or a version-specific preview recipe.
	if avail.PackageKind == "aur" || (avail.AssetURL == "" && avail.InstallHint != "") {
		hint := avail.InstallHint
		if hint != "" {
			if err := c.desktop.CopyText(c.loopCtx, hint); err != nil {
				return err
			}
			c.setToastLocked("info", i18n.Tf(c.vm.ActiveLocale, "update.aur_hint_copied", hint))
		}
		return nil
	}

	c.vm.UpdateStatus.State = model.UpdateStateDownloading
	c.vm.UpdateStatus.ProgressPct = 0
	c.vm.UpdateStatus.Error = ""

	infoCopy := *avail
	destDir := c.opts.Paths.TempDir
	if destDir == "" {
		destDir = filepath.Join(os.TempDir(), "deziromenu-updates")
	} else {
		destDir = filepath.Join(destDir, "updates")
	}

	ctx := c.loopCtx
	locale := c.vm.ActiveLocale
	hooks := c.opts.UpgradeHooks
	// Default Spec §17.1 + v0.1.5 safe upgrade hooks: StopWrites -> CommitCheckpoint -> StopEngine -> StopAllHelpers -> LaunchInstaller -> QuitSelf.
	beforeStop := hooks.StopWrites
	hooks.StopWrites = func(ctx context.Context) error {
		c.emitInternal(internalEvent{kind: evUpdateProgress, updateState: model.UpdateStateInstalling, updateProgress: 100})
		c.emitInternal(internalEvent{kind: evToast, toastSeverity: "info", toastMsg: i18n.T(locale, "update.closing_processes")})
		if beforeStop != nil {
			return beforeStop(ctx)
		}
		return nil
	}
	if hooks.CommitCheckpoint == nil {
		hooks.CommitCheckpoint = func(context.Context) error {
			return nil
		}
	}
	if hooks.StopEngine == nil && c.engine != nil && c.vm.BackendConnected {
		eng := c.engine
		hooks.StopEngine = func(sCtx context.Context) error {
			stopCtx, cancel := context.WithTimeout(sCtx, 3*time.Second)
			defer cancel()
			_, err := eng.DaemonStop(stopCtx, "upgrading to "+infoCopy.Version)
			return err
		}
	}
	if hooks.StopAllHelpers == nil && c.opts.StopAllHelpers != nil {
		hooks.StopAllHelpers = c.opts.StopAllHelpers
	}
	if hooks.QuitSelf == nil {
		c.subMu.RLock()
		quitFn := c.onQuitForUpgrade
		c.subMu.RUnlock()
		if quitFn != nil {
			hooks.QuitSelf = quitFn
		}
	}

	go func() {
		dlCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()

		path, err := c.updater.DownloadAndVerify(dlCtx, &infoCopy, destDir, func(pct int) {
			c.emitInternal(internalEvent{
				kind:           evUpdateProgress,
				updateState:    model.UpdateStateDownloading,
				updateProgress: pct,
			})
		})
		if err != nil {
			c.emitInternal(internalEvent{
				kind:        evUpdateFinished,
				updateState: model.UpdateStateError,
				err:         err,
			})
			return
		}

		c.emitInternal(internalEvent{
			kind:           evUpdateProgress,
			updateState:    model.UpdateStateVerifying,
			updateProgress: 100,
			updatePath:     path,
		})
		if err := c.updater.InstallRelease(dlCtx, path, infoCopy, hooks); err != nil {
			c.emitInternal(internalEvent{
				kind:        evUpdateFinished,
				updateState: model.UpdateStateError,
				updatePath:  path,
				err:         err,
			})
			return
		}

		c.emitInternal(internalEvent{
			kind:        evUpdateFinished,
			updateState: model.UpdateStateReadyToInstall,
			updatePath:  path,
		})
	}()
	return nil
}

func (c *Core) handleSkipUpdateLocked() error {
	if c.vm.UpdateStatus.Available != nil {
		c.config.AutoUpdate.SkippedVersion = c.vm.UpdateStatus.Available.Version
		c.vm.Config = c.config
		c.vm.AutoUpdate = c.config.AutoUpdate
		c.persistConfigLocked()
	}
	c.vm.UpdateStatus.State = model.UpdateStateIdle
	c.vm.UpdateStatus.Available = nil
	c.vm.UpdateStatus.Error = ""
	return nil
}

func (c *Core) handleSetAutoUpdateLocked(enabled bool, intervalHours int) error {
	c.config.AutoUpdate.Enabled = enabled
	if intervalHours > 0 {
		c.config.AutoUpdate.CheckIntervalHours = intervalHours
	}
	c.vm.Config = c.config
	c.vm.AutoUpdate = c.config.AutoUpdate
	c.persistConfigLocked()
	return nil
}
