package mygoui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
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

func TestHiddenPanelReleasesTransientContent(t *testing.T) {
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	tt.Frame()
	old := core.Snapshot()
	old.Preview = &appcore.PreviewPanel{Data: &worker.Preview{Kind: "image", Image: make([]byte, 384*384*4)}}
	old.LibrarySheet = &appcore.LibrarySheet{Preview: "confidential"}
	old.ExtensionSheet = &appcore.ExtensionSheet{}
	old.Modal = appcore.ModalLibrary
	old.CommandMode = true
	old.RawQuery = "> private argument"
	l.vm.Set(&old)
	l.previewSig.Set(old.Preview)
	l.libraryDraft = &libraryDraft{}
	l.extensionDraft = &extensionDraft{}
	late := old
	late.Revision += 100
	late.StructuralRevision += 100
	l.queueView(late)
	l.NotifyHidden()
	l.applySnapshotOnUI(late)
	tt.Frame()
	vm := l.vm.Peek()
	if vm.Modal != appcore.ModalNone || vm.CommandMode || vm.RawQuery != "" || vm.Preview != nil || vm.ExtensionSheet != nil || vm.LibrarySheet != nil || l.libraryDraft != nil || l.extensionDraft != nil || l.previewSig.Peek() != nil || l.pendingView.Load() != nil {
		t.Fatal("hidden window retained transient data")
	}
	if old.Preview == nil || old.LibrarySheet == nil {
		t.Fatal("mutated a shared snapshot")
	}
	l.NotifyShown()
	if e := core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "> core.version"}); e != nil {
		t.Fatal(e)
	}
	waitForCond(t, tt, "resume", func() bool { return l.vm.Peek().RawQuery == "> core.version" })
}

func TestMultiSelectionMenuParity(t *testing.T) {
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	m := extension.Manifest{ID: "test.rename", Name: "Test", ResultActions: []extension.Command{
		{ID: "single", Title: "legacy", Kind: command.Action, Kinds: []string{"file"}},
		{ID: "both", Title: "plural", Kind: command.Action, Kinds: []string{"file"}, Selection: "multiple", Extensions: []string{".txt"}},
	}}
	cat := &extension.Catalog{Items: []extension.Installed{{Version: extension.Version{Manifest: m}, Revision: "1", Enabled: true}}}
	v := core.Snapshot()
	v.Extensions = cat
	v.FlatResults = nil
	for _, id := range []string{"a", "b"} {
		file := filepath.Join(t.TempDir(), id+".TXT")
		v.FlatResults = append(v.FlatResults, model.SearchItem{Kind: model.ItemKindFile, NativePath: file, ResultID: id, DisplayName: id, TargetRef: model.TargetRef{Kind: model.ItemKindFile, FileRef: &model.FileRef{CurrentNativePath: file}}})
	}
	v.SelectedFiles = []string{"b", "a"}
	l.vm.Set(&v)
	l.actionTarget = "a"
	loc := i18n.Localizer{Locale: model.LangEn}
	click := l.buildItemContextActions(loc, v.FlatResults[0], false)
	_, key := l.actionsForTarget(&v, loc)
	if len(click) != len(key) || len(click) != 4 {
		t.Fatalf("menus %v %v", click, key)
	}
	for i, a := range click {
		if strings.Contains(a.Label, "legacy") || a.Label != key[i].Label || a.Run == nil {
			t.Fatalf("bad choice %d %s", i, a.Label)
		}
	}
	if s := key[len(key)-1].Label; !strings.Contains(s, "plural") || !strings.Contains(s, "2") {
		t.Fatal(s)
	}
}
