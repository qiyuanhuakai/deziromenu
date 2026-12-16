package mygoui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestExplicitSnippetTextButton(t *testing.T) {
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 960, 725)
	t.Cleanup(tt.Close)
	do := func(a appcore.Action) {
		t.Helper()
		if e := core.DispatchSync(a); e != nil {
			t.Fatal(e)
		}
	}
	wait := func(check func() bool) {
		t.Helper()
		for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
			tt.Frame()
			if check() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("dialog state did not update", core.Snapshot().LibrarySheet)
	}
	do(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	do(appcore.Action{Type: appcore.ActionOpenSearch})
	do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "new_snippet"})
	e := core.Snapshot().LibrarySheet.Entry
	e.Title = "自定义片段"
	do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "save", Entry: e, Body: "测试关键词 {clipboard}"})
	visible := func() bool { _, ok := tt.Find(e.Title); return ok }
	wait(func() bool { return l.libraryDraft != nil && l.libraryDraft.page == "list" && visible() })
	l.libraryDraft.filter.Set("关键词")
	wait(func() bool { return !visible() })
	if core.Snapshot().LibrarySheet.BodySearch != nil {
		t.Fatal("implicit search")
	}
	if err := tt.Click(i18n.T(core.Snapshot().ActiveLocale, "tpl.searchBodies")); err != nil {
		t.Fatal(err)
	}
	wait(visible)
	s := core.Snapshot().LibrarySheet
	if !s.BodySearch.For("关键词") || s.Body != "" || s.Preview != "" || s.Entry.Kind == library.Snippet {
		t.Fatal("unexpected body or expansion")
	}
	l.libraryDraft.filter.Set("其他")
	wait(func() bool { return !visible() })
	do(appcore.Action{Type: appcore.ActionPanelHidden})
	if core.Snapshot().LibrarySheet != nil {
		t.Fatal("retained filter data after hiding")
	}
}

func TestNumberedSnippetEditor(t *testing.T) {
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
	wait := func(page string) {
		t.Helper()
		waitForCond(t, tt, page, func() bool {
			vm := l.vm.Peek()
			return !vm.TemplateBusy && !vm.LibraryBusy && l.libraryDraft != nil && l.libraryDraft.page == page && vm.LibrarySheet != nil && vm.LibrarySheet.Page == page
		})
		tt.Frame()
	}
	click := func(key string) {
		t.Helper()
		txt := i18n.T(l.vm.Peek().ActiveLocale, key)
		tt.Frame()
		if err := tt.Click(txt); err != nil {
			t.Fatal(key, err)
		}
		tt.Frame()
	}
	do(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	do(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	do(appcore.Action{Type: appcore.ActionOpenSearch})
	do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "new_snippet"})
	wait("edit")
	click("tpl.sampleCode")
	if !library.NumberedSnippet(l.libraryDraft.template.body.Peek()) {
		t.Fatal("no code template")
	}
	click("tpl.samplePreview")
	if !l.libraryDraft.template.preview.Peek() {
		t.Fatal("sample preview missing")
	}
	click("modal.save")
	wait("list")
	e := l.vm.Peek().Library.Entries[0]
	do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "run", Entry: e})
	wait("invoke")
	values := l.libraryDraft.template.values
	if values["slot1"].Peek() != "greet" || values["slot3"].Peek() != "show" {
		t.Fatal("defaults not loaded")
	}
	tt.Type("test")
	values["slot2"].Set("value")
	values["slot3"].Set("log")
	click("tpl.expand")
	wait("resolved")
	if got := l.vm.Peek().LibrarySheet.Preview; got != "function test(value) {\n  return log(value)\n}" {
		t.Fatalf("expansion %q", got)
	}
	click("tpl.editArgs")
	wait("invoke")
	if l.libraryDraft.template.values["slot2"].Peek() != "value" || l.libraryDraft.template.values["slot3"].Peek() != "log" {
		t.Fatal("edits lost on return")
	}
}

func TestSnippetInsertionAndSafeExample(t *testing.T) {
	core, l, tt := organizeFixture(t)
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "new_snippet"}); err != nil {
		t.Fatal(err)
	}
	waitForCond(t, tt, "editor", func() bool { return l.libraryDraft != nil && l.libraryDraft.page == "edit" })
	tt.Frame()
	d := l.libraryDraft.template
	loc := i18n.New(model.LangZhCN, "")
	click := func(k string) {
		t.Helper()
		if err := tt.Click(loc.T(k)); err != nil {
			t.Fatal(k, err)
		}
		tt.Frame()
	}
	click("tpl.field")
	tt.Type("customer")
	tt.Frame()
	if got := d.body.Peek(); got != "{arg:customer}" {
		t.Fatalf("selection did not follow inserted placeholder: %q", got)
	}
	tt.Key(0, ui.KeyEnd)
	click("tpl.clip")
	if got := d.body.Peek(); got != "{arg:customer}{clipboard}" {
		t.Fatalf("clipboard token inserted in wrong place: %q", got)
	}
	const sample = "{arg:customer|trim} {clipboard|upper} {cursor}"
	example, ok := snippetExample(sample, "", loc)
	if !ok || example != "‹customer› ‹剪贴板› " {
		t.Fatal(example, ok)
	}
	e := library.Entry{Kind: library.Snippet}
	if err := e.PrepareTemplate(sample); err != nil || templateArgSpec(e, sample) != "" {
		t.Fatal("stale automatic arg", err)
	}
	e.Args[0].Sensitive = true
	if got := templateArgSpec(e, sample); got != "!customer" {
		t.Fatal("lost private field", got)
	}
}
