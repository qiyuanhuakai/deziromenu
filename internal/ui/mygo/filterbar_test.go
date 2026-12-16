package mygoui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestSearchFilterBarSortHideRestore(t *testing.T) {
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
	do(appcore.Action{Type: appcore.ActionSetQuery, Query: "documents"})
	waitForCond(t, tt, "files", func() bool { return l.vm.Peek().Scope == model.ScopeFiles && l.vm.Peek().RawQuery == "documents" })
	l.filtersExpanded.Set(true)
	loc := i18n.Localizer{Locale: l.vm.Peek().ActiveLocale}
	click := func(s string) {
		t.Helper()
		waitForCond(t, tt, s, func() bool { _, ok := tt.Find(s); return ok })
		if e := tt.Click(s); e != nil {
			t.Fatal(s, e)
		}
		tt.Frame()
	}
	for _, order := range []model.SortOrder{model.SortNameAsc, model.SortSizeDesc, model.SortModifiedDesc, model.SortModifiedAsc, model.SortSizeAsc, model.SortRelevance, model.SortNameDesc} {
		click(loc.T("filter.sort") + " · " + SortOrderLabelLoc(loc, l.vm.Peek().Sort))
		click(SortOrderLabelLoc(loc, order))
		waitForCond(t, tt, string(order), func() bool { return l.vm.Peek().Sort == order })
	}
	click(loc.T("filter.kind.folder"))
	waitForCond(t, tt, "folder", func() bool { return len(l.vm.Peek().FilterChips.Kinds) > 0 })
	click(loc.T("type.image"))
	waitForCond(t, tt, "file type clears folder", func() bool { return len(l.vm.Peek().FilterChips.Kinds) == 0 && len(l.vm.Peek().FilterChips.Types) == 1 })
	ast, err := query.Parse("type:document ext:md,mdwn size:>2mib modified:3d")
	if err != nil {
		t.Fatal(err)
	}
	do(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: ast.Filters})
	click(loc.T("filter.manage"))
	click(loc.T("filter.hideAll"))
	waitForCond(t, tt, "hide all", func() bool { return !l.vm.Peek().FilterVisible("type-document") })
	do(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
	l.filtersExpanded.Set(true)
	waitForText(t, tt, "ext:md,mdwn ×")
	if _, ok := tt.Find(loc.T("type.image")); ok {
		t.Fatal("hidden control remained")
	}
	for _, s := range []string{"ext:md,mdwn", "size:>2mib", "modified:3d", loc.T("type.document"), SortOrderLabelLoc(loc, model.SortNameDesc)} {
		click(s + " ×")
		waitForCond(t, tt, "remove "+s, func() bool { _, found := tt.Find(s + " ×"); return !found })
	}
	vm := core.Snapshot()
	if !vm.FilterChips.IsEmpty() || vm.Sort != model.SortRelevance || vm.RawQuery != "documents" {
		t.Fatal(vm.FilterChips, vm.Sort, vm.RawQuery)
	}
	for _, key := range []string{loc.T("filter.manage"), loc.T("search.filters") + " ▴", loc.T("search.filters") + " ▾"} {
		if _, ok := tt.Find(key); ok {
			t.Fatal("empty filter row or toggle remained", key)
		}
	}
	// Reopen the settings tab with no in-search management control.
	do(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	click(loc.T("filter.reset"))
	waitForCond(t, tt, "restore", func() bool { return l.vm.Peek().FilterVisible("sort") })
	do(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
	do(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeContent})
	do(appcore.Action{Type: appcore.ActionSetQuery, Query: ""})
	waitForCond(t, tt, "content", func() bool { return l.vm.Peek().Scope == model.ScopeContent && l.vm.Peek().RawQuery == "" })
	if !l.filtersExpanded.Peek() {
		click(loc.T("search.filters") + " ▾")
	}
	click(loc.T("type.document"))
	waitForText(t, tt, loc.T("filter.contentTerm"))
	if core.Snapshot().SearchInProgress {
		t.Fatal("ran a filter-only content search")
	}
	do(appcore.Action{Type: appcore.ActionSetSort, Sort: model.SortSizeAsc})
	do(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	vm = core.Snapshot()
	if !vm.FilterChips.IsEmpty() || vm.Sort != model.SortRelevance {
		t.Fatal("app scope kept incompatible filters or order")
	}
}
