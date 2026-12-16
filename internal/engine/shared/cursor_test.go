package shared

import (
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestCursorPreservesSearchAndRelativeDate(t *testing.T) {
	now := time.Date(2026, 2, 2, 23, 59, 55, 0, time.UTC)
	parse := func(s string, d time.Duration) model.SearchRequest {
		ast, e := query.ParseWithOptions(s, query.ParseOptions{Now: now.Add(d), Location: time.UTC})
		if e != nil {
			t.Fatal(e)
		}
		return model.SearchRequest{Scope: model.ScopeFiles, Sort: model.SortRelevance, Query: ast}
	}
	const text = `"release notes" public modified:today modified:7d size:>100`
	first := parse(text, 0)
	second := parse(text, 10*time.Second)
	second.Limit = 90
	cur := SearchCursor{Offset: 11, IssuedAtUnix: now.Unix()}.Bind(first)
	read := func(req model.SearchRequest) (SearchCursor, *model.AppError) {
		return DecodeAndValidateCursor(EncodeCursor(cur), req, 0, 0, 0, time.Minute, now.Add(10*time.Second))
	}
	cursor, err := read(second)
	if err != nil || cursor.Offset != 11 {
		t.Fatal(err)
	}
	if ComputeQueryHash(first) != ComputeQueryHash(cursor.Resume(second)) || ComputeQueryHash(second) == ComputeQueryHash(first) {
		t.Fatal("bad restored bounds or mutated input")
	}
	for _, changed := range []string{`public "release notes" modified:today modified:7d size:>100`, `"release notes" public modified:today modified:7d size:>=100`, `"release notes" public modified:today modified:30d size:>100`} {
		if _, err := read(parse(changed, 0)); err == nil || err.Code != model.ErrCursorExpired {
			t.Fatal("accepted changed query", changed)
		}
	}
	req := second
	req.Sort = model.SortNameDesc
	if _, err := read(req); err == nil {
		t.Fatal("accepted new sort")
	}
	a, b := first, first
	a.Query.OrGroups = [][]string{{"a b", "c"}}
	b.Query.OrGroups = [][]string{{"a", "b c"}}
	if ComputeQueryHash(a) == ComputeQueryHash(b) {
		t.Fatal("lost clause boundaries")
	}
}
