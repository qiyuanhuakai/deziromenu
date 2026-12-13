package appcore

import (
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
	start, end int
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
	pos := 0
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
				pages = append(pages, launchpadPage{start: i})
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
			break
		}
	}
	pages[len(pages)-1].end = len(grid)
	return grid, pages
}

func (c *Core) reflowLaunchpadLocked(anchor int) {
	lp := &c.vm.Launchpad
	lp.Columns, lp.Rows = gridSize(lp.PageSize, lp.Columns, lp.Rows)
	lp.PageSize = lp.Columns * lp.Rows
	c.launchpadGridItems, c.launchpadPages = layoutLaunchpad(c.launchpadGridItems, lp.Columns, lp.Rows)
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
	// Retain the flat, manually ordered list for older non-grid callers.
	start := min(len(filtered), lp.Page*lp.PageSize)
	end := min(len(filtered), start+lp.PageSize)
	lp.PageApps = filtered[start:end:end]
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
		// Place pinned apps first in Launchpad grid, preserving user custom Order within pinned & unpinned groups.
		var pinnedGroup, otherGroup []AppItemView
		for _, av := range catalogApps {
			if pinnedOnly && !av.Override.Pinned {
				continue
			}
			if !matchesOriginFilter(av.Entry, lp.OriginFilter) {
				continue
			}
			if av.Override.Pinned {
				pinnedGroup = append(pinnedGroup, av)
			} else {
				otherGroup = append(otherGroup, av)
			}
		}
		filtered = make([]AppItemView, 0, len(pinnedGroup)+len(otherGroup))
		filtered = append(filtered, pinnedGroup...)
		filtered = append(filtered, otherGroup...)
	}
	c.launchpadFiltered = filtered[:len(filtered):len(filtered)]

	// Build resolved folder views from visible filtered apps.
	byID := make(map[string]AppItemView, len(filtered))
	for _, av := range filtered {
		byID[av.Entry.AppID] = av
	}

	rawFolders := c.catalog.Folders()
	folderViews := make([]LaunchpadFolderView, 0, len(rawFolders))
	inFolder := make(map[string]bool)

	if filterText == "" && !pinnedOnly {
		for _, f := range rawFolders {
			members := make([]AppItemView, 0, len(f.AppIDs))
			for _, id := range f.AppIDs {
				if av, ok := byID[id]; ok {
					members = append(members, av)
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
	if filterText == "" {
		sort.SliceStable(grid, func(i, j int) bool {
			pi := grid[i].Kind == "app" && grid[i].App != nil && grid[i].App.Override.Pinned
			pj := grid[j].Kind == "app" && grid[j].App != nil && grid[j].App.Override.Pinned
			if pi != pj {
				return pi
			}
			li, idi := launchpadGridItemSortMeta(grid[i])
			lj, idj := launchpadGridItemSortMeta(grid[j])
			ki := launchpadAlphaSortKey(li)
			kj := launchpadAlphaSortKey(lj)
			if ki != kj {
				return ki < kj
			}
			lowI := strings.ToLower(li)
			lowJ := strings.ToLower(lj)
			if lowI != lowJ {
				return lowI < lowJ
			}
			return idi < idj
		})
	}
	c.launchpadGridItems = grid[:len(grid):len(grid)]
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

func (c *Core) handleLaunchpadReorderLocked(appID string, targetIndex int) error {
	if appID == "" {
		return model.NewError(model.ErrInvalidQuery, "app_id is required to reorder")
	}
	if !c.catalog.exists(appID) {
		return model.NewError(model.ErrNotFound, "application not found")
	}
	c.refreshLaunchpadLocked()
	all := c.launchpadFiltered
	if len(all) == 0 {
		return c.catalog.SetOrder(appID, targetIndex)
	}

	// Move appID to targetIndex within the visible ordered list and assign dense deterministic Order values.
	curIdx := -1
	for i, av := range all {
		if av.Entry.AppID == appID {
			curIdx = i
			break
		}
	}
	if curIdx < 0 {
		return c.catalog.SetOrder(appID, targetIndex)
	}
	if targetIndex < 0 {
		targetIndex = 0
	}
	if targetIndex >= len(all) {
		targetIndex = len(all) - 1
	}

	moved := all[curIdx]
	reordered := make([]AppItemView, 0, len(all))
	reordered = append(reordered, all[:curIdx]...)
	reordered = append(reordered, all[curIdx+1:]...)
	reordered = append(reordered[:targetIndex], append([]AppItemView{moved}, reordered[targetIndex:]...)...)

	for idx, av := range reordered {
		_ = c.catalog.SetOrder(av.Entry.AppID, idx)
	}
	c.persistAppsStateLocked()
	c.refreshCatalogViewsAndQueryLocked()
	return nil
}
