package mygoui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestSyntaxAndClear(t *testing.T) {
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	do := func(a appcore.Action) {
		t.Helper()
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	do(appcore.Action{Type: appcore.ActionOpenSearch})
	do(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeFiles})
	waitForCond(t, tt, "files", func() bool { return l.vm.Peek().Scope == model.ScopeFiles && l.searchInput != nil })
	tt.Frame()
	click := func(text string) {
		t.Helper()
		waitForCond(t, tt, text, func() bool { _, ok := tt.Find(text); return ok })
		if err := tt.Click(text); err != nil {
			t.Fatal(text, err)
		}
		tt.Frame()
	}
	wait := func(want string) {
		t.Helper()
		waitForCond(t, tt, "query "+want, func() bool { return l.queryText.Peek() == want && l.vm.Peek().RawQuery == want })
		if active, disabled := tt.TextInputActive(); !active || disabled {
			t.Fatal("lost focus", want)
		}
	}
	tr := func(k string) string { return i18n.T(l.vm.Peek().ActiveLocale, k) }
	click(tr("search.syntax"))
	click(tr("filter.ext") + " ext:pdf")
	wait("ext:pdf")
	tt.Type("mp4")
	wait("ext:mp4")
	tt.Type(" type:i")
	wait("ext:mp4 type:i")
	click("type:image")
	wait("ext:mp4 type:image")
	click(tr("search.clear"))
	wait("")
	if l.vm.Peek().Scope != model.ScopeFiles {
		t.Fatal("changed scope")
	}
	tt.Type("文档 ext:p")
	wait("文档 ext:p")
	tt.Key(ui.Ctrl, ui.KeyRight)
	wait("文档 ext:pdf")
	tt.Compose("zhong", 5)
	tt.Frame()
	if _, found := tt.Find(tr("search.clear")); found {
		t.Fatal("clear during IME")
	}
	tt.Type("中")
	tt.Frame()
	click(tr("search.clear"))
	wait("")
	do(appcore.Action{Type: appcore.ActionCommandMode})
	waitForCond(t, tt, "command page", func() bool { return l.vm.Peek().CommandPage })
	tt.Frame()
	tt.Type("test")
	waitForCond(t, tt, "command filter", func() bool { return l.vm.Peek().RawQuery == "> test" })
	click(tr("search.clear"))
	waitForCond(t, tt, "empty commands", func() bool {
		return l.queryText.Peek() == "" && l.vm.Peek().RawQuery == "> " && l.vm.Peek().CommandPage
	})
	do(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	waitForCond(t, tt, "launchpad", func() bool { return l.vm.Peek().Surface == model.SurfaceLaunchpad })
	tt.Frame()
	tt.Type("code")
	waitForCond(t, tt, "launchpad filter", func() bool { return l.vm.Peek().Launchpad.FilterQuery == "code" })
	click(tr("search.clear"))
	waitForCond(t, tt, "empty launchpad", func() bool { return l.vm.Peek().Launchpad.FilterQuery == "" })
}

func TestPinnedAppsGlassSearch(t *testing.T) {
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	do := func(a appcore.Action) {
		t.Helper()
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	do(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	do(appcore.Action{Type: appcore.ActionOpenSearch})
	do(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	do(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0})
	do(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	waitForCond(t, tt, "app discovery", func() bool { return len(l.vm.Peek().CatalogApps) > 1 })
	do(appcore.Action{Type: appcore.ActionSetAppPin, AppID: "app-vscode", Pinned: true})
	waitForCond(t, tt, "quick pin", func() bool { _, ok := tt.Find("Visual Studio Code"); return ok && len(l.vm.Peek().PinnedApps) > 0 })
	tt.Frame()
	if _, ok := tt.Find(i18n.T(l.vm.Peek().ActiveLocale, "search.empty.pinned")); !ok {
		t.Fatal("pinned apps missing")
	}
	// On the transparent light surface, most pixels under the caption
	// should be light, including when the rest of the canvas is clear.
	box, _ := tt.Find("Visual Studio Code")
	img := tt.Image()
	total, light := 0, 0
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		for x := int(box.X); x < int(box.X+box.W); x++ {
			r, g, b, a := img.At(x, y).RGBA()
			total++
			if a != 0 && min(r, g, b) > a*2/3 {
				light++
			}
		}
	}
	if total == 0 || light*2 < total {
		t.Fatalf("dark quick pin under light text theme (%d/%d)", light, total)
	}
}
