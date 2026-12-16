package appcore

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestLiveFilterBarAndInlineCalculator(t *testing.T) {
	c := extensionCore(t)
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatalf("%s: %v", a.Type, err)
		}
	}
	call := func(a ExtensionAction) *ExtensionSheet {
		t.Helper()
		if sheet := c.Snapshot().ExtensionSheet; sheet != nil {
			a.Sheet = sheet.ID
		}
		do(Action{Type: ActionExtension, Extension: a})
		waitUntil(t, 10*time.Second, func() bool { return !c.Snapshot().ExtensionBusy })
		next := c.Snapshot().ExtensionSheet
		if next == nil || next.Error != "" {
			t.Fatalf("extension %q: %+v", a.Op, next)
		}
		return next
	}
	do(Action{Type: ActionOpenSearch})
	s := call(ExtensionAction{Op: "new"})
	src := `-- @filter {"id":"md","title":"笔记","query":"ext:md modified:7d","sort":"modified_desc"}
-- @hide-filter type-video
function run() error("should not execute") end`
	s = call(ExtensionAction{Op: "save", Manifest: s.Plugin.Manifest, Code: src})
	if len(c.Snapshot().FilterBar.Buttons) != 0 {
		t.Fatal("disabled script added buttons")
	}
	s = call(ExtensionAction{Op: "change", Change: extension.Change{Operation: "enable"}})
	do(Action{Type: ActionCloseModal})
	vm := c.Snapshot()
	if vm.FilterVisible("type-video") || len(vm.FilterBar.Buttons) != 1 {
		t.Fatal(vm.FilterBar)
	}
	b := vm.FilterBar.Buttons[0]
	toggle := Action{Type: ActionToggleFilterButton, FilterKey: b.Key, FilterRevision: b.Revision}
	do(Action{Type: ActionFilterVisibility, FilterKey: "type-video", Enabled: true})
	vm = c.Snapshot()
	if !vm.FilterVisible("type-video") {
		t.Fatal("manual override ignored")
	}
	do(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	do(Action{Type: ActionSetFilterChips, FilterChips: model.QueryFilters{Kinds: []model.EntryKindFilter{model.EntryKindFolder}}})
	do(toggle)
	vm = c.Snapshot()
	if vm.Sort != model.SortModifiedDesc || !slices.Equal(vm.EffectiveFilters.Extensions, []string{"md"}) || len(vm.EffectiveFilters.Kinds) > 0 || len(vm.EffectiveFilters.Modified) != 1 || !b.Active(vm.FilterChips, vm.Sort) {
		t.Fatal(vm.EffectiveFilters, vm.FilterChips)
	}
	do(Action{Type: ActionFilterVisibility, FilterKey: b.Key, Enabled: false})
	if !errors.Is(c.DispatchSync(toggle), command.ErrStale) {
		t.Fatal("hidden button executed")
	}
	do(Action{Type: ActionResetFilterVisibility})
	do(toggle)
	vm = c.Snapshot()
	if vm.FilterVisible("type-video") || !vm.FilterChips.IsEmpty() || vm.Sort != model.SortRelevance || c.workers.Stats().LuaPID != 0 {
		t.Fatal("did not restore filter defaults")
	}
	do(Action{Type: ActionSetScope, Scope: model.ScopeApps})
	if !errors.Is(c.DispatchSync(toggle), command.ErrStale) {
		t.Fatal("scope mismatch")
	}
	do(Action{Type: ActionSetScope, Scope: model.ScopeAll})
	call(ExtensionAction{Op: "manage", ID: s.Plugin.Manifest.ID})
	call(ExtensionAction{Op: "change", Change: extension.Change{Operation: "disable"}})
	do(Action{Type: ActionCloseModal})
	vm = c.Snapshot()
	if !vm.FilterVisible("type-video") || len(vm.FilterBar.Buttons) > 0 || !errors.Is(c.DispatchSync(toggle), command.ErrStale) {
		t.Fatal("stale script buttons")
	}

	call(ExtensionAction{Op: "builtins"})
	call(ExtensionAction{Op: "inspect_builtin", ID: "calculator"})
	call(ExtensionAction{Op: "accept_package"})
	call(ExtensionAction{Op: "change", Change: extension.Change{Operation: "enable"}})
	do(Action{Type: ActionCloseModal})
	do(Action{Type: ActionSetQuery, Query: "calc 12 in to cm"})
	first := c.Snapshot()
	if !first.CommandMode || len(first.CommandResults) != 1 {
		t.Fatalf("route: %+v", first.CommandResults)
	}
	waitUntil(t, 5*time.Second, func() bool {
		v := c.Snapshot()
		return len(v.FlatResults) == 1 && v.FlatResults[0].DisplayName == "30.48 cm"
	})
	if first.CommandResults[0].DisplayName == "30.48 cm" || c.Snapshot().SelectedResultID != first.SelectedResultID {
		t.Fatal("late result changed the snapshot or selection")
	}
	do(Action{Type: ActionSetQuery, Query: "calc 30+12"})
	do(Action{Type: ActionSetQuery, Query: "ordinary search"})
	time.Sleep(250 * time.Millisecond)
	if v := c.Snapshot(); v.CommandMode || len(v.CommandResults) > 0 || c.workers.Stats().LuaPID != 0 {
		t.Fatal("stale calculator")
	}
}
