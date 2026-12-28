package appcore

import (
	"slices"
	"sort"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const (
	defaultLaunchpadPageSize = 24 // 6 columns × 4 rows fixed non-scrolling viewport grid (v0.1.3)
	minLaunchpadPageSize     = 6
	maxLaunchpadPageSize     = 12 * 10
)

// LaunchpadFolderView pairs a persisted LaunchpadFolder with its resolved visible member apps (v0.1.3).
type LaunchpadFolderView struct {
	Folder model.LaunchpadFolder `json:"folder"`
	Apps   []AppItemView         `json:"apps,omitempty"`
}

// LaunchpadGridItem is a single unified top-level grid tile (either a standalone app or a folder, v0.1.3).
type LaunchpadGridItem struct {
	Page       int                  `json:"page"`
	Column     int                  `json:"column"`
	Row        int                  `json:"row"`
	ColumnSpan int                  `json:"column_span"`
	RowSpan    int                  `json:"row_span"`
	Kind       string               `json:"kind"` // "app" or "folder"
	App        *AppItemView         `json:"app,omitempty"`
	Folder     *LaunchpadFolderView `json:"folder,omitempty"`
}

// LaunchpadViewModel holds the separated macOS/tablet-style paged app grid state (v0.1.3).
// Kept strictly independent from Search's RawQuery and card-list results.
type LaunchpadViewModel struct {
	Columns          int                   `json:"columns"`
	Rows             int                   `json:"rows"`
	FilterQuery      string                `json:"filter_query,omitempty"`
	ActiveCategoryID string                `json:"active_category_id,omitempty"`
	OriginFilter     model.AppOrigin       `json:"origin_filter,omitempty"`  // "", "windows", "wsl", "linux"
	UnifiedFilter    string                `json:"unified_filter,omitempty"` // "all", "pinned", "origin:windows", "origin:wsl", "cat:<id>"
	Page             int                   `json:"page"`
	PageSize         int                   `json:"page_size"`
	TotalPages       int                   `json:"total_pages"`
	TotalApps        int                   `json:"total_apps"`
	PageApps         []AppItemView         `json:"page_apps,omitempty"`
	AllFilteredApps  []AppItemView         `json:"all_filtered_apps,omitempty"`
	Folders          []LaunchpadFolderView `json:"folders,omitempty"`
	OpenFolderID     string                `json:"open_folder_id,omitempty"`
	GridItems        []LaunchpadGridItem   `json:"grid_items,omitempty"`
	AllGridItems     []LaunchpadGridItem   `json:"all_grid_items,omitempty"`
}

// clone returns an immutable shallow copy of LaunchpadViewModel in O(1) time.
// PageApps, AllFilteredApps, Folders, GridItems, and AllGridItems are 3-index-capped (len == cap)
// immutable slices replaced atomically on rebuild and never mutated in place.
func (l LaunchpadViewModel) clone() LaunchpadViewModel {
	return l
}

// markLaunchpadDirtyLocked marks the cached filtered Launchpad list stale so the next refresh rebuilds it.
func (c *Core) markLaunchpadDirtyLocked() {
	c.launchpadCacheDirty = true
}

// Cache page boundaries and coordinates together. Cutting a flat slice
// before considering folder spans loses the tiles that overflow the page.
type launchpadPage struct {
	start, end       int
	appStart, appEnd int
}

func gridSize(size, columns, rows int) (int, int) {
	if columns >= 3 && columns <= 12 && rows >= 2 && rows <= 10 {
		return columns, rows
	}
	if size < minLaunchpadPageSize {
		size = defaultLaunchpadPageSize
	}
	size = min(size, maxLaunchpadPageSize)
	for col := min(12, (size+3)/4); col >= 3; col-- {
		if size%col == 0 && size/col <= 10 {
			return col, size / col
		}
	}
	for col := 3; col <= 12; col++ {
		if size%col == 0 && size/col >= 2 && size/col <= 10 {
			return col, size / col
		}
	}
	return min(12, max(3, size/2)), min(10, max(2, size/12))
}

// A row bitmask represents all occupied cells, including the lower row
// of a 2x2 folder. Advance monotonically to preserve visual reading order.
func layoutLaunchpad(items []LaunchpadGridItem, columns, rows int) ([]LaunchpadGridItem, []launchpadPage) {
	grid := append([]LaunchpadGridItem(nil), items...)
	pages := []launchpadPage{{}}
	var occupied [10]uint16
	pos, appCount := 0, 0
	for i := range grid {
		g := &grid[i]
		w, h := 1, 1
		if g.Folder != nil {
			switch g.Folder.Folder.Size {
			case model.FolderSize2x1:
				w = 2
			case model.FolderSize2x2:
				w, h = 2, 2
			}
		}
		for {
			x, y := pos%columns, pos/columns
			if y+h > rows {
				pages[len(pages)-1].end = i
				pages[len(pages)-1].appEnd = appCount
				pages = append(pages, launchpadPage{start: i, appStart: appCount})
				occupied = [10]uint16{}
				pos = 0
				continue
			}
			bits := uint16((1<<w)-1) << x
			if x+w > columns || occupied[y]&bits != 0 || (h == 2 && occupied[y+1]&bits != 0) {
				pos++
				continue
			}
			occupied[y] |= bits
			if h == 2 {
				occupied[y+1] |= bits
			}
			g.Page = len(pages) - 1
			g.Column, g.Row, g.ColumnSpan, g.RowSpan = x, y, w, h
			pos += w
			if g.Folder != nil {
				appCount += len(g.Folder.Apps)
			} else if g.App != nil {
				appCount++
			}
			break
		}
	}
	pages[len(pages)-1].end = len(grid)
	pages[len(pages)-1].appEnd = appCount
	return grid, pages
}

func (c *Core) reflowLaunchpadLocked(anchor int) {
	lp := &c.vm.Launchpad
	lp.Columns, lp.Rows = gridSize(lp.PageSize, lp.Columns, lp.Rows)
	lp.PageSize = lp.Columns * lp.Rows
	c.launchpadGridItems, c.launchpadPages = layoutLaunchpad(c.launchpadGridItems, lp.Columns, lp.Rows)
	if lp.OpenFolderID != "" {
		for _, tile := range c.launchpadGridItems {
			if tile.Folder != nil && tile.Folder.Folder.ID == lp.OpenFolderID {
				lp.Page = tile.Page
				return
			}
		}
	}
	if anchor >= 0 {
		lp.Page = sort.Search(len(c.launchpadPages), func(i int) bool { return c.launchpadPages[i].end > anchor })
	}
}

func (c *Core) refreshLaunchpadLocked() {
	if c.launchpadCacheDirty {
		c.rebuildLaunchpadFilteredCacheLocked()
		c.launchpadCacheDirty = false
		c.reflowLaunchpadLocked(-1)
	} else if len(c.launchpadPages) == 0 {
		c.reflowLaunchpadLocked(-1)
	}
	c.sliceLaunchpadPageLocked()
}

// Page navigation does not re-filter, re-sort or recompute Pinyin.
func (c *Core) sliceLaunchpadPageLocked() {
	lp := &c.vm.Launchpad
	if len(c.launchpadPages) == 0 {
		c.reflowLaunchpadLocked(-1)
	}

	filtered := c.launchpadFiltered
	gridAll := c.launchpadGridItems
	lp.AllFilteredApps = filtered
	lp.AllGridItems = gridAll
	lp.Folders = c.launchpadFolders
	lp.TotalApps = len(filtered)

	// Validate OpenFolderID still exists.
	if lp.OpenFolderID != "" {
		found := false
		for _, fv := range lp.Folders {
			if fv.Folder.ID == lp.OpenFolderID {
				found = true
				break
			}
		}
		if !found {
			lp.OpenFolderID = ""
		}
	}

	lp.TotalPages = len(c.launchpadPages)
	lp.Page = max(0, min(lp.Page, lp.TotalPages-1))
	page := c.launchpadPages[lp.Page]
	lp.GridItems = gridAll[page.start:page.end:page.end]
	// Batch actions must match the actual page, including the members
	// of visible folders. PageSize is a cell count, not an app count.
	lp.PageApps = nil
	if page.appEnd <= len(filtered) {
		lp.PageApps = filtered[page.appStart:page.appEnd:page.appEnd]
	}
}

func (c *Core) rebuildLaunchpadFilteredCacheLocked() {
	lp := &c.vm.Launchpad
	if lp.UnifiedFilter == "" {
		lp.UnifiedFilter = deriveUnifiedFilter(lp.ActiveCategoryID, lp.OriginFilter)
	}
	pinnedOnly := lp.UnifiedFilter == "pinned"

	var filtered []AppItemView
	filterText := strings.TrimSpace(lp.FilterQuery)
	if filterText != "" {
		// When actively filtering inside Launchpad, match ALL visible apps (including inside folders)
		// so users can always find any app directly by name, alias, or Pinyin.
		ast, err := query.Parse(filterText)
		if err != nil {
			ast = model.QueryAST{Raw: filterText, Terms: strings.Fields(filterText)}
		}
		histSnap := c.history.Snapshot(c.catalog.HiddenAppIDs())
		items := c.catalog.SearchApps(ast, histSnap.RankingStats, model.SortRelevance)
		for _, item := range items {
			ent, ov, ok := c.catalog.Get(item.AppID)
			if !ok || ov.Hidden {
				continue
			}
			if pinnedOnly && !ov.Pinned {
				continue
			}
			if !matchesCategoryFilter(ent, ov, lp.ActiveCategoryID) {
				continue
			}
			if !matchesOriginFilter(ent, lp.OriginFilter) {
				continue
			}
			filtered = append(filtered, AppItemView{
				Entry:          ent,
				Override:       ov,
				SearchItem:     item,
				LaunchpadLabel: computeLaunchpadLabel(ent, ov),
			})
		}
	} else {
		_, catalogApps, _ := c.catalog.Views(lp.ActiveCategoryID)
		// The grid applies pinning and custom order once, below. In the
		// common unfiltered case no extra app array is necessary.
		if !pinnedOnly && lp.OriginFilter == "" {
			filtered = catalogApps
		} else {
			for i := range catalogApps {
				av := &catalogApps[i]
				if (!pinnedOnly || av.Override.Pinned) && matchesOriginFilter(av.Entry, lp.OriginFilter) {
					filtered = append(filtered, *av)
				}
			}
		}
	}

	var folderViews []LaunchpadFolderView
	var inFolder map[string]bool
	if filterText == "" && !pinnedOnly && len(c.catalog.folders) != 0 {
		rawFolders := c.catalog.Folders()
		folderViews = make([]LaunchpadFolderView, 0, len(rawFolders))
		inFolder = make(map[string]bool)
		byID := make(map[string]int, len(filtered))
		for i := range filtered {
			byID[filtered[i].Entry.AppID] = i
		}
		for _, f := range rawFolders {
			members := make([]AppItemView, 0, len(f.AppIDs))
			for _, id := range f.AppIDs {
				if i, ok := byID[id]; ok {
					members = append(members, filtered[i])
				}
			}
			if len(members) == 0 {
				continue
			}
			sort.SliceStable(members, func(i, j int) bool {
				ki := launchpadAlphaSortKey(members[i].LaunchpadLabel)
				kj := launchpadAlphaSortKey(members[j].LaunchpadLabel)
				if ki != kj {
					return ki < kj
				}
				return members[i].Entry.AppID < members[j].Entry.AppID
			})
			for _, m := range members {
				inFolder[m.Entry.AppID] = true
			}
			folderViews = append(folderViews, LaunchpadFolderView{
				Folder: f,
				Apps:   members[:len(members):len(members)],
			})
		}
		sort.SliceStable(folderViews, func(i, j int) bool {
			ki := launchpadAlphaSortKey(folderViews[i].Folder.Name)
			kj := launchpadAlphaSortKey(folderViews[j].Folder.Name)
			if ki != kj {
				return ki < kj
			}
			return folderViews[i].Folder.ID < folderViews[j].Folder.ID
		})
	}
	c.launchpadFolders = folderViews[:len(folderViews):len(folderViews)]

	// Compose unified top-level GridItems: both apps and folders sorted together alphabetically
	// by initial/Pinyin/display name (LaunchpadLabel for apps, Folder.Name for folders, v0.1.4),
	// with pinned standalone apps kept at the front.
	grid := make([]LaunchpadGridItem, 0, len(folderViews)+len(filtered))
	for i := range folderViews {
		grid = append(grid, LaunchpadGridItem{
			Kind:   "folder",
			Folder: &folderViews[i],
		})
	}
	for i := range filtered {
		if inFolder[filtered[i].Entry.AppID] {
			continue // Already grouped inside a top-level folder tile!
		}
		grid = append(grid, LaunchpadGridItem{
			Kind: "app",
			App:  &filtered[i],
		})
	}
	// Without a custom order, folders or different pin/order groups, the
	// catalog is already sorted by the same key. A query is relevance-ranked.
	ordered := len(folderViews) == 0 && len(c.catalog.gridOrder) == 0
	if ordered && filterText == "" {
		for i := 1; i < len(filtered); i++ {
			a, b := &filtered[i-1].Override, &filtered[i].Override
			if a.Order != b.Order || a.Pinned != b.Pinned {
				ordered = false
				break
			}
		}
	}
	if filterText == "" && !ordered {
		sortLaunchpadGrid(grid, c.catalog.gridOrder)
	}
	if ordered || filterText != "" {
		c.launchpadFiltered = filtered[:len(filtered):len(filtered)]
		c.launchpadGridItems = grid[:len(grid):len(grid)]
		return
	}
	// Flatten only on a catalog/filter change. Rebind tile pointers to
	// the new immutable backing store so the old list can be collected.
	flat := make([]AppItemView, 0, len(filtered))
	for i := range grid {
		g := &grid[i]
		if g.App != nil {
			flat = append(flat, *g.App)
			g.App = &flat[len(flat)-1]
		} else if g.Folder != nil {
			start := len(flat)
			flat = append(flat, g.Folder.Apps...)
			g.Folder.Apps = flat[start:len(flat):len(flat)]
		}
	}
	c.launchpadFiltered = flat[:len(flat):len(flat)]
	c.launchpadGridItems = grid[:len(grid):len(grid)]
}

func sortLaunchpadGrid(grid []LaunchpadGridItem, custom []string) {
	order := make(map[string]int, len(custom))
	for i, key := range custom {
		order[key] = i + 1 // zero means absent
	}
	type tile struct {
		item   LaunchpadGridItem
		key    launchpadSortKey
		pinned bool
		rank   int
	}
	tiles := make([]tile, len(grid))
	for i, g := range grid {
		label, id := launchpadGridItemSortMeta(g)
		tiles[i] = tile{item: g, key: newLaunchpadSortKey(label, id), pinned: g.App != nil && g.App.Override.Pinned}
		if len(order) != 0 {
			tiles[i].rank = order[g.Key()]
		}
	}
	sort.SliceStable(tiles, func(i, j int) bool {
		a, b := &tiles[i], &tiles[j]
		if a.pinned != b.pinned {
			return a.pinned
		}
		if a.rank != b.rank {
			return b.rank == 0 || (a.rank != 0 && a.rank < b.rank)
		}
		return a.key.less(b.key)
	})
	for i := range tiles {
		grid[i] = tiles[i].item
	}
}

func launchpadGridItemSortMeta(item LaunchpadGridItem) (label string, id string) {
	if item.Kind == "folder" && item.Folder != nil {
		return item.Folder.Folder.Name, item.Folder.Folder.ID
	}
	if item.App != nil {
		lbl := item.App.LaunchpadLabel
		if lbl == "" {
			lbl = item.App.Entry.DisplayName
		}
		return lbl, item.App.Entry.AppID
	}
	return "", ""
}

func normalizeUnifiedFilter(raw string) (unified string, activeCat string, origin model.AppOrigin) {
	clean := strings.TrimSpace(raw)
	switch clean {
	case "", "all":
		return "all", "", ""
	case "pinned":
		return "pinned", "", ""
	case "origin:windows":
		return "origin:windows", "", model.AppOriginWindows
	case "origin:wsl":
		return "origin:wsl", "", model.AppOriginWSL
	case "origin:linux":
		return "origin:linux", "", model.AppOriginLinux
	}
	if strings.HasPrefix(clean, "cat:") {
		catID := strings.TrimSpace(strings.TrimPrefix(clean, "cat:"))
		if catID != "" {
			return "cat:" + catID, catID, ""
		}
	}
	return "all", "", ""
}

func deriveUnifiedFilter(activeCat string, origin model.AppOrigin) string {
	if activeCat != "" {
		return "cat:" + activeCat
	}
	if origin != "" {
		return "origin:" + string(origin)
	}
	return "all"
}

func matchesOriginFilter(ent model.AppEntry, filter model.AppOrigin) bool {
	if filter == "" {
		return true
	}
	origin := ent.Origin
	if origin == "" || origin == model.AppOriginManual {
		origin = desktop.ClassifyAppOrigin(ent)
	}
	return origin == filter
}

// Key is stable across discovery, renames, DPI changes and page reflow.
func (g LaunchpadGridItem) Key() string {
	if g.App != nil {
		return "app:" + g.App.Entry.AppID
	}
	if g.Folder != nil {
		return "folder:" + g.Folder.Folder.ID
	}
	return ""
}

func (c *Core) handleLaunchpadReorderLocked(a Action) error {
	c.refreshLaunchpadLocked()
	lp := &c.vm.Launchpad
	if strings.TrimSpace(lp.FilterQuery) != "" {
		return nil
	}
	key := "app:" + a.AppID
	if a.FolderID != "" {
		key = "folder:" + a.FolderID
	}
	// Pulling a child out of a large folder can dissolve that folder.
	// Validate the destination first and rebuild before looking up its index.
	extracted := false
	if a.AppID != "" && a.DropTarget != "" {
		for _, group := range lp.Folders {
			if !slices.Contains(group.Folder.AppIDs, a.AppID) {
				continue
			}
			if a.DropTarget == "folder:"+group.Folder.ID || !slices.ContainsFunc(lp.AllGridItems, func(g LaunchpadGridItem) bool { return g.Key() == a.DropTarget }) {
				return nil
			}
			if _, err := c.catalog.RemoveAppFromFolder(group.Folder.ID, a.AppID); err != nil {
				return err
			}
			extracted = true
			c.markLaunchpadDirtyLocked()
			c.refreshLaunchpadLocked()
			break
		}
	}
	keys := make([]string, 0, len(lp.AllGridItems))
	from, to := -1, a.Order
	visible := make(map[string]bool, len(lp.AllGridItems))
	for i, tile := range lp.AllGridItems {
		k := tile.Key()
		if k == key {
			from = i
		}
		keys = append(keys, k)
		visible[k] = true
	}
	if from < 0 {
		return model.NewError(model.ErrNotFound, "launchpad tile not found")
	}
	if a.DropTarget != "" {
		if !visible[a.DropTarget] || key == a.DropTarget {
			return nil
		}
		for i, k := range keys {
			if k == a.DropTarget {
				to = i
				break
			}
		}
		if from < to {
			to--
		}
		if a.DropAfter {
			to++
		}
	}
	to = max(0, min(to, len(keys)-1))
	if from == to && !extracted {
		return nil
	}
	keys = slices.Delete(keys, from, from+1)
	keys = slices.Insert(keys, to, key)

	// Keep slots belonging to other categories and hidden apps intact.
	var merged []string
	for _, old := range c.catalog.gridOrder {
		if visible[old] {
			if len(keys) > 0 {
				merged = append(merged, keys[0])
				keys = keys[1:]
			}
			continue
		}
		merged = append(merged, old)
	}
	c.catalog.gridOrder = append(merged, keys...)
	c.persistAppsStateLocked()
	c.markLaunchpadDirtyLocked()
	c.refreshLaunchpadLocked()
	for _, g := range lp.AllGridItems {
		if g.Key() == key {
			lp.Page = g.Page
			c.sliceLaunchpadPageLocked()
			break
		}
	}
	return nil
}
