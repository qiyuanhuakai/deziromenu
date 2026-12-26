package appcore

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func TestSearchOrderingAcrossQuickEditsAndReturn(t *testing.T) {
	engine := newMockEngine()
	engine.searchFn = func(ctx context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		if p.RawQuery != "documents" {
			<-ctx.Done()
		}
		return &model.SearchBatch{QuerySequence: p.QuerySequence, Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, State: model.CoverageComplete}, Items: []model.SearchItem{{ResultID: p.RawQuery, DisplayName: p.RawQuery, Kind: model.ItemKindFile}, {ResultID: "other", DisplayName: "other", Kind: model.ItemKindFile}}}, nil
	}
	c := newTestCore(t, newMockDesktop(), engine)
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionOpenSearch})
	do(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	for i, q := range []string{"d", "do", "dooc", "do", "doc", "docu", "docum", "documen", "document", "documents"} {
		do(Action{Type: ActionSetQuery, EditSequence: uint64(i + 1), Query: q})
	}
	do(Action{Type: ActionSetFilterChips, FilterChips: model.QueryFilters{Extensions: []string{"txt"}}})
	do(Action{Type: ActionSetSort, Sort: model.SortModifiedAsc})
	do(Action{Type: ActionSetSort, Sort: model.SortRelevance})
	waitUntil(t, time.Second, func() bool { return !c.Snapshot().SearchInProgress })
	current := c.Snapshot()
	if len(current.FlatResults) != 2 || current.FlatResults[0].ResultID != "documents" || current.Sort != model.SortRelevance || len(current.FilterChips.Extensions) != 1 {
		t.Fatal("stale edit, sort or filter", current.RawQuery, current.FlatResults)
	}
	current.FlatResults[0].DisplayName = "modified by caller"
	if c.Snapshot().FlatResults[0].DisplayName != "documents" {
		t.Fatal("public snapshot mutated the publisher")
	}
	do(Action{Type: ActionSelectResult, ResultID: "other"})
	calls := engine.searchCalls.Load()
	for range 3 {
		do(Action{Type: ActionToggleSurface})
		do(Action{Type: ActionToggleSurface})
		do(Action{Type: ActionLibrary, LibraryOp: "list"})
		do(Action{Type: ActionViewBack})
	}
	after := c.Snapshot()
	if after.SelectedResultID != "other" || len(after.FlatResults) != 2 || after.Surface != model.SurfaceSearch || engine.searchCalls.Load() != calls {
		t.Fatalf("return lost selection or re-queried: %s %d -> %d", after.SelectedResultID, calls, engine.searchCalls.Load())
	}
}
func TestLatePageCannotFinishNewRequest(t *testing.T) {
	c := &Core{querySeq: 10, activeRequestID: "page-2", backendInstanceID: "now"}
	for _, ev := range []internalEvent{{querySeq: 10, requestID: "page-1"}, {querySeq: 9, requestID: "page-2"}, {querySeq: 10, requestID: "page-2", instanceID: "old"}, {querySeq: 10, requestID: "__debounce_fire__"}} {
		if c.acceptSearchEventLocked(ev) {
			t.Fatalf("accepted %q", ev.requestID)
		}
	}
	if !c.acceptSearchEventLocked(internalEvent{querySeq: 10, requestID: "page-2", instanceID: "now"}) {
		t.Fatal("lost response")
	}
}
func TestNoConfigReplacementWhenSettingsUnchanged(t *testing.T) {
	c := newTestCore(t, newMockDesktop(), nil)
	set := func() {
		if err := c.DispatchSync(Action{Type: ActionSetOpacity, Opacity: .71}); err != nil {
			t.Fatal(err)
		}
	}
	set()
	fi, err := os.Stat(c.opts.Paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	set()
	current, err := os.Stat(c.opts.Paths.ConfigFile)
	if err != nil || !os.SameFile(fi, current) {
		t.Fatal("identical setting rewrote config")
	}
}
