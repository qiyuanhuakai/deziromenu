package capfs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

type fakeSearch func(context.Context, protocol.SearchParams) (*model.SearchBatch, error)

func (s fakeSearch) Search(ctx context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
	return s(ctx, p)
}
func TestSearchScopeNeverLeaksGlobalMetadata(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "中文 目录")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	ok := file(t, filepath.Join(dir, "visible.txt"), "ok")
	other := file(t, filepath.Join(root, "hidden.txt"), "forbidden")
	private := file(t, filepath.Join(dir, "private.txt"), "forbidden")
	scope, e := Capture(dir, nil)
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	engine := fakeSearch(func(_ context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		calls++
		if len(p.Query.Filters.InPaths) != 1 || p.Query.Filters.InPaths[0] != dir || p.Limit != 6 || p.RawQuery != "" {
			t.Fatalf("unconstrained query %+v", p)
		}
		count := int64(123456)
		b := &model.SearchBatch{Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, Hint: other, FailedSources: []string{"forbidden"}}, NextCursor: other, Count: model.ResultCount{Matched: &count, Kind: model.CountExact}}
		kind := model.ItemKindFile
		if p.Scope == model.ScopeContent {
			kind = model.ItemKindContentHit
		}
		for _, name := range []string{other, ok, private} {
			snippet := "forbidden"
			if name == ok && p.Scope == model.ScopeContent {
				snippet = strings.Repeat("中", 300)
			}
			b.Items = append(b.Items, model.SearchItem{NativePath: name, DisplayName: "forbidden", DisplayPath: other, Kind: kind, MatchInfo: model.MatchInfo{Snippets: []model.Snippet{{Text: snippet}}}})
		}
		return b, nil
	})
	for _, kind := range []model.SearchScope{model.ScopeFiles, model.ScopeContent} {
		page, e := scope.Search(t.Context(), engine, []string{private}, "text", kind, 6, "")
		if e != nil || len(page.Items) != 1 || page.Coverage != "partial" || page.CountKind != "unknown" || page.Items[0].Path != ok || page.Items[0].Name != "visible.txt" {
			t.Fatalf("%+v %v", page, e)
		}
		if kind == model.ScopeContent && len([]rune(page.Items[0].Snippet)) != 240 {
			t.Fatal("snippet budget")
		}
		b, _ := json.Marshal(page)
		for _, needle := range []string{"hidden.txt", "forbidden", "123456", "private.txt"} {
			if strings.Contains(string(b), needle) {
				t.Fatal(string(b))
			}
		}
	}
	if _, e := scope.Search(t.Context(), engine, nil, `text in:"`+filepath.Join(root, "no-access")+`"`, model.ScopeFiles, 6, ""); e == nil || calls != 2 {
		t.Fatal("outside request reached engine", e, calls)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := scope.Search(canceled, engine, nil, "text", model.ScopeFiles, 6, ""); !errors.Is(e, context.Canceled) || calls != 2 {
		t.Fatal(e)
	}
	if e = os.Rename(dir, dir+"-old"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e := scope.Search(t.Context(), engine, nil, "text", model.ScopeFiles, 6, ""); !errors.Is(e, denied) || calls != 2 {
		t.Fatal("stale root accepted", e)
	}
}
