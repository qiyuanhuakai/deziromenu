package seekfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func testPageService(t *testing.T, handle func(request) response) endpoint {
	t.Helper()
	pipe := fmt.Sprintf(`\\.\pipe\deziromenu-pages-%d-%d`, os.Getpid(), time.Now().UnixNano())
	listener, err := platform.ListenIPC(pipe)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { _ = listener.Close(); <-done })
	go func() {
		defer close(done)
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			var req request
			if err := json.NewDecoder(c).Decode(&req); err != nil {
				c.Close()
				return
			}
			_ = json.NewEncoder(c).Encode(handle(req))
			c.Close()
		}
	}()
	return endpoint{pipe: pipe, pid: os.Getpid()}
}

func TestBoundedLocalSortPages(t *testing.T) {
	dir := t.TempDir()
	// Supply more candidates than can fit in the local sort window. A
	// complete service response is a single page, not the whole result set.
	ep := testPageService(t, func(req request) response {
		offset, _ := strconv.Atoi(req.Cursor)
		var rows []serviceRow
		for i := 0; i < req.Limit; i++ {
			rows = append(rows, serviceRow{Path: filepath.Join(dir, fmt.Sprintf("file%05d", candidateBudget-offset-i))})
		}
		return response{OK: true, Rows: rows, NextCursor: strconv.Itoa(offset + len(rows))}
	})
	src := model.Source{SourceID: "files", NativeRoot: dir, NamePolicy: model.NamePolicy{Enabled: true}}
	e := &Engine{cfg: configuration{Sources: []model.Source{src}}, routes: []route{{ep: ep, root: dir, sourceID: "files", elevated: true}}}
	q := model.SearchRequest{Scope: model.ScopeFiles, Limit: 25, Sort: model.SortNameAsc, RawQuery: "file", DeadlineMS: 15000}
	for i := 0; i < 2; i++ {
		b := e.Search(t.Context(), q)
		if b.Error != nil || b.Coverage.CheckedCandidates != candidateBudget || b.Coverage.State != model.CoverageBudgetExhausted || b.Completion != model.CompletionComplete || b.Count.Kind == model.CountExact || len(b.Items) != 25 || b.NextCursor == "" {
			t.Fatalf("page %d: %d hits, next=%q err=%v coverage=%+v", i, len(b.Items), b.NextCursor, b.Error, b.Coverage)
		}
		if cap(b.Items) > 50 {
			t.Fatal("page pins the entire window")
		}
		for j, it := range b.Items {
			if want := fmt.Sprintf("file%05d", 25*i+j+1); it.DisplayName != want {
				t.Fatalf("got %q want %q", it.DisplayName, want)
			}
		}
		q.Cursor = b.NextCursor
	}
}

// More than one service window of matches can fail the local visibility
// checks. They must not let substring hits overtake an exact name. Nor
// should the 500-row request limit become a relevance boundary.
func TestRelevanceAcrossFilteredWindows(t *testing.T) {
	dir := t.TempDir()
	excluded := filepath.Join(dir, "excluded")
	var prefixes, ordinary []serviceRow
	for i := range 104 {
		ordinary = append(ordinary, serviceRow{Path: filepath.Join(dir, fmt.Sprintf("!!archive-long-%03d", i))})
		prefixes = append(prefixes, serviceRow{Path: filepath.Join(excluded, strconv.Itoa(i), "archive")})
	}
	const exact = 547
	for i := range exact {
		prefixes = append(prefixes, serviceRow{Path: filepath.Join(dir, "public", fmt.Sprintf("%03d", i), "archive")})
	}
	ordinary = append(ordinary, prefixes...)
	ep := testPageService(t, func(req request) response {
		rows := ordinary
		if strings.HasPrefix(req.Query, "^^") {
			return response{OK: true}
		}
		if strings.HasPrefix(req.Query, "^") {
			rows = prefixes
		}
		start, _ := strconv.Atoi(req.Cursor)
		end := min(len(rows), start+min(500, req.Limit))
		res := response{OK: true, Rows: rows[start:end]}
		if end < len(rows) {
			res.NextCursor = strconv.Itoa(end)
		}
		return res
	})
	src := model.Source{SourceID: "files", NativeRoot: dir, NamePolicy: model.NamePolicy{Enabled: true, ExcludePaths: []string{excluded}}}
	e := &Engine{cfg: configuration{Sources: []model.Source{src}}, routes: []route{{ep: ep, root: dir, sourceID: src.SourceID}}}
	q := model.SearchRequest{Scope: model.ScopeFiles, Sort: model.SortRelevance, RawQuery: "archive", DeadlineMS: 5000}
	n := 0
	seen := map[string]bool{}
	for _, limit := range []int{23, 101, 200, 113, 79, 88, 69, 71} {
		q.Limit = limit
		b := e.Search(t.Context(), q)
		if b.Error != nil || b.Completion != model.CompletionComplete {
			t.Fatalf("page %d err=%v coverage=%+v", n, b.Error, b.Coverage)
		}
		for _, item := range b.Items {
			if seen[item.NativePath] || strings.HasPrefix(item.NativePath, excluded) || (item.DisplayName == "archive") != (n < exact) {
				t.Fatalf("wrong result at %d: %s", n, item.NativePath)
			}
			seen[item.NativePath] = true
			n++
		}
		q.Cursor = b.NextCursor
		if q.Cursor == "" {
			break
		}
	}
	if n != exact+104 || q.Cursor != "" {
		t.Fatal("unexpected result count or cursor", n, q.Cursor)
	}
}

func TestReverseOrderBeyondCandidateBudget(t *testing.T) {
	const n = candidateBudget + 300
	dir := t.TempDir()
	ep := testPageService(t, func(req request) response {
		start, _ := strconv.Atoi(req.Cursor)
		end := min(n, start+req.Limit)
		res := response{OK: true, MenuOrder: req.MenuOrder}
		for i := start; i < end; i++ {
			index := i
			if req.MenuOrder != "" {
				index = n - 1 - i
			}
			size := int64(index)
			res.Rows = append(res.Rows, serviceRow{
				Path: filepath.Join(dir, fmt.Sprintf("result%05d.txt", index)), Size: &size,
				Modified: time.Unix(int64(n-index), 0).UTC().Format(time.RFC3339Nano),
			})
		}
		if end < n {
			res.NextCursor = strconv.Itoa(end)
		}
		return res
	})
	src := model.Source{SourceID: "files", NativeRoot: dir, NamePolicy: model.NamePolicy{Enabled: true}}
	e := &Engine{cfg: configuration{Sources: []model.Source{src}}, routes: []route{{ep: ep, root: dir, sourceID: src.SourceID}}}
	for _, order := range []model.SortOrder{model.SortSizeDesc, model.SortNameDesc, model.SortModifiedAsc} {
		req := model.SearchRequest{Scope: model.ScopeFiles, RawQuery: "result", Sort: order, DeadlineMS: 8000}
		want := n - 1
		for _, limit := range []int{16, 49, 29} {
			req.Limit = limit
			b := e.Search(t.Context(), req)
			if b.Error != nil || len(b.Items) != limit || b.NextCursor == "" || b.Coverage.CheckedCandidates > 500 || b.Coverage.BudgetExhausted {
				t.Fatalf("order %s got %d rows err %v coverage %+v", order, len(b.Items), b.Error, b.Coverage)
			}
			for _, it := range b.Items {
				if it.DisplayName != fmt.Sprintf("result%05d.txt", want) {
					t.Fatalf("%s: got %s, want record %d", order, it.DisplayName, want)
				}
				want--
			}
			req.Cursor = b.NextCursor
		}
	}
}

func TestReverseOrderRequiresServiceAcknowledgement(t *testing.T) {
	for _, old := range []bool{true, false} {
		dir := t.TempDir()
		ep := testPageService(t, func(req request) response {
			start, _ := strconv.Atoi(req.Cursor)
			end := min(137, start+req.Limit)
			res := response{OK: true}
			// An old service ignores the option. If support disappears
			// mid-stream we must not mix ascending and descending rows.
			if !old && req.MenuOrder != "" && start == 0 {
				res.MenuOrder = req.MenuOrder
				end = 8
			}
			for i := start; i < end; i++ {
				n := i
				if res.MenuOrder != "" {
					n = 136 - i
				}
				res.Rows = append(res.Rows, serviceRow{Path: filepath.Join(dir, fmt.Sprintf("name%03d.txt", n))})
			}
			if end < 137 {
				res.NextCursor = strconv.Itoa(end)
			}
			return res
		})
		src := model.Source{SourceID: "files", NativeRoot: dir, NamePolicy: model.NamePolicy{Enabled: true}}
		e := &Engine{cfg: configuration{Sources: []model.Source{src}}, routes: []route{{ep: ep, sourceID: "files", root: dir}}}
		b := e.Search(t.Context(), model.SearchRequest{RawQuery: "name", Scope: model.ScopeFiles, Limit: 16, Sort: model.SortNameDesc, DeadlineMS: 5000})
		if old {
			if b.Error != nil || len(b.Items) != 16 || b.Items[0].DisplayName != "name136.txt" || b.Coverage.CheckedCandidates != 137 {
				t.Fatalf("unsupported flag did not fall back to local order: %d %v %+v", len(b.Items), b.Error, b.Coverage)
			}
		} else if b.Error == nil || b.Error.Code != model.ErrCursorExpired || len(b.Items) > 0 {
			t.Fatalf("lost service order during scroll: %d %v", len(b.Items), b.Error)
		}
	}
}

func TestDirectoryAccessIsPerRequest(t *testing.T) {
	d := t.TempDir()
	access := directoryAccess{}
	f := filepath.Join(d, "unavailable", "x")
	if access.visible(f) {
		t.Fatal("exposed directory that cannot be listed")
	}
	if err := os.Mkdir(filepath.Dir(f), 0700); err != nil {
		t.Fatal(err)
	}
	if access.visible(f) || !(directoryAccess{}).visible(f) {
		t.Fatal("directory decisions must be scoped to the request")
	}
}

func TestSeekFSHandoffRetainsOwner(t *testing.T) {
	pipe := fmt.Sprintf(`\\.\pipe\deziromenu-handoff-%d-%d`, os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		r, err := (endpoint{pipe: pipe, pid: os.Getpid()}).info(ctx)
		if err == nil && r.PID != os.Getpid() {
			err = errors.New("wrong pid")
		}
		result <- err
	}()
	time.Sleep(12 * time.Millisecond)
	ln, err := platform.ListenIPC(pipe)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctxStop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer ctxStop()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := json.NewDecoder(conn).Decode(&request{}); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(conn).Encode(response{OK: true, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	_ = ln.Close()
	expired, stop := context.WithTimeout(t.Context(), time.Millisecond)
	defer stop()
	if _, err := (endpoint{pipe: pipe, pid: os.Getpid()}).info(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lost deadline: %v", err)
	}
}
