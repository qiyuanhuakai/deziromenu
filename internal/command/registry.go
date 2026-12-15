package command

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
)

// Publish one immutable registry per workspace revision. Index records are
// adapted at presentation time, never copied into the command catalog.
type Registry struct {
	entries map[string]Descriptor
	aliases map[string][]string
	ordered []string
	execute Executor
}

func New(entries []Descriptor, execute Executor) (*Registry, error) {
	r := &Registry{entries: make(map[string]Descriptor, len(entries)), aliases: map[string][]string{}, execute: execute}
	for _, d := range entries {
		if !ValidID(d.ID) || d.Title == "" || !ValidText(d.Title, 512) || !ValidText(d.Subtitle, 1024) || d.Source == "" || !slices.Contains([]string{Action, View, Query}, d.Kind) {
			return nil, fmt.Errorf("%w: descriptor %s", ErrInvalid, d.ID)
		}
		if _, ok := r.entries[d.ID]; ok {
			return nil, fmt.Errorf("duplicate command %s", d.ID)
		}
		if err := ValidateSchema(d.Args); err != nil {
			return nil, err
		}
		for _, a := range d.Aliases {
			a = strings.ToLower(a)
			if !ValidAlias(a) {
				return nil, fmt.Errorf("%w: alias %s", ErrInvalid, a)
			}
			if !slices.Contains(r.aliases[a], d.ID) {
				r.aliases[a] = append(r.aliases[a], d.ID)
			}
		}
		r.entries[d.ID] = clone(d)
		r.ordered = append(r.ordered, d.ID)
	}
	slices.SortStableFunc(r.ordered, func(a, b string) int {
		l, h := r.entries[a], r.entries[b]
		if l.Pinned != h.Pinned {
			if l.Pinned {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(l.Title, h.Title), cmp.Compare(a, b))
	})
	return r, nil
}

func (r *Registry) GetCommand(id string) (Descriptor, bool) {
	if r == nil {
		return Descriptor{}, false
	}
	d, ok := r.entries[id]
	return clone(d), ok
}
func (d Descriptor) Visible(caller string) bool {
	if d.Private && caller != UI {
		return false
	}
	return slices.Contains(d.Expose, caller) || len(d.Expose) == 0 && caller == UI
}
func (r *Registry) ListCommands(caller string) []Descriptor { return r.SearchCommands(caller, "", 0) }

type Route struct {
	Command   bool
	Text      string
	Matches   []string
	Parameter string
}

// Prefix matching is exact, opt-in and independent of plugin loading order.
// The escape is consumed only immediately before a leading command marker.
func (r *Registry) Route(raw string) Route {
	s := strings.TrimLeft(raw, " \t")
	if strings.HasPrefix(s, `\>`) {
		return Route{Text: s[1:]}
	}
	explicit := strings.HasPrefix(s, ">")
	if explicit {
		s = strings.TrimLeft(s[1:], " \t")
	}
	if r != nil {
		if a, v, ok := strings.Cut(s, " "); ok {
			ids := r.aliases[strings.ToLower(a)]
			if len(ids) > 0 {
				return Route{Command: true, Text: a, Matches: slices.Clone(ids), Parameter: v}
			}
		}
	}
	if explicit {
		return Route{Command: true, Text: s}
	}
	return Route{Text: raw}
}

func (r *Registry) SearchCommands(caller, q string, limit int) []Descriptor {
	if r == nil {
		return nil
	}
	words := strings.Fields(strings.ToLower(q))
	var exact, other []Descriptor
next:
	for _, id := range r.ordered {
		d := r.entries[id]
		if !d.Visible(caller) {
			continue
		}
		if len(words) > 0 {
			terms := strings.ToLower(d.Title + " " + d.ID + " " + strings.Join(d.Keywords, " ") + " " + strings.Join(d.Aliases, " ") + " " + d.Subtitle)
			for _, w := range words {
				if !strings.Contains(terms, w) {
					continue next
				}
			}
			if strings.EqualFold(q, d.Title) || slices.ContainsFunc(d.Aliases, func(a string) bool { return strings.EqualFold(a, q) }) {
				exact = append(exact, d)
				continue
			}
		}
		other = append(other, d)
	}
	out := append(exact, other...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		out[i] = clone(out[i])
	}
	return out
}
func (r *Registry) Invoke(ctx context.Context, req Request) (Outcome, error) {
	if err := ctx.Err(); err != nil {
		return Outcome{}, err
	}
	d, ok := r.GetCommand(req.ID)
	if !ok || req.Revision != "" && d.Revision != req.Revision {
		return Outcome{}, ErrStale
	}
	if !d.Visible(req.Caller) || req.Caller != UI && (req.Operation != "" || req.ActionID != "" || req.Session != "") {
		return Outcome{}, ErrDenied
	}
	var err error
	req.Args, err = ValidateArgs(d.Args, req.Args)
	if err != nil {
		return Outcome{}, err
	}
	if r.execute == nil {
		return Outcome{}, ErrUnsupported
	}
	return r.execute(ctx, d, req)
}

func clone(d Descriptor) Descriptor {
	d.Aliases = slices.Clone(d.Aliases)
	d.Keywords = slices.Clone(d.Keywords)
	d.Permissions = slices.Clone(d.Permissions)
	d.Platforms = slices.Clone(d.Platforms)
	d.Expose = slices.Clone(d.Expose)
	d.Args = slices.Clone(d.Args)
	for i := range d.Args {
		d.Args[i].Options = slices.Clone(d.Args[i].Options)
	}
	return d
}
