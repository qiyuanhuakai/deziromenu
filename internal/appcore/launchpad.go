package appcore

import (
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const (
	defaultLaunchpadPageSize = 28 // 7 columns × 4 rows macOS/tablet Launchpad grid
	minLaunchpadPageSize     = 6
	maxLaunchpadPageSize     = 60
)

// LaunchpadViewModel holds the separated macOS/tablet-style paged app grid state (v0.1.0).
// Kept strictly independent from Search's RawQuery and card-list results.
type LaunchpadViewModel struct {
	FilterQuery      string        `json:"filter_query,omitempty"`
	ActiveCategoryID string        `json:"active_category_id,omitempty"`
	Page             int           `json:"page"`
	PageSize         int           `json:"page_size"`
	TotalPages       int           `json:"total_pages"`
	TotalApps        int           `json:"total_apps"`
	PageApps         []AppItemView `json:"page_apps,omitempty"`
	AllFilteredApps  []AppItemView `json:"all_filtered_apps,omitempty"`
}

func (l LaunchpadViewModel) clone() LaunchpadViewModel {
	out := l
	out.PageApps = append([]AppItemView(nil), l.PageApps...)
	out.AllFilteredApps = append([]AppItemView(nil), l.AllFilteredApps...)
	return out
}

func (c *Core) refreshLaunchpadLocked() {
	lp := &c.vm.Launchpad
	if lp.PageSize < minLaunchpadPageSize {
		lp.PageSize = defaultLaunchpadPageSize
	}
	if lp.PageSize > maxLaunchpadPageSize {
		lp.PageSize = maxLaunchpadPageSize
	}

	var filtered []AppItemView
	filterText := strings.TrimSpace(lp.FilterQuery)
	if filterText != "" {
		// Use the full AppCatalog matcher (Exact > Prefix > Alias > Substring > Pinyin > Bounded Fuzzy)
		// filtered by active category if selected.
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
			if lp.ActiveCategoryID != "" && ov.Category != lp.ActiveCategoryID {
				continue
			}
			filtered = append(filtered, AppItemView{
				Entry:      ent,
				Override:   ov,
				SearchItem: item,
			})
		}
	} else {
		_, catalogApps, _ := c.catalog.Views(lp.ActiveCategoryID)
		// Place pinned apps first in Launchpad grid, preserving user custom Order within pinned & unpinned groups.
		var pinnedGroup, otherGroup []AppItemView
		for _, av := range catalogApps {
			if av.Override.Pinned {
				pinnedGroup = append(pinnedGroup, av)
			} else {
				otherGroup = append(otherGroup, av)
			}
		}
		filtered = make([]AppItemView, 0, len(catalogApps))
		filtered = append(filtered, pinnedGroup...)
		filtered = append(filtered, otherGroup...)
	}

	lp.AllFilteredApps = filtered
	lp.TotalApps = len(filtered)

	totalPages := (len(filtered) + lp.PageSize - 1) / lp.PageSize
	if totalPages < 1 {
		totalPages = 1
	}
	lp.TotalPages = totalPages
	if lp.Page < 0 {
		lp.Page = 0
	}
	if lp.Page >= totalPages {
		lp.Page = totalPages - 1
	}

	start := lp.Page * lp.PageSize
	if start >= len(filtered) {
		lp.PageApps = nil
		return
	}
	end := start + lp.PageSize
	if end > len(filtered) {
		end = len(filtered)
	}
	lp.PageApps = append([]AppItemView(nil), filtered[start:end]...)
}

func (c *Core) handleLaunchpadReorderLocked(appID string, targetIndex int) error {
	if appID == "" {
		return model.NewError(model.ErrInvalidQuery, "app_id is required to reorder")
	}
	if !c.catalog.exists(appID) {
		return model.NewError(model.ErrNotFound, "application not found")
	}
	c.refreshLaunchpadLocked()
	all := c.vm.Launchpad.AllFilteredApps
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
