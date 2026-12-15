package capfs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func PrivatePaths(p persistence.Paths) []string {
	return []string{p.StateDir, p.ConfigDir, p.EngineStateDir, p.IndexCacheDir, p.RuntimeDir, p.IconCacheDir, p.TempDir}
}

type Searcher interface {
	Search(context.Context, protocol.SearchParams) (*model.SearchBatch, error)
}
type Hit struct {
	Ref     string `json:"ref"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	Snippet string `json:"snippet,omitempty"`
}
type Page struct {
	Items     []Hit  `json:"items"`
	Coverage  string `json:"coverage"`
	CountKind string `json:"count_kind"`
	Next      string `json:"-"`
}

var ErrBackend = errors.New("INDEX_UNAVAILABLE")

// Search sends a single structural AND constraint to the existing backend.
// Never reflect backend totals, diagnostics, display labels or source paths.
// Next is private state. Out-of-process clients receive a session-bound token.
func (s Scope) Search(ctx context.Context, client Searcher, protected []string, text string, scope model.SearchScope, limit int, cursor string) (Page, error) {
	if client == nil {
		return Page{}, ErrBackend
	}
	if limit < 1 || limit > 50 || !command.ValidText(text, 2048) || strings.TrimSpace(text) == "" || !s.Directory || scope != model.ScopeFiles && scope != model.ScopeContent {
		return Page{}, command.ErrInvalid
	}
	if e := ctx.Err(); e != nil {
		return Page{}, e
	}
	if _, err := s.Check(s.Root, protected); err != nil {
		return Page{}, denied
	}
	ast, e := query.Parse(text)
	if e != nil || len(ast.Filters.InPaths) > 1 {
		return Page{}, command.ErrInvalid
	}
	ast, e = query.WithinDirectory(ast, s.Root)
	if e != nil {
		return Page{}, denied
	}
	root := ast.Filters.InPaths[0]
	if meta, err := s.Check(root, protected); err != nil || !meta.Directory {
		return Page{}, denied
	}
	ms := 5000
	if d, ok := ctx.Deadline(); ok {
		ms = min(ms, max(1, int(time.Until(d).Milliseconds())))
	}
	batch, err := client.Search(ctx, protocol.SearchParams{Query: ast, Scope: scope, Limit: limit, Cursor: cursor, Sort: model.SortRelevance, DeadlineMS: ms})
	if ctx.Err() != nil {
		return Page{}, ctx.Err()
	}
	if err != nil || batch == nil || batch.Error != nil {
		return Page{}, ErrBackend
	}
	page := Page{Items: []Hit{}, Coverage: "partial", CountKind: "unknown", Next: batch.NextCursor}
	if batch.Coverage.Complete && batch.Completion == model.CompletionComplete {
		page.Coverage = "complete"
	}
	used := 0
	for _, r := range batch.Items {
		if e := ctx.Err(); e != nil {
			return Page{}, e
		}
		if len(page.Items) >= limit {
			page.Coverage = "partial"
			break
		}
		v, ok := s.hit(r, scope, root, protected)
		if !ok {
			page.Coverage = "partial"
			continue
		}
		b, _ := json.Marshal(v)
		used += len(b) + 1
		if used > 60<<10 {
			page.Coverage = "partial"
			break
		}
		page.Items = append(page.Items, v)
	}
	if _, err := s.Check(s.Root, protected); err != nil {
		return Page{}, denied
	}
	if ctx.Err() != nil {
		return Page{}, ctx.Err()
	}
	return page, nil
}
func (s Scope) hit(r model.SearchItem, scope model.SearchScope, root string, protected []string) (Hit, bool) {
	var h Hit
	name := r.NativePath
	if r.Stale || r.Offline || r.Unavailable || r.MatchInfo.ContentStale || !below(name, root) {
		return h, false
	}
	if scope == model.ScopeContent {
		if r.Kind != model.ItemKindContentHit {
			return h, false
		}
	} else if r.Kind != model.ItemKindFile && r.Kind != model.ItemKindFolder {
		return h, false
	}
	info, e := s.Check(name, protected)
	if e != nil || info.Directory != (r.Kind == model.ItemKindFolder) {
		return h, false
	}
	if ref := r.TargetRef.FileRef; ref != nil {
		if ref.IsSymlink || ref.IsOffline || ref.CurrentNativePath != "" && ref.CurrentNativePath != name {
			return h, false
		}
		id, e := safeStat(name)
		if e != nil || identity(id) != info.ID {
			return h, false
		}
		if ref.IdentityStable && strings.HasPrefix(ref.OpaqueObjectID, "obj_") && platform.ComputeOpaqueObjectID(ref.IndexDomainID, id, []byte(name), runtime.GOOS != "windows") != ref.OpaqueObjectID {
			return h, false
		}
		v := ref.FileVersion
		if v.SizeKnown && v.SizeBytes != id.SizeBytes || v.ModTimeUnixNano != 0 && v.ModTimeUnixNano != id.ModTimeUnixNano {
			return h, false
		}
	}
	h = Hit{Ref: fmt.Sprintf("%x", sha256.Sum256([]byte(info.ID+"\x00"+name))), Name: info.Name, Path: name, Kind: string(r.Kind), Size: info.Size}
	if scope == model.ScopeContent && len(r.MatchInfo.Snippets) > 0 {
		text := r.MatchInfo.Snippets[0].Text
		if utf8.ValidString(text) && len(text) <= 4096 {
			rs := []rune(text)
			h.Snippet = string(rs[:min(240, len(rs))])
		}
	}
	return h, true
}
