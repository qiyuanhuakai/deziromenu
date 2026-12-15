package appcore

import (
	"fmt"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func TestLaunchpadReflowKeepsEveryTile(t *testing.T) {
	var items []LaunchpadGridItem
	for i := 0; i < 307; i++ {
		item := LaunchpadGridItem{Kind: "app", App: &AppItemView{Entry: model.AppEntry{AppID: fmt.Sprint(i)}}}
		if i%7 == 0 || i%11 == 0 {
			size := model.FolderSize2x2
			if i%11 == 0 {
				size = model.FolderSize2x1
			}
			item = LaunchpadGridItem{Kind: "folder", Folder: &LaunchpadFolderView{Folder: model.LaunchpadFolder{ID: fmt.Sprint(i), Size: size}}}
		}
		items = append(items, item)
	}
	c := &Core{launchpadGridItems: items}
	lp := &c.vm.Launchpad
	lp.PageSize = 24
	c.refreshLaunchpadLocked()
	lp.Page = 4
	c.sliceLaunchpadPageLocked()
	for _, dims := range [][2]int{{4, 6}, {6, 4}, {3, 2}, {5, 3}, {12, 10}, {4, 2}, {6, 4}} {
		anchor := lp.GridItems[0]
		prev := lp.GridItems
		if err := c.handleActionLocked(Action{Type: ActionLaunchpadSetPageSize, PageSize: dims[0] * dims[1], GridColumns: dims[0], GridRows: dims[1]}); err != nil {
			t.Fatal(err)
		}
		if prev[0] != anchor {
			t.Fatal("reflow mutated an already published page")
		}
		if lp.Columns != dims[0] || lp.Rows != dims[1] {
			t.Fatalf("grid not updated for %v", dims)
		}
		_, anchorID := launchpadGridItemSortMeta(anchor)
		cur := lp.Page
		idx := 0
		kept := false
		for page := 0; page < lp.TotalPages; page++ {
			lp.Page = page
			c.sliceLaunchpadPageLocked()
			taken := map[[2]int]bool{}
			for _, g := range lp.GridItems {
				_, id := launchpadGridItemSortMeta(g)
				if id != fmt.Sprint(idx) {
					t.Fatalf("grid %v, page %d: wanted tile %d, got %s", dims, page, idx, id)
				}
				idx++
				if page == cur && id == anchorID {
					kept = true
				}
				if g.Folder != nil && g.Folder.Folder.Size == model.FolderSize2x2 && (g.RowSpan != 2 || g.ColumnSpan != 2) {
					t.Fatal("2x2 folder treated as a strip")
				}
				for y := g.Row; y < g.Row+g.RowSpan; y++ {
					for x := g.Column; x < g.Column+g.ColumnSpan; x++ {
						cell := [2]int{x, y}
						if x >= lp.Columns || y >= lp.Rows || taken[cell] {
							t.Fatalf("grid %v page %d invalid cell %v", dims, page, cell)
						}
						taken[cell] = true
					}
				}
			}
		}
		if idx != len(items) || !kept {
			t.Fatalf("grid %v: %d tiles, kept anchor %v", dims, idx, kept)
		}
		lp.Page = cur
		c.sliceLaunchpadPageLocked()
	}
}

func TestGridOrderAndBatchAcrossPages(t *testing.T) {
	desk := newMockDesktop()
	for i := range 12 {
		name := fmt.Sprintf("Tool%02d", i)
		desk.apps = append(desk.apps, model.AppEntry{AppID: name, DisplayName: name, SourceKind: model.AppSourceSystem, Available: true})
	}
	c := newTestCore(t, desk, nil)
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionLaunchpadSetPageSize, PageSize: 6, GridColumns: 3, GridRows: 2})
	do(Action{Type: ActionLaunchpadReorderApp, AppID: "Tool00", DropTarget: "app:Tool06", DropAfter: true})
	lp := c.Snapshot().Launchpad
	if lp.Page != 1 || lp.GridItems[0].App.Entry.AppID != "Tool00" {
		t.Fatal("did not follow moved app")
	}
	do(Action{Type: ActionLaunchpadFilter, Query: "Tool01"})
	do(Action{Type: ActionCreateLaunchpadFolder, TargetAppID: "Tool01"})
	id := c.Snapshot().Launchpad.OpenFolderID
	if id == "" {
		t.Fatal("context menu could not create single app folder")
	}
	do(Action{Type: ActionAddAppToFolder, FolderID: id, AppID: "Tool02"})
	do(Action{Type: ActionResizeLaunchpadFolder, FolderID: id, FolderSize: model.FolderSize2x2})
	do(Action{Type: ActionOpenLaunchpadFolder})
	lp = c.Snapshot().Launchpad
	if len(lp.GridItems) != 3 || len(lp.PageApps) != 4 {
		t.Fatalf("page included off-screen apps: %d grid %d apps", len(lp.GridItems), len(lp.PageApps))
	}
	if &lp.PageApps[0] != &lp.AllFilteredApps[0] {
		t.Fatal("page apps were copied")
	}
	do(Action{Type: ActionLaunchpadReorderApp, FolderID: id, DropTarget: "app:Tool09"})
	lp = c.Snapshot().Launchpad
	found := false
	for _, g := range lp.GridItems {
		if g.Folder != nil && g.Folder.Folder.ID == id {
			found = true
		}
	}
	if !found {
		t.Fatal("lost moved folder")
	}
	do(Action{Type: ActionLaunchpadReorderApp, AppID: "Tool01", DropTarget: "app:Tool03"})
	lp = c.Snapshot().Launchpad
	if len(lp.Folders) != 0 || lp.AllGridItems[0].App.Entry.AppID != "Tool01" {
		t.Fatal("failed to drag app out of large folder")
	}
	st, err := persistence.LoadAppsState(c.opts.Paths.AppsStateFile)
	if err != nil {
		t.Fatal(err)
	}
	reloaded := &Core{catalog: NewAppCatalog(st), launchpadCacheDirty: true}
	reloaded.catalog.MergeDiscovered(desk.apps)
	reloaded.refreshLaunchpadLocked()
	if len(reloaded.launchpadGridItems) != 12 {
		t.Fatal("restart lost apps")
	}
	for i, g := range lp.AllGridItems {
		if g.Key() != reloaded.launchpadGridItems[i].Key() {
			t.Errorf("order lost on restart at %d", i)
		}
	}
}
