package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func session(t *testing.T, s *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ct, st := mcp.NewInMemoryTransports()
	server, e := s.Connect(t.Context(), st, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = server.Close() })
	c := mcp.NewClient(&mcp.Implementation{Name: "trusted-admin", Version: "1"}, nil)
	cl, e := c.Connect(t.Context(), ct, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}
func names(t *testing.T, c *mcp.ClientSession) []string {
	t.Helper()
	tools, e := c.ListTools(t.Context(), nil)
	if e != nil {
		t.Fatal(e)
	}
	var result []string
	for _, tool := range tools.Tools {
		result = append(result, tool.Name)
	}
	slices.Sort(result)
	return result
}

type fakeIndex struct {
	search  func(context.Context, protocol.SearchParams) (*model.SearchBatch, error)
	sources *protocol.SourcesListResult
	closed  atomic.Int32
}

func (f *fakeIndex) Search(ctx context.Context, q protocol.SearchParams) (*model.SearchBatch, error) {
	return f.search(ctx, q)
}
func (f *fakeIndex) SourcesList(context.Context) (*protocol.SourcesListResult, error) {
	return f.sources, nil
}
func (f *fakeIndex) Close() error { f.closed.Add(1); return nil }

func TestExplicitToolGrantsAndActiveRevocation(t *testing.T) {
	base, dir := t.TempDir(), t.TempDir()
	paths, _ := persistence.ResolvePaths(persistence.PathOptions{PortableDir: base})
	file := filepath.Join(dir, "ok.txt")
	outside := filepath.Join(t.TempDir(), "private-notebook-456")
	for _, path := range []string{file, outside} {
		if e := os.WriteFile(path, []byte("x"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var calls, starts atomic.Int32
	issued := make(chan struct{})
	cancelled := make(chan struct{})
	index := &fakeIndex{sources: &protocol.SourcesListResult{Sources: []model.Source{{SourceID: "source1", NativeRoot: dir}, {SourceID: "hidden", NativeRoot: outside}}, Statuses: []model.IndexStatus{{SourceID: "source1", State: model.SourceStateReady, Reason: outside}}}}
	index.search = func(ctx context.Context, q protocol.SearchParams) (*model.SearchBatch, error) {
		calls.Add(1)
		if q.Scope != model.ScopeFiles || len(q.Query.Filters.InPaths) != 1 || q.Query.Filters.InPaths[0] != dir || q.Limit != 2 {
			t.Errorf("bad scope %v", q)
		}
		if strings.Contains(q.Query.Raw, "slow") {
			close(issued)
			<-ctx.Done()
			close(cancelled)
			return nil, ctx.Err()
		}
		if strings.Contains(q.Query.Raw, "broken") {
			return nil, errors.New(outside)
		}
		v := &model.SearchBatch{Coverage: model.Coverage{Complete: true, Hint: outside}, Completion: model.CompletionComplete, NextCursor: outside}
		for _, path := range []string{file, outside} {
			v.Items = append(v.Items, model.SearchItem{Kind: model.ItemKindFile, NativePath: path, DisplayName: outside, MatchInfo: model.MatchInfo{Snippets: []model.Snippet{{Text: outside}}}})
		}
		if q.Cursor != "" {
			if q.Cursor != outside {
				t.Error("wrong token")
			}
			v.NextCursor = ""
		}
		return v, nil
	}
	opts := Options{Portable: base, index: func(search bool) backend {
		if search {
			starts.Add(1)
		}
		return index
	}, menu: func(context.Context, menuapi.Request) (menuapi.Response, error) {
		t.Error("unexpected menu call")
		return menuapi.Response{}, nil
	}}
	disabled := session(t, New(opts))
	if got := names(t, disabled); !slices.Equal(got, []string{"get_capabilities", "get_version"}) {
		t.Fatal(got)
	}
	if _, e := os.Stat(paths.StateDir); !os.IsNotExist(e) {
		t.Fatal("starting MCP created state")
	}
	p := mcppolicy.Default()
	p.Limit = 2
	scope, e := capfs.Capture(dir, nil)
	if e != nil {
		t.Fatal(e)
	}
	p.Roots = []mcppolicy.Root{{ID: uuid.NewString(), Scope: scope, Files: true}}
	p, e = mcppolicy.Save(paths.StateDir, mcppolicy.Default(), p)
	if e != nil {
		t.Fatal(e)
	}
	server := New(opts)
	c := session(t, server)
	other := session(t, server)
	if got := names(t, c); !slices.Equal(got, []string{"get_capabilities", "get_index_status", "get_version", "list_sources", "search_files"}) {
		t.Fatal(got)
	}
	call := func(cl *mcp.ClientSession, name string, args map[string]any, success bool) map[string]any {
		t.Helper()
		r, e := cl.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		b, _ := json.Marshal(r)
		if strings.Contains(string(b), "private-notebook-456") || (e == nil && !r.IsError) != success {
			t.Fatalf("%s: %v %s", name, e, b)
		}
		if !success {
			return nil
		}
		return r.StructuredContent.(map[string]any)
	}
	for _, name := range []string{"get_index_status", "list_sources"} {
		call(c, name, map[string]any{}, true)
	}
	if starts.Load() != 0 || calls.Load() != 0 {
		t.Fatal("status woke index")
	}
	for _, name := range []string{"invoke_command", "search_content", "eval_lua", "read_file", "clipboard_read"} {
		call(c, name, map[string]any{"client": "trusted-admin"}, false)
	}
	call(c, "search_files", map[string]any{"query": "x", "scope": "forged"}, false)
	call(c, "search_files", map[string]any{"query": "x", "filters": map[string]any{"directory": filepath.Dir(outside)}}, false)
	if calls.Load() != 0 {
		t.Fatal("denied search reached index")
	}
	page := call(c, "search_files", map[string]any{"query": "x", "limit": 500}, true)
	if page["coverage"] != "partial" || len(page["items"].([]any)) != 1 {
		t.Fatal(page)
	}
	cursor := page["next_cursor"].(string)
	args := map[string]any{"query": "x", "cursor": cursor}
	call(other, "search_files", args, false)
	call(c, "search_files", map[string]any{"query": "y", "cursor": cursor}, false)
	call(c, "search_files", args, true)
	call(c, "search_files", args, false)
	call(c, "search_files", map[string]any{"query": "broken"}, false)
	result := make(chan bool, 1)
	go func() {
		r, e := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "search_files", Arguments: map[string]any{"query": "slow"}})
		result <- e != nil || r.IsError
	}()
	select {
	case <-issued:
	case <-time.After(4 * time.Second):
		t.Fatal("no slow search")
	}
	if _, e = mcppolicy.Save(paths.StateDir, p, mcppolicy.Default()); e != nil {
		t.Fatal(e)
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("revoke did not cancel")
	}
	if !<-result {
		t.Fatal("revoked data delivered")
	}
	call(c, "search_files", map[string]any{"query": "x"}, false)
	if calls.Load() != 4 || index.closed.Load() != 6 {
		t.Fatal(calls.Load(), index.closed.Load())
	}
}

func TestMenuToolsWithoutGUI(t *testing.T) {
	base := t.TempDir()
	paths, _ := persistence.ResolvePaths(persistence.PathOptions{PortableDir: base})
	p := mcppolicy.Default()
	p.Apps = true
	p.Items = []mcppolicy.Item{{ID: "core.version", Category: mcppolicy.Commands, Revision: "1", Execute: true}, {ID: "user.a", Category: mcppolicy.Links, Revision: "1"}, {ID: "user.b", Category: mcppolicy.Snippets, Revision: "1"}}
	if _, e := mcppolicy.Save(paths.StateDir, mcppolicy.Default(), p); e != nil {
		t.Fatal(e)
	}
	c := session(t, New(Options{Portable: base}))
	if got := names(t, c); !slices.Equal(got, []string{"get_capabilities", "get_version", "invoke_command", "list_commands", "list_quicklinks", "list_snippets", "search_apps"}) {
		t.Fatal(got)
	}
	for _, id := range []string{"core.version", "plugin.unsafe.eval"} {
		out, e := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "invoke_command", Arguments: map[string]any{"id": id}})
		code := command.ErrDenied.Error()
		if id == "core.version" {
			code = menuapi.ErrUnavailable.Error()
		}
		if e != nil || !out.IsError || !strings.Contains(out.Content[0].(*mcp.TextContent).Text, code) {
			t.Fatal(out, e)
		}
	}
}
