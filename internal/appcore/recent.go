package appcore

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const recentDisplayLimit = 24

// Load desktop history only on demand. There's no timer or empty query to
// the search engine. OS results are never copied to the application's history
// until the user actually opens one.
func (c *Core) loadRecentFilesLocked() {
	provider, ok := c.desktop.(desktop.RecentFilesProvider)
	if !ok || c.opts.DisableSystemRecents || c.loopCtx == nil || c.panelHidden || c.vm.Surface != model.SurfaceSearch ||
		c.vm.CompactCollapsed() || !c.vm.IsEmptyInput || c.vm.Scope != model.ScopeAll && c.vm.Scope != model.ScopeFiles ||
		!c.config.History.Enabled || c.vm.Incognito || c.recentCancel != nil || c.opts.Now().Sub(c.recentReadAt) < 10*time.Second {
		return
	}
	ctx, cancel := context.WithTimeout(c.loopCtx, 2*time.Second)
	c.recentCancel = cancel
	c.recentReadAt = c.opts.Now()
	c.recentSequence++
	seq := c.recentSequence
	go func() {
		defer cancel()
		files := provider.RecentFiles(ctx, recentDisplayLimit)
		c.emitInternal(internalEvent{kind: evRecentFiles, recents: files, recentSequence: seq})
	}()
}

func (c *Core) resetRecentsLocked() {
	c.recentSequence++
	if c.recentCancel != nil {
		c.recentCancel()
		c.recentCancel = nil
	}
	c.recentReadAt = time.Time{}
	c.systemRecent = nil
	c.modifiedFiles = nil
	c.modifiedReadAt = time.Time{}
}

func (c *Core) showRecentFilesLocked() {
	if !c.vm.IsEmptyInput {
		return
	}
	c.vm.FlatResults = nil
	c.vm.ShowingModified = false
	if c.vm.CompactCollapsed() || c.vm.Scope != model.ScopeAll && c.vm.Scope != model.ScopeFiles || !c.config.History.Enabled || c.vm.Incognito {
		return
	}
	moved := c.recentRenameLocked().moved
	recent := slices.Clone(c.vm.RecentItems)
	for _, f := range c.systemRecent {
		if f.Used.UnixNano() <= c.recentAfter || !filepath.IsAbs(f.Path) {
			continue
		}
		name := filepath.Base(f.Path)
		id := platform.ComputeOpaqueEntryID("recent", []byte(f.Path), runtime.GOOS != "windows")
		ref := &model.FileRef{IndexDomainID: "recent", OpaqueEntryID: id, OpaqueObjectID: id, CurrentNativePath: f.Path}
		recent = append(recent, model.RecentItem{
			ResultID: "recent:" + id, Kind: model.ItemKindFile, Available: true, LastUsedAt: f.Used,
			TargetRef:   model.TargetRef{Kind: model.ItemKindFile, FileRef: ref, OpaqueTargetID: id},
			DisplayName: name, DisplayPath: filepath.Dir(f.Path), Type: query.ClassifyFile(name, false).TypeGroup,
		})
	}
	slices.SortStableFunc(recent, func(a, b model.RecentItem) int { return b.LastUsedAt.Compare(a.LastUsedAt) })
	seen := make(map[string]bool)
	for _, r := range recent {
		if r.Kind != model.ItemKindFile && r.Kind != model.ItemKindContentHit || !r.Available || r.TargetRef.FileRef == nil || r.TargetRef.FileRef.IsDir {
			continue
		}
		path := r.TargetRef.FileRef.CurrentNativePath
		if path == "" || moved.contains(path) {
			continue
		}
		key := filepath.Clean(path)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		it := recentItemToSearchItem(r)
		it.Kind = model.ItemKindFile
		it.TargetRef.Kind = model.ItemKindFile
		it.Extension = query.ClassifyFile(it.DisplayName, false).LastExt
		it.AvailableActions = []model.ActionKind{model.ActionOpen, model.ActionReveal, model.ActionCopyPath}
		c.vm.FlatResults = append(c.vm.FlatResults, it)
		if len(c.vm.FlatResults) >= recentDisplayLimit {
			break
		}
	}
	if len(c.vm.FlatResults) == 0 {
		c.vm.FlatResults = c.modifiedFiles
		c.vm.ShowingModified = len(c.modifiedFiles) > 0
		c.loadModifiedLocked()
	}
	if !slices.ContainsFunc(c.vm.FlatResults, func(it model.SearchItem) bool { return it.ResultID == c.vm.SelectedResultID }) {
		c.vm.SelectedResultID = ""
	}
}

// If the OS has no open history, display a clearly labelled list of recently
// modified personal documents. Restrict every request to an indexed folder,
// a small page and a short time budget. This is never a whole-drive query.
func (c *Core) loadModifiedLocked() {
	if c.opts.DisableSystemRecents || !c.vm.BackendConnected || c.engine == nil || c.recentCancel != nil || c.recentReadAt.IsZero() ||
		!c.vm.IsEmptyInput || c.vm.Surface != model.SurfaceSearch || c.panelHidden || !c.vm.PanelVisible || c.vm.ActiveView != ViewLauncher ||
		!c.config.History.Enabled || c.vm.Incognito || c.opts.Now().Sub(c.modifiedReadAt) < 2*time.Minute {
		return
	}
	var indexed []string
	for _, st := range c.vm.IndexStatuses {
		if st.State != model.SourceStateReady {
			continue
		}
		for _, src := range c.vm.Sources {
			if src.SourceID == st.SourceID && src.NamePolicy.Enabled {
				indexed = append(indexed, src.NativeRoot)
			}
		}
	}
	if len(indexed) == 0 {
		return
	}
	c.modifiedReadAt = c.opts.Now()
	ctx, cancel := context.WithTimeout(c.loopCtx, 850*time.Millisecond)
	c.recentCancel = cancel
	c.recentSequence++
	seq, after := c.recentSequence, c.recentAfter
	moved := c.recentRenameLocked().moved
	go func() {
		defer cancel()
		var files []model.SearchItem
		seen := map[string]bool{}
		for _, root := range c.desktop.DefaultSearchRoots(ctx) {
			dir := root.NativePath
			if ctx.Err() != nil {
				break
			}
			if !root.Recommended || !filepath.IsAbs(dir) || platform.IsDriveRoot(dir) || !slices.ContainsFunc(indexed, func(p string) bool {
				return platform.PathUnderRoot(dir, p, platform.DefaultCaseSensitive()) || platform.PathUnderRoot(p, dir, platform.DefaultCaseSensitive())
			}) {
				continue
			}
			params := protocol.SearchParams{Scope: model.ScopeFiles, Limit: 12, DeadlineMS: 225, Sort: model.SortModifiedDesc,
				Query: model.QueryAST{Filters: model.QueryFilters{InPaths: []string{dir}, Kinds: []model.EntryKindFilter{model.EntryKindFile}}}}
			batch, err := c.engine.Search(ctx, params)
			if err != nil || batch == nil {
				continue
			}
			for _, it := range batch.Items {
				if it.Kind != model.ItemKindFile || moved.contains(it.NativePath) || it.ModTime == nil || it.ModTime.UnixNano() <= after || seen[it.ResultID] ||
					!platform.PathUnderRoot(it.NativePath, dir, platform.DefaultCaseSensitive()) || strings.HasPrefix(it.DisplayName, ".") {
					continue
				}
				switch strings.ToLower(filepath.Ext(it.NativePath)) {
				case ".lnk", ".url", ".tmp", ".part", ".crdownload", ".ini":
					continue
				}
				seen[it.ResultID] = true
				files = append(files, it)
			}
		}
		slices.SortStableFunc(files, func(a, b model.SearchItem) int { return b.ModTime.Compare(*a.ModTime) })
		c.emitInternal(internalEvent{kind: evRecentModified, modified: files[:min(len(files), 12)], recentSequence: seq})
	}()
}

func (c *Core) checkModifiedLocked() {
	if c.vm.IsEmptyInput && len(c.vm.FlatResults) == 0 {
		c.loadModifiedLocked()
	}
}
