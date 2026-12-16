package mygoui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestSearchFolderPicker(t *testing.T) {
	core := newTestCore(t)
	first, second := t.TempDir(), t.TempDir()
	picked := make(chan string, 3)
	picked <- first
	picked <- second
	l := NewLauncherUI(core, HostHooks{PickDirectory: func(title string) (string, bool) {
		path := <-picked
		return path, path != ""
	}})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	do := func(a appcore.Action) {
		t.Helper()
		if e := core.DispatchSync(a); e != nil {
			t.Fatal(e)
		}
	}
	do(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	do(appcore.Action{Type: appcore.ActionOpenSearch})
	waitForCond(t, tt, "empty search", func() bool {
		return l.vm.Peek().Surface == model.SurfaceSearch && l.vm.Peek().Modal == appcore.ModalNone
	})
	tt.Frame()
	click := func(k string) {
		t.Helper()
		if err := tt.Click(i18n.T(l.vm.Peek().ActiveLocale, k)); err != nil {
			t.Fatal(k, err)
		}
	}
	click("dir.choose")
	waitForCond(t, tt, "choose at empty input", func() bool {
		return l.vm.Peek().Directory == first && l.vm.Peek().Scope == model.ScopeFiles && l.vm.Peek().DirectoryState != appcore.LocationPending
	})
	do(appcore.Action{Type: appcore.ActionSetQuery, Query: "report"})
	do(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeContent})
	waitForCond(t, tt, "content", func() bool { return l.vm.Peek().Scope == model.ScopeContent && l.queryText.Peek() == "report" })
	tt.Frame()
	click("dir.change")
	waitForCond(t, tt, "re-scope", func() bool {
		return l.vm.Peek().Directory == second && l.vm.Peek().Scope == model.ScopeContent && l.vm.Peek().RawQuery == "report"
	})
	tt.Frame()
	click("dir.clear")
	waitForCond(t, tt, "unrestricted", func() bool {
		return l.vm.Peek().Directory == "" && l.vm.Peek().Scope == model.ScopeContent && l.vm.Peek().RawQuery == "report"
	})
}
