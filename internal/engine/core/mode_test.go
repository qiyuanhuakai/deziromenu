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
	_ = os.WriteFile(filepath.Join(root, "fallback_file.txt"), []byte("hello"), 0o600)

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

	// Request NTFS accelerated mode: MUST fall back cleanly to ordinary directory walk and still index files!
	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeNTFSAccelerated,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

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

	ast, _ := query.Parse("fallback_file")
	batch := eng.Search(ctx, model.SearchRequest{RequestID: "fb1", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(batch.Items) != 1 {
		t.Fatalf("expected fallback walk to index fallback_file.txt, got %d items", len(batch.Items))
	}
}
