package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestLinuxCachedTreeOfflineEditsAndLiveWatches(t *testing.T) {
	for _, watch := range []bool{false, true} {
		t.Run(fmt.Sprintf("watch=%v", watch), func(t *testing.T) {
			tmp, root := t.TempDir(), t.TempDir()
			deep := filepath.Join(root, "old", "src")
			if err := os.MkdirAll(deep, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(p, body string) {
				t.Helper()
				if err := os.WriteFile(p, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 400; i++ {
				write(filepath.Join(deep, fmt.Sprintf("entry-%03d.bin", i)), "example")
			}
			write(filepath.Join(deep, "keep.txt"), "existingneedle remains searchable")
			write(filepath.Join(deep, "edit.txt"), "oldneedle")
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			opts := Options{StateDir: filepath.Join(tmp, "state"), IndexDir: filepath.Join(tmp, "index"), DisableWatchers: !watch, DebounceWindow: 35 * time.Millisecond}
			open := func() *Engine {
				t.Helper()
				e, err := Open(opts)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = e.Close() })
				return e
			}
			idle := func(e *Engine) {
				t.Helper()
				if err := e.WaitIdle(ctx); err != nil {
					t.Fatal(err)
				}
			}
			find := func(e *Engine, s string, scope model.SearchScope) bool {
				ast, _ := query.Parse(s)
				b := e.Search(ctx, model.SearchRequest{RequestID: s, Scope: scope, Query: ast, Limit: 5})
				return len(b.Items) == 1
			}
			e := open()
			cp := model.DefaultContentPolicy()
			cp.Enabled = true
			cp.IncludePaths = []string{deep}
			add, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, NamePolicy: model.NamePolicy{Enabled: true}, ContentPolicy: cp})
			if err != nil {
				t.Fatal(err)
			}
			idle(e)
			if !find(e, "existingneedle", model.ScopeContent) {
				t.Fatal("initial extraction failed")
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			e = open()
			if !find(e, "entry-395", model.ScopeFiles) {
				t.Fatal("failed to serve cache immediately")
			}
			idle(e)
			if e.ShardPublishCount() != 0 || e.DeltaStats().DirtyCount != 0 {
				t.Fatal("unchanged tree rewritten")
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(deep, "entry-395.bin"), filepath.Join(deep, "renamed.bin")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(deep, "entry-206.bin")); err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(deep, "newfolder")
			if err := os.Mkdir(folder, 0700); err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(folder, "added.txt"), "freshneedle here")
			write(filepath.Join(deep, "edit.txt"), "differentneedle updated")
			e = open()
			idle(e)
			for _, q := range []string{"renamed", "added.txt", "entry-395", "entry-206"} {
				if got := find(e, q, model.ScopeFiles); got == strings.HasPrefix(q, "entry-") {
					t.Errorf("incorrect offline change for %q: found=%v", q, got)
				}
			}
			for _, q := range []string{"existingneedle", "differentneedle", "freshneedle", "oldneedle"} {
				if got := find(e, q, model.ScopeContent); got == (q == "oldneedle") {
					t.Errorf("incorrect content for %q: found=%v", q, got)
				}
			}
			e.mu.RLock()
			pending := e.contentBytes
			e.mu.RUnlock()
			if pending != 0 {
				t.Errorf("published documents still retaining %d bytes of text", pending)
			}
			if watch {
				st := e.IndexStatus(add.Source.SourceID).Statuses[0]
				if st.WatchCount != 4 {
					t.Errorf("expected root + 3 directory watches, got %d", st.WatchCount)
				}
				write(filepath.Join(folder, "live.txt"), "another text")
				until := time.Now().Add(3 * time.Second)
				for !find(e, "live.txt", model.ScopeFiles) {
					if time.Now().After(until) {
						t.Fatal("no event from new nested directory")
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
		})
	}
}

func TestLinuxContentIsolationAndSubtreeCleanup(t *testing.T) {
	tmp := t.TempDir()
	opts := Options{StateDir: filepath.Join(tmp, "state"), IndexDir: filepath.Join(tmp, "index"), DebounceWindow: 25 * time.Millisecond}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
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
	wait := func() {
		t.Helper()
		if err := e.WaitIdle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	add := func(title string) (string, string) {
		t.Helper()
		root := filepath.Join(tmp, title)
		if err := os.MkdirAll(filepath.Join(root, "sub", "inner"), 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(root, "sub", "inner", title+".txt")
		if err := os.WriteFile(file, []byte(title+"contentmarker"), 0600); err != nil {
			t.Fatal(err)
		}
		cp := model.DefaultContentPolicy()
		cp.Enabled = true
		cp.IncludePaths = []string{root}
		a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, Mode: model.SourceModeDirectoryWalk, NamePolicy: model.NamePolicy{Enabled: true}, ContentPolicy: cp})
		if err != nil {
			t.Fatal(err)
		}
		wait()
		return a.Source.SourceID, root
	}
	found := func(term string, scope model.SearchScope) bool {
		t.Helper()
		ast, err := query.Parse(term)
		if err != nil {
			t.Fatal(err)
		}
		items := e.Search(ctx, model.SearchRequest{Scope: scope, Query: ast, Limit: 10}).Items
		return len(items) == 1
	}
	one, _ := add("first")
	two, root := add("second")
	if !found("firstcontentmarker", model.ScopeContent) || !found("secondcontentmarker", model.ScopeContent) {
		t.Fatal("initial extraction")
	}
	e.RebuildIndex(one, "content")
	wait()
	if !found("secondcontentmarker", model.ScopeContent) {
		t.Error("rebuilding source A invalidated source B")
	}
	if _, err := e.ClearContent(one); err != nil {
		t.Fatal(err)
	}
	wait()
	if found("firstcontentmarker", model.ScopeContent) || !found("first.txt", model.ScopeFiles) {
		t.Error("clearing a source must retain only its names")
	}
	if !found("secondcontentmarker", model.ScopeContent) {
		t.Error("clearing source A invalidated source B")
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	e = open()
	wait()
	if !found("secondcontentmarker", model.ScopeContent) {
		t.Error("source B missing after restart")
	}
	from := filepath.Join(root, "sub")
	outside := filepath.Join(tmp, "movedoutside")
	if err := os.Rename(from, outside); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(4 * time.Second)
	for found("second.txt", model.ScopeFiles) && time.Now().Before(until) {
		time.Sleep(25 * time.Millisecond)
	}
	wait()
	if found("second.txt", model.ScopeFiles) {
		t.Error("a moved-out descendant still matches")
	}
	e.mu.RLock()
	docs := len(e.contentDocs)
	e.mu.RUnlock()
	if docs != 0 {
		t.Errorf("retained %d documents for moved-out subtree", docs)
	}
	if n := e.IndexStatus(two).Statuses[0].Counts.Extracted; n != 0 {
		t.Errorf("reported %d documents after removing subtree", n)
	}
	e.snapMu.RLock()
	cached := len(e.currentSnap.ContentDocs)
	e.snapMu.RUnlock()
	if cached != 0 {
		t.Errorf("snapshot retained %d invalid documents", cached)
	}
	if err := os.Rename(outside, from); err != nil {
		t.Fatal(err)
	}
	until = time.Now().Add(5 * time.Second)
	for (!found("secondcontentmarker", model.ScopeContent) || !found("second.txt", model.ScopeFiles)) && time.Now().Before(until) {
		time.Sleep(25 * time.Millisecond)
	}
	if !found("secondcontentmarker", model.ScopeContent) || !found("second.txt", model.ScopeFiles) {
		t.Errorf("moving a directory back: name=%v content=%v, delta=%+v", found("second.txt", model.ScopeFiles), found("secondcontentmarker", model.ScopeContent), e.DeltaStats())
	}
}

type waitUntilShutdown struct {
	ContentExtractor
	started chan struct{}
}

func (b waitUntilShutdown) Extract(ctx context.Context, _ ExtractInput) (*ExtractOutput, error) {
	close(b.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestLinuxExtractionResumesWithOneQueueSlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	root, base := t.TempDir(), t.TempDir()
	limits := model.DefaultResourceLimits()
	limits.TaskLogBudgetBytes = 256 // even a single job exceeds this soft limit
	limits.FilenameCacheBytes = 1 << 20
	opts := Options{StateDir: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "index"), DisableWatchers: true, Limits: limits}
	const count = 47
	for i := 0; i < count; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("page%02d.txt", i)), []byte(fmt.Sprintf("indexword%02d", i)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	begin := make(chan struct{})
	opts.Extractor = waitUntilShutdown{NewBuiltinFallbackExtractor(), begin}
	open := func() *Engine {
		e, err := Open(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close() })
		return e
	}
	e := open()
	policy := model.DefaultContentPolicy()
	policy.Enabled = true
	policy.IncludePaths = []string{root}
	a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, Mode: model.SourceModeDirectoryWalk, NamePolicy: model.NamePolicy{Enabled: true}, ContentPolicy: policy})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-begin:
	case <-ctx.Done():
		t.Fatal("blocked before first extraction")
	}
	e.taskMu.Lock()
	queued := len(e.taskQueue)
	e.taskMu.Unlock()
	if queued > 1 {
		t.Fatalf("queue exceeded budget: %d", queued)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	opts.Extractor = nil
	e = open()
	found := func(q string) bool {
		t.Helper()
		ast, _ := query.Parse(q)
		b := e.Search(ctx, model.SearchRequest{Scope: model.ScopeContent, Query: ast, Limit: 5})
		return len(b.Items) == 1
	}
	if err := e.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	status := e.IndexStatus(a.Source.SourceID).Statuses[0]
	if status.Counts.Extracted != count || status.Counts.PendingExtract != 0 || !found("indexword46") {
		t.Fatalf("incomplete restart: %+v", status.Counts)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "page46.txt")
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("quietedit46"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	e = open()
	if err := e.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if !found("quietedit46") || found("indexword46") || !found("indexword45") {
		t.Fatal("same-size offline edit with preserved mtime was missed")
	}
	if e.ShardPublishCount() != 0 {
		t.Fatal("content-only update rewrote names")
	}
	e.RebuildIndex(a.Source.SourceID, "content")
	if err := e.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if !found("indexword45") || !found("quietedit46") {
		t.Fatal("tiny queue dropped a content rebuild")
	}
}
