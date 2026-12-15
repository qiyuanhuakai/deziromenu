package mygoui

import (
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"testing"
	"time"
)

func TestAccessPanelWritesAndRendersGrants(t *testing.T) {
	c := newCoreWithWorker(t, "")
	l := NewLauncherUI(c, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 960, 725)
	t.Cleanup(tt.Close)
	for _, a := range []appcore.Action{{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}}, {Type: appcore.ActionOpenSearch}, {Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: "access"}}} {
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(check func(*mcppolicy.Policy) bool) {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			tt.Frame()
			vm := l.vm.Peek()
			if s := vm.ExtensionSheet; s != nil && s.Page == "access" && vm.Access != nil && !vm.ExtensionBusy && check(vm.Access) {
				tt.Frame()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("access not updated: %+v UI=%+v page=%+v", c.Snapshot().Access, l.vm.Peek().Access, c.Snapshot().ExtensionSheet)
	}
	click := func(k string) {
		t.Helper()
		if err := tt.Click(i18n.T(c.Snapshot().ActiveLocale, k)); err != nil {
			t.Fatalf("click %s: %v", k, err)
		}
		tt.Frame()
	}
	wait(func(p *mcppolicy.Policy) bool { return !p.Active() })
	click("lib.enable")
	wait(func(p *mcppolicy.Policy) bool { return p.Apps })
	l.extensionDraft.access.limit.Set("7")
	click("modal.save")
	wait(func(p *mcppolicy.Policy) bool { return p.Limit == 7 })
	l.extensionDraft.path.Set(t.TempDir())
	click("mcp.allow")
	wait(func(p *mcppolicy.Policy) bool { return len(p.Roots) == 1 && p.Roots[0].Files && !p.Roots[0].Content })
	click("mcp.grants")
	tt.Frame()
	click("mcp.remove")
	wait(func(p *mcppolicy.Policy) bool { return len(p.Roots) == 0 && p.Apps })
	click("mcp.pause")
	wait(func(p *mcppolicy.Policy) bool { return p.Paused })
	click("mcp.resume")
	wait(func(p *mcppolicy.Policy) bool { return p.Active() })
	click("mcp.clear")
	wait(func(p *mcppolicy.Policy) bool { return !p.Active() && !p.Paused })
	if d := newExtensionDraft(&appcore.ExtensionSheet{Page: "approve", Note: "mcp.expose"}); d.caller.Peek() != command.MCP {
		t.Fatal("wrong approval caller")
	}
}
