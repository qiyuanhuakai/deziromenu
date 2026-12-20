package appcore

import (
	"context"
	"errors"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// Use the existing single writer for catalog access (its ranking index is lazy).
// There is no second app catalog, and IPC reads never publish UI state.
type access struct {
	ctx  context.Context
	run  func()
	done chan struct{}
}

func (c *Core) withOwner(ctx context.Context, fn func()) error {
	a := access{ctx, fn, make(chan struct{})}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.doneCh:
		return menuapi.ErrUnavailable
	case c.ownerReads <- a:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.doneCh:
		return menuapi.ErrUnavailable
	case <-a.done:
		return ctx.Err()
	}
}
func page(n, offset, limit int) (int, int, int) {
	a := min(n, max(0, offset))
	b := a + min(n-a, max(1, limit))
	next := 0
	if b < n {
		next = b
	}
	return a, b, next
}
func (c *Core) HandleMenu(ctx context.Context, q menuapi.Request) (menuapi.Response, error) {
	var out menuapi.Response
	if q.Caller == command.MCP {
		return c.handleMCP(ctx, q)
	}
	if q.Caller != command.CLI {
		return out, command.ErrDenied
	}
	reg := c.registry.Load()
	switch q.Method {
	case "commands.list", "quicklinks.list", "snippets.list", "favorites.list":
		items := reg.SearchCommands(q.Caller, q.Query, 0)
		if q.Method != "commands.list" {
			catalog := c.latestSnap.Load().Library
			var filtered []command.Descriptor
			for _, d := range items {
				if d.Source != "library" {
					continue
				}
				e, ok := catalog.Find(d.ID)
				if !ok || e.Revision != d.Revision || e.Private() {
					continue
				}
				if q.Method == "quicklinks.list" && e.Kind != library.Quicklink || q.Method == "snippets.list" && e.Kind != library.Snippet {
					continue
				}
				filtered = append(filtered, d)
			}
			items = filtered
		}
		a, b, next := page(len(items), q.Offset, min(50, q.Limit))
		out.Commands = items[a:b]
		out.Next = next
	case "plugins.list":
		var matches []menuapi.Plugin
		for _, item := range c.extensions.Snapshot().Items {
			m := item.Manifest
			if q.Query != "" && !strings.Contains(strings.ToLower(m.ID+" "+m.Name), strings.ToLower(q.Query)) {
				continue
			}
			matches = append(matches, menuapi.Plugin{ID: m.ID, Name: m.Name, Version: m.Version, Enabled: item.Enabled, Dev: item.Dev})
		}
		a, b, next := page(len(matches), q.Offset, min(50, q.Limit))
		out.Plugins = matches[a:b]
		out.Next = next
	case "commands.invoke":
		if name, ok := strings.CutPrefix(q.Command.ID, "plugin."); ok {
			if idx := strings.LastIndexByte(name, '.'); idx > 0 {
				if i, found := c.extensions.Snapshot().Find(name[:idx]); found && !i.Enabled {
					return out, errors.New("PLUGIN_DISABLED")
				}
			}
		}
		q.Command.Caller = q.Caller
		v, err := reg.Invoke(ctx, q.Command)
		if err != nil {
			return out, err
		}
		out.Outcome = &v
	case "apps.search":
		return c.menuApps(ctx, q)
	default:
		return out, command.ErrUnsupported
	}
	return out, nil
}

func (c *Core) menuApps(ctx context.Context, q menuapi.Request) (menuapi.Response, error) {
	var out menuapi.Response

	ast, err := query.Parse(q.Query)
	if q.Sort == "" {
		q.Sort = model.SortRelevance
	}
	if err != nil || !q.Sort.ValidFor(model.ScopeApps) || !ast.Filters.IsEmpty() {
		return out, command.ErrInvalid
	}
	var ready <-chan struct{}
	if err = c.withOwner(ctx, func() {
		c.refreshAppsIfNeededLocked()
		ready = c.catalogReady
	}); err != nil {
		return menuapi.Response{}, err
	}
	if ready != nil {
		select {
		case <-ready:
		case <-ctx.Done():
			return out, ctx.Err()
		case <-c.doneCh:
			return out, menuapi.ErrUnavailable
		}
	}
	err = c.withOwner(ctx, func() {
		items := c.catalog.SearchApps(ast, nil, q.Sort)
		a, b, next := page(len(items), q.Offset, q.Limit)
		for _, item := range items[a:b] {
			if q.Caller == command.MCP {
				available := !item.Unavailable && !item.Stale && !item.Offline
				out.Entries = append(out.Entries, menuapi.MCPMetadata{ID: item.AppID, Title: item.DisplayName, Available: &available})
			} else {
				out.Apps = append(out.Apps, menuapi.App{ID: item.AppID, Title: item.DisplayName})
			}
		}
		out.Next = next
	})
	if err != nil {
		return menuapi.Response{}, err
	}
	return out, nil
}
