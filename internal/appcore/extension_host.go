package appcore

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/gittool"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func (c *Core) runPlugin(ctx context.Context, r extension.Invocation) (command.Outcome, error) {
	if r.Preview || r.Caller != command.UI {
		before := c.extensions.Snapshot()
		defer func() {
			if before != c.extensions.Snapshot() {
				c.emitInternal(internalEvent{kind: evExtension})
			}
		}()
	}
	var notification atomic.Pointer[string]
	o, e := c.extensions.Run(ctx, r, func(ctx context.Context, g extension.Grant, call worker.Call) (any, error) {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if call.Capability == "notify" {
			text := call.Args[0].(string)
			notification.Store(&text)
			return true, nil
		}
		result, err := c.extensionHost(ctx, g, call)
		if err != nil {
			for _, safe := range []error{context.Canceled, context.DeadlineExceeded, command.ErrStale, command.ErrDenied, command.ErrUnsupported, command.ErrLimit, capfs.ErrBackend, gittool.ErrUnavailable, command.ErrInvalid} {
				if errors.Is(err, safe) {
					return nil, safe
				}
			}
			// Do not return OS error strings containing host paths to the worker.
			return nil, command.ErrDenied
		}
		return result, nil
	})
	if e != nil {
		for _, safe := range []error{command.ErrUnsupported, command.ErrDenied, command.ErrInvalid, command.ErrLimit, command.ErrStale, capfs.ErrBackend, gittool.ErrUnavailable} {
			if strings.HasPrefix(e.Error(), safe.Error()) {
				return command.Outcome{}, safe
			}
		}
		return command.Outcome{}, e
	}
	if note := notification.Load(); note != nil && o.Type == "executed" {
		o = command.Outcome{Type: "notification", Text: *note}
	}
	return o, nil
}

func (c *Core) extensionHost(ctx context.Context, g extension.Grant, call worker.Call) (any, error) {
	port, _ := c.desktop.(desktop.TextActions)
	if g.Caller == command.MCP {
		switch call.Capability {
		case "search.apps", "search.files", "search.content":
		default:
			return nil, command.ErrDenied
		}
	}
	arg := ""
	if len(call.Args) > 0 {
		arg, _ = call.Args[0].(string)
	}
	switch call.Capability {
	case "process.run":
		if g.Caller != command.UI || g.Capability != "process.run" || len(call.Args) != 0 || len(g.ToolDigest) != 64 || worker.ElevatedHost() {
			return nil, command.ErrDenied
		}
		scope, digest, err := gittool.Probe(ctx, g.Scope.Root, capfs.PrivatePaths(c.opts.Paths))
		if err != nil {
			return nil, err
		}
		if scope != g.Scope || digest != g.ToolDigest {
			return nil, gittool.ErrUnavailable
		}
		out, err := c.workers.Run(ctx, worker.GitVersionMethod, worker.Job{File: scope.Root, Plugin: scope.Identity, Revision: digest}, nil)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, gittool.ErrUnavailable
		}
		return map[string]any{"stdout": out.Outcome.Text, "truncated": false, "exit_code": 0}, nil
	case "clipboard.read":
		if port != nil {
			return port.ReadPlainText(ctx, 64<<10)
		}
	case "clipboard.write":
		if port != nil {
			return true, port.WritePlainText(ctx, arg, true)
		}
	case "open.url":
		if port != nil {
			return true, port.OpenWeb(ctx, arg)
		}
	case "open.file":
		if _, e := g.Scope.Check(arg, capfs.PrivatePaths(c.opts.Paths)); e != nil {
			return nil, e
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return true, c.desktop.OpenPath(ctx, arg, nil)
	case "open.app":
		var entry model.AppEntry
		e := c.withOwner(ctx, func() {
			if ent, ov, ok := c.catalog.Get(arg); ok && !ov.Hidden && ent.Available {
				entry = ent
				entry.LaunchTarget = ent.LaunchTarget.Clone()
			}
		})
		if e != nil {
			return nil, e
		}
		if entry.AppID == "" {
			return nil, command.ErrStale
		}
		if ok, _ := c.desktop.ValidateAppTarget(ctx, entry); !ok {
			return nil, command.ErrStale
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return true, c.desktop.LaunchApp(ctx, entry)
	case "search.apps":
		ast, e := query.Parse(arg)
		if e != nil {
			return nil, command.ErrInvalid
		}
		n := call.Args[1].(int)
		rows := make([]any, 0, n)
		more := false
		e = c.withOwner(ctx, func() {
			items := c.catalog.SearchApps(ast, nil, model.SortRelevance)
			for _, item := range items {
				if len(rows) >= n {
					more = true
					break
				}
				if name := item.DisplayName; command.ValidText(name, 512) && command.ValidText(item.AppID, 512) {
					rows = append(rows, map[string]any{"name": name, "id": item.AppID, "available": !item.Unavailable})
				}
			}
		})
		if e != nil {
			return nil, e
		}
		return map[string]any{"items": rows, "truncated": more}, nil
	case "search.files", "search.content":
		snap := c.latestSnap.Load()
		if c.engine == nil || snap == nil || !snap.BackendConnected {
			return nil, capfs.ErrBackend
		}
		scope := model.ScopeFiles
		if call.Capability == "search.content" {
			scope = model.ScopeContent
		}
		page, e := g.Scope.Search(ctx, c.engine, capfs.PrivatePaths(c.opts.Paths), arg, scope, call.Args[1].(int), "")
		if e != nil {
			return nil, e
		}
		return map[string]any{"items": page.Items, "coverage": page.Coverage, "count_kind": page.CountKind, "truncated": page.Next != "" || page.Coverage != "complete"}, nil
	}
	return nil, command.ErrUnsupported
}
