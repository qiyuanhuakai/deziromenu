package mygoui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func viewerShowing(tt *ui.Tester) bool {
	for _, node := range tt.Access().Nodes {
		if node.Label == "全预览" && node.Role == ui.RoleDialog {
			return true
		}
	}
	return false
}

func TestLaunchpadKeyboardViewer(t *testing.T) {
	core, l, tt := organizeFixture(t)
	l.NotifyShown()
	waitForCond(t, tt, "focus launchpad", func() bool { return tt.Focused(i18n.T(model.LangZhCN, "launchpad.search")) })
	vm := l.vm.Peek
	first, second := vm().Launchpad.GridItems[0].Key(), vm().Launchpad.GridItems[1].Key()
	tt.KeyPress(0, ui.KeyRight)
	waitForCond(t, tt, "right selects second app", func() bool { return l.lpCursor.Peek() == second })
	tt.KeyPress(0, ui.KeySpace)
	waitForCond(t, tt, "app preview", func() bool { return vm().Preview != nil && vm().Preview.Target == second && viewerShowing(tt) })
	if vm().Launchpad.FilterQuery != "" || l.lpFilterText.Peek() != "" || vm().Preview.Item.Kind != model.ItemKindApp {
		t.Fatal("preview typed into filter", vm().Preview)
	}
	if err := tt.Click("上一项"); err != nil {
		t.Fatal(err)
	}
	waitForCond(t, tt, "previous app", func() bool { return vm().Preview != nil && vm().Preview.Target == first })
	if err := tt.Click("下一项"); err != nil {
		t.Fatal(err)
	}
	waitForCond(t, tt, "next app", func() bool { return vm().Preview != nil && vm().Preview.Target == second })
	tt.KeyPress(0, ui.KeyLeft)
	waitForCond(t, tt, "left updates preview", func() bool { return vm().Preview != nil && vm().Preview.Target == first && viewerShowing(tt) })
	tt.KeyPress(0, ui.KeySpace)
	waitForCond(t, tt, "preview closed", func() bool { return vm().Preview == nil && !viewerShowing(tt) && l.lpCursor.Peek() == first })
	if core.Desktop().(*stubDesktop).launches.Load() != 0 {
		t.Fatal("browsing launched an app")
	}
	tt.KeyPress(0, ui.KeyEnter)
	waitForCond(t, tt, "enter starts selected", func() bool { return core.Desktop().(*stubDesktop).launches.Load() == 1 })
}

func TestFolderKeyboardViewer(t *testing.T) {
	core, l, tt := organizeFixture(t)
	l.NotifyShown()
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionCreateLaunchpadFolder, TargetAppID: "app-vscode", DraggedAppID: "app-notepad", Name: "Tools"}); err != nil {
		t.Fatal(err)
	}
	waitForText(t, tt, "拖到此处移出文件夹")
	vm := l.vm.Peek
	f := vm().Launchpad.Folders[0]
	tt.KeyPress(0, ui.KeyRight)
	waitForCond(t, tt, "next child", func() bool { return l.lpCursor.Peek() == f.Apps[1].SearchItem.ResultID })
	tt.KeyPress(0, ui.KeySpace)
	waitForCond(t, tt, "child preview", func() bool {
		return viewerShowing(tt) && vm().Preview != nil && vm().Preview.Target == f.Apps[1].SearchItem.ResultID
	})
	tt.KeyPress(0, ui.KeyEscape)
	waitForCond(t, tt, "still in folder", func() bool { return vm().Preview == nil && vm().Launchpad.OpenFolderID == f.Folder.ID })
	tt.KeyPress(0, ui.KeyEscape)
	waitForCond(t, tt, "parent selected", func() bool { return vm().Launchpad.OpenFolderID == "" && l.lpCursor.Peek() == "folder:"+f.Folder.ID })
	tt.KeyPress(0, ui.KeySpace)
	waitForCond(t, tt, "folder preview", func() bool { return viewerShowing(tt) && vm().Preview != nil && len(vm().Preview.Members) == 2 })
	tt.KeyPress(0, ui.KeySpace)
	waitForCond(t, tt, "close folder preview", func() bool { return vm().Preview == nil && !viewerShowing(tt) })
	tt.KeyPress(0, ui.KeyEnter)
	waitForText(t, tt, "拖到此处移出文件夹")
	if core.Desktop().(*stubDesktop).launches.Load() != 0 {
		t.Fatal("unexpected app launch")
	}
}

func TestSearchKeyboardViewer(t *testing.T) {
	core, l, tt := organizeFixture(t)
	l.NotifyShown()
	for _, a := range []appcore.Action{{Type: appcore.ActionOpenSearch}, {Type: appcore.ActionSetScope, Scope: model.ScopeApps}} {
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	vm := l.vm.Peek
	waitForCond(t, tt, "focus search", func() bool {
		return vm().Surface == model.SurfaceSearch && tt.Focused(i18n.T(model.LangZhCN, "search.placeholder"))
	})
	tt.Type("o")
	waitForCond(t, tt, "query matches both apps", func() bool { return len(vm().FlatResults) >= 2 && vm().RawQuery == "o" })
	tt.KeyPress(0, ui.KeyLeft)
	tt.Frame()
	if a, b := l.searchInput.TextSelection(); a != 0 || b != 0 || l.searchBrowsing {
		t.Fatalf("lost caret %d %d", a, b)
	}
	tt.KeyPress(0, ui.KeyRight)
	tt.Frame()
	if a, b := l.searchInput.TextSelection(); a != 1 || b != 1 {
		t.Fatal("right did not move caret")
	}
	first, second := vm().FlatResults[0].ResultID, vm().FlatResults[1].ResultID
	tt.KeyPress(0, ui.KeyDown)
	waitForCond(t, tt, "down", func() bool { return vm().SelectedResultID == second })
	tt.KeyPress(0, ui.KeySpace)
	waitForCond(t, tt, "search preview", func() bool { return vm().Preview != nil && vm().Preview.Target == second && viewerShowing(tt) })
	for i, k := range []ui.Key{ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown} {
		tt.KeyPress(0, k)
		want := []string{first, second}[i%2]
		waitForCond(t, tt, fmt.Sprint("switch preview ", k), func() bool { return vm().Preview != nil && vm().Preview.Target == want })
	}
	tt.KeyPress(0, ui.KeySpace)
	waitForCond(t, tt, "close search preview", func() bool {
		return vm().Preview == nil && !viewerShowing(tt) && tt.Focused(i18n.T(model.LangZhCN, "search.placeholder"))
	})
	tt.Type("ne two")
	waitForCond(t, tt, "multi-word query", func() bool { return vm().RawQuery == "one two" })
	if core.Desktop().(*stubDesktop).launches.Load() != 0 {
		t.Fatal("navigation executed selection")
	}
}

func TestFavoriteKeyboardViewer(t *testing.T) {
	core, l, tt := organizeFixture(t)
	do := func(a appcore.Action) {
		t.Helper()
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "new_snippet"})
		e := core.Snapshot().LibrarySheet.Entry
		e.Title = fmt.Sprintf("Snippet %d", i)
		e.Sensitive = i == 1
		do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "save", Entry: e, Body: "unchanged {clipboard}"})
		waitForCond(t, tt, "show favorites", func() bool {
			return l.libraryList != nil && l.vm.Peek().Modal == appcore.ModalNone && len(l.vm.Peek().Library.Entries) == i+1
		})
	}
	f, vm := l.libraryList, l.vm.Peek
	tt.KeyPress(ui.Ctrl, ui.KeyL)
	waitForCond(t, tt, "filter field", func() bool { return tt.Focused(i18n.T(model.LangZhCN, "lib.filter")) })
	rows := ui.Untrack(f.filtered.Get).rows
	for i, e := range rows {
		if i == 0 {
			tt.KeyPress(0, ui.KeyHome)
			tt.KeyPress(0, ui.KeyUp)
			tt.KeyPress(0, ui.KeySpace)
		} else {
			tt.KeyPress(0, ui.KeyDown)
		}
		waitForCond(t, tt, e.Title, func() bool {
			v := vm().Preview
			if v == nil || v.EntryID != e.ID || !viewerShowing(tt) {
				return false
			}
			if e.Private() {
				return v.Private && v.Data == nil && tt.HasText("私密项目不显示内容")
			}
			return v.Data != nil && v.Data.Text == "unchanged {clipboard}"
		})
	}
	tt.KeyPress(0, ui.KeySpace)
	waitForCond(t, tt, "return to selected favorite", func() bool { return vm().Preview == nil && f.selected.Peek() == rows[1].ID })
}

func TestPreviewImageToolbar(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 50, 32))
	v := &appcore.PreviewPanel{Target: "fixture", Path: "picture.png", Native: true, Item: model.SearchItem{Kind: model.ItemKindFile, DisplayName: "picture.png"}, Data: &worker.Preview{Kind: "image", Width: 50, Height: 32, Image: im.Pix, OriginalWidth: 50, OriginalHeight: 32}}
	l := &LauncherUI{previewSig: ui.NewSignal(v), vm: ui.NewSignal(&appcore.ViewModel{Preview: v})}
	uk, _, mat := BuildDeziroKit(DefaultAppearancePrefs(), false)
	tt := ui.NewTester(func() {
		c := ui.Current()
		uk.Apply(c)
		l.previewViewer(c, uk, mat, DeriveSemanticColors(mat.Dark, c.Theme()), i18n.New(model.LangZhCN, ""))
	}, 920, 640)
	t.Cleanup(tt.Close)
	tt.Frame()
	if !viewerShowing(tt) {
		t.Fatal("preview closed unexpectedly")
	}
	for _, key := range []string{"prv.zoomIn", "prv.zoomOut", "prv.fit"} {
		if err := tt.Click(i18n.T(model.LangZhCN, key)); err != nil {
			t.Fatal(key, err)
		}
		tt.Frame()
	}
}

func TestFavoriteFilterMatchesGroupsAndIdentity(t *testing.T) {
	lib := &library.Catalog{}
	for n := 0; n < 108; n++ {
		lib.Entries = append(lib.Entries, library.Entry{ID: fmt.Sprint(n), Kind: library.File, Pinned: n%3 == 0, Title: fmt.Sprintf("File %04d", n)})
	}
	if v := filteredFavorites(favoriteSource{catalog: lib}, "pinned", "  fILE "); len(v.rows) != 36 || v.index("105") != 35 || favoriteCounts(lib)["paths"] != 108 {
		t.Fatal("filtered list lost a page")
	}
}

func TestGridNavigationAcrossSpansAndPages(t *testing.T) {
	app := func(id string, page, x, y int) appcore.LaunchpadGridItem {
		return appcore.LaunchpadGridItem{Page: page, Column: x, Row: y, App: &appcore.AppItemView{Entry: model.AppEntry{AppID: id}}}
	}
	g := []appcore.LaunchpadGridItem{
		app("a", 0, 0, 0),
		{Column: 1, ColumnSpan: 2, RowSpan: 2, Folder: &appcore.LaunchpadFolderView{Folder: model.LaunchpadFolder{ID: "box"}}},
		app("b", 0, 3, 0), app("c", 0, 0, 1), app("d", 0, 3, 1),
		app("e", 1, 0, 0), app("f", 1, 1, 0),
	}
	lp := appcore.LaunchpadViewModel{Columns: 4, Rows: 2, TotalPages: 2, GridItems: g[:5], AllGridItems: g}
	for _, step := range []struct {
		from string
		key  ui.Key
		page int
		to   string
	}{
		{"app:a", ui.KeyRight, 0, "folder:box"},
		{"app:d", ui.KeyLeft, 0, "folder:box"},
		{"folder:box", ui.KeyRight, 0, "app:b"},
		{"app:a", ui.KeyDown, 0, "app:c"},
		{"app:d", ui.KeyUp, 0, "app:b"},
		{"app:d", ui.KeyRight, 1, "app:e"},
		{"app:d", ui.KeyDown, 1, "app:f"},
		{"app:a", ui.KeyLeft, 0, "app:a"},
		{"app:d", ui.KeyPageDown, 1, "app:f"},
	} {
		page, id := gridTarget(lp, step.from, step.key, 920)
		if page != step.page || id != step.to {
			t.Fatalf("%s %v => %d %q", step.from, step.key, page, id)
		}
	}
	if steps := gridSteps(lp, "app:b", 920); steps != (previewSteps{{"folder:box", 0}, {"app:c", 0}}) {
		t.Fatal("toolbar skipped the next row", steps)
	}
	if steps := gridSteps(lp, "app:d", 920); steps != (previewSteps{{"app:c", 0}, {"app:e", 1}}) {
		t.Fatal("toolbar skipped the next page", steps)
	}
	if steps := gridSteps(lp, "app:a", 920); steps[0].id != "" {
		t.Fatal("previous active on first app", steps)
	}
	lp.Page, lp.GridItems = 1, g[5:]
	if steps := gridSteps(lp, "app:f", 920); steps[1].id != "" {
		t.Fatal("next active on last app", steps)
	}
	if page, id := gridTarget(lp, "app:e", ui.KeyLeft, 920); page != 0 || id != "app:b" {
		t.Fatal(page, id)
	}
	if page, id := gridTarget(lp, "app:f", ui.KeyRight, 920); page != 1 || id != "app:f" {
		t.Fatal(page, id)
	}
}

func TestViewerTextInputAndIME(t *testing.T) {
	for _, search := range []bool{false, true} {
		t.Run(fmt.Sprint("search_", search), func(t *testing.T) {
			core, l, tt := organizeFixture(t)
			l.NotifyShown()
			vm := l.vm.Peek
			field, text := "launchpad.search", l.lpFilterText
			if search {
				for _, a := range []appcore.Action{{Type: appcore.ActionOpenSearch}, {Type: appcore.ActionSetScope, Scope: model.ScopeApps}} {
					if err := core.DispatchSync(a); err != nil {
						t.Fatal(err)
					}
				}
				field, text = "search.placeholder", l.queryText
			}
			focused := func() bool { return tt.Focused(i18n.T(model.LangZhCN, field)) }
			waitForCond(t, tt, "focus", func() bool { return focused() })
			tt.Compose("ni", 2)
			tt.KeyPress(0, ui.KeySpace)
			tt.KeyPress(0, ui.KeyDown)
			tt.Frame()
			if !l.composing.Load() || vm().Preview != nil || text.Peek() != "" || l.lpCursor.Peek() != "" || l.searchBrowsing {
				t.Fatal("IME key reached the viewer")
			}
			tt.Compose("", 0)
			waitForCond(t, tt, "composing done", func() bool { return !l.composing.Load() })
			if search {
				tt.Type("o")
				waitForCond(t, tt, "query ready", func() bool { return vm().RawQuery == "o" && len(vm().FlatResults) >= 2 })
			}
			old := text.Peek()
			tt.KeyPress(0, ui.KeyDown)
			tt.Type(" ") // GTK can send a commit without a KeyPressed event.
			waitForCond(t, tt, "text commit opens viewer", func() bool { return viewerShowing(tt) && vm().Preview != nil })
			if text.Peek() != old {
				t.Fatal("extra space", text.Peek())
			}
			tt.KeyPress(0, ui.KeySpace)
			waitForCond(t, tt, "focus restored", func() bool { return !viewerShowing(tt) && vm().Preview == nil && focused() })
			tt.Type("q")
			waitForCond(t, tt, "editor still accepts text", func() bool { return text.Peek() == old+"q" })
			tt.Type(" ")
			tt.Type("z")
			waitForCond(t, tt, "literal space in query", func() bool {
				return text.Peek() == old+"q z" && vm().Preview == nil &&
					(search && vm().RawQuery == text.Peek() || !search && vm().Launchpad.FilterQuery == text.Peek())
			})
		})
	}
}

func TestViewerPagesPreserveUnicodeAndLogicalLines(t *testing.T) {
	text := strings.Repeat("一", 8000) + "\r\nsecond\n" + strings.Repeat("third\r", 100)
	pages := previewPages(text, true)
	for _, page := range pages {
		if !utf8.ValidString(page) || len(page) > 4110 {
			t.Fatal("invalid or oversize text page", len(page))
		}
	}
	view := strings.Join(pages, "")
	if !strings.HasPrefix(view, "1   "+strings.Repeat("一", 8000)+"\n2   second\n") || !strings.HasSuffix(view, "102   third\n") {
		t.Fatal("line numbers did not match logical lines")
	}
}
