package mygoui

import (
	"slices"
	"testing"

	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestWindowsEditorPreservesArguments(t *testing.T) {
	for _, args := range [][]string{nil, {""}, {`C:\Program Files\Native App\`, `"quotes"`, "& | %PATH%", "", "中 文", "-d", "Ubuntu"}} {
		if got := parseLaunchArgs(formatLaunchArgs(args)); !slices.Equal(got, args) {
			t.Fatalf("%q → %q", args, got)
		}
	}
}

func TestSourceMenusAndConsoleDraft(t *testing.T) {
	core, l, tt := organizeFixture(t)
	do := func(a appcore.Action) {
		t.Helper()
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(appcore.Action{Type: appcore.ActionAddManualApp, ManualApp: &appcore.ManualAppInput{
		DisplayName: "AppUnderTest", LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{Path: `C:\Example Folder\tool.exe`}}}})
	app := func() appcore.AppItemView {
		for _, v := range l.vm.Peek().CatalogApps {
			if v.Entry.SourceKind == model.AppSourceManual {
				return v
			}
		}
		return appcore.AppItemView{}
	}
	waitForCond(t, tt, "manual app", func() bool { return app().Entry.Origin == model.AppOriginWindows })
	id := app().Entry.AppID
	loc := i18n.New(model.LangZhCN, "")
	choose := func(menu []controls.ContextAction, label string) {
		t.Helper()
		for _, a := range menu {
			for _, o := range a.Children {
				if o.Label == label && !o.Disabled {
					o.Run()
					return
				}
			}
		}
		t.Fatalf("no option %s", label)
	}
	choose(l.buildAppTileContextActions(loc, app()), "WSL")
	waitForCond(t, tt, "override from tile", func() bool { return app().Entry.Origin == model.AppOriginWSL })
	choose(l.buildItemContextActions(loc, app().SearchItem, false), loc.T("action.detect"))
	waitForCond(t, tt, "automatic from result", func() bool { return app().Entry.Origin == model.AppOriginWindows && app().Override.Origin == "" })
	do(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalEditApp, AppID: id})
	waitForCond(t, tt, "manual edit", func() bool { return l.appFormEditID.Peek() == id })
	l.appFormConsole.Set("hide")
	l.appFormArgs.Set(`--example "2 words"`)
	do(appcore.Action{Type: appcore.ActionSetAppPin, AppID: "app-vscode", Pinned: true})
	waitForCond(t, tt, "catalog refresh", func() bool { return len(l.vm.Peek().PinnedApps) > 0 })
	if l.appFormConsole.Peek() != "hide" || l.appFormArgs.Peek() == "" {
		t.Fatal("refresh lost edits")
	}
	if err := tt.Click(loc.T("modal.save")); err != nil {
		t.Fatal(err)
	}
	waitForCond(t, tt, "saved console setting", func() bool {
		ref := app().Entry.LaunchTarget.Executable
		return ref != nil && ref.HideTerminal && !ref.RequiresTerminal && slices.Equal(ref.Args, []string{"--example", "2 words"})
	})
}
