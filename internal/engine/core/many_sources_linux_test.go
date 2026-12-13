package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestLinuxMoreThan32Locations(t *testing.T) {
	base, root := t.TempDir(), t.TempDir()
	opts := Options{StateDir: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "index"), DisableWatchers: true, Extractor: NewBuiltinFallbackExtractor()}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	open := func() *Engine {
		e, err := Open(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close() })
		return e
	}
	e := open()
	idle := func() {
		t.Helper()
		if err := e.WaitIdle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	add := func(dir string) string {
		a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: dir, Mode: model.SourceModeAuto, NamePolicy: model.NamePolicy{Enabled: true}})
		if err != nil {
			t.Fatal(err)
		}
		idle()
		return a.Source.SourceID
	}
	find := func(q string, scope model.SearchScope) []model.SearchItem {
		t.Helper()
		ast, err := query.Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		b := e.Search(ctx, model.SearchRequest{Scope: scope, Query: ast, Limit: 100})
		if b.Error != nil {
			t.Fatal(b.Error)
		}
		return b.Items
	}
	for i := 0; i < 35; i++ {
		dir := filepath.Join(root, fmt.Sprintf("dir%02d", i))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("multilocation-%02d.txt", i)), []byte("pickthisdoc"), 0600); err != nil {
			t.Fatal(err)
		}
		add(dir)
	}
	verify := func(want int) {
		t.Helper()
		if hits := find("multilocation", model.ScopeFiles); len(hits) != want {
			t.Fatalf("got %d distinct files, want %d", len(hits), want)
		}
		e.mu.RLock()
		defer e.mu.RUnlock()
		for id, src := range e.sources {
			if n := e.countEntriesForSourceLocked(id); n < 1 {
				t.Fatalf("lost membership of %s, count %d", src.source.NativeRoot, n)
			}
		}
	}
	verify(35)
	parent := add(root)
	verify(35)
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = open()
	idle()
	if n := e.ShardPublishCount(); n != 0 {
		t.Fatalf("%d unexpected publishes on restart", n)
	}
	verify(35)
	var last string
	for _, s := range e.ListSources().Sources {
		if s.SourceID != parent {
			last = s.SourceID
		}
	}
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	if _, err := e.ConfigureContent(protocol.ContentConfigureParams{SourceID: last, ContentPolicy: &cp}); err != nil {
		t.Fatal(err)
	}
	idle()
	if hits := find("pickthisdoc", model.ScopeContent); len(hits) != 1 {
		t.Fatalf("got %d documents", len(hits))
	}
	if _, err := e.RemoveSource(parent); err != nil {
		t.Fatal(err)
	}
	idle()
	verify(35)
	for _, s := range e.ListSources().Sources[:4] {
		if _, err := e.RemoveSource(s.SourceID); err != nil {
			t.Fatal(err)
		}
	}
	idle()
	verify(31)
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = open()
	idle()
	verify(31)
}
