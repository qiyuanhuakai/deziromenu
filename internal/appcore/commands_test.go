package appcore

import (
	"errors"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestCommandScopeAndNavigation(t *testing.T) {
	eng := newMockEngine()
	core := newTestCore(t, newMockDesktop(), eng)
	dispatch := func(a Action) {
		t.Helper()
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	dispatch(Action{Type: ActionOpenSearch})
	dispatch(Action{Type: ActionCompactMode, Enabled: true})
	vm := core.Snapshot()
	if !vm.CompactCollapsed() {
		t.Fatal("not compact")
	}
	dispatch(Action{Type: ActionExpandSearch, Enabled: true})
	vm = core.Snapshot()
	if vm.CompactCollapsed() {
		t.Fatal("not expanded")
	}
	dispatch(Action{Type: ActionSetQuery, Query: "> core.settings"})
	vm = core.Snapshot()
	if !vm.CommandMode || len(vm.FlatResults) != 1 || vm.FlatResults[0].Kind != model.ItemKindCommand || vm.CompactCollapsed() || eng.searchCalls.Load() != 0 {
		t.Fatal(vm.FlatResults, eng.searchCalls.Load())
	}
	id := vm.SelectedResultID
	dispatch(Action{Type: ActionExecuteSelected, ItemAction: model.ActionOpen})
	waitUntil(t, time.Second, func() bool { return core.Snapshot().ActiveView == ViewSettings })
	dispatch(Action{Type: ActionSetView, View: ViewLauncher})
	vm = core.Snapshot()
	if vm.SelectedResultID != id || vm.RawQuery != "> core.settings" {
		t.Fatal("lost parent")
	}
	dispatch(Action{Type: ActionSetQuery, Query: "> core.version"})
	if err := core.DispatchSync(Action{Type: ActionInvokeItem, ResultID: id}); err == nil {
		t.Fatal("stale command invoked")
	}
	if eng.searchCalls.Load() != 0 {
		t.Fatal("index called")
	}
	dispatch(Action{Type: ActionSetScope, Scope: model.ScopeApps})
	vm = core.Snapshot()
	if vm.CommandMode || len(vm.CommandResults) > 0 {
		t.Fatal("scope polluted")
	}
	dispatch(Action{Type: ActionSetQuery, Query: ""})
	dispatch(Action{Type: ActionPanelHidden})
	vm = core.Snapshot()
	if !vm.CompactCollapsed() {
		t.Fatal("compact state lost on hide")
	}
}
func TestMenuWithoutIndex(t *testing.T) {
	desk := newMockDesktop()
	desk.apps = []model.AppEntry{{AppID: "app:editor", DisplayName: "Simple Editor", SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "editor"}}}}
	c := newTestCore(t, desk, nil)
	q := menuapi.Request{Method: "apps.search", Query: "editor", Limit: 10, Caller: command.CLI}
	v, err := c.HandleMenu(t.Context(), q)
	if err != nil || len(v.Apps) != 1 || v.Apps[0].ID != "app:editor" {
		t.Fatal(v, err)
	}
	q.Method = "commands.list"
	q.Query = ""
	q.Limit = 1
	v, err = c.HandleMenu(t.Context(), q)
	if err != nil || len(v.Commands) != 1 || v.Next != 1 {
		t.Fatal(v, err)
	}
	q.Method = "commands.invoke"
	q.Command.ID = "core.settings"
	q.Command.Caller = command.UI
	if _, err = c.HandleMenu(t.Context(), q); !errors.Is(err, command.ErrInteractive) {
		t.Fatal(err)
	}
	if vm := c.Snapshot(); vm.RawQuery != "" || vm.ActiveView == ViewSettings {
		t.Fatal("CLI changed UI")
	}
}

func TestLayoutCommandsLeaveCommandMode(t *testing.T) {
	eng := newMockEngine()
	c := newTestCore(t, newMockDesktop(), eng)
	do := func(a Action) {
		t.Helper()
		if e := c.DispatchSync(a); e != nil {
			t.Fatal(e)
		}
	}
	do(Action{Type: ActionOpenSearch})
	for _, compact := range []bool{true, true, false, true} {
		id := "core.layout.full"
		if compact {
			id = "core.layout.compact"
		}
		do(Action{Type: ActionSetQuery, Query: "> " + id})
		vm := c.Snapshot()
		if !vm.CommandMode || len(vm.CommandResults) != 1 || vm.CommandResults[0].TargetRef.OpaqueTargetID != id {
			t.Fatal(vm.CommandResults)
		}
		do(Action{Type: ActionExecuteSelected, ItemAction: model.ActionOpen})
		waitUntil(t, time.Second, func() bool { return !c.Snapshot().CommandBusy })
		vm = c.Snapshot()
		if vm.CommandMode || vm.RawQuery != "" || vm.CompactCollapsed() != compact || vm.Config.Appearance.CompactSearch != compact || !vm.IsEmptyInput || vm.Modal != ModalNone || vm.ActiveView != ViewLauncher || vm.Surface != model.SurfaceSearch {
			t.Fatalf("layout %s left query %q command=%v empty=%v collapsed=%v preference=%v", id, vm.RawQuery, vm.CommandMode, vm.IsEmptyInput, vm.CompactCollapsed(), vm.Config.Appearance.CompactSearch)
		}
		do(Action{Type: ActionExpandSearch, Enabled: true})
		vm = c.Snapshot()
		if vm.CompactCollapsed() {
			t.Fatal("could not expand")
		}
	}
	if eng.searchCalls.Load() != 0 {
		t.Fatal("layout command called index")
	}
	do(Action{Type: ActionSetScope, Scope: model.ScopeApps})
	do(Action{Type: ActionSetQuery, Query: "editor"})
	do(Action{Type: ActionCompactMode, Enabled: false})
	do(Action{Type: ActionCompactMode, Enabled: true})
	vm := c.Snapshot()
	if vm.RawQuery != "editor" || vm.Scope != model.ScopeApps || vm.CompactCollapsed() {
		t.Fatal("settings lost a normal query")
	}
}

func TestFavoriteCommandKeepsOneRowAndRoute(t *testing.T) {
	eng := newMockEngine()
	c := newTestCore(t, newMockDesktop(), eng)
	send := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	send(Action{Type: ActionOpenSearch})
	send(Action{Type: ActionCommandMode})
	vm := c.Snapshot()
	var id, name string
	for _, result := range vm.CommandResults {
		if result.TargetRef.OpaqueTargetID == "core.layout.compact" {
			id, name = result.ResultID, result.DisplayName
		}
	}
	if id == "" {
		t.Fatal("missing layout command")
	}
	send(Action{Type: ActionLibrary, LibraryOp: "favorite", ResultID: id})
	entry := c.Snapshot().LibrarySheet.Entry
	entry.Pinned, entry.Aliases = true, []string{"mini"}
	send(Action{Type: ActionLibrary, LibraryOp: "save", Entry: entry})
	saved := committedEntry(t, c, ViewLauncher)
	check := func() {
		t.Helper()
		now := c.Snapshot()
		if len(now.CommandResults) == 0 || now.CommandResults[0].ResultID != id || !now.CommandResults[0].Pinned {
			t.Fatal("pinned original command was displaced")
		}
		for _, item := range now.CommandResults[1:] {
			if item.DisplayName == name || item.TargetRef.OpaqueTargetID == saved.ID {
				t.Fatal("duplicate command and favorite in results")
			}
		}
	}
	check()
	send(Action{Type: ActionSetQuery, Query: "> " + name})
	check()
	send(Action{Type: ActionSetQuery, Query: "> mini "})
	vm = c.Snapshot()
	if len(vm.CommandResults) != 1 || vm.CommandResults[0].TargetRef.OpaqueTargetID != saved.ID {
		t.Fatal("alias no longer resolves to the saved command")
	}
	send(Action{Type: ActionLibrary, LibraryOp: "favorite", ResultID: vm.CommandResults[0].ResultID})
	saved.Aliases = nil
	send(Action{Type: ActionLibrary, LibraryOp: "save", Entry: saved})
	vm = libraryResult(t, c)
	if !vm.CommandPage || eng.searchCalls.Load() != 0 {
		t.Fatal("editing an alias sent a command to the index")
	}
}
