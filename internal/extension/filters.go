package extension

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// Filter declarations are inert data. They can only fill native filter
// fields on a user click. Neither VM callbacks nor directory access are
// involved in rendering a toolbar or running the resulting search.
type Filter struct {
	ID    string            `toml:"id" json:"id"`
	Title string            `toml:"title" json:"title"`
	Query string            `toml:"query" json:"query"`
	Sort  model.SortOrder   `toml:"sort,omitempty" json:"sort,omitempty"`
	Scope model.SearchScope `toml:"scope,omitempty" json:"scope,omitempty"`
}

func FilterKeys() []string {
	return []string{"type-document", "type-code", "type-image", "type-archive", "type-audio", "type-video", "kind-file", "kind-dir", "mod-today", "mod-7d", "mod-30d", "size-10m", "sort"}
}

func (f Filter) Applies(scope model.SearchScope) bool {
	if scope == model.ScopeApps {
		return false
	}
	if f.Scope == model.ScopeContent {
		return scope == model.ScopeContent
	}
	if f.Scope == model.ScopeFiles {
		return scope == model.ScopeAll || scope == model.ScopeFiles
	}
	return true
}

func (m Manifest) validateFilters() error {
	if len(m.Filters) > 8 || len(m.HideFilters) > len(FilterKeys()) {
		return ErrManifest
	}
	seen := map[string]bool{}
	for _, f := range m.Filters {
		if !localName.MatchString(f.ID) || seen[f.ID] || !command.ValidLabel(f.Title, 96) || strings.TrimSpace(f.Title) == "" || utf8.RuneCountInString(f.Title) > 24 ||
			!command.ValidLabel(f.Query, 384) || f.Sort != "" && !f.Sort.IsValid() ||
			f.Scope != "" && f.Scope != model.ScopeFiles && f.Scope != model.ScopeContent {
			return ErrManifest
		}
		ast, err := query.Parse(f.Query)
		v := ast.Filters
		if err != nil || len(ast.Terms)+len(ast.Phrases)+len(ast.OrGroups)+len(v.InPaths) > 0 || (v.IsEmpty() && f.Sort == "") ||
			len(v.Kinds) > 1 || len(v.Modified) > 1 || len(v.Sizes) > 1 || len(v.Extensions) > 16 || slices.Contains(v.Types, model.TypeGroupFolder) {
			return ErrManifest
		}
		if slices.Contains(v.Kinds, model.EntryKindFolder) && (f.Scope != model.ScopeFiles || len(v.Sizes)+len(v.Types)+len(v.Extensions) > 0) {
			return ErrManifest
		}
		if f.Scope != model.ScopeFiles {
			for _, ty := range v.Types {
				if ty != model.TypeGroupDocument && ty != model.TypeGroupCode && ty != model.TypeGroupOther {
					return ErrManifest
				}
			}
		}
		seen[f.ID] = true
	}
	hidden := map[string]bool{}
	for _, key := range m.HideFilters {
		if !slices.Contains(FilterKeys(), key) || hidden[key] {
			return ErrManifest
		}
		hidden[key] = true
	}
	return nil
}

// Only initial single-line comments are inspected. Replacing the source
// replaces the declarations too, including when the last one is removed.
func (m *Manifest) scriptFilters(code string) error {
	m.Filters, m.HideFilters = nil, nil
	for line := range strings.Lines(strings.TrimPrefix(code, "\ufeff")) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		comment, ok := strings.CutPrefix(line, "--")
		if !ok {
			break
		}
		comment = strings.TrimSpace(comment)
		if raw, ok := strings.CutPrefix(comment, "@filter "); ok {
			var f Filter
			dec := json.NewDecoder(strings.NewReader(raw))
			dec.DisallowUnknownFields()
			if len(raw) > 1024 || len(m.Filters) >= 8 || dec.Decode(&f) != nil || dec.Decode(new(any)) != io.EOF {
				return ErrManifest
			}
			m.Filters = append(m.Filters, f)
		} else if key, ok := strings.CutPrefix(comment, "@hide-filter "); ok {
			if len(m.HideFilters) >= len(FilterKeys()) {
				return ErrManifest
			}
			m.HideFilters = append(m.HideFilters, strings.TrimSpace(key))
		}
	}
	return m.validateFilters()
}

type FilterButton struct {
	Filter
	Key, Owner, Revision string
	Preset               model.QueryFilters
}
type FilterBar struct {
	Buttons []FilterButton
	Hidden  map[string]bool
}

func (c *Catalog) FilterBar() FilterBar {
	var bar FilterBar
	if c == nil || c.ReadOnly {
		return bar
	}
	for _, i := range c.Items {
		if !i.Enabled {
			continue
		}
		for _, f := range i.Manifest.Filters {
			ast, err := query.Parse(f.Query)
			if err != nil {
				continue
			}
			bar.Buttons = append(bar.Buttons, FilterButton{Filter: f, Preset: ast.Filters, Key: i.Manifest.ID + "/" + f.ID, Owner: i.Manifest.Name, Revision: i.Revision})
		}
		for _, key := range i.Manifest.HideFilters {
			if bar.Hidden == nil {
				bar.Hidden = map[string]bool{}
			}
			bar.Hidden[key] = true
		}
	}
	return bar
}

func (b FilterBar) Visible(key string, overrides map[string]bool) bool {
	if visible, ok := overrides[key]; ok {
		return visible
	}
	return !b.Hidden[key]
}

// Toggle operates on the same native fields saved searches use. Leave
// unrelated chips alone. Relative dates will be resolved when searching.
func (b FilterButton) Active(chips model.QueryFilters, order model.SortOrder) bool {
	p := b.Preset
	return (b.Sort == "" || order == b.Sort) &&
		(len(p.Types) == 0 || slices.Equal(chips.Types, p.Types)) &&
		(len(p.Kinds) == 0 || slices.Equal(chips.Kinds, p.Kinds)) &&
		(len(p.Extensions) == 0 || slices.Equal(chips.Extensions, p.Extensions)) &&
		(len(p.Modified) == 0 || len(chips.Modified) == 1 && chips.Modified[0].RawExpr == p.Modified[0].RawExpr) &&
		(len(p.Sizes) == 0 || len(chips.Sizes) == 1 && chips.Sizes[0].RawExpr == p.Sizes[0].RawExpr)
}

func (b FilterButton) Toggle(chips model.QueryFilters, order model.SortOrder) (model.QueryFilters, model.SortOrder) {
	p := b.Preset
	off := b.Active(chips, order)
	value := p
	if off {
		value = model.QueryFilters{}
	}
	if len(p.Kinds) > 0 {
		chips.Kinds = value.Kinds
	}
	if len(p.Types) > 0 {
		chips.Types = value.Types
	}
	if len(p.Extensions) > 0 {
		chips.Extensions = value.Extensions
	}
	if len(p.Modified) > 0 {
		chips.Modified = value.Modified
	}
	if len(p.Sizes) > 0 {
		chips.Sizes = value.Sizes
	}
	if b.Sort != "" {
		order = b.Sort
		if off {
			order = model.SortRelevance
		}
	}
	return chips, order
}
