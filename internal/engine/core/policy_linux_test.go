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

func TestLinuxPauseDuringExtractionAndRestore(t *testing.T) {
	base, root := t.TempDir(), t.TempDir()
	for i := 0; i < 32; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("doc%02d.txt", i)), []byte("text version"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	opts := Options{StateDir: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "index"), Extractor: waitUntilShutdown{NewBuiltinFallbackExtractor(), start}, Limits: model.DefaultResourceLimits()}
	opts.Limits.TaskLogBudgetBytes = 256
	e, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	cp.IncludePaths = []string{root}
	a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, NamePolicy: model.NamePolicy{Enabled: true}, ContentPolicy: cp})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-start:
	case <-time.After(4 * time.Second):
		t.Fatal("no extraction")
	}
	id := a.Source.SourceID
	e.PauseIndex(id)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	if err := e.WaitIdle(ctx); err != nil {
		t.Fatalf("pause left extraction or producer running: %v", err)
	}
	if e.pendingDocuments(id) != 0 || e.IndexStatus(id).Statuses[0].State != model.SourceStatePaused {
		t.Fatal("indexing after pause")
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "late.txt"), []byte("late arrival"), 0600); err != nil {
		t.Fatal(err)
	}
	opts.Extractor = nil
	e, err = Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if s := e.IndexStatus(id).Statuses[0]; s.State != model.SourceStatePaused || s.Counts.PendingExtract != 0 {
		t.Fatalf("lost pause on restart: %+v", s)
	}
	e.mu.RLock()
	w := e.sources[id].watcher
	e.mu.RUnlock()
	if w != nil {
		t.Fatal("paused root registered inotify watch")
	}
	e.ResumeIndex(id)
	if err := e.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if s := e.IndexStatus(id).Statuses[0]; s.State != model.SourceStateReady || s.Counts.Extracted != 33 {
		t.Fatalf("resume missed documents: %+v", s)
	}
}

func TestLinuxUpdatePolicyWatcherAndRename(t *testing.T) {
	base, root := t.TempDir(), t.TempDir()
	child := filepath.Join(root, "b")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	put := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(child, name), []byte("source text"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("early.txt")
	e, err := Open(Options{StateDir: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "index"), DebounceWindow: 25 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	excluded := model.NamePolicy{Enabled: true, ExcludePaths: []string{child}}
	a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, NamePolicy: excluded})
	if err != nil {
		t.Fatal(err)
	}
	id := a.Source.SourceID
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	wait := func() {
		t.Helper()
		if err := e.WaitIdle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	find := func(name string) bool {
		ast, _ := query.Parse(name)
		return len(e.Search(ctx, model.SearchRequest{Scope: model.ScopeFiles, Query: ast, Limit: 5}).Items) > 0
	}
	wait()
	if find("early.txt") {
		t.Fatal("exclusion ignored")
	}
	dis := "project"
	before := e.ShardPublishCount()
	r, err := e.UpdateSource(protocol.SourcesUpdateParams{SourceID: id, DisplayName: &dis})
	if err != nil {
		t.Fatal(err)
	}
	wait()
	if r.JobID != "" || before != e.ShardPublishCount() || r.Source.DisplayName != dis {
		t.Fatal("renaming triggered an index scan")
	}
	include := model.NamePolicy{Enabled: true}
	if _, err = e.UpdateSource(protocol.SourcesUpdateParams{SourceID: id, NamePolicy: &include}); err != nil {
		t.Fatal(err)
	}
	wait()
	if !find("early.txt") {
		t.Fatal("unexcluded directory not found")
	}
	put("afterreset.txt")
	until := time.Now().Add(3 * time.Second)
	for !find("afterreset.txt") && time.Now().Before(until) {
		time.Sleep(35 * time.Millisecond)
	}
	if !find("afterreset.txt") {
		t.Fatal("newly enabled directory did not receive events")
	}
	before = e.ShardPublishCount()
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	cp.IncludePaths = []string{child}
	if _, err = e.UpdateSource(protocol.SourcesUpdateParams{SourceID: id, ContentPolicy: &cp}); err != nil {
		t.Fatal(err)
	}
	wait()
	if before != e.ShardPublishCount() || e.IndexStatus(id).Statuses[0].Counts.Extracted != 2 {
		t.Fatal("content update rewrote file names or did not extract the directory")
	}
	if _, err = e.UpdateSource(protocol.SourcesUpdateParams{SourceID: id, NamePolicy: &excluded}); err != nil {
		t.Fatal(err)
	}
	if find("early.txt") {
		t.Fatal("revoked path visible during update")
	}
	wait()
	if find("afterreset.txt") || e.IndexStatus(id).Statuses[0].Counts.Extracted != 0 {
		t.Fatal("excluded directory still indexed")
	}
}
