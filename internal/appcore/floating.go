package appcore

import (
	"slices"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Floating search borrows the one launcher window and search engine. Retain
// only the normal search parameters, never old results or command arguments.
func (c *Core) beginFloatingSearchLocked() {
	vm := &c.vm
	if !vm.FloatingSearch {
		if vm.CommandMode {
			c.floatingReturn = c.commandReturn
		} else {
			c.floatingReturn = vm.saveSearchInput()
		}
	}
	vm.FloatingSearch = true
	vm.Sort = model.SortRelevance
	c.setDirectoryLocked("")
	vm.Scope, vm.FilterChips = model.ScopeAll, model.QueryFilters{}
	vm.ScopeSubtitle = c.scopeSubtitleLocked(vm.Scope)
	vm.RawQuery = ""
	vm.CompactExpanded = false
	c.userMovedSelect = false
	c.recomputeQueryLocked()
}

// Hiding is not a request to read a directory, start a query or wake an idle
// worker. The next regular Search activation revalidates the restored scope.
func (c *Core) endFloatingSearchLocked() {
	vm := &c.vm
	if !vm.FloatingSearch {
		return
	}
	vm.FloatingSearch = false
	vm.CompactExpanded = false
	c.commandReturn = nil
	vm.CommandMode, vm.CommandPage, vm.CommandAmbiguous = false, false, false
	vm.CommandResults = nil
	c.leaveSearchLocked()
	c.setDirectoryLocked("")
	vm.Scope, vm.FilterChips, vm.RawQuery = model.ScopeAll, model.QueryFilters{}, ""
	vm.SelectedResultID = ""
	if old := c.floatingReturn; old != nil {
		vm.SelectedResultID = old.selected
		vm.Sort, vm.IncludePathMatch, vm.EnableFuzzy = old.sort, old.path, old.fuzzy
		vm.RawQuery, vm.Scope, vm.FilterChips = old.query, old.scope, old.filters
		if old.directory != "" {
			vm.Directory, vm.DirectoryState = old.directory, LocationPending
		}
	}
	c.floatingReturn = nil
	vm.ScopeSubtitle = c.scopeSubtitleLocked(vm.Scope)
	vm.IsEmptyInput = vm.Directory == "" && strings.TrimSpace(vm.RawQuery) == "" && vm.FilterChips.IsEmpty()
	vm.ParsedQuery = model.QueryAST{}
	vm.EffectiveFilters = model.QueryFilters{}
	vm.QueryError, vm.ResultError = nil, nil
	vm.ScopeIncompatible = nil
	c.userMovedSelect = vm.SelectedResultID != ""
	c.rawFileResults, vm.AppResults, vm.FileResults, vm.ContentResults, vm.FlatResults = nil, nil, nil, nil, nil
}

func sameHotkey(a, b model.HotkeyBinding) bool {
	if a.Trigger != b.Trigger {
		return false
	}
	if a.Trigger != model.HotkeyTriggerCombo {
		return strings.EqualFold(a.Key, b.Key)
	}
	parts := func(combo string) []string {
		keys := strings.Split(strings.ToUpper(combo), "+")
		for i := range keys {
			keys[i] = strings.TrimSpace(keys[i])
		}
		slices.Sort(keys)
		return keys
	}
	return slices.Equal(parts(a.Combo), parts(b.Combo))
}

func (c *Core) syncFloatingHotkeyLocked() error {
	const target = model.FloatingSearchHotkey
	if !c.vm.TaskbarResident || c.config.Startup.DisableFloatingHotkey {
		c.vm.FloatingHotkeyStatus = desktop.HotkeyStatus{State: model.HotkeyUnbound}
		return c.desktop.UnregisterSurfaceHotkey(c.loopCtx, target)
	}
	b := c.config.Startup.FloatingHotkey
	conflict := sameHotkey(b, c.vm.SearchHotkey) || sameHotkey(b, c.vm.LaunchpadHotkey)
	if combo := extension.NormalizeCombo(b.Combo); b.Trigger == model.HotkeyTriggerCombo && combo != "" {
		for _, sc := range c.vm.Extensions.Shortcuts() {
			conflict = conflict || sc.Combo == combo
		}
	}
	if conflict {
		c.vm.FloatingHotkeyStatus = desktop.HotkeyStatus{State: model.HotkeyConflict, Requested: b.DisplayString(), Reason: i18n.T(c.vm.ActiveLocale, "hotkey.inUse")}
		return c.desktop.UnregisterSurfaceHotkey(c.loopCtx, target)
	}
	st, err := c.desktop.RegisterSurfaceHotkey(c.loopCtx, target, b, c.onFloatingHotkeyActivate)
	c.vm.FloatingHotkeyStatus = st
	return err
}
