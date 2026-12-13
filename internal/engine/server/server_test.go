package server_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func testIPCAddress(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\DeziroMenu-srvtest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	return filepath.Join(t.TempDir(), "run", "deziromenud.sock")
}

func TestIPCServerClientEndToEnd(t *testing.T) {
	base := t.TempDir()
	eng, err := core.Open(core.Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		OwnerMode:       model.OwnerModeDaemon,
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	addr := testIPCAddress(t)
	srv, err := server.New(server.Options{
		IPCAddress: addr,
		Engine:     eng,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()

	cli := client.New(client.Options{
		IPCAddress: addr,
		ClientName: "server-test",
	})
	defer cli.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Handshake verifies protocol version, instance ID, owner mode, and capabilities.
	hello, err := cli.Hello(ctx)
	if err != nil {
		t.Fatalf("Hello: %v", err)
	}
	if hello.ProtocolVersion != protocol.Version || hello.OwnerMode != model.OwnerModeDaemon || hello.InstanceID == "" {
		t.Fatalf("unexpected hello: %+v", hello)
	}

	// 2. Subscribe to events.
	var eventCount atomic.Int32
	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()
	subRes, err := cli.Subscribe(subCtx, 0, func(f protocol.Frame) {
		eventCount.Add(1)
	})
	if err != nil || subRes.SubscriptionID == "" {
		t.Fatalf("Subscribe failed: res=%+v err=%v", subRes, err)
	}

	// 3. Add a real directory source, index, and search via IPC.
	dataRoot := t.TempDir()
	_ = os.WriteFile(filepath.Join(dataRoot, "quarterly_budget_2026.txt"), []byte("DeziroMenu IPC search text"), 0o600)

	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	addRes, err := cli.SourcesAdd(ctx, protocol.SourcesAddParams{
		NativeRoot:    dataRoot,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cp,
	})
	if err != nil || addRes.Source.SourceID == "" {
		t.Fatalf("SourcesAdd: res=%+v err=%v", addRes, err)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}
	fresh, err := cli.Hello(ctx)
	if err != nil || fresh.InstanceID != hello.InstanceID || len(fresh.Sources) != 1 || fresh.Sources[0].SourceID != addRes.Source.SourceID {
		t.Fatalf("Hello returned stale capabilities or sources on a live connection: %+v %v", fresh, err)
	}
	time.Sleep(300 * time.Millisecond)

	ast, _ := query.Parse("quarterly_budget")
	fileBatch, err := cli.Search(ctx, protocol.SearchParams{
		QuerySequence: 1,
		Scope:         model.ScopeFiles,
		Query:         ast,
		Limit:         10,
	})
	if err != nil || len(fileBatch.Items) != 1 {
		t.Fatalf("IPC file Search failed: err=%v batch=%+v", err, fileBatch)
	}

	astContent, _ := query.Parse("IPC search")
	contentBatch, err := cli.Search(ctx, protocol.SearchParams{
		QuerySequence: 2,
		Scope:         model.ScopeContent,
		Query:         astContent,
		Limit:         10,
	})
	if err != nil || len(contentBatch.Items) != 1 {
		t.Fatalf("IPC content Search failed: err=%v batch=%+v", err, contentBatch)
	}

	// 4. Diagnostics summary returns sanitized stats.
	diag, err := cli.DiagnosticsSummary(ctx, false)
	if err != nil || !diag.Sanitized || diag.InstanceID != hello.InstanceID {
		t.Fatalf("DiagnosticsSummary unexpected: err=%v diag=%+v", err, diag)
	}

	// 4b. Low-Memory Mode memory.trim RPC clears caches and reports before/after memory snapshots.
	trimRes, err := cli.TrimMemory(ctx)
	if err != nil {
		t.Fatalf("TrimMemory RPC failed: %v", err)
	}
	if !trimRes.WorkingSetTrimmed || trimRes.Before.GoHeapBytes == 0 || trimRes.After.GoHeapBytes == 0 {
		t.Fatalf("unexpected TrimMemory result: %+v", trimRes)
	}
	// Verify search continues working cleanly after memory.trim.
	fileBatchAfterTrim, err := cli.Search(ctx, protocol.SearchParams{
		QuerySequence: 3,
		Scope:         model.ScopeFiles,
		Query:         ast,
		Limit:         10,
	})
	if err != nil || len(fileBatchAfterTrim.Items) != 1 {
		t.Fatalf("IPC file Search after TrimMemory failed: err=%v batch=%+v", err, fileBatchAfterTrim)
	}

	// 4c. content.configure RPC end-to-end: toggle off -> search 0 -> toggle back on -> search 1.
	cpOff := cp
	cpOff.Enabled = false
	cfgOffRes, err := cli.ContentConfigure(ctx, protocol.ContentConfigureParams{
		SourceID:      addRes.Source.SourceID,
		ContentPolicy: &cpOff,
	})
	if err != nil || cfgOffRes.Source == nil || cfgOffRes.Source.ContentPolicy.Enabled {
		t.Fatalf("ContentConfigure(off) failed: err=%v res=%+v", err, cfgOffRes)
	}
	contentBatchOff, err := cli.Search(ctx, protocol.SearchParams{
		QuerySequence: 4,
		Scope:         model.ScopeContent,
		Query:         astContent,
		Limit:         10,
	})
	if err != nil || len(contentBatchOff.Items) != 0 {
		t.Fatalf("expected 0 IPC content results after disabling via content.configure, err=%v got=%d", err, len(contentBatchOff.Items))
	}
	cpOn := cp
	cpOn.Enabled = true
	cfgOnRes, err := cli.ContentConfigure(ctx, protocol.ContentConfigureParams{
		SourceID:      addRes.Source.SourceID,
		ContentPolicy: &cpOn,
	})
	if err != nil || cfgOnRes.Source == nil || !cfgOnRes.Source.ContentPolicy.Enabled {
		t.Fatalf("ContentConfigure(on) failed: err=%v res=%+v", err, cfgOnRes)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle after ContentConfigure(on): %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	contentBatchOn, err := cli.Search(ctx, protocol.SearchParams{
		QuerySequence: 5,
		Scope:         model.ScopeContent,
		Query:         astContent,
		Limit:         10,
	})
	if err != nil || len(contentBatchOn.Items) != 1 {
		t.Fatalf("expected 1 IPC content result after re-enabling via content.configure, err=%v got=%d", err, len(contentBatchOn.Items))
	}

	if eventCount.Load() == 0 {
		t.Fatalf("expected at least one subscription event")
	}

	// 5. Pause/Resume/Stop lifecycle.
	pauseRes, err := cli.IndexPause(ctx, addRes.Source.SourceID)
	if err != nil || len(pauseRes.Statuses) != 1 || pauseRes.Statuses[0].State != model.SourceStatePaused {
		t.Fatalf("IndexPause unexpected: err=%v res=%+v", err, pauseRes)
	}
	// Watchers are disabled in this test. Resume must reconcile the gap
	// before it can report Ready, including any changes made while paused.
	if err := os.WriteFile(filepath.Join(dataRoot, "created_while_paused.txt"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	resumeRes, err := cli.IndexResume(ctx, addRes.Source.SourceID)
	if err != nil || len(resumeRes.Statuses) != 1 || resumeRes.Statuses[0].State != model.SourceStateCatchingUp || resumeRes.JobID == "" {
		t.Fatalf("IndexResume unexpected: err=%v res=%+v", err, resumeRes)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := cli.IndexStatus(ctx, addRes.Source.SourceID)
	if err != nil || len(status.Statuses) != 1 || status.Statuses[0].State != model.SourceStateReady {
		t.Fatalf("after resume: err=%v progress=%+v", err, status)
	}
	ast, _ = query.Parse("created_while_paused")
	batch, err := cli.Search(ctx, protocol.SearchParams{QuerySequence: 8, Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if err != nil || len(batch.Items) != 1 {
		t.Fatalf("resume missed file: %v %+v", err, batch)
	}

	stopRes, err := cli.DaemonStop(ctx, "test_complete")
	if err != nil || !stopRes.Accepted {
		t.Fatalf("DaemonStop failed: err=%v res=%+v", err, stopRes)
	}

	select {
	case <-srv.StopCh():
	case <-time.After(2 * time.Second):
		t.Fatalf("server did not stop after DaemonStop")
	}
	<-srvDone
	select {
	case <-subRes.Disconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("event stream did not notify the subscriber when its connection closed")
	}
}
