package appcore

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// A selection survives turning indexing off. Older configurations with no
// include list used the source itself while enabled.
func ContentFolders(s model.Source) []string {
	if len(s.ContentPolicy.IncludePaths) > 0 {
		return slices.Clone(s.ContentPolicy.IncludePaths)
	}
	if s.ContentPolicy.Enabled && !platform.IsDriveRoot(s.NativeRoot) {
		return []string{s.NativeRoot}
	}
	return nil
}

// Serialize settings writes in the same order the UI dispatched them, without
// blocking the event loop or letting a slow "enable" overtake a later "off".
func (c *Core) enqueueIndexWriteLocked(write func(context.Context)) {
	previous := c.indexWriteDone
	done := make(chan struct{})
	c.indexWriteDone = done
	ctx := c.loopCtx
	go func() {
		defer close(done)
		if previous != nil {
			select {
			case <-previous:
			case <-ctx.Done():
				return
			}
		}
		if ctx.Err() == nil {
			write(ctx)
		}
	}()
}

// Reuse an existing containing filename source. Never silently turn that
// source's entire root into the new content scope.
func (c *Core) selectContentFolderLocked(path string, formats []string) error {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) || platform.IsDriveRoot(path) || filepath.Dir(path) == path {
		err := model.NewError(model.ErrContentNotConfigured, i18n.T(c.vm.ActiveLocale, "settings.indexing.choose_content"))
		c.setErrorToastLocked(err)
		return err
	}
	var best *model.Source
	for i := range c.vm.Sources {
		s := &c.vm.Sources[i]
		if platform.PathUnderRoot(path, s.NativeRoot, s.FilesystemIdentity.CaseSensitive) && (best == nil || len(s.NativeRoot) > len(best.NativeRoot)) {
			best = s
		}
	}
	if best == nil {
		cp := model.DefaultContentPolicy()
		cp.Enabled = true
		cp.IncludePaths = []string{path}
		if len(formats) > 0 {
			cp.FormatGroups = slices.Clone(formats)
		}
		return c.handleAddSourceLocked(Action{NativeRoot: path, DisplayName: filepath.Base(path), ContentPolicy: &cp})
	}
	cp := best.ContentPolicy
	cp.IncludePaths = ContentFolders(*best)
	cs := best.FilesystemIdentity.CaseSensitive
	if !slices.ContainsFunc(cp.IncludePaths, func(parent string) bool { return platform.PathUnderRoot(path, parent, cs) }) {
		cp.IncludePaths = slices.DeleteFunc(cp.IncludePaths, func(child string) bool { return platform.PathUnderRoot(child, path, cs) })
		cp.IncludePaths = append(cp.IncludePaths, path)
	}
	cp.Enabled = true
	if len(formats) > 0 {
		cp.FormatGroups = slices.Clone(formats)
	}
	return c.handleConfigureContentLocked(Action{SourceID: best.SourceID, ContentPolicy: &cp})
}

func (c *Core) handleConfigureContentLocked(a Action) error {
	if c.engine == nil || !c.vm.BackendConnected {
		err := model.NewError(model.ErrBackendUnavailable, "索引引擎未连接")
		c.setErrorToastLocked(err)
		return err
	}
	if a.NativeRoot != "" && a.ContentPolicy != nil {
		return c.selectContentFolderLocked(a.NativeRoot, a.ContentPolicy.FormatGroups)
	}
	base := protocol.ContentConfigureParams{SourceID: a.SourceID, ContentDiskBudgetBytes: a.ContentDiskBudget, MaxExtractWorkers: a.MaxExtractWorkers}
	var writes []protocol.ContentConfigureParams
	if a.ContentPolicy == nil {
		writes = append(writes, base)
	} else {
		for i := range c.vm.Sources {
			src := &c.vm.Sources[i]
			if a.SourceID != "" && a.SourceID != src.SourceID {
				continue
			}
			cp := *a.ContentPolicy
			if a.SourceID == "" {
				folders := ContentFolders(*src)
				if len(folders) == 0 && (a.SelectedContentOnly || platform.IsDriveRoot(src.NativeRoot) || len(c.vm.Sources) > 1) {
					continue
				}
				// Global controls change only the state and visible format
				// switches. Preserve each source's paths, encoding and limits.
				cp = src.ContentPolicy
				cp.Enabled = a.ContentPolicy.Enabled
				cp.IncludePaths = folders
				if len(a.ContentPolicy.FormatGroups) > 0 {
					cp.FormatGroups = a.ContentPolicy.FormatGroups
				}
			}
			cp.IncludePaths = slices.Clone(cp.IncludePaths)
			cp.ExcludePaths = slices.Clone(cp.ExcludePaths)
			cp.ExcludeGlobs = slices.Clone(cp.ExcludeGlobs)
			cp.FormatGroups = slices.Clone(cp.FormatGroups)
			src.ContentPolicy = cp
			q := base
			q.SourceID = src.SourceID
			q.ContentPolicy = &cp
			writes = append(writes, q)
		}
		if len(writes) == 0 {
			if !a.ContentPolicy.Enabled {
				return nil
			}
			err := model.NewError(model.ErrContentNotConfigured, i18n.T(c.vm.ActiveLocale, "settings.indexing.choose_content"))
			c.setErrorToastLocked(err)
			return err
		}
		c.refreshContentCoverageSummaryLocked()
	}
	c.enqueueIndexWriteLocked(func(ctx context.Context) {
		defer c.spawnSourcesRefresh()
		for _, q := range writes {
			timeout, done := context.WithTimeout(ctx, 10*time.Second)
			_, err := c.engine.ContentConfigure(timeout, q)
			done()
			if err != nil {
				c.emitInternal(internalEvent{kind: evToast, toastSeverity: "error", toastMsg: err.Error()})
			}
		}
	})
	return nil
}
