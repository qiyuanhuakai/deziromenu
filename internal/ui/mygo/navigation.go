package mygoui

import (
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func folderColumns(n, width int) int {
	columns := min(4, max(1, n))
	if width < 560 {
		columns = min(columns, 3)
	}
	return columns
}

// Use the actual packed cells, including both dimensions of large folders.
// Reflow may fill holes after a tall tile, so slice order alone is not
// visual order. The expanded folder uses the exact same columns as its view.
type gridCell struct {
	key        string
	x, y, w, h int
}

func gridCells(lp appcore.LaunchpadViewModel, page, width int) []gridCell {
	if lp.OpenFolderID != "" {
		for _, f := range lp.Folders {
			if f.Folder.ID != lp.OpenFolderID {
				continue
			}
			cols := folderColumns(len(f.Apps), width)
			cells := make([]gridCell, 0, len(f.Apps))
			for i, a := range f.Apps {
				cells = append(cells, gridCell{a.SearchItem.ResultID, i % cols, i / cols, 1, 1})
			}
			return cells
		}
		return nil
	}
	items := lp.GridItems
	if page != lp.Page {
		all := lp.AllGridItems
		start := sort.Search(len(all), func(i int) bool { return all[i].Page >= page })
		end := start
		for end < len(all) && all[end].Page == page {
			end++
		}
		items = all[start:end]
	}
	cells := make([]gridCell, 0, len(items))
	for _, g := range items {
		cells = append(cells, gridCell{g.Key(), g.Column, g.Row, max(1, g.ColumnSpan), max(1, g.RowSpan)})
	}
	return cells
}

func (cell gridCell) axis(vertical bool) (start, end, across, far int) {
	if vertical {
		return cell.y, cell.y + cell.h, cell.x, cell.x + cell.w
	}
	return cell.x, cell.x + cell.w, cell.y, cell.y + cell.h
}

func absDistance(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func closestCell(cells []gridCell, ref gridCell, key ui.Key, adjacentPage bool) int {
	vertical := key == ui.KeyUp || key == ui.KeyDown
	reverse := key == ui.KeyUp || key == ui.KeyLeft
	from, to, lo, hi := ref.axis(vertical)
	best := -1
	var score [4]int
	for i, next := range cells {
		a, b, x, y := next.axis(vertical)
		dist := a - to
		if reverse {
			dist = from - b
		}
		if dist < 0 {
			continue
		}
		// Overlap on the perpendicular axis first, then distance and
		// center alignment. This preserves columns at a 2x2 folder.
		gap := max(0, max(x-hi, lo-y)+1)
		if !vertical && !adjacentPage && gap > 0 {
			continue
		}
		current := [4]int{gap, dist, absDistance(x + y - lo - hi), x}
		if best < 0 || slices.Compare(current[:], score[:]) < 0 {
			best, score = i, current
		}
	}
	return best
}

func gridTarget(lp appcore.LaunchpadViewModel, selected string, key ui.Key, width int) (int, string) {
	page := lp.Page
	cells := gridCells(lp, page, width)
	if len(cells) == 0 {
		return page, ""
	}
	i := max(0, slices.IndexFunc(cells, func(c gridCell) bool { return c.key == selected }))
	ref := cells[i]
	switch key {
	case ui.KeyHome:
		return page, cells[0].key
	case ui.KeyEnd:
		return page, cells[len(cells)-1].key
	case ui.KeyPageUp, ui.KeyPageDown:
		if lp.OpenFolderID != "" {
			step := folderColumns(len(cells), width) * 2
			if key == ui.KeyPageUp {
				step = -step
			}
			return page, cells[max(0, min(len(cells)-1, i+step))].key
		}
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
		if j := closestCell(cells, ref, key, false); j >= 0 {
			return page, cells[j].key
		}
	default:
		return page, ref.key
	}
	if lp.OpenFolderID != "" {
		return page, ref.key
	}
	forward := key == ui.KeyRight || key == ui.KeyDown || key == ui.KeyPageDown
	next := page - 1
	if forward {
		next = page + 1
	}
	if next < 0 || next >= lp.TotalPages {
		return page, ref.key
	}
	adjacent := gridCells(lp, next, width)
	if len(adjacent) == 0 {
		return page, ref.key
	}
	if key == ui.KeyPageUp || key == ui.KeyPageDown {
		return next, adjacent[min(i, len(adjacent)-1)].key
	}
	if key == ui.KeyUp {
		ref.y = lp.Rows
	} else if key == ui.KeyDown {
		ref.y = -ref.h
	} else if key == ui.KeyLeft {
		ref.x = lp.Columns
	} else {
		ref.x = -ref.w
	}
	if j := closestCell(adjacent, ref, key, true); j >= 0 {
		return next, adjacent[j].key
	}
	return page, ref.key
}

// Toolbar buttons follow reading order. A row end goes to the next row,
// even when the Right key would cross the page in the same row.
type previewStep struct {
	id   string
	page int
}
type previewSteps [2]previewStep

func gridSteps(lp appcore.LaunchpadViewModel, selected string, width int) (out previewSteps) {
	ordered := func(page int) []gridCell {
		cells := gridCells(lp, page, width)
		slices.SortFunc(cells, func(a, b gridCell) int {
			if a.y != b.y {
				return a.y - b.y
			}
			return a.x - b.x
		})
		return cells
	}
	cells := ordered(lp.Page)
	i := slices.IndexFunc(cells, func(c gridCell) bool { return c.key == selected })
	if i < 0 {
		return
	}
	for k, delta := range []int{-1, 1} {
		j, page, items := i+delta, lp.Page, cells
		if j < 0 || j >= len(items) {
			page += delta
			if lp.OpenFolderID != "" || page < 0 || page >= lp.TotalPages {
				continue
			}
			items = ordered(page)
			if len(items) == 0 {
				continue
			}
			j = 0
			if delta < 0 {
				j = len(items) - 1
			}
		}
		out[k] = previewStep{items[j].key, page}
	}
	return
}

func (l *LauncherUI) previewSteps(v *appcore.PreviewPanel) (steps previewSteps) {
	vm := l.vm.Get()
	if vm == nil || vm.Preview != v {
		return
	}
	if vm.ActiveView == appcore.ViewLauncher && vm.Surface == model.SurfaceLaunchpad {
		return gridSteps(vm.Launchpad, v.Target, l.winWidth.Get())
	}
	if vm.ActiveView == appcore.ViewLibrary && l.libraryList != nil {
		set := l.libraryList.filtered.Get()
		i := set.index(v.EntryID)
		if i > 0 {
			steps[0].id = set.rows[i-1].ID
		}
		if i >= 0 && i+1 < len(set.rows) {
			steps[1].id = set.rows[i+1].ID
		}
		return
	}
	rows := vm.FlatResults
	i := slices.IndexFunc(rows, func(it model.SearchItem) bool { return it.ResultID == v.Target })
	if i > 0 {
		steps[0].id = rows[i-1].ResultID
	}
	if i >= 0 && i+1 < len(rows) {
		steps[1].id = rows[i+1].ResultID
	}
	return
}

func (l *LauncherUI) stepPreview(v *appcore.PreviewPanel, index int) {
	vm := l.vm.Peek()
	if !l.canBrowse(vm) || vm.Preview != v {
		return
	}
	if vm.ActiveView != appcore.ViewLauncher || vm.Surface != model.SurfaceLaunchpad {
		l.browse([2]ui.Key{ui.KeyLeft, ui.KeyRight}[index])
		return
	}
	step := gridSteps(vm.Launchpad, v.Target, l.winWidth.Peek())[index]
	if step.id != "" {
		l.selectGridItem(vm, step.page, step.id, 0)
	}
}

func (l *LauncherUI) canBrowse(vm *appcore.ViewModel) bool {
	return vm != nil && vm.Modal == appcore.ModalNone && (vm.ActiveView == appcore.ViewLauncher || vm.ActiveView == appcore.ViewLibrary) &&
		vm.RecordingHotkeySurface == "" && vm.RecordingShortcutID == "" && !l.composing.Load() && l.dialogDepth.Load() == 0 && !l.HasOpenContextMenu() && !l.aliasModalOpen.Peek() && (vm.Launchpad.OpenFolderID == "" || !l.folderRenaming.Peek()) && !l.FileDragActive()
}

// OnTextKey deliberately excludes printable characters. OnKey runs before
// text insertion. Only take Space while browsing, leaving IME selection,
// literal spaces in a query and modified keys to the editor.
func (l *LauncherUI) bindPreviewSpace(input *ui.TextInputElement, value *ui.Signal[string]) {
	input.Element.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind != ui.PointerPress {
			return
		}
		l.searchBrowsing = false
		l.lpCursor.Set("")
		if l.libraryList != nil {
			l.libraryList.navigating = false
		}
	})
	shouldPreview := func(previous string) bool {
		vm := l.vm.Peek()
		if !l.canBrowse(vm) || input.Composing() {
			return false
		}
		if vm.Preview != nil || previous == "" {
			return true
		}
		switch {
		case vm.ActiveView == appcore.ViewLibrary:
			return l.libraryList != nil && l.libraryList.navigating
		case vm.Surface == model.SurfaceLaunchpad:
			return l.lpCursor.Peek() != ""
		default:
			return l.searchBrowsing
		}
	}
	// A Windows key press can be followed by its translated WM_CHAR,
	// even though OnKey already consumed the key.
	tookSpace := false
	input.Element.OnKey(func(k ui.KeyEvent) bool {
		tookSpace = false
		if k.Key != ui.KeySpace || k.Mods != 0 || !shouldPreview(value.Peek()) {
			return false
		}
		tookSpace = k.Repeat || l.toggleViewer(l.vm.Peek())
		return tookSpace
	})

	// GTK can commit a printable key through its input method without ever
	// sending KeyPressed. Catch only an isolated ASCII space inserted by the
	// user, before the field's edit watcher submits a new query. Pasting,
	// composition, programmatic changes and multi-word typing are untouched.
	previous := value.Peek()
	ui.Watch(value.Get, func(text, _ string) { previous = text })
	pasting := false
	input.OnPaste(func(text string) bool {
		pasting = text == " "
		if pasting {
			l.postUI(func() { pasting = false })
		}
		return false
	})
	input.OnChange(func() {
		handled := tookSpace
		tookSpace = false
		next := value.Peek()
		if !pasting && len(next) == len(previous)+1 && ui.Current().Modifiers() == 0 && (handled || shouldPreview(previous)) && insertedSpace(previous, next) {
			value.Set(previous)
			if handled || l.toggleViewer(l.vm.Peek()) {
				return
			}
			value.Set(next)
		}
		pasting = false
		previous = next
	})
}

func insertedSpace(before, after string) bool {
	if len(after) != len(before)+1 {
		return false
	}
	i := 0
	for i < len(before) && before[i] == after[i] {
		i++
	}
	return after[i] == ' ' && before[i:] == after[i+1:]
}

func (l *LauncherUI) toggleViewer(vm *appcore.ViewModel) bool {
	if !l.canBrowse(vm) {
		return false
	}
	if vm.Preview != nil {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview})
		return true
	}
	switch {
	case vm.ActiveView == appcore.ViewLibrary:
		if f := l.libraryList; f != nil {
			return l.favoriteKey(f, ui.KeySpace, 0)
		}
		return false
	case vm.Surface == model.SurfaceLaunchpad:
		return l.gridKey(ui.KeySpace)
	default:
		if vm.SelectedResultID == "" {
			return false
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Enabled: true, ResultID: vm.SelectedResultID, ItemAction: model.ActionOpen})
		return true
	}
}

func (l *LauncherUI) gridKey(key ui.Key) bool {
	vm := l.vm.Peek()
	if !l.canBrowse(vm) || vm.ActiveView != appcore.ViewLauncher || vm.Surface != model.SurfaceLaunchpad {
		return false
	}
	lp := vm.Launchpad
	page, id := gridTarget(lp, l.lpCursor.Peek(), key, l.winWidth.Peek())
	if id == "" {
		return false
	}
	return l.selectGridItem(vm, page, id, key)
}

func (l *LauncherUI) selectGridItem(vm *appcore.ViewModel, page int, id string, key ui.Key) bool {
	l.lpCursor.Set(id)
	if page != vm.Launchpad.Page {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: page})
	}
	switch key {
	case ui.KeyEnter:
		if vm.Preview != nil {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview})
		}
		if folder, ok := strings.CutPrefix(id, "folder:"); ok {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: folder})
		} else if l.lpMultiSelect.Peek() {
			toggleSelection(l.lpSelectedIDs, strings.TrimPrefix(id, "app:"))
		} else {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionInvokeItem, ResultID: id, ItemAction: model.ActionLaunch})
		}
	case ui.KeySpace:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Enabled: vm.Preview == nil, ResultID: id})
	default:
		if vm.Preview != nil && vm.Preview.Target != id {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Enabled: true, ResultID: id})
		}
	}
	return true
}

func (l *LauncherUI) syncNavigation(old *appcore.ViewModel, next *appcore.ViewModel) {
	if old == nil || next.ActiveView != old.ActiveView || next.Surface != old.Surface || next.RawQuery != old.RawQuery || next.Scope != old.Scope || next.CommandPage != old.CommandPage {
		l.searchBrowsing = false
	}
	// Keep the cursor when temporarily visiting another primary page.
	// The membership check below validates it on return.
	if next.ActiveView != appcore.ViewLauncher || next.Surface != model.SurfaceLaunchpad {
		return
	}
	lp := next.Launchpad
	if next.Preview != nil {
		l.lpCursor.Set(next.Preview.Target)
		return
	}
	if old != nil && old.Launchpad.OpenFolderID != "" && lp.OpenFolderID == "" {
		l.lpCursor.Set("folder:" + old.Launchpad.OpenFolderID)
	}
	if id := l.lpCursor.Peek(); id != "" {
		cells := gridCells(lp, lp.Page, l.winWidth.Peek())
		if !slices.ContainsFunc(cells, func(c gridCell) bool { return c.key == id }) {
			if lp.OpenFolderID != "" && len(cells) > 0 {
				l.lpCursor.Set(cells[0].key)
			} else {
				l.lpCursor.Set("")
			}
		}
	}
}

func (l *LauncherUI) browse(key ui.Key) bool {
	vm := l.vm.Peek()
	if !l.canBrowse(vm) {
		return false
	}
	if vm.ActiveView == appcore.ViewLibrary {
		if f := l.libraryList; f != nil {
			return l.favoriteKey(f, key, 0)
		}
		return false
	}
	if vm.Surface == model.SurfaceLaunchpad {
		return l.gridKey(key)
	}
	if vm.CompactCollapsed() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionExpandSearch, Enabled: true})
		return true
	}
	if len(vm.FlatResults) == 0 {
		return false
	}
	n := 0
	switch key {
	case ui.KeyLeft, ui.KeyUp:
		n = -1
	case ui.KeyRight, ui.KeyDown:
		n = 1
	case ui.KeyPageUp:
		n = -6
	case ui.KeyPageDown:
		n = 6
	default:
		return false
	}
	l.searchBrowsing = true
	l.keyboardScrollPending.Store(true)
	l.core.Dispatch(appcore.Action{Type: appcore.ActionMoveSelection, MoveDelta: n})
	return true
}

var browseKeys = []ui.Key{ui.KeyLeft, ui.KeyRight, ui.KeyDown, ui.KeyUp, ui.KeyPageUp, ui.KeyPageDown}

func (l *LauncherUI) registerPagingShortcuts() {
	// Fallback when a grid or non-text surface owns focus. Entry fields
	// handle caret motion and selection before these window shortcuts.
	for _, key := range browseKeys {
		ui.Shortcut(0, key, func() { l.browse(key) })
	}
	ui.Shortcut(0, ui.KeySpace, func() {
		if !ui.Current().ShortcutRepeated() {
			l.toggleViewer(l.vm.Peek())
		}
	})
	ui.Shortcut(0, ui.KeyEnter, func() {
		vm := l.vm.Peek()
		if vm != nil && vm.Surface == model.SurfaceLaunchpad && vm.ActiveView == appcore.ViewLauncher && l.lpCursor.Peek() != "" {
			l.gridKey(ui.KeyEnter)
		}
	})
}
