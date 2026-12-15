package mygoui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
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
