package mygoui

import (
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"testing"
)

func TestActionSheetKeyboardAndCompact(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)
	for _, a := range []appcore.Action{{Type: appcore.ActionOpenSearch}, {Type: appcore.ActionCompactMode, Enabled: true}} {
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	waitForCond(t, tt, "compact", func() bool { return lui.vm.Peek().CompactCollapsed() })
	if !lui.handleSearchTextKey(ui.TextKey{Key: ui.KeyDown}) {
		t.Fatal("down")
	}
	waitForCond(t, tt, "expand", func() bool { return !lui.vm.Peek().CompactCollapsed() })
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "> core.settings"})
	waitForCond(t, tt, "commands", func() bool { return lui.vm.Peek().CommandMode })
	k := ui.TextKey{Key: ui.KeyK, Mods: ui.Ctrl}
	lui.composing.Store(true)
	if lui.handleSearchTextKey(k) {
		t.Fatal("IME")
	}
	lui.composing.Store(false)
	if !lui.handleSearchTextKey(k) || !lui.HasOpenContextMenu() {
		t.Fatal("shortcut")
	}
	tt.Frame()
	id := lui.actionTarget
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "> core.version"})
	waitForCond(t, tt, "target vanished", func() bool { return lui.vm.Peek().SelectedResultID != id })
	lui.handleSearchTextKey(ui.TextKey{Key: ui.KeyEnter})
	if lui.HasOpenContextMenu() || core.Snapshot().ActiveView == appcore.ViewSettings || core.Snapshot().CommandBusy {
		t.Fatal("acted on stale item")
	}
	lui.dispatchConfiguredShortcut(model.ShortcutActions)
	tt.Frame()
	lui.handleSearchTextKey(ui.TextKey{Key: ui.KeyEscape})
	if lui.HasOpenContextMenu() || core.Snapshot().RawQuery != "> core.version" {
		t.Fatal("escape order")
	}
}
