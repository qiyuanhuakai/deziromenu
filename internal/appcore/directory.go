package appcore

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/shared"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const (
	LocationPending  = "pending"
	LocationMissing  = "missing"
	LocationOutside  = "outside"
	LocationConflict = "conflict"
	LocationOffline  = "offline"
	LocationReady    = "ready"
)

func (c *Core) setDirectoryLocked(path string) {
	c.directorySeq++
	if c.directoryStop != nil {
		c.directoryStop()
		c.directoryStop = nil
	}
	c.vm.Directory = path
	c.vm.DirectoryState = ""
	c.directoryValid = false
	if path == "" {
		return
	}
	c.vm.DirectoryState = LocationPending
	seq := c.directorySeq
	ctx, cancel := context.WithTimeout(c.loopCtx, 3*time.Second)
	c.directoryStop = cancel
	go func() {
		defer cancel()
		ok := make(chan bool, 1)
		select {
		case c.probes <- struct{}{}:
		case <-ctx.Done():
			c.emitInternal(internalEvent{kind: evDirectory, directorySeq: seq})
			return
		}
		go func() {
			defer func() { <-c.probes }()
			if !filepath.IsAbs(path) || !utf8.ValidString(path) {
				ok <- false
				return
			}
			info, err := os.Stat(path)
			if err != nil || !info.IsDir() || platform.IsVirtualOrExcludedMount(path) {
				ok <- false
				return
			}
			f, err := os.Open(path)
			if err == nil {
				_ = f.Close()
			}
			ok <- err == nil
		}()
		valid := false
		select {
		case valid = <-ok:
		case <-ctx.Done():
			if ctx.Err() == context.Canceled {
				return
			}
		}
		c.emitInternal(internalEvent{kind: evDirectory, directorySeq: seq, directoryValid: valid})
	}()
}
func (c *Core) directoryCoverageLocked() string {
	dir := c.vm.Directory
	if dir == "" {
		return ""
	}
	if c.directoryStop != nil {
		return LocationPending
	}
	if !c.directoryValid {
		return LocationMissing
	}
	if !c.vm.BackendConnected {
		return LocationOffline
	}
	if c.vm.Scope == model.ScopeContent {
		if !shared.EffectiveContentScopeForLocalPath(dir, c.vm.Sources, nil, nil).Eligible {
			return LocationOutside
		}
	} else if len(shared.EffectiveNameMembershipForLocalPath(dir, c.vm.Sources, nil, nil)) == 0 {
		return LocationOutside
	}
	return LocationReady
}
func (c *Core) constrainDirectoryLocked(ast *model.QueryAST) bool {
	vm := &c.vm
	if vm.Directory == "" {
		return true
	}
	vm.DirectoryState = c.directoryCoverageLocked()
	if vm.DirectoryState == LocationReady {
		if narrowed, err := query.WithinDirectory(*ast, vm.Directory); err == nil {
			*ast = narrowed
			return true
		}
		vm.DirectoryState = LocationConflict
	}
	vm.ParsedQuery = *ast
	vm.IsEmptyInput = false
	vm.Coverage = model.Coverage{State: model.CoverageUnconfigured, Hint: i18n.T(vm.ActiveLocale, "dir."+vm.DirectoryState)}
	vm.ResultError = model.NewError(model.ErrInvalidQuery, vm.Coverage.Hint)
	vm.SelectedResultID = ""
	return false
}
func (c *Core) searchDirectoryLocked(path, text string, scope model.SearchScope) error {
	if path != "" && (!filepath.IsAbs(path) || !utf8.ValidString(path) || strings.ContainsRune(path, 0)) {
		c.setToastLocked("error", i18n.T(c.vm.ActiveLocale, "dir.missing"))
		return model.NewError(model.ErrInvalidQuery, "invalid directory")
	}
	if path != "" {
		path = filepath.Clean(path)
	}
	if !slices.Contains([]model.SearchScope{model.ScopeFiles, model.ScopeContent}, scope) {
		scope = model.ScopeFiles
	}
	// A directory request may come from a shortcut or the CLI while
	// Favorites is active. Resume the search pane before validation.
	c.vm.ActiveView, c.vm.Surface = ViewLauncher, model.SurfaceSearch
	c.vm.Launchpad.OpenFolderID = ""
	c.vm.Scope = scope
	c.vm.ScopeSubtitle = c.scopeSubtitleLocked(scope)
	c.vm.RawQuery = text
	c.vm.FilterChips.InPaths = nil
	c.vm.FilterChips = sanitizeFilterChips(c.vm.FilterChips, c.vm.FilterChips, scope)
	c.userMovedSelect = false
	c.setDirectoryLocked(path)
	c.recomputeQueryLocked()
	return nil
}
func fileKind(k model.SearchItemKind) bool {
	return k == model.ItemKindFile || k == model.ItemKindFolder || k == model.ItemKindContentHit
}
func itemPath(it model.SearchItem) string {
	if !fileKind(it.Kind) {
		return ""
	}
	path := it.NativePath
	if r := it.TargetRef.FileRef; r != nil {
		if len(r.CurrentNativePathBytes) > 0 && !utf8.Valid(r.CurrentNativePathBytes) {
			return ""
		}
		if r.CurrentNativePath != "" {
			if path != "" && path != r.CurrentNativePath {
				return ""
			}
			path = r.CurrentNativePath
		}
	}
	if !filepath.IsAbs(path) || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return ""
	}
	return path
}
func (c *Core) searchInsideLocked(it model.SearchItem) error {
	path := itemPath(it)
	if path == "" || it.Offline || it.Unavailable {
		return model.NewError(model.ErrTargetMissing, i18n.T(c.vm.ActiveLocale, "dir.missing"))
	}
	if it.Kind != model.ItemKindFolder {
		path = filepath.Dir(path)
	}
	return c.searchDirectoryLocked(path, "", c.vm.Scope)
}
