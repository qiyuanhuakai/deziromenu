package appcore

import (
	"fmt"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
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
