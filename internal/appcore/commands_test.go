package appcore

import (
	"errors"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"testing"
	"time"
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
