package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"reflect"
)

// Keep at most one in-memory return position, not a history of searches
// or copies of result pages. Request sequence numbers also change on IPC
// reconnection and cancellation and cannot identify the user's query.
type searchBookmark struct {
	raw, dir    string
	scope       model.SearchScope
	sort        model.SortOrder
	filters     model.QueryFilters
	path, fuzzy bool
	first       int
	id          string
}

func mainResults(vm *appcore.ViewModel) bool {
	return vm != nil && vm.Surface == model.SurfaceSearch && vm.ActiveView == appcore.ViewLauncher && !vm.CommandPage && !vm.FloatingSearch
}

func (b searchBookmark) matches(vm *appcore.ViewModel) bool {
	return b.raw == vm.RawQuery && b.scope == vm.Scope && b.dir == vm.Directory && b.sort == vm.Sort &&
		b.path == vm.IncludePathMatch && b.fuzzy == vm.EnableFuzzy && reflect.DeepEqual(b.filters, vm.FilterChips)
}

func queryPosition(vm *appcore.ViewModel) searchBookmark {
	return searchBookmark{raw: vm.RawQuery, dir: vm.Directory, scope: vm.Scope, sort: vm.Sort, filters: vm.FilterChips, path: vm.IncludePathMatch, fuzzy: vm.EnableFuzzy}
}

func (l *LauncherUI) prepareResultList(prev, next *appcore.ViewModel) {
	if next.Scope != l.lastQueryScope {
		l.filtersExpanded.Set(next.Scope == model.ScopeFiles || !next.FilterChips.IsEmpty())
		l.lastQueryScope = next.Scope
	}
	if prev == nil {
		return
	}
	changed := !queryPosition(prev).matches(next)
	if mainResults(prev) && (!mainResults(next) || !changed && len(next.FlatResults) == 0) && l.listState.List != nil {
		if first, _ := l.listState.List.Visible(); first >= 0 && first < len(prev.FlatResults) {
			b := queryPosition(prev)
			b.first, b.id = first, prev.FlatResults[first].ResultID
			l.searchBookmark = &b
		}
	}
	if mainResults(next) && l.searchBookmark != nil && !l.searchBookmark.matches(next) {
		l.searchBookmark = nil
	}
	if changed && (!mainResults(next) || l.searchBookmark == nil) {
		l.listState.Reset()
		l.lastSelectedResultID = ""
		l.keyboardScrollPending.Store(false)
	}
}

func (l *LauncherUI) restoreResultList(vm *appcore.ViewModel) {
	b := l.searchBookmark
	if b == nil || !mainResults(vm) || len(vm.FlatResults) == 0 {
		return
	}
	index := -1
	for i := range vm.FlatResults {
		if vm.FlatResults[i].ResultID == b.id {
			index = i
			break
		}
	}
	if index < 0 {
		if vm.SearchInProgress {
			return
		}
		index = min(b.first, len(vm.FlatResults)-1)
	}
	l.postUI(func() {
		current := l.vm.Peek()
		if l.searchBookmark != b || !mainResults(current) || l.listState.List == nil || !b.matches(current) {
			return
		}
		l.searchBookmark = nil
		if index < len(current.FlatResults) {
			l.listState.List.ScrollTo(index, style.Start)
		}
	})
}

// VirtualList asks for the item keys from layout, empty and paging
// callbacks. An immutable result array can answer all of them once.
func (l *LauncherUI) rowKeys(items []model.SearchItem) []any {
	if len(items) == 0 {
		l.resultKeys, l.firstResult = nil, nil
		return nil
	}
	if l.firstResult != &items[0] || len(l.resultKeys) != len(items) {
		l.firstResult = &items[0]
		l.resultKeys = make([]any, len(items))
		for i := range items {
			l.resultKeys[i] = items[i].ResultID
		}
	}
	return l.resultKeys
}

func iconSurfaceChanged(prev, next *appcore.ViewModel) bool {
	if prev == nil {
		return false
	}
	if prev.Surface != next.Surface || prev.ActiveView != next.ActiveView || prev.ResolvedTheme != next.ResolvedTheme {
		return true
	}
	if next.Surface == model.SurfaceLaunchpad {
		a, b := &prev.Launchpad, &next.Launchpad
		return a.Page != b.Page || a.FilterQuery != b.FilterQuery || a.OpenFolderID != b.OpenFolderID || a.Columns != b.Columns || a.Rows != b.Rows
	}
	return prev.QuerySequence != next.QuerySequence && !queryPosition(prev).matches(next)
}
