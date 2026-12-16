package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// AddExamples is called once on first interactive use. Example entries use
// normal IDs, revisions and storage. The marker survives removal of the
// last entry. Never try to repair a partial or unreadable user catalog here.
func (c *Catalog) AddExamples(ctx context.Context, root string, examples []Mutation, reserved []string) (*Catalog, error) {
	if c == nil || c.ReadOnly || !filepath.IsAbs(root) {
		return c, ErrUnavailable
	}
	marker := filepath.Join(filepath.Dir(path(root)), "examples-v1")
	if _, err := os.Lstat(marker); err == nil {
		return c, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, ErrUnavailable
	}
	taken := make(map[string]bool)
	for _, a := range reserved {
		taken[strings.ToLower(a)] = true
	}
	for _, e := range c.Entries {
		for _, a := range e.Aliases {
			taken[strings.ToLower(a)] = true
		}
	}
	next := c
	var snippet Entry
	var body *string
	for _, m := range examples {
		if m.Delete || m.Entry.ID != "" || len(m.Entry.Aliases) != 1 || len(next.Entries) >= MaxItems {
			return c, command.ErrInvalid
		}
		for _, e := range c.Entries {
			if e.Kind == m.Entry.Kind && (e.Title == m.Entry.Title ||
				e.Kind == Favorite && e.Target == m.Entry.Target ||
				e.Kind == Quicklink && e.Template == m.Entry.Template) {
				m.Entry.Title = ""
				break
			}
		}
		if m.Entry.Title == "" {
			continue
		}
		alias := strings.ToLower(m.Entry.Aliases[0])
		if taken[alias] {
			m.Entry.Aliases = nil
		}
		taken[alias] = true
		n, entry, err := next.prepare(m)
		if err != nil {
			return c, err
		}
		next = n
		if entry.Kind == Snippet {
			if body != nil || m.Body == nil {
				return c, command.ErrInvalid
			}
			snippet, body = entry, m.Body
		}
	}
	if err := ctx.Err(); err != nil {
		return c, err
	}
	if persistence.EnsurePrivateDir(filepath.Dir(marker)) != nil {
		return c, ErrUnavailable
	}
	// Reserve the one-time operation before committing, so an interrupted
	// initialisation cannot bring back an entry the user later removed.
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return c, ErrUnavailable
	}
	if err = f.Close(); err == nil && next != c {
		err = next.commit(ctx, root, snippet, body)
	}
	if err != nil {
		_ = os.Remove(marker)
		return c, err
	}
	return next, nil
}
