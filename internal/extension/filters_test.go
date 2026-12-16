package extension

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const filtersManifest = `id = "demo.filters"
name = "示例插件"
version = "1.0.0"
api_version = 1
runtime = "moelua"
entry = "main.lua"
hide_filters = ["type-video", "sort"]

[[filters]]
id = "notes"
title = "笔记"
query = "ext:md,txt modified:7d"
sort = "modified_desc"
[[filters]]
id = "photos"
title = "相片"
scope = "files"
query = "type:image"
`

func TestFilterOnlyPluginLifecycle(t *testing.T) {
	ctx, src, base := t.Context(), t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(src, "plugin.toml"), []byte(filtersManifest), 0600))
	must(t, os.WriteFile(filepath.Join(src, "main.lua"), []byte("-- declarative only"), 0600))
	sup := buildWorker(t)
	mgr := Open(base, nil, sup)
	p, err := Load(ctx, src, false)
	must(t, err)
	must(t, mgr.Install(ctx, p, ""))
	change := func(op string) {
		t.Helper()
		item, ok := mgr.Snapshot().Find(p.Manifest.ID)
		if !ok {
			t.Fatal("missing")
		}
		must(t, mgr.Change(ctx, Change{Operation: op, ID: p.Manifest.ID, Revision: item.Revision, Caller: command.UI}))
	}
	baseline := func() {
		t.Helper()
		b := mgr.Snapshot().FilterBar()
		if len(b.Buttons)+len(b.Hidden) != 0 || !b.Visible("sort", nil) {
			t.Fatal(b)
		}
	}
	baseline()
	change("enable")
	mgr = Open(base, nil, sup)
	bar := mgr.Snapshot().FilterBar()
	if len(bar.Buttons) != 2 || bar.Visible("sort", nil) || !bar.Visible("sort", map[string]bool{"sort": true}) || !bar.Visible("type-audio", nil) {
		t.Fatal(bar)
	}
	notes, photos := bar.Buttons[0], bar.Buttons[1]
	if notes.Key != "demo.filters/notes" || notes.Revision == "" || !notes.Applies(model.ScopeAll) || !notes.Applies(model.ScopeContent) || notes.Applies(model.ScopeApps) || photos.Applies(model.ScopeContent) || !photos.Applies(model.ScopeFiles) {
		t.Fatal(bar)
	}
	start := model.QueryFilters{Kinds: []model.EntryKindFilter{model.EntryKindFile}, InPaths: []string{src}}
	f, order := notes.Toggle(start, model.SortNameAsc)
	if !notes.Active(f, order) || order != model.SortModifiedDesc || !slices.Equal(f.Extensions, []string{"md", "txt"}) || !slices.Equal(f.InPaths, start.InPaths) || len(f.Modified) != 1 {
		t.Fatal(f, order)
	}
	f, order = notes.Toggle(f, order)
	if notes.Active(f, order) || order != model.SortRelevance || len(f.Modified)+len(f.Extensions) > 0 || !slices.Equal(f.Kinds, start.Kinds) || !slices.Equal(f.InPaths, start.InPaths) {
		t.Fatal(f, order)
	}
	if sup.Stats().LuaPID != 0 {
		t.Fatal("unexpected execution")
	}
	change("disable")
	baseline()
	change("enable")
	change("remove")
	baseline()
}

func TestLuaFilterCommentsAreStatic(t *testing.T) {
	code := "-- A note\r\n-- @filter {\"id\":\"pdf\",\"title\":\"PDF\",\"query\":\"ext:pdf\"}\r\n-- @hide-filter type-video\nfunction run() return 'foo' end\n-- @hide-filter sort"
	p := pack(t, manifest("script.notes"), code)
	if len(p.Manifest.Filters) != 1 || !slices.Equal(p.Manifest.HideFilters, []string{"type-video"}) {
		t.Fatal(p.Manifest)
	}
	f := filepath.Join(t.TempDir(), "notes.lua")
	must(t, ExportSource(f, code))
	s, err := ImportSource(f)
	must(t, err)
	if pack(t, p.Manifest, s).Digest != p.Digest {
		t.Fatal("export changed declarations")
	}
	stripped := pack(t, p.Manifest, "function run() return 'foo' end")
	if len(stripped.Manifest.Filters)+len(stripped.Manifest.HideFilters) > 0 || stripped.Digest == p.Digest {
		t.Fatal("stale declarations")
	}
	for _, bad := range []string{
		`-- @filter {"id":"a","title":"PDF","query":"ext:pdf","run":"foo"}`,
		"-- @filter {}", "-- @hide-filter filters", "-- @hide-filter sort\n-- @hide-filter sort",
		`-- @filter {"id":"a","title":"PDF","query":"ext:pdf"} {}`,
	} {
		if _, err := Script(p.Manifest, []byte(bad+"\n"+code)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestRejectUnsafeAndContradictoryFilters(t *testing.T) {
	for _, s := range []string{"in:/tmp", "document", "ext:md invoice", "kind:folder ext:pdf", "kind:folder", "type:image", "size:>9mib size:<1mib", "modified:today modified:7d", "some OR text", `"phrase"`} {
		f := manifest("demo.filter")
		f.Filters = []Filter{{ID: "t", Title: "test", Query: s}}
		if f.Validate() == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, bad := range []string{`hide_filters = ["reset"]`, `hide_filters = ["type-video", "type-video"]`} {
		if _, err := ParseManifest([]byte(strings.Replace(filtersManifest, `hide_filters = ["type-video", "sort"]`, bad, 1))); err == nil {
			t.Error(bad)
		}
	}
}
