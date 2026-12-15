package core_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestImportedNTFSPreferenceFallsBackToDirectoryWalk(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fallback_file.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	base := t.TempDir()
	eng, err := core.Open(core.Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	caps := eng.Capabilities()
	if caps.NTFSHelper == nil || caps.NTFSAccelerationAvailable {
		t.Fatalf("expected NTFSHelper info with Available=false, got %+v", caps.NTFSHelper)
	}

	// This tests DZN2 importing a preference from Windows. Subscribe before
	// adding the source so even a one-file scan cannot finish unobserved.
	sub, events, _, _ := eng.Subscribe(0)
	defer eng.Unsubscribe(sub)
	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeNTFSAccelerated,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	if addRes.JobID == "" || addRes.Status.Mode != model.SourceModeDirectoryWalk || addRes.Status.FallbackReason == "" {
		t.Fatalf("expected immediate fallback to start a scan, got %+v", addRes.Status)
	}
	// The scan includes durable writes of a shard, a manifest and source
	// state. Its completion deadline is independent of the query timeout.
	scan, stop := context.WithTimeout(t.Context(), 15*time.Second)
	defer stop()
	last := addRes.Status
	sawCommit := false
	for last.State != model.SourceStateReady {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatal("index status subscription closed before ready")
			}
			status, ok := event.Payload.(model.IndexStatus)
			if event.Topic != protocol.EventIndexStatus || !ok || status.SourceID != addRes.Source.SourceID {
				continue
			}
			last = status
			if last.State != model.SourceStateScanning && last.State != model.SourceStateReady {
				t.Fatalf("fallback scan failed at stage %q, state=%s code=%s reason=%s", last.Stage, last.State, last.ErrorCode, last.Reason)
			}
			if last.Stage == model.IndexStageCommitting && last.State == model.SourceStateScanning {
				sawCommit = true
			}
		case <-scan.Done():
			t.Fatalf("fallback scan timeout, last state=%s stage=%s scanned=%d indexed=%d", last.State, last.Stage, last.Counts.Scanned, last.Counts.Indexed)
		}
	}
	if !sawCommit || last.Counts.Indexed == 0 {
		t.Fatalf("ready without publishing the fallback index: committing=%t counts=%+v", sawCommit, last.Counts)
	}
	if err := eng.WaitIdle(scan); err != nil {
		t.Fatalf("index ready but still busy, generation %d: %v", last.Generation, err)
	}
	stop()

	stRes := eng.IndexStatus(addRes.Source.SourceID)
	if len(stRes.Statuses) != 1 {
		t.Fatalf("expected 1 status, got %d", len(stRes.Statuses))
	}
	st := stRes.Statuses[0]
	if st.RequestedMode != model.SourceModeNTFSAccelerated {
		t.Fatalf("expected RequestedMode=ntfs_accelerated, got %q", st.RequestedMode)
	}
	if st.Mode != model.SourceModeDirectoryWalk {
		t.Fatalf("expected effective fallback Mode=directory_walk, got %q", st.Mode)
	}
	if st.FallbackReason == "" {
		t.Fatalf("expected non-empty FallbackReason when NTFS helper is absent")
	}

	manifest, err := core.ReadManifest(filepath.Join(base, "index"))
	if err != nil || manifest.Generation != last.Generation || manifest.Generation != st.Generation || manifest.NameEntryCount != int(st.Counts.Indexed) || manifest.NameShardSHA256 == "" {
		t.Fatalf("published fallback manifest: %+v, status=%+v, error=%v", manifest, st, err)
	}
	index, err := core.OpenDZN2Mapped(filepath.Join(base, "index", manifest.NameShardFile), manifest.NameShardSHA256)
	if err != nil {
		t.Fatalf("cannot reopen committed fallback index: %v", err)
	}
	n := index.Count()
	if err := index.Close(); err != nil || n != manifest.NameEntryCount {
		t.Fatalf("reopened %d entries, expected %d: %v", n, manifest.NameEntryCount, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ast, _ := query.Parse("fallback_file")
	batch := eng.Search(ctx, model.SearchRequest{RequestID: "fb1", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(batch.Items) != 1 || batch.Items[0].DisplayName != "fallback_file.txt" {
		t.Fatalf("expected fallback_file.txt from directory walk, got %+v", batch.Items)
	}
}
