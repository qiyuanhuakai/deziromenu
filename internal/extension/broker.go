package extension

import (
	"context"
	"math"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

// Host is supplied by AppCore. A plugin can pass values, but cannot issue
// itself a scope, select its caller or turn a read-only invocation into an action.
type Host func(context.Context, Grant, worker.Call) (any, error)
type Invocation struct {
	command.Request
	Language string
	// CopyOnce is set only by the native confirmation for a displayed
	// clipboard choice. Never pass it to the plugin handler or persist it.
	CopyOnce bool
	// Page is the last validated host-owned page, never taken from an IPC request.
	Page      *command.Outcome
	Selected  map[string]any
	Selection []any
	Preview   bool
}

func Choice(o *command.Outcome, r command.Request) (command.Choice, error) {
	if o == nil || o.Session == "" || r.Session != o.Session || r.ActionID == "" || r.Caller != command.UI {
		return command.Choice{}, command.ErrStale
	}
	options := o.Actions
	if r.ItemID != "" {
		options = nil
		for _, item := range o.Items {
			if item.ID == r.ItemID {
				options = item.Actions
				break
			}
		}
	}
	for _, a := range options {
		if a.ID == r.ActionID {
			return a, nil
		}
	}
	return command.Choice{}, command.ErrStale
}
func (m *Manager) Run(ctx context.Context, inv Invocation, host Host) (command.Outcome, error) {
	var zero command.Outcome
	i, c, ok := m.Snapshot().Lookup(inv.ID)
	if !ok || i.Revision != inv.Revision {
		return zero, command.ErrStale
	}
	if c.Renderer != "" || !i.Descriptor(c).Visible(inv.Caller) {
		return zero, command.ErrDenied
	}
	has := func(group []Command) bool {
		return slices.ContainsFunc(group, func(v Command) bool { return v.ID == c.ID })
	}
	if inv.Preview && inv.Selected == nil || has(i.Manifest.Previewers) != inv.Preview || has(i.Manifest.ResultActions) && inv.Selected == nil || inv.Selected != nil && inv.Caller != command.UI {
		return zero, command.ErrDenied
	}
	if len(inv.Selection) > 0 && (inv.Selected == nil || !has(i.Manifest.ResultActions) || !c.AcceptsCount(len(inv.Selection))) {
		return zero, command.ErrDenied
	}
	if has(i.Manifest.ResultActions) && len(inv.Selection) == 0 && !c.AcceptsCount(1) {
		return zero, command.ErrDenied
	}
	method := "execute"
	writable := c.Kind == command.Action
	fields := c.Args
	var a command.Choice
	var e error
	if inv.Page != nil {
		if inv.Preview {
			return zero, command.ErrDenied
		}
		a, e = Choice(inv.Page, inv.Request)
		if e != nil {
			return zero, e
		}
		fields = inv.Page.Fields
		method = "invoke_action"
		writable = true
	} else {
		if inv.Session != "" || inv.ActionID != "" || inv.ItemID != "" {
			return zero, command.ErrDenied
		}
		if c.Kind == command.Query {
			method = "query"
		}
		if inv.Preview {
			method = "preview_plugin"
		}
		inv.Session = uuid.NewString()
	}
	args, e := command.ValidateArgs(fields, inv.Args)
	if e != nil {
		return zero, e
	}
	l, e := m.begin(ctx, i.Manifest.ID, inv.Revision, inv.Caller)
	if e != nil {
		return zero, e
	}
	defer l.close()
	if inv.Caller == command.MCP {
		if _, ok := l.grants["mcp.expose"]; !ok {
			return zero, command.ErrDenied
		}
	}
	pkg, e := m.load(l.ctx, i.Version, true)
	if e != nil {
		if l.ctx.Err() == nil {
			l.invalidate()
		}
		return zero, e
	}
	broker := l.broker(host, writable, inv.Preview)
	if inv.Preview {
		selected, ok := inv.Selected["path"].(string)
		if !ok || !filepath.IsAbs(selected) {
			return zero, command.ErrDenied
		}
		call := broker
		broker = func(ctx context.Context, c worker.Call) (any, error) {
			if c.Capability != "config.get" && c.Capability != "storage.get" {
				path, valid := stringAt(c.Args, 0, 32768)
				if c.Capability != "fs.read" || !valid || path != selected {
					return nil, command.ErrDenied
				}
			}
			return call(ctx, c)
		}
	}
	if inv.CopyOnce {
		if inv.Caller != command.UI || inv.Page == nil || inv.Preview || a.Kind != "clipboard.write_text" || !slices.Contains(i.Manifest.PermissionNames(), "clipboard.write") {
			return zero, command.ErrDenied
		}
		l.grants["clipboard.write"] = Grant{Caller: command.UI, Duration: Once, Capability: "clipboard.write"}
	}
	if a.Kind != "" && a.Kind != "submit" && a.Kind != "callback" {
		call := worker.Call{Capability: a.Kind, Args: []any{a.Target}}
		if a.Kind == "clipboard.write_text" {
			call.Capability = "clipboard.write"
			call.Args = []any{a.Text}
		}
		if _, e = broker(l.ctx, call); e != nil {
			return zero, e
		}
		return command.Outcome{Type: "executed"}, nil
	}
	if m.workers == nil {
		return zero, command.ErrUnsupported
	}
	job := pkg.Job(c.Handler)
	job.Args = args
	job.Context = map[string]any{"platform": runtime.GOOS, "language": inv.Language, "caller": inv.Caller, "session": inv.Session, "command_id": c.ID, "operation": method, "item_id": inv.ItemID, "action_id": inv.ActionID}
	if inv.Selected != nil {
		job.Context["selected"] = inv.Selected
		if len(inv.Selection) > 0 {
			job.Context["selection"] = inv.Selection
		} else {
			job.Context["selection"] = []any{inv.Selected}
		}
	}
	scopes := map[string]any{}
	for k, g := range l.grants {
		if !inv.Preview && g.Scope.Root != "" && k != "process.run" {
			scopes[k] = g.Scope.Root
		}
	}
	job.Context["scopes"] = scopes
	res, e := m.workers.Run(l.ctx, method, job, broker)
	if e != nil {
		return zero, e
	}
	if e = l.verify(l.ctx); e != nil {
		return zero, e
	}
	o := res.Outcome
	o.Session = inv.Session
	// Forms without a named submit action still get a stable host action.
	if o.Type == "form" && len(o.Actions) == 0 {
		o.Actions = []command.Choice{{ID: "submit", Title: "Submit", Kind: "submit"}}
	}
	switch o.Type {
	case "image_copy", "project":
		required := "fs.image_copy"
		if o.Type == "project" {
			required = "project.open"
		}
		if !writable || inv.Caller != command.UI || !has(i.Manifest.ResultActions) || len(inv.Selection) != 1 || !slices.Contains(i.Manifest.PermissionNames(), required) {
			return zero, command.ErrDenied
		}
	case "rename":
		if !writable || inv.Caller != command.UI || !has(i.Manifest.ResultActions) || len(o.Names) != len(inv.Selection) || !slices.Contains(i.Manifest.PermissionNames(), "fs.rename") {
			return zero, command.ErrDenied
		}
	case "detail", "text", "form", "buttons", "grid", "table", "actions", "list", "notification", "executed":
	default:
		return zero, command.ErrInvalid
	}
	if o.Type != "form" && len(o.Fields) != 0 || o.Type != "grid" && o.Type != "table" && o.Type != "list" && len(o.Items) != 0 {
		return zero, command.ErrInvalid
	}
	if !writable && o.Type == "notification" || inv.Preview && (o.Type != "detail" && o.Type != "text" || len(o.Actions) > 0 || len(o.Items) > 0 || len(o.Fields) > 0) {
		return zero, command.ErrDenied
	}
	if e = o.Validate(); e != nil {
		return zero, e
	}
	return o, nil
}
func stringAt(args []any, index, limit int) (string, bool) {
	if index >= len(args) {
		return "", false
	}
	v, ok := args[index].(string)
	return v, ok && command.ValidText(v, limit)
}
func count(args []any, maximum int) (int, error) {
	if len(args) == 1 {
		return maximum, nil
	}
	if len(args) != 2 {
		return 0, command.ErrInvalid
	}
	raw := args[1]
	if opts, ok := raw.(map[string]any); ok {
		raw = opts["limit"]
	}
	n, ok := raw.(float64)
	if !ok || math.IsNaN(n) || math.Trunc(n) != n || n <= 0 || n > float64(maximum) {
		return 0, command.ErrInvalid
	}
	return int(n), nil
}
func (l *Lease) broker(h Host, write, preview bool) worker.Broker {
	var toolUsed atomic.Bool
	return func(ctx context.Context, c worker.Call) (any, error) {
		if e := l.verify(ctx); e != nil {
			return nil, e
		}
		cap := c.Capability
		if l.caller == command.MCP && cap != "config.get" {
			return nil, command.ErrDenied
		}
		switch cap {
		case "fs.write", "network.http":
			return nil, command.ErrUnsupported
		case "fs.list":
			cap = "fs.read"
		case "storage.get", "config.get":
			key, ok := stringAt(c.Args, 0, 64)
			if len(c.Args) != 1 || !ok || !localName.MatchString(key) {
				return nil, command.ErrInvalid
			}
			if cap == "config.get" {
				for _, a := range l.inst.Manifest.Settings {
					if a.Name == key && !a.Sensitive {
						if v, ok := l.inst.Settings[key]; ok {
							return v, nil
						}
						return a.Default, nil
					}
				}
				return nil, command.ErrDenied
			}
			return l.storage(ctx, key, nil)
		case "storage.set":
			if !write {
				return nil, command.ErrDenied
			}
			key, ok := stringAt(c.Args, 0, 64)
			val, valid := stringAt(c.Args, 1, 64<<10)
			if !ok || !valid || len(c.Args) != 2 {
				return nil, command.ErrInvalid
			}
			return l.storage(ctx, key, &val)
		case "notify":
			if !write {
				return nil, command.ErrDenied
			}
			if _, ok := stringAt(c.Args, 0, 512); !ok || len(c.Args) != 1 {
				return nil, command.ErrInvalid
			}
			if h == nil {
				return nil, command.ErrUnsupported
			}
			return h(ctx, Grant{Capability: cap, Caller: l.caller}, c)
		}
		if preview && cap != "fs.read" {
			return nil, command.ErrDenied
		}
		g, ok := l.grants[cap]
		if !ok {
			return nil, command.ErrDenied
		}
		if !write && cap != "fs.read" && cap != "search.files" && cap != "search.content" && cap != "search.apps" {
			return nil, command.ErrDenied
		}
		name, str := stringAt(c.Args, 0, 32768)
		switch cap {
		case "fs.read", "open.file":
			if !str || name == "" || !filepath.IsAbs(name) {
				return nil, command.ErrInvalid
			}
			switch c.Capability {
			case "fs.read":
				max, e := count(c.Args, 64<<10)
				if e != nil {
					return nil, e
				}
				text, more, e := g.Scope.Read(ctx, name, int64(max), l.m.protected)
				if e != nil {
					return nil, e
				}
				return map[string]any{"text": text, "truncated": more}, nil
			case "fs.list":
				limit, e := count(c.Args, 50)
				if e != nil {
					return nil, e
				}
				list, more, e := g.Scope.List(ctx, name, limit, l.m.protected)
				if e != nil {
					return nil, e
				}
				rows := make([]any, 0, len(list))
				size := 0
				for _, v := range list {
					size += len(v.Name) + len(v.Path) + 96
					if size > 64<<10 {
						more = true
						break
					}
					rows = append(rows, map[string]any{"name": v.Name, "path": v.Path, "directory": v.Directory, "size": v.Size})
				}
				return map[string]any{"items": rows, "truncated": more}, nil
			case "open.file":
				if len(c.Args) != 1 || !safeOpenFile(name) {
					return nil, command.ErrDenied
				}
				if _, e := g.Scope.Check(name, l.m.protected); e != nil {
					return nil, e
				}
			}
		case "open.url":
			u, e := url.Parse(name)
			if !str || len(c.Args) != 1 || e != nil || u.User != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" || strings.ContainsAny(name, "\\\r\n\t ") {
				return nil, command.ErrDenied
			}
		case "clipboard.read":
			if len(c.Args) != 0 {
				return nil, command.ErrInvalid
			}
		case "clipboard.write", "open.app":
			if _, ok := stringAt(c.Args, 0, 64<<10); !ok || len(c.Args) != 1 {
				return nil, command.ErrInvalid
			}
		case "search.files", "search.content", "search.apps":
			if !str || len(name) > 2048 || strings.TrimSpace(name) == "" {
				return nil, command.ErrInvalid
			}
			n, e := count(c.Args, 50)
			if e != nil {
				return nil, e
			}
			c.Args = []any{name, n}
			if cap != "search.apps" {
				if !g.Scope.Directory {
					return nil, command.ErrDenied
				}
				if _, e = g.Scope.Check(g.Scope.Root, l.m.protected); e != nil {
					return nil, e
				}
			}
		case "process.run":
			if l.caller != command.UI || !write || preview || len(g.ToolDigest) != 64 || g.Scope.Directory || len(c.Args) != 1 {
				return nil, command.ErrDenied
			}
			spec, ok := c.Args[0].(map[string]any)
			args, valid := spec["args"].([]any)
			if !ok || len(spec) != 2 || spec["tool"] != "git" || !valid || len(args) != 1 || args[0] != "--version" {
				return nil, command.ErrUnsupported
			}
			if !toolUsed.CompareAndSwap(false, true) {
				return nil, command.ErrLimit
			}
			// Do not forward any plugin-provided strings as process input.
			c.Args = nil
		default:
			return nil, command.ErrUnsupported
		}
		if h == nil {
			return nil, command.ErrUnsupported
		}
		if e := l.check(ctx); e != nil {
			return nil, e
		}
		return h(ctx, g, c)
	}
}
func safeOpenFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".txt", ".md", ".csv", ".log", ".json", ".png", ".jpeg", ".jpg", ".gif", ".bmp", ".webp", ".pdf", ".mp3", ".wav", ".mp4":
		return true
	}
	return false
}
