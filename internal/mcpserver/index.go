package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

type searchFilters struct {
	Directory string `json:"directory,omitempty" jsonschema:"Absolute subdirectory within the approved root"`
	Extension string `json:"extension,omitempty" jsonschema:"Single file extension"`
}
type searchInput struct {
	Query   string        `json:"query"`
	Scope   string        `json:"scope,omitempty" jsonschema:"Grant ID from list_sources. Required if more than one root is available"`
	Limit   int           `json:"limit,omitempty"`
	Cursor  string        `json:"cursor,omitempty"`
	Filters searchFilters `json:"filters,omitempty"`
}
type searchOutput struct {
	Items     []capfs.Hit `json:"items"`
	Coverage  string      `json:"coverage"`
	CountKind string      `json:"count_kind"`
	Next      string      `json:"next_cursor,omitempty"`
}
type sourceInput struct {
	Offset int    `json:"offset,omitempty"`
	Scope  string `json:"scope,omitempty"`
}
type statusInput struct {
	Offset int    `json:"offset,omitempty"`
	ID     string `json:"source_id,omitempty"`
}
type source struct {
	ID      string `json:"source_id"`
	Path    string `json:"path"`
	Files   bool   `json:"files"`
	Content bool   `json:"content"`
	State   string `json:"state"`
}
type sources struct {
	Next    int      `json:"next_offset,omitempty"`
	Sources []source `json:"sources"`
}

func (x *service) registerIndex(s *mcp.Server) {
	if len(x.grants.Roots) == 0 {
		return
	}
	for _, content := range []bool{false, true} {
		allowed := false
		for _, r := range x.grants.Roots {
			allowed = allowed || (!content && r.Files || content && r.Content)
		}
		if !allowed {
			continue
		}
		name, desc, kind := "search_files", "Find indexed names in a granted directory.", model.ScopeFiles
		if content {
			name, desc, kind = "search_content", "Find indexed text with short excerpts under a separate content grant.", model.ScopeContent
		}
		controlled(x, s, name, desc, func(ctx context.Context, session *mcp.ServerSession, in searchInput) (searchOutput, error) {
			return x.search(ctx, session, in, kind)
		})
	}
	controlled(x, s, "list_sources", "List authorized scopes and their current index states.", func(ctx context.Context, _ *mcp.ServerSession, in sourceInput) (sources, error) {
		return x.sources(ctx, in.Scope, in.Offset)
	})
	controlled(x, s, "get_index_status", "Get status projected onto approved scopes without starting the index.", func(ctx context.Context, _ *mcp.ServerSession, in statusInput) (sources, error) {
		return x.sources(ctx, in.ID, in.Offset)
	})
}

// A cursor is opaque, session-bound, single use, and tied to all query inputs.
// Never return the index's raw token, which can contain unapproved paths.
type continuation struct {
	session *mcp.ServerSession
	binding [32]byte
	token   string
	expires time.Time
}

func (x *service) take(session *mcp.ServerSession, key string, binding [32]byte) (string, error) {
	if key == "" {
		return "", nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	v, ok := x.cursors[key]
	if !ok || v.session != session || v.binding != binding || !time.Now().Before(v.expires) {
		return "", command.ErrStale
	}
	delete(x.cursors, key)
	return v.token, nil
}
func (x *service) put(session *mcp.ServerSession, binding [32]byte, token string) (string, error) {
	if token == "" {
		return "", nil
	}
	if len(token) > 32<<10 {
		return "", command.ErrLimit
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	now := time.Now()
	for key, v := range x.cursors {
		if !now.Before(v.expires) {
			delete(x.cursors, key)
		}
	}
	if len(x.cursors) >= 64 {
		return "", command.ErrLimit
	}
	key := uuid.NewString()
	x.cursors[key] = continuation{session, binding, token, now.Add(90 * time.Second)}
	return key, nil
}

type filtered struct {
	backend
	ext string
}

func (f filtered) Search(ctx context.Context, req protocol.SearchParams) (*model.SearchBatch, error) {
	if f.ext != "" {
		other := req.Query.Filters.Extensions
		if len(other) > 0 && !slices.Contains(other, f.ext) {
			return nil, command.ErrInvalid
		}
		req.Query.Filters.Extensions = []string{f.ext}
	}
	return f.backend.Search(ctx, req)
}

func (x *service) search(ctx context.Context, session *mcp.ServerSession, in searchInput, kind model.SearchScope) (searchOutput, error) {
	var zero searchOutput
	limit, e := x.limit(in.Limit)
	if e != nil || len(in.Cursor) > 64 || !command.ValidText(in.Query, 2048) || strings.TrimSpace(in.Query) == "" {
		return zero, command.ErrInvalid
	}
	root, e := x.grants.Directory(in.Scope, kind == model.ScopeContent)
	if e != nil {
		return zero, e
	}
	scope := root.Scope
	if dir := in.Filters.Directory; dir != "" {
		info, e := scope.Check(dir, x.protected)
		if e != nil || !info.Directory {
			return zero, command.ErrDenied
		}
		scope = capfs.Scope{Root: dir, Identity: info.ID, Directory: true}
	}
	ext := strings.ToLower(strings.TrimPrefix(in.Filters.Extension, "."))
	if len(ext) > 32 || !command.ValidLabel(ext, 32) || strings.ContainsAny(ext, `/\:*?"<>|. `) || ext == "" && in.Filters.Extension != "" {
		return zero, command.ErrInvalid
	}
	key := in.Cursor
	in.Cursor = ""
	in.Limit = limit
	b, _ := json.Marshal([]any{x.grants.Revision, kind, scope.Identity, in})
	binding := sha256.Sum256(b)
	token, e := x.take(session, key, binding)
	if e != nil {
		return zero, e
	}
	index := x.index(true)
	defer index.Close()
	page, e := scope.Search(ctx, filtered{index, ext}, x.protected, in.Query, kind, limit, token)
	if e != nil {
		return zero, e
	}
	if _, e = root.Scope.Check(root.Scope.Root, x.protected); e != nil {
		return zero, command.ErrDenied
	}
	if ext != "" {
		n := len(page.Items)
		page.Items = slices.DeleteFunc(page.Items, func(i capfs.Hit) bool {
			return !query.MatchExtension(i.Name, i.Kind == string(model.ItemKindFolder), ext)
		})
		if n > len(page.Items) {
			page.Coverage = "partial"
		}
	}
	next, e := x.put(session, binding, page.Next)
	if e != nil {
		return zero, e
	}
	return searchOutput{page.Items, page.Coverage, page.CountKind, next}, nil
}

func (x *service) sources(ctx context.Context, id string, offset int) (sources, error) {
	if offset < 0 {
		return sources{}, command.ErrInvalid
	}
	out := sources{Sources: []source{}}
	if id != "" {
		ok := false
		for _, v := range x.grants.Roots {
			if v.ID == id {
				ok = true
				break
			}
		}
		if !ok {
			return sources{}, command.ErrDenied
		}
	}
	index := x.index(false)
	defer index.Close()
	v, e := index.SourcesList(ctx)
	if e != nil || v == nil {
		return sources{}, capfs.ErrBackend
	}
	for _, r := range x.grants.Roots {
		if ctx.Err() != nil {
			return sources{}, ctx.Err()
		}
		if id != "" && r.ID != id {
			continue
		}
		if _, e := r.Scope.Check(r.Scope.Root, x.protected); e != nil {
			continue
		}
		row := source{ID: r.ID, Path: r.Scope.Root, Files: r.Files, Content: r.Content, State: string(model.SourceStateUnconfigured)}
		best := -1
		for _, s := range v.Sources {
			rel, e := filepath.Rel(s.NativeRoot, r.Scope.Root)
			if e != nil || rel != "." && !filepath.IsLocal(rel) || len(s.NativeRoot) <= best || !r.Files && !s.ContentPolicy.Enabled {
				continue
			}
			best = len(s.NativeRoot)
			row.State = "unknown"
			for _, st := range v.Statuses {
				if st.SourceID == s.SourceID && st.State.IsValid() {
					row.State = string(st.State)
					break
				}
			}
		}
		out.Sources = append(out.Sources, row)
	}
	start := min(offset, len(out.Sources))
	end := min(start+x.grants.Limit, len(out.Sources))
	if end < len(out.Sources) {
		out.Next = end
	}
	out.Sources = out.Sources[start:end]
	return out, nil
}
