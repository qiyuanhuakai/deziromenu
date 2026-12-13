package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestLinuxPrivateContentScopeAndPagination(t *testing.T) {
	base, root, names := t.TempDir(), t.TempDir(), t.TempDir()
	chosen, other := filepath.Join(root, "in"), filepath.Join(root, "out")
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	opts := Options{StateDir: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "index"), Extractor: NewBuiltinFallbackExtractor(), DebounceWindow: 25 * time.Millisecond}
	open := func() *Engine {
		e, err := Open(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close() })
		return e
	}
	for _, dir := range []string{names, chosen, other} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(dir, file, body string) {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		write(chosen, fmt.Sprintf("aa-example-%02d.txt", i), "insidebody")
	}
	write(other, "outside-example.txt", "outsidebody")
	write(names, "zz-example.txt", "unselected")
	e := open()
	idle := func() {
		t.Helper()
		if err := e.WaitIdle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	cp.IncludePaths = []string{chosen}
	a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, NamePolicy: model.NamePolicy{Enabled: false}, ContentPolicy: cp})
	if err != nil {
		t.Fatal(err)
	}
	id := a.Source.SourceID
	idle()
	b, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: names, NamePolicy: model.NamePolicy{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	idle()
	search := func(q string, scope model.SearchScope) model.SearchBatch {
		ast, err := query.Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		return e.Search(ctx, model.SearchRequest{Scope: scope, Query: ast, Sort: model.SortNameAsc, Limit: 1})
	}
	expect := func(q string, n int) {
		t.Helper()
		b := search(q, model.ScopeContent)
		if len(b.Items) != n {
			t.Fatalf("query %s returned %d results: %v", q, len(b.Items), b.Error)
		}
	}
	expect("insidebody", 1)
	expect("outsidebody", 0)
	verify := func() {
		t.Helper()
		b := search("example", model.ScopeFiles)
		if len(b.Items) != 1 || b.Items[0].DisplayName != "zz-example.txt" || b.NextCursor != "" || b.Count.Matched == nil || *b.Count.Matched != 1 {
			t.Fatalf("private files displaced results: items=%d count=%+v next=%q", len(b.Items), b.Count, b.NextCursor)
		}
	}
	verify()
	e.PauseIndex(id)
	expect("insidebody", 0)
	e.PauseIndex(b.Source.SourceID)
	if len(search("example", model.ScopeFiles).Items) > 0 {
		t.Fatal("paused root exposed")
	}
	e.ResumeIndex("")
	idle()
	verify()
	expect("insidebody", 1)
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = open()
	idle()
	expect("insidebody", 1)
	verify()
	cp.IncludePaths = []string{other}
	if _, err := e.ConfigureContent(protocol.ContentConfigureParams{SourceID: id, ContentPolicy: &cp}); err != nil {
		t.Fatal(err)
	}
	idle()
	expect("insidebody", 0)
	expect("outsidebody", 1)
	write(other, "fresh-example.txt", "freshneedle")
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && len(search("freshneedle", model.ScopeContent).Items) == 0; {
		time.Sleep(40 * time.Millisecond)
	}
	expect("freshneedle", 1)
	verify()
	if _, err := e.ClearContent(id); err != nil {
		t.Fatal(err)
	}
	idle()
	expect("freshneedle", 0)
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = open()
	idle()
	expect("freshneedle", 0)
	verify()
	e.snapMu.RLock()
	count := e.currentSnap.NameIndex.Count()
	e.snapMu.RUnlock()
	if count != 2 {
		t.Fatalf("disabled content-only root left private records on disk: %d, want only 2 public entries", count)
	}
	if s := e.IndexStatus(id).Statuses[0]; s.WatchCount != 0 {
		t.Fatalf("watching disabled location %d", s.WatchCount)
	}
	if _, err := e.ConfigureContent(protocol.ContentConfigureParams{SourceID: id, ContentPolicy: &cp}); err != nil {
		t.Fatal(err)
	}
	idle()
	expect("freshneedle", 1)
	verify()
}

func TestLinuxConfigRollbackAndExclusions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	base, root := t.TempDir(), t.TempDir()
	opts := Options{StateDir: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "index"), Extractor: NewBuiltinFallbackExtractor()}
	if err := os.WriteFile(filepath.Join(root, "kept.txt"), []byte("keptdocumentbody"), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e != nil {
			_ = e.Close()
		}
	}()
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	cp.IncludePaths = []string{root}
	add, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, NamePolicy: model.NamePolicy{Enabled: true}, ContentPolicy: cp})
	if err != nil {
		t.Fatal(err)
	}
	verify := func(n int) {
		t.Helper()
		if err := e.WaitIdle(ctx); err != nil {
			t.Fatal(err)
		}
		q, _ := query.Parse("keptdocumentbody")
		b := e.Search(ctx, model.SearchRequest{Scope: model.ScopeContent, Query: q, Limit: 5})
		if len(b.Items) != n {
			t.Fatalf("content count=%d want %d error=%v", len(b.Items), n, b.Error)
		}
	}
	verify(1)
	original := e.ListSources()
	limits := e.Capabilities().ResourceLimits
	budget := int64(1024)
	other := cp
	other.IncludePaths = []string{root, t.TempDir()}
	rev := e.policyRevision
	for _, bad := range []protocol.ContentConfigureParams{
		{SourceID: "missing", ContentDiskBudgetBytes: &budget, GlobalContentExcludeGlobs: []string{"*.txt"}},
		{ContentPolicy: &other, GlobalContentExcludeGlobs: []string{"*.txt"}},
		{SourceID: add.Source.SourceID, ContentPolicy: &other, ContentDiskBudgetBytes: &budget},
	} {
		if _, err := e.ConfigureContent(bad); err == nil {
			t.Fatal("invalid policy accepted")
		}
		got := e.ListSources()
		if !reflect.DeepEqual(got.GlobalContentExcludeGlobs, original.GlobalContentExcludeGlobs) || !reflect.DeepEqual(got.Sources, original.Sources) || e.policyRevision != rev || e.Capabilities().ResourceLimits.ContentDiskBudgetBytes != limits.ContentDiskBudgetBytes {
			t.Fatalf("partial change after failed configuration %+v", got)
		}
		verify(1)
	}
	for i, globs := range [][]string{{"*.txt"}, {}} {
		if _, err := e.ConfigureContent(protocol.ContentConfigureParams{GlobalContentExcludeGlobs: globs}); err != nil {
			t.Fatal(err)
		}
		verify(i)
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		e, err = Open(opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(e.ListSources().GlobalContentExcludeGlobs) != len(globs) {
			t.Fatalf("lost persisted exclusions %v", globs)
		}
		verify(i)
	}
}
