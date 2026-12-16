package appcore

import (
	"maps"
	"slices"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (vm *ViewModel) FilterVisible(key string) bool {
	return vm.FilterBar.Visible(key, vm.Config.FilterVisibility)
}

func (c *Core) filterVisibilityLocked(a Action) error {
	switch a.Type {
	case ActionResetFilterVisibility:
		c.config.FilterVisibility = nil
	case ActionHideAllFilters:
		prefs := map[string]bool{}
		for _, k := range extension.FilterKeys() {
			prefs[k] = false
		}
		for _, b := range c.vm.FilterBar.Buttons {
			prefs[b.Key] = false
		}
		c.config.FilterVisibility = prefs
	default:
		if !slices.Contains(extension.FilterKeys(), a.FilterKey) && !slices.ContainsFunc(c.vm.FilterBar.Buttons, func(b extension.FilterButton) bool { return b.Key == a.FilterKey }) {
			return command.ErrStale
		}
		prefs := maps.Clone(c.config.FilterVisibility)
		if prefs == nil {
			prefs = map[string]bool{}
		}
		prefs[a.FilterKey] = a.Enabled
		c.config.FilterVisibility = prefs
	}
	c.vm.Config = c.config
	c.persistConfigLocked()
	return nil
}

func (c *Core) toggleFilterButtonLocked(a Action) error {
	vm := &c.vm
	if vm.ActiveView != ViewLauncher || vm.Surface != model.SurfaceSearch || vm.Modal != ModalNone || vm.CommandMode || !vm.FilterVisible(a.FilterKey) {
		return command.ErrStale
	}
	for _, button := range vm.FilterBar.Buttons {
		if button.Key != a.FilterKey || button.Revision != a.FilterRevision || !button.Applies(vm.Scope) {
			continue
		}
		next, order := button.Toggle(vm.FilterChips, vm.Sort)
		vm.FilterChips = sanitizeFilterChips(vm.FilterChips, next, vm.Scope)
		vm.Sort = order
		c.userMovedSelect = false
		c.recomputeQueryLocked()
		return nil
	}
	return command.ErrStale
}
