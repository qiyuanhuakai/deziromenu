package mygoui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/tests/workertest"
)

func TestCalculatorRealInput(t *testing.T) {
	core := newCoreWithWorker(t, workertest.Build(t))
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
	for _, a := range []appcore.ExtensionAction{{Op: "builtins"}, {Op: "inspect_builtin", ID: "calculator"}, {Op: "accept_package"}, {Op: "change", Change: extension.Change{Operation: "enable"}}} {
		if sh := core.Snapshot().ExtensionSheet; sh != nil {
			a.Sheet = sh.ID
		}
		do(appcore.Action{Type: appcore.ActionExtension, Extension: a})
		waitForCond(t, tt, a.Op, func() bool { return !core.Snapshot().ExtensionBusy })
	}
	waitForCond(t, tt, "manage calculator", func() bool {
		v := l.vm.Peek()
		return v.ExtensionSheet != nil && v.ExtensionSheet.Page == "manage" && v.ExtensionSheet.Plugin.Enabled && !v.ExtensionBusy
	})
	click := func(s string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(s); err != nil {
			t.Fatal(s, err)
		}
		tt.Frame()
	}
	tr := func(k string) string { return i18n.T(l.vm.Peek().ActiveLocale, k) }
	click(tr("ext.run"))
	waitForCond(t, tt, "open calculator", func() bool {
		s := l.vm.Peek().ExtensionSheet
		return s != nil && s.Page == "query" && s.Result.Session != ""
	})
	tt.Frame()
	if yes, _ := tt.TextInputActive(); !yes {
		t.Fatal("could not focus")
	}
	focus := focusedAccessID(tt)
	wait := func(query, answer string) {
		t.Helper()
		waitForCond(t, tt, "calculator result for "+query, func() bool {
			vm := l.vm.Peek()
			s := vm.ExtensionSheet
			return !vm.ExtensionBusy && s != nil && s.Page == "query" && s.Args["query"] == query && s.Result.Session != "" && (answer == "" || s.Result.Title == answer)
		})
		tt.Frame()
		if active, _ := tt.TextInputActive(); !active || focusedAccessID(tt) != focus {
			t.Fatal("query edit lost input focus", query)
		}
	}
	tt.Type("1")
	wait("1", "1")
	tt.Type("2")
	wait("12", "12")
	click("+")
	click("3")
	click("=")
	wait("15", "15")
	click("×")
	click("2")
	wait("(15)×2", "30")
	tt.Key(0, ui.KeyEnter)
	wait("30", "30")
	click("AC")
	tt.Type("99+1")
	click("=")
	click("AC")
	tt.Type("4")
	wait("4", "4")
	click("AC")
	click("√")
	click("9")
	click(")")
	wait("sqrt(9)", "3")
	click("x²")
	wait("sqrt(9)^2", "9")
	click("⌫")
	wait("sqrt(9)^", "")
	click("AC")
	click("sin")
	click("rad")
	click("3")
	click("0")
	wait("sin(rad(30))", "0.5")
	click("2 GiB → MiB")
	wait("2 GiB → MiB", "2048 MiB")
	tt.Type("3")
	wait("3 GiB → MiB", "3072 MiB")
	click("=")
	if l.extensionDraft.values["query"].Peek() != "3 GiB → MiB" {
		t.Fatal("lost conversion after =")
	}
	click(tr("calc.copy"))
	waitForCond(t, tt, "confirm copy", func() bool {
		s := l.vm.Peek().ExtensionSheet
		return s != nil && s.Page == "confirm_action" && s.Confirm.Text == "3072 MiB"
	})
	do(appcore.Action{Type: appcore.ActionCloseModal})
	do(appcore.Action{Type: appcore.ActionOpenSearch})
	do(appcore.Action{Type: appcore.ActionSetQuery, Query: "calc 7*8"})
	waitForCond(t, tt, "inline result", func() bool {
		vm := l.vm.Peek()
		return vm.Modal == appcore.ModalNone && len(vm.CommandResults) == 1 && vm.CommandResults[0].DisplayName == "56"
	})
	l.searchInput.Focus()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	waitForCond(t, tt, "calculator from search", func() bool {
		s := l.vm.Peek().ExtensionSheet
		return s != nil && s.Page == "query" && s.Result.Title == "56"
	})
	tt.Frame()
	focus = focusedAccessID(tt)
	click("AC")
	tt.Type("2")
	tt.Type("3")
	wait("23", "23")
}
