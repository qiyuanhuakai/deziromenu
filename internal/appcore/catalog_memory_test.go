package appcore

import (
	"fmt"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func sampleCatalogEntries() []model.AppEntry {
	items := make([]model.AppEntry, 180)
	for i := range items {
		id := fmt.Sprintf("app-%03d", i)
		items[i] = model.AppEntry{AppID: id, DisplayName: "工具 " + id, Available: true, SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows}
	}
	return items
}

func BenchmarkLauncherCatalog(b *testing.B) {
	items := sampleCatalogEntries()
	c := &Core{catalog: NewAppCatalog(persistence.AppsState{})}
	c.catalog.MergeDiscovered(items)
	c.refreshEmptyCatalogForTest()
	b.Run("refresh", func(b *testing.B) {
		for b.Loop() {
			c.catalog.MergeDiscovered(items)
			c.refreshEmptyCatalogForTest()
		}
	})
	b.Run("history", func(b *testing.B) {
		for b.Loop() {
			c.vm.PinnedApps, c.vm.CatalogApps, c.vm.HiddenApps = c.catalog.Views("")
		}
	})
	b.Run("layout", func(b *testing.B) {
		for b.Loop() {
			c.rebuildLaunchpadFilteredCacheLocked()
		}
	})
}

func (c *Core) refreshEmptyCatalogForTest() {
	c.vm.PinnedApps, c.vm.CatalogApps, c.vm.HiddenApps = c.catalog.Views("")
	c.rebuildLaunchpadFilteredCacheLocked()
}

func TestCatalogReusesOnlyCurrentProjection(t *testing.T) {
	items := sampleCatalogEntries()
	c := &Core{catalog: NewAppCatalog(persistence.AppsState{})}
	c.catalog.MergeDiscovered(items)
	c.refreshEmptyCatalogForTest()
	old := c.vm.CatalogApps
	if len(old) != len(items) || len(c.launchpadFiltered) != len(items) || &old[0] != &c.launchpadFiltered[0] || len(old) != cap(old) {
		t.Fatal("expected one immutable, capacity-limited catalog for both pages")
	}
	id := old[0].Entry.AppID
	if err := c.catalog.HideApp(id); err != nil {
		t.Fatal(err)
	}
	c.catalog.ensureIndex() // e.g. search runs before the empty page is republished
	_, visible, hidden := c.catalog.Views("")
	if len(visible) != len(items)-1 || len(hidden) != 1 || hidden[0].Entry.AppID != id || old[0].Override.Hidden {
		t.Fatal("hide is stale or overwrote the earlier snapshot")
	}
	if err := c.catalog.RestoreApp(id); err != nil {
		t.Fatal(err)
	}
	if err := c.catalog.SetPinned(items[5].AppID, true); err != nil {
		t.Fatal(err)
	}
	if err := c.catalog.SetAlias(id, "重命名", nil); err != nil {
		t.Fatal(err)
	}
	c.refreshEmptyCatalogForTest()
	if len(c.vm.PinnedApps) != 1 || c.launchpadFiltered[0].Entry.AppID != items[5].AppID || len(c.vm.HiddenApps) != 0 || old[0].LaunchpadLabel == "重命名" {
		t.Fatal("restoring or pinning invalidated the wrong snapshot")
	}
	category, err := c.catalog.AddCategory("sample")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.catalog.SetAppCategory(id, category.ID); err != nil {
		t.Fatal(err)
	}
	pinned, filtered, _ := c.catalog.Views(category.ID)
	if len(pinned) != 1 || len(filtered) != 1 || filtered[0].Entry.AppID != id || filtered[0].LaunchpadLabel != "重命名" {
		t.Fatal("category projection lost pinned items or aliases")
	}
	_, all, _ := c.catalog.Views("")
	if len(all) != len(items) {
		t.Fatal("category filter leaked into full catalog")
	}
	c.catalog.MergeDiscovered(append(items, model.AppEntry{AppID: "new", DisplayName: "New App", Available: true}))
	c.refreshEmptyCatalogForTest()
	if len(c.launchpadFiltered) != len(items)+1 || len(c.vm.CatalogApps) != len(items)+1 || len(old) != len(items) {
		t.Fatal("new application not visible on both pages")
	}
}
