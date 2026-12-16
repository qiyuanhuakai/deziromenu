package appcore

import (
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestFloatingSearchSession(t *testing.T) {
	c := newTestCore(t, newMockDesktop(), nil)
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionOpenSearch})
	do(Action{Type: ActionCompactMode, Enabled: false})
	path := t.TempDir()
	do(Action{Type: ActionSearchDirectory, NativeRoot: path, Query: "report", Scope: model.ScopeContent})
	do(Action{Type: ActionSetSort, Sort: model.SortModifiedAsc})
	for _, exit := range []ActionType{ActionPanelHidden, ActionOpenSearch, ActionOpenLaunchpad} {
		do(Action{Type: ActionOpenFloatingSearch})
		vm := c.Snapshot()
		if !vm.FloatingSearch || vm.Sort != model.SortRelevance || !vm.CompactCollapsed() || vm.Config.Appearance.CompactSearch || vm.Scope != model.ScopeAll || vm.RawQuery != "" || vm.Directory != "" || !vm.FilterChips.IsEmpty() {
			t.Fatal("expected empty transient search")
		}
		do(Action{Type: ActionSetSort, Sort: model.SortSizeAsc})
		do(Action{Type: ActionSetQuery, Query: "test"})
		vm = c.Snapshot()
		if vm.CompactCollapsed() {
			t.Fatal("did not expand")
		}
		do(Action{Type: ActionSetQuery})
		vm = c.Snapshot()
		if !vm.CompactCollapsed() {
			t.Fatal("did not collapse")
		}
		do(Action{Type: ActionSetQuery, Query: "> core.settings"})
		do(Action{Type: exit})
		vm = c.Snapshot()
		if vm.FloatingSearch || vm.Config.Appearance.CompactSearch || vm.Scope != model.ScopeContent || vm.RawQuery != "report" || vm.Directory != path || vm.Sort != model.SortModifiedAsc || vm.CommandMode {
			t.Fatalf("%s lost saved search: %q %q", exit, vm.RawQuery, vm.Directory)
		}
		do(Action{Type: ActionOpenSearch})
	}
}
func TestFloatingSearchHotkeyLifecycle(t *testing.T) {
	c := newTestCore(t, newMockDesktop(), nil)
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionSetTaskbarResident, Enabled: true})
	vm := c.Snapshot()
	if vm.FloatingHotkeyStatus.State != model.HotkeyActive || vm.Config.Startup.FloatingHotkey != model.DefaultFloatingHotkey() {
		t.Fatalf("%+v", vm.FloatingHotkeyStatus)
	}
	do(Action{Type: ActionSetSurfaceHotkey, Surface: model.FloatingSearchHotkey, HotkeyBinding: &vm.SearchHotkey})
	if c.Snapshot().FloatingHotkeyStatus.State != model.HotkeyConflict {
		t.Fatal("conflicting gesture")
	}
	binding := model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+Alt+F"}
	do(Action{Type: ActionCompleteHotkeyCapture, Surface: model.FloatingSearchHotkey, HotkeyBinding: &binding})
	vm = c.Snapshot()
	if vm.Config.Startup.FloatingHotkey != binding || vm.SearchHotkey != model.DefaultSearchHotkey() || vm.LaunchpadHotkey != model.DefaultLaunchpadHotkey() {
		t.Fatal("capture routed to another surface")
	}
	for _, a := range []Action{{Type: ActionEnableFloatingHotkey}, {Type: ActionSetTaskbarResident}, {Type: ActionSetTaskbarResident, Enabled: true}} {
		do(a)
		if c.Snapshot().FloatingHotkeyStatus.State != model.HotkeyUnbound {
			t.Fatal("disabled hotkey still registered")
		}
	}
	do(Action{Type: ActionEnableFloatingHotkey, Enabled: true})
	if c.Snapshot().FloatingHotkeyStatus.State != model.HotkeyActive {
		t.Fatal("not restored")
	}
	do(Action{Type: ActionSetTaskbarResident})
	if c.Snapshot().FloatingHotkeyStatus.State != model.HotkeyUnbound {
		t.Fatal("still bound when icon off")
	}
}
