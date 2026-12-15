package appcore

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
)

// Metadata is approved by ID and revision. Editing a link, marking it private,
// changing a script or revoking its plugin permission invalidates the old row.
type AccessChoice struct {
	Item  mcppolicy.Item
	Title string
}

func eligibleCommand(d command.Descriptor) bool {
	return d.Visible(command.MCP) && (d.Source == "builtin" || d.Source == "plugin" && slices.Contains(d.Permissions, "mcp.expose")) &&
		!slices.ContainsFunc(d.Args, func(a command.Arg) bool { return a.Sensitive })
}
func libraryCategory(e library.Entry) string {
	if !e.Enabled || e.Private() {
		return ""
	}
	switch e.Kind {
	case library.Quicklink:
		return mcppolicy.Links
	case library.Snippet:
		return mcppolicy.Snippets
	}
	return ""
}
func (c *Core) accessChoicesLocked() []AccessChoice {
	var out []AccessChoice
	for _, d := range c.registry.Load().ListCommands(command.MCP) {
		if eligibleCommand(d) {
			out = append(out, AccessChoice{Item: mcppolicy.Item{ID: d.ID, Revision: d.Revision, Category: mcppolicy.Commands}, Title: d.Title})
		}
	}
	if c.vm.Library != nil {
		for _, e := range c.vm.Library.Entries {
			if kind := libraryCategory(e); kind != "" {
				out = append(out, AccessChoice{Item: mcppolicy.Item{ID: e.ID, Revision: e.Revision, Category: kind}, Title: e.Title})
			}
		}
	}
	return out
}

func (c *Core) handleMCP(ctx context.Context, r menuapi.Request) (menuapi.Response, error) {
	var zero menuapi.Response
	snap := c.latestSnap.Load()
	if snap == nil || snap.Incognito || c.opts.ElevatedHost || snap.Access == nil || r.Policy == "" || snap.Access.Revision != r.Policy || r.Limit < 0 || r.Offset < 0 || !command.ValidText(r.Query, 2048) {
		return zero, command.ErrDenied
	}
	p := snap.Access
	run, cancel, e := p.Call(ctx, c.opts.Paths.StateDir)
	if e != nil {
		return zero, command.ErrDenied
	}
	defer cancel()
	if r.Limit <= 0 || r.Limit > p.Limit {
		r.Limit = p.Limit
	}
	out, e := c.projectAccess(run, snap, r)
	now := c.latestSnap.Load()
	if !p.Current(c.opts.Paths.StateDir) || now.Incognito || now.Access != p || c.access.Snapshot() != p {
		return zero, command.ErrDenied
	}
	if (r.Method == "commands.invoke" || r.Method == "commands.list") && !snap.Extensions.SameRevisions(c.extensions.Snapshot()) ||
		(r.Method == "quicklinks.list" || r.Method == "snippets.list") && snap.Library != now.Library {
		return zero, command.ErrDenied
	}
	if run.Err() != nil {
		return zero, run.Err()
	}
	if e != nil {
		return zero, e
	}
	return out, nil
}
func (c *Core) projectAccess(ctx context.Context, snap *ViewModel, r menuapi.Request) (menuapi.Response, error) {
	var out menuapi.Response
	reg := c.registry.Load()
	p := snap.Access
	switch r.Method {
	case "apps.search":
		if !p.Apps || strings.TrimSpace(r.Query) == "" {
			return out, command.ErrDenied
		}
		return c.menuApps(ctx, r)
	case "commands.list", "quicklinks.list", "snippets.list":
		category := strings.TrimSuffix(r.Method, ".list")
		q := strings.ToLower(r.Query)
		for _, grant := range p.Items {
			if grant.Category != category {
				continue
			}
			d, ok := reg.GetCommand(grant.ID)
			if !ok || d.Private || grant.Revision != d.Revision {
				continue
			}
			item := menuapi.MCPMetadata{ID: d.ID, Title: d.Title}
			if category == mcppolicy.Commands {
				if !eligibleCommand(d) || !strings.HasPrefix(strings.ToLower(d.ID), q) {
					continue
				}
				item.Kind = d.Kind
				for _, arg := range d.Args {
					arg.Default = nil
					item.Args = append(item.Args, arg)
				}
			} else {
				entry, ok := snap.Library.Find(d.ID)
				if !ok || entry.Revision != grant.Revision || libraryCategory(entry) != category || !strings.Contains(strings.ToLower(d.Title), q) {
					continue
				}
			}
			out.Entries = append(out.Entries, item)
		}
		a, b, next := page(len(out.Entries), r.Offset, r.Limit)
		out.Entries = out.Entries[a:b]
		out.Next = next
		return out, nil
	case "commands.invoke":
		q := r.Command
		d, ok := reg.GetCommand(q.ID)
		if !ok || !eligibleCommand(d) || q.Revision != d.Revision || q.ActionID != "" || q.Operation != "" || q.ItemID != "" || q.Session != "" {
			return out, command.ErrDenied
		}
		g, ok := p.Issue(q.ID, d.Revision, mcppolicy.Commands)
		if !ok || !g.Execute {
			return out, command.ErrDenied
		}
		if d.Source == "plugin" {
			i, _, ok := c.extensions.Snapshot().Lookup(q.ID)
			if !ok || i.Revision != d.Revision || !slices.ContainsFunc(i.Grants, func(gr extension.Grant) bool { return gr.Caller == command.MCP && gr.Capability == "mcp.expose" }) {
				return out, command.ErrDenied
			}
			for _, name := range d.Permissions {
				if name != "mcp.expose" && name != "ui.render" {
					out.Execution = &menuapi.MCPExecution{Status: "requires_confirmation"}
					return out, nil
				}
			}
		}
		q.Caller = command.MCP
		value, err := reg.Invoke(ctx, q)
		result := &menuapi.MCPExecution{}
		switch {
		case errors.Is(err, command.ErrInteractive):
			result.Status = "requires_interaction"
		case err != nil:
			if errors.Is(err, command.ErrDenied) || errors.Is(err, command.ErrInvalid) || errors.Is(err, command.ErrStale) {
				return out, err
			}
			result.Status = "failed"
		case value.Type == "text" || value.Type == "detail":
			result.Status = "executed"
			result.Text = value.Text
			result.Truncated = value.Truncated
		case value.Type == "accepted":
			result.Status = "accepted"
		case value.Type == "executed":
			result.Status = "executed"
		default:
			result.Status = "requires_interaction"
		}
		out.Execution = result
		return out, nil
	}
	return out, command.ErrDenied
}
