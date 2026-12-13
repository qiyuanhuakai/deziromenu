package core_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// TestV014_LiveThrottledScanProgressDuringOrdinaryWalk proves that ordinary directory walks
// stream live EventIndexStatus progress ticks (State=scanning, Counts.Scanned > 0, Mode=directory_walk)
// before completing with State=ready and full Counts.Indexed.
func TestV014_LiveThrottledScanProgressDuringOrdinaryWalk(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "tree")
	for d := 0; d < 25; d++ {
		dir := filepath.Join(root, fmt.Sprintf("dir_%02d", d))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for f := 0; f < 100; f++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file_%03d.txt", f)), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	eng, err := core.Open(core.Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	_, evCh, _, _ := eng.Subscribe(0)
	var mu sync.Mutex
	var statusEvents []model.IndexStatus
	stopCollect := make(chan struct{})
	var collectWG sync.WaitGroup
	collectWG.Add(1)
	go func() {
		defer collectWG.Done()
		for {
			select {
			case <-stopCollect:
				return
			case ev := <-evCh:
				if ev.Topic == protocol.EventIndexStatus {
					if st, ok := ev.Payload.(model.IndexStatus); ok {
						mu.Lock()
						statusEvents = append(statusEvents, st)
						mu.Unlock()
					}
				}
			}
		}
	}()

	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeDirectoryWalk,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	close(stopCollect)
	collectWG.Wait()

	mu.Lock()
	defer mu.Unlock()
	sawScanningWithProgress := false
	sawReadyWithIndexed := false
	for _, st := range statusEvents {
		if st.SourceID != addRes.Source.SourceID {
			continue
		}
		if st.State == model.SourceStateScanning && st.Counts.Scanned > 0 && st.Mode == model.SourceModeDirectoryWalk {
			sawScanningWithProgress = true
		}
		if st.State == model.SourceStateReady && st.Counts.Indexed >= 2500 {
			sawReadyWithIndexed = true
		}
	}
	if !sawScanningWithProgress {
		t.Fatalf("expected live throttled EventIndexStatus with State=scanning and Counts.Scanned>0 during 2,500+ file walk; got %d events: %+v", len(statusEvents), statusEvents)
	}
	if !sawReadyWithIndexed {
		t.Fatalf("expected final EventIndexStatus with State=ready and Counts.Indexed>=2500; got %+v", statusEvents)
	}
}
