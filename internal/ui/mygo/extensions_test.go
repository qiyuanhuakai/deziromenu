package mygoui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/tests/workertest"
)

func TestExtensionEditorAndNavigation(t *testing.T) {
	core := newCoreWithWorker(t, workertest.Build(t))
	example, err := filepath.Abs("../../../docs/plugin-sdk/examples/projects")
	if err != nil {
		t.Fatal(err)
	}
	draftPath := filepath.Join(t.TempDir(), "编辑.lua")
	l := NewLauncherUI(core, HostHooks{SaveFile: func(string, string) (string, bool) { return draftPath, true }, PickFile: func(string) (string, bool) { return draftPath, true }, PickDirectory: func(string) (string, bool) { return example, true }})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	for _, a := range []appcore.Action{{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}}, {Type: appcore.ActionOpenSearch}, {Type: appcore.ActionExtension}} {
		if e := core.DispatchSync(a); e != nil {
			t.Fatal(e)
		}
	}
	wait := func(page string, pred func(*appcore.ExtensionSheet) bool) {
		t.Helper()
		deadline := time.Now().Add(7 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			vm := l.vm.Peek()
			if s := vm.ExtensionSheet; s != nil && s.Page == page && !vm.ExtensionBusy && (pred == nil || pred(s)) {
				tt.Frame()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		if s := core.Snapshot().ExtensionSheet; s != nil {
			t.Fatalf("expected %s got %s note=%q err=%q", page, s.Page, s.Note, s.Error)
		}
		t.Fatalf("expected %s was closed", page)
	}
	click := func(k string) {
		t.Helper()
		label := i18n.T(core.Snapshot().ActiveLocale, k)
		if e := tt.Click(label); e != nil {
			t.Fatalf("click %q: %v", label, e)
		}
		tt.Frame()
	}
	wait("list", nil)
	click("ext.new")
	wait("edit", nil)
	click("ext.details")
	tt.Frame()
	if l.extensionDraft.tab.Peek() != 1 {
		t.Fatal("details tab")
	}
	l.extensionDraft.script.name.Set("演示项目")
	click("ext.externalEdit")
	click("ext.saveCopy")
	wait("edit", func(s *appcore.ExtensionSheet) bool { return s.Note == "ext.written" })
	if data, e := os.ReadFile(draftPath); e != nil || string(data) != l.extensionDraft.script.source.Peek() {
		t.Fatal("did not export current draft", e)
	}
	click("ext.saveCopy")
	wait("edit", func(s *appcore.ExtensionSheet) bool { return s.Note == "ext.writeFailed" })
	const updated = `local m=require("deziromenu")
 function run(args)
 if m.context().action_id=="go" then return m.result.detail(m.context().item_id) end
 return m.result.list{items={{id="one",title="第一项",actions={{id="go",title="Go"}}},{id="two",title="第二项",actions={{id="go",title="Go"}}}}}
 end`
	if err := os.WriteFile(draftPath, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	click("ext.reload")
	wait("edit", func(s *appcore.ExtensionSheet) bool { return s.Note == "ext.loaded" })
	if l.extensionDraft.script.source.Peek() != updated || l.extensionDraft.script.name.Peek() != "演示项目" || len(core.Snapshot().Extensions.Public()) != 0 {
		t.Fatal("lost external draft, changed metadata or executed it")
	}
	click("ext.check")
	wait("edit", func(s *appcore.ExtensionSheet) bool { return s.Note == "ext.valid" })
	click("ext.test")
	wait("edit", func(s *appcore.ExtensionSheet) bool { return s.Note == "ext.tested" && len(s.Result.Items) == 2 })
	click("modal.save")
	wait("manage", nil)
	if core.Snapshot().ExtensionSheet.Plugin.Manifest.Name != "演示项目" {
		t.Fatal("lost draft")
	}
	click("lib.enable")
	wait("manage", func(s *appcore.ExtensionSheet) bool { return s.Plugin.Enabled })
	click("ext.shortcut")
	wait("shortcut", nil)
	l.extensionDraft.path.Set("Alt+Ctrl+7")
	click("modal.save")
	wait("manage", func(s *appcore.ExtensionSheet) bool {
		return len(s.Plugin.Shortcuts) == 1 && s.Plugin.Shortcuts[0].Combo == "Ctrl+Alt+7"
	})
	click("ext.run")
	wait("invoke", nil)
	// Select the parameter field by traversing focus just like the user.
	for range 12 {
		if active, disabled := tt.TextInputActive(); active && !disabled {
			break
		}
		tt.KeyPress(0, ui.KeyTab)
		tt.KeyRelease(0, ui.KeyTab)
	}
	if active, disabled := tt.TextInputActive(); !active || disabled {
		t.Fatal("cannot focus the command argument")
	}
	tt.Compose("zhong", 5)
	if _, active := tt.TextInputState().Client.MarkedRange(); !active {
		t.Fatal("no IME composition in focused parameter")
	}
	// Tester.Key passes through the platform IME filter. KeyPress alone
	// bypasses that filter and is appropriate only for raw shortcut tests.
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	if s := core.Snapshot(); s.ExtensionBusy || s.ExtensionSheet == nil || s.ExtensionSheet.Page != "invoke" || l.extensionDraft.values["text"].Peek() != "" {
		t.Fatal("submitted unfinished composition")
	}
	tt.Type("中")
	tt.Frame()
	if got := l.extensionDraft.values["text"].Peek(); got != "中" {
		t.Fatalf("committed text %q", got)
	}
	previous := core.Snapshot()
	tt.KeyPress(ui.Ctrl|ui.Shift, ui.KeyTab)
	tt.KeyRelease(ui.Ctrl|ui.Shift, ui.KeyTab)
	tt.KeyPress(0, ui.KeyPageDown)
	tt.KeyRelease(0, ui.KeyPageDown)
	if e := core.DispatchSync(appcore.Action{Type: appcore.ActionPanelShown}); e != nil {
		t.Fatal(e)
	}
	if s := core.Snapshot(); s.Scope != previous.Scope || s.SelectedResultID != previous.SelectedResultID || s.Modal != appcore.ModalExtensions {
		t.Fatalf("form changed background selection or scope: %s -> %s", previous.Scope, s.Scope)
	}
	tt.KeyPress(0, ui.KeyTab)
	tt.Frame()
	if core.Snapshot().Surface != model.SurfaceSearch {
		t.Fatal("tab escaped modal")
	}
	click("ext.run")
	wait("result", func(s *appcore.ExtensionSheet) bool { return s.Result.Type == "list" })
	tt.KeyPress(0, ui.KeyDown)
	tt.Frame()
	if l.extensionDraft.offset.Peek() != 1 {
		t.Fatal("selection did not move")
	}
	tt.KeyPress(0, ui.KeyEnter)
	wait("result", func(s *appcore.ExtensionSheet) bool { return s.Result.Text == "two" })
	tt.KeyPress(0, ui.KeyEscape)
	wait("result", func(s *appcore.ExtensionSheet) bool { return s.Result.Type == "list" })
	tt.KeyPress(0, ui.KeyEscape)
	wait("invoke", nil)
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: "list"}}); err != nil {
		t.Fatal(err)
	}
	wait("list", nil)
	click("ext.directory")
	wait("review", func(s *appcore.ExtensionSheet) bool { return s.Plugin.Manifest.ID == "example.projects" })
	click("ext.install")
	wait("manage", func(s *appcore.ExtensionSheet) bool { return !s.Plugin.Enabled })
	click("lib.enable")
	wait("manage", func(s *appcore.ExtensionSheet) bool { return s.Plugin.Enabled })
	click("ext.run")
	wait("query", func(s *appcore.ExtensionSheet) bool { return s.Result.Session != "" })
	before := core.Snapshot().ExtensionSheet.Result.Session
	for _, term := range []string{"old", "test", "中文"} {
		l.extensionDraft.values["query"].Set(term)
		tt.Frame()
	}
	wait("query", func(s *appcore.ExtensionSheet) bool {
		return s.Result.Session != "" && s.Result.Session != before && s.Args["query"] == "中文"
	})
	tt.KeyPress(0, ui.KeyEscape)
	wait("manage", nil)
}

func TestPluginGuideAndBuiltinsThroughControls(t *testing.T) {
	dir := t.TempDir()
	core := newCoreWithWorker(t, workertest.Build(t))
	l := NewLauncherUI(core, HostHooks{PickDirectory: func(string) (string, bool) { return dir, true }})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	for _, a := range []appcore.Action{{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}}, {Type: appcore.ActionOpenSearch}, {Type: appcore.ActionCommandMode}} {
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	tr := func(k string) string { return i18n.T(core.Snapshot().ActiveLocale, k) }
	click := func(k string) {
		t.Helper()
		if e := tt.Click(tr(k)); e != nil {
			t.Fatalf("click %s: %v", k, e)
		}
		tt.Frame()
	}
	wait := func(page string) *appcore.ExtensionSheet {
		t.Helper()
		waitForCond(t, tt, page, func() bool {
			s := l.vm.Peek()
			if s.ExtensionSheet != nil && !s.ExtensionBusy && s.ExtensionSheet.Error != "" {
				t.Fatalf("%s: %s", s.ExtensionSheet.Page, s.ExtensionSheet.Error)
			}
			return !s.ExtensionBusy && s.ExtensionSheet != nil && s.ExtensionSheet.Page == page
		})
		tt.Frame()
		return l.vm.Peek().ExtensionSheet
	}
	waitForCond(t, tt, "command page", func() bool { return l.vm.Peek().CommandPage })
	click("guide.title")
	wait("guide")
	click("guide.plugin")
	click("guide.create")
	project := wait("project")
	if filepath.Dir(project.ProjectPath) != dir || len(core.Snapshot().Extensions.Items) != 0 {
		t.Fatal("created outside chosen parent or auto-installed")
	}
	click("guide.review")
	s := wait("review")
	if s.Plugin.Manifest.Name != "Hello Deziro" || s.Plugin.Dev || len(s.Plugin.Manifest.Permissions) != 0 {
		t.Fatal("unexpected project review")
	}
	click("ext.install")
	s = wait("manage")
	if s.Plugin.Enabled || len(s.Plugin.Grants) != 0 {
		t.Fatal("auto-enabled")
	}
	click("lib.enable")
	waitForCond(t, tt, "explicitly enabled", func() bool { return l.vm.Peek().ExtensionSheet.Plugin.Enabled })
	click("nav.close")
	waitForCond(t, tt, "commands after close", func() bool { return l.vm.Peek().Modal == appcore.ModalNone })
	click("ext.title")
	waitForCond(t, tt, "plugin settings", func() bool {
		return l.vm.Peek().ActiveView == appcore.ViewSettings && l.settingsTab.Peek() == "plugins"
	})
	tt.Frame()
	click("builtin.inspect")
	s = wait("review")
	if s.Plugin.Source != "builtin:calculator" {
		t.Fatal(s.Plugin.Source)
	}
	click("ext.source")
	s = wait("source")
	if len(s.Sources.Names()) < 4 {
		t.Fatal("modules missing")
	}
	click("ext.copy")
	s = wait("workspace")
	if !s.Plugin.Project || !s.Plugin.User || s.Plugin.Enabled || s.Plugin.Manifest.ID == "example.calculator" {
		t.Fatal("invalid source copy")
	}
	d := l.extensionDraft.project
	d.files["main.lua"].Set(d.files["main.lua"].Peek() + "\n-- test\n")
	tt.Frame()
	editor := l.extensionDraft.inputs["code:main.lua"].(*ui.TextAreaElement)
	editor.SetTextSelection(4, 9)
	d.file.Set("plugin.toml")
	tt.Frame()
	d.file.Set("main.lua")
	tt.Frame()
	if x, y := l.extensionDraft.inputs["code:main.lua"].TextSelection(); x != 4 || y != 9 {
		t.Fatal("lost source selection", x, y)
	}
	click("script.args")
	tt.Frame()
	l.extensionDraft.values["query"].Set("2^5")
	click("ext.test")
	waitForCond(t, tt, "project trial", func() bool {
		s := l.vm.Peek().ExtensionSheet
		return s != nil && s.Trial != nil && s.Result.Title == "32"
	})
	if d.files["main.lua"].Peek() != s.Sources.Text("main.lua")+"\n-- test\n" {
		t.Fatal("lost unsaved source")
	}
	click("nav.back")
	wait("source")
	click("nav.back")
	wait("review")
	click("modal.cancel")
	wait("builtins")
	if len(core.Snapshot().Extensions.Items) != 1 {
		t.Fatal("installed on decline")
	}
	click("builtin.inspect")
	wait("review")
	click("ext.install")
	s = wait("manage")
	if s.Plugin.Enabled || len(s.Plugin.Grants) > 0 || s.Plugin.Manifest.ID != "example.calculator" {
		t.Fatal("unexpected built-in state")
	}
	click("nav.close")
	waitForCond(t, tt, "plugin settings", func() bool {
		return l.vm.Peek().Modal == appcore.ModalNone && l.vm.Peek().ActiveView == appcore.ViewSettings
	})
	tt.Frame()
	click("builtin.manage")
	s = wait("manage")
	if s.Plugin.Manifest.ID != "example.calculator" {
		t.Fatal(s.Plugin.Manifest.ID)
	}
	click("nav.back")
	wait("list")
}

func TestScriptCaretCompletion(t *testing.T) {
	for _, tc := range []struct {
		value   string
		pos, at int
		first   string
	}{
		{"中文  menu.res", 12, 4, "menu.result."},
		{"local answer=menu.context", 25, 13, "menu.context()"},
		{"☃ + ", 4, 4, "menu."},
		{"local unrelated", 15, 15, "menu."},
	} {
		at, hints := completions(tc.value, tc.pos)
		if at != tc.at || len(hints) == 0 || !strings.HasPrefix(hints[0], tc.first) {
			t.Errorf("%q caret %d: %d, %v", tc.value, tc.pos, at, hints)
		}
	}
}
