package library

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestCatalogAtomicRevisionsAndCorruption(t *testing.T) {
	root := t.TempDir()
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path(root))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("eager data creation")
	}
	m := Mutation{Entry: Entry{Title: "报告", Enabled: true, Kind: Search, Preset: &Preset{Scope: model.ScopeFiles, Sort: model.SortModifiedDesc, Query: "report", Filters: model.QueryFilters{Modified: []model.TimeRangeFilter{{RawExpr: "7d"}}}}}}
	n, e, err := c.Apply(t.Context(), root, m)
	if err != nil || len(n.Entries) != 1 || len(c.Entries) != 0 {
		t.Fatal(e, err)
	}
	loaded, err := Load(root)
	if err != nil || loaded.Entries[0].Revision != e.Revision {
		t.Fatal(err)
	}
	prev := e
	e.Title = "recent"
	n, e, err = loaded.Apply(t.Context(), root, Mutation{Entry: e})
	if err != nil || e.ID != prev.ID || e.Revision == prev.Revision {
		t.Fatal(err)
	}
	if _, _, err = n.Apply(t.Context(), root, Mutation{Entry: prev, Delete: true}); !errors.Is(err, command.ErrStale) {
		t.Fatal(err)
	}
	n, _, err = n.Apply(t.Context(), root, Mutation{Entry: e, Delete: true})
	if err != nil || len(n.Entries) != 0 {
		t.Fatal(err)
	}
	for _, data := range []string{`{"schema_version":2}`, `{`, `{"schema_version":1,"future":true}`, `{"schema_version":1}{}`} {
		if err := os.WriteFile(path(root), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		bad, err := Load(root)
		if err == nil || !bad.ReadOnly {
			t.Fatal("missing read-only protection")
		}
		if _, _, err := bad.Apply(t.Context(), root, m); err == nil {
			t.Fatal("overwrote invalid data")
		}
		b, _ := os.ReadFile(path(root))
		if string(b) != data {
			t.Fatal("data changed")
		}
	}
}
func TestPresetReevaluatesDates(t *testing.T) {
	now := time.Date(2026, 1, 20, 12, 0, 0, 0, time.UTC)
	before := now.AddDate(0, 0, -2)
	f := model.QueryFilters{Modified: []model.TimeRangeFilter{{RawExpr: "7d"}, {Before: &before}}}
	a, err := query.ResolveDates(f, now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := query.ResolveDates(f, now.Add(24*time.Hour))
	if err != nil || !a.Modified[0].After.Add(24*time.Hour).Equal(*b.Modified[0].After) || !before.Equal(*b.Modified[1].Before) || f.Modified[0].After != nil {
		t.Fatal(a, b, err)
	}
}
