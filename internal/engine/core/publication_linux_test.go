package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

type publicationBarrier struct {
	ContentExtractor
	started, release chan struct{}
}

func (b publicationBarrier) Extract(ctx context.Context, in ExtractInput) (*ExtractOutput, error) {
	if in.Priority != PriorityBackground {
		return b.ContentExtractor.Extract(ctx, in)
	}
	close(b.started)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.release:
		return b.ContentExtractor.Extract(ctx, in)
	}
}

// Stop the writer between extraction and the first searchable content snapshot.
// Neither a status poll nor a completion event can report this as searchable.
func TestLinuxReadyAfterPublication(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	base, root := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "test.txt"), []byte("publicationmarker"), 0600); err != nil {
		t.Fatal(err)
	}
	barrier := publicationBarrier{NewBuiltinFallbackExtractor(), make(chan struct{}), make(chan struct{})}
	e, err := Open(Options{StateDir: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "index"), DisableWatchers: true, Extractor: barrier})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	_, startup, _, _ := e.Subscribe(0)
	a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, NamePolicy: model.NamePolicy{Enabled: true}, ContentPolicy: cp})
	if err != nil {
		t.Fatal(err)
	}
	id := a.Source.SourceID
	read := func() model.IndexStatus { return e.IndexStatus(id).Statuses[0] }
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-barrier.started:
	}
	// Independent of scheduling speed, extraction must be announced by
	// the time the extractor enters, even for a one-file batch.
	seen := false
	for len(startup) > 0 {
		if st, ok := (<-startup).Payload.(model.IndexStatus); ok && st.SourceID == id && st.Stage == model.IndexStageExtracting {
			seen = true
		}
	}
	if !seen {
		t.Fatal("extractor started before the stage change was delivered")
	}
	for read().State != model.SourceStateReady && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	_, events, _, _ := e.Subscribe(e.EventSeq())
	ast, _ := query.Parse("publicationmarker")
	search := func() model.SearchBatch {
		return e.Search(ctx, model.SearchRequest{Scope: model.ScopeContent, Query: ast, Limit: 5})
	}
	func() {
		e.publishMu.Lock()
		defer e.publishMu.Unlock()
		close(barrier.release)
		for {
			select {
			case ev := <-events:
				st, ok := ev.Payload.(model.IndexStatus)
				if !ok || st.Counts.Extracted != 1 || st.Counts.PendingExtract != 0 {
					continue
				}
				b := search()
				if b.Coverage.Complete || !b.Coverage.Building || b.Coverage.State != model.CoverageBuilding {
					t.Fatalf("incomplete snapshot advertised as complete: %+v", b.Coverage)
				}
				if st.Stage != model.IndexStageCommitting || read().Stage != model.IndexStageCommitting || len(b.Items) != 0 {
					t.Fatalf("premature content completion, event stage=%s polled stage=%s", st.Stage, read().Stage)
				}
				return
			case <-ctx.Done():
				t.Fatalf("missing progress event, last status %+v", read())
			}
		}
	}()
	if err := e.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	b := search()
	if st := read(); st.Stage != model.IndexStageReady || st.Counts.PendingExtract != 0 || st.Counts.Extracted != 1 || len(b.Items) != 1 || !b.Coverage.Complete || b.Coverage.Building {
		t.Fatalf("missing published content: %+v", st)
	}
}
