package appcore

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
)

// AccessChange only comes from a user's explicit selection in the fixed host
// settings panel. It is not a menu IPC method or plugin callback.
type AccessChange struct {
	Op, ID, Revision, Path           string
	Files, Content, Execute, Enabled bool
	Limit                            int
}

func (c *Core) changeAccessLocked(s *ExtensionSheet, a AccessChange) error {
	if c.vm.Incognito || s == nil || s.Page != "access" || c.vm.Access == nil || c.vm.Access.ReadOnly {
		return command.ErrDenied
	}
	prev := c.vm.Access
	next := *prev
	switch a.Op {
	case "pause":
		next.Paused = a.Enabled
	case "apps":
		next.Apps = a.Enabled
	case "start":
		next.AllowStart = a.Enabled
	case "clear":
		next = mcppolicy.Default()
	case "limit":
		next.Limit = a.Limit
	case "remove_root":
		next.Roots = slices.DeleteFunc(slices.Clone(prev.Roots), func(r mcppolicy.Root) bool { return r.ID == a.ID })
		if len(next.Roots) == 0 {
			next.AllowStart = false
		}
	case "remove_item":
		next.Items = slices.DeleteFunc(slices.Clone(prev.Items), func(i mcppolicy.Item) bool { return i.ID == a.ID })
	case "item":
		var item mcppolicy.Item
		for _, row := range c.accessChoicesLocked() {
			if row.Item.ID == a.ID && row.Item.Revision == a.Revision {
				item = row.Item
				break
			}
		}
		if item.ID == "" || a.Execute && item.Category != mcppolicy.Commands {
			return command.ErrDenied
		}
		item.Execute = a.Execute
		next.Items = slices.DeleteFunc(slices.Clone(prev.Items), func(i mcppolicy.Item) bool { return i.ID == a.ID })
		next.Items = append(next.Items, item)
	case "root":
		if !a.Files && !a.Content {
			return command.ErrInvalid
		}
	default:
		return command.ErrInvalid
	}
	store := c.access
	protected := capfs.PrivatePaths(c.opts.Paths)
	c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
		if a.Op == "root" {
			scope, e := capfs.Capture(a.Path, protected)
			if e != nil || !scope.Directory {
				return nil, command.ErrDenied
			}
			next.Roots = slices.DeleteFunc(slices.Clone(prev.Roots), func(r mcppolicy.Root) bool { return r.Scope.Root == scope.Root || r.Scope.Identity == scope.Identity })
			next.Roots = append(next.Roots, mcppolicy.Root{ID: uuid.NewString(), Scope: scope, Files: a.Files, Content: a.Content})
		}
		if e := store.Apply(ctx, prev, next); e != nil {
			return nil, e
		}
		page := *s
		page.Note = "mcp.saved"
		page.Error = ""
		return &page, nil
	})
	return nil
}
