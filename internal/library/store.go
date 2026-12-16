// Package library manages user-created shortcuts. A single owner publishes a
// new immutable catalog only after an atomic write succeeds. Readers never
// open files or wait on pending mutations.
package library

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const (
	File       = "file"
	Folder     = "folder"
	Favorite   = "command"
	Search     = "search"
	MaxItems   = 2048
	maxCatalog = 4 << 20
)

var ErrUnavailable = errors.New("LIBRARY_READ_ONLY")

type Preset struct {
	Query       string             `json:"query"`
	Scope       model.SearchScope  `json:"scope"`
	Directory   string             `json:"directory,omitempty"`
	Filters     model.QueryFilters `json:"filters"`
	Sort        model.SortOrder    `json:"sort"`
	IncludePath bool               `json:"include_path"`
	Fuzzy       bool               `json:"fuzzy"`
	Sources     []string           `json:"source_ids,omitempty"`
}
type Entry struct {
	Description   string        `json:"description,omitempty"`
	Group         string        `json:"group,omitempty"`
	IconRef       string        `json:"icon_ref,omitempty"`
	Template      string        `json:"template,omitempty"`
	Args          []command.Arg `json:"args,omitempty"`
	RecordHistory bool          `json:"record_history,omitempty"`
	Sensitive     bool          `json:"sensitive,omitempty"`
	Format        string        `json:"format,omitempty"`
	UsesClipboard bool          `json:"uses_clipboard,omitempty"`
	BodyRef       string        `json:"body_ref,omitempty"`
	BodyBytes     int           `json:"body_bytes,omitempty"`
	BodyDigest    string        `json:"body_digest,omitempty"`
	ID            string        `json:"id"`
	Kind          string        `json:"kind"`
	Title         string        `json:"title"`
	Aliases       []string      `json:"aliases,omitempty"`
	Pinned        bool          `json:"pinned"`
	Enabled       bool          `json:"enabled"`
	ModifiedAt    time.Time     `json:"modified_at"`
	Revision      string        `json:"revision"`
	Target        string        `json:"target,omitempty"`
	Identity      string        `json:"identity,omitempty"`
	Preset        *Preset       `json:"preset,omitempty"`
}
type Catalog struct {
	Schema   int     `json:"schema_version"`
	Entries  []Entry `json:"entries"`
	ReadOnly bool    `json:"-"`
}

func (c *Catalog) Find(id string) (Entry, bool) {
	if c != nil {
		for _, e := range c.Entries {
			if e.ID == id {
				return e, true
			}
		}
	}
	return Entry{}, false
}
func (e Entry) Validate() error {
	if !strings.HasPrefix(e.ID, "user.") || !command.ValidID(e.ID) || strings.TrimSpace(e.Title) == "" || !command.ValidText(e.Title, 384) || strings.ContainsAny(e.Title, "\n\r") || len(e.Aliases) > 12 || !command.ValidText(e.Target, 32768) || !command.ValidText(e.Identity, 256) {
		return command.ErrInvalid
	}
	for _, a := range e.Aliases {
		if !command.ValidAlias(a) {
			return command.ErrInvalid
		}
	}
	if e.Kind != Search && e.Preset != nil {
		return command.ErrInvalid
	}
	if !command.ValidText(e.Description, 640) || !command.ValidText(e.Group, 128) || !command.ValidText(e.IconRef, 128) || strings.ContainsAny(e.IconRef, "/\\:") || command.ValidateSchema(e.Args) != nil {
		return command.ErrInvalid
	}
	if e.Kind != Snippet && (e.BodyRef != "" || e.BodyBytes != 0 || e.BodyDigest != "" || e.UsesClipboard) {
		return command.ErrInvalid
	}
	if e.Kind != Quicklink && e.Template != "" {
		return command.ErrInvalid
	}
	switch e.Kind {
	case Quicklink:
		expected := len(e.Args)
		if err := e.PrepareTemplate(e.Template); err != nil || len(e.Args) != expected {
			return command.ErrInvalid
		}
	case Snippet:
		if e.Format != "text" || e.BodyBytes <= 0 || e.BodyBytes > MaxBody || len(e.BodyDigest) != 64 || !validRef(e.BodyRef) {
			return command.ErrInvalid
		}
	case File, Folder:
		if !filepath.IsAbs(e.Target) || e.Identity == "" {
			return command.ErrInvalid
		}
	case Favorite:
		if !command.ValidID(e.Target) || strings.HasPrefix(e.Target, "user.") || e.Identity == "" {
			return command.ErrInvalid
		}
	case Search:
		if e.Preset == nil || e.Target != "" {
			return command.ErrInvalid
		}
		return e.Preset.Validate(time.Now())
	default:
		return command.ErrInvalid
	}
	return nil
}

func (p Preset) Validate(now time.Time) error {
	if !command.ValidText(p.Query, 8192) || !command.ValidText(p.Directory, 32768) || len(p.Sources) > 256 || !slices.Contains([]model.SortOrder{model.SortRelevance, model.SortNameDesc, model.SortNameAsc, model.SortModifiedDesc, model.SortModifiedAsc, model.SortSizeDesc, model.SortSizeAsc}, p.Sort) {
		return command.ErrInvalid
	}
	switch p.Scope {
	case model.ScopeApps, model.ScopeAll, model.ScopeFiles, model.ScopeContent:
	default:
		return command.ErrInvalid
	}
	if p.Directory != "" && (!filepath.IsAbs(p.Directory) || p.Scope == model.ScopeApps) {
		return command.ErrInvalid
	}
	a, err := query.ParseWithOptions(p.Query, query.ParseOptions{Now: now})
	if err != nil {
		return command.ErrInvalid
	}
	filters, err := query.ResolveDates(p.Filters, now)
	if err != nil {
		return command.ErrInvalid
	}
	a = query.MergeFilters(a, filters)
	if a.IsEmpty() || len(query.CheckScopeCompatibility(a, p.Scope)) != 0 {
		return command.ErrInvalid
	}
	if p.Directory != "" {
		if _, err := query.WithinDirectory(a, p.Directory); err != nil {
			return command.ErrInvalid
		}
	}
	return nil
}

func revision(e Entry) string {
	e.Revision = ""
	b, _ := json.Marshal(e)
	return fmt.Sprintf("%x", sha256.Sum256(b))[:24]
}

func path(root string) string { return filepath.Join(root, "workspace", "entries.json") }
func Load(root string) (*Catalog, error) {
	bad := &Catalog{Schema: 1, ReadOnly: true}
	if !filepath.IsAbs(root) {
		return bad, ErrUnavailable
	}
	f, e := os.Open(path(root))
	if errors.Is(e, os.ErrNotExist) {
		return &Catalog{Schema: 1}, nil
	}
	if e != nil {
		return bad, ErrUnavailable
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxCatalog+1))
	if e != nil || len(b) > maxCatalog || !utf8.Valid(b) {
		return bad, ErrUnavailable
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var c Catalog
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.Schema != 1 || len(c.Entries) > MaxItems {
		return bad, ErrUnavailable
	}
	seen := map[string]bool{}
	total := 0
	for _, e := range c.Entries {
		if seen[e.ID] || e.Revision != revision(e) || e.Validate() != nil {
			return bad, ErrUnavailable
		}
		seen[e.ID] = true
		if e.Kind == Snippet {
			total += e.BodyBytes
			if seen[e.BodyRef] || total > MaxBodies {
				return bad, ErrUnavailable
			}
			seen[e.BodyRef] = true
		}
	}
	return &c, nil
}

type Mutation struct {
	Body   *string `json:"-"`
	Entry  Entry
	Delete bool
}

func (c *Catalog) Apply(ctx context.Context, root string, m Mutation) (*Catalog, Entry, error) {
	if c == nil || c.ReadOnly || !filepath.IsAbs(root) {
		return c, Entry{}, ErrUnavailable
	}
	if ctx.Err() != nil {
		return c, Entry{}, ctx.Err()
	}
	next, e, err := c.prepare(m)
	if err != nil {
		return c, e, err
	}
	i := slices.IndexFunc(c.Entries, func(v Entry) bool { return v.ID == e.ID })
	var create *string
	if !m.Delete && e.Kind == Snippet {
		create = m.Body
	}
	if err := next.commit(ctx, root, e, create); err != nil {
		return c, e, err
	}
	if i >= 0 && c.Entries[i].Kind == Snippet && (m.Delete || create != nil) {
		_ = os.Remove(bodyPath(root, c.Entries[i].BodyRef))
	}
	return next, e, nil
}

func (c *Catalog) prepare(m Mutation) (*Catalog, Entry, error) {
	e := m.Entry
	e.Title = strings.TrimSpace(e.Title)
	next := &Catalog{Schema: 1, Entries: slices.Clone(c.Entries)}
	i := slices.IndexFunc(c.Entries, func(v Entry) bool { return v.ID == e.ID })
	if e.ID == "" {
		if m.Delete {
			return c, e, command.ErrInvalid
		}
		if len(c.Entries) >= MaxItems {
			return c, e, command.ErrLimit
		}
		e.ID = "user." + uuid.NewString()
	} else if i < 0 || e.Revision != c.Entries[i].Revision || e.Kind != c.Entries[i].Kind {
		return c, e, command.ErrStale
	}
	if m.Delete {
		next.Entries = slices.Delete(next.Entries, i, i+1)
	} else {
		e.ModifiedAt = time.Now().UTC()
		if e.Kind == Snippet {
			if m.Body == nil {
				if i < 0 || e.BodyRef != c.Entries[i].BodyRef || e.BodyDigest != c.Entries[i].BodyDigest || e.BodyBytes != c.Entries[i].BodyBytes {
					return c, e, command.ErrInvalid
				}
			} else {
				e.Format = "text"
				e.UsesClipboard = false
				if err := e.PrepareTemplate(*m.Body); err != nil {
					return c, e, err
				}
				e.BodyRef = uuid.NewString()
				e.BodyBytes = len(*m.Body)
				e.BodyDigest = bodyDigest(e, *m.Body)
			}
		} else if e.Kind == Quicklink {
			if err := e.PrepareTemplate(e.Template); err != nil {
				return c, e, err
			}
		}
		if err := e.Validate(); err != nil {
			return c, e, err
		}
		e.Revision = revision(e)
		if i < 0 {
			next.Entries = append(next.Entries, e)
		} else {
			next.Entries[i] = e
		}
	}
	return next, e, nil
}

// Write the new snippet (if any) before publishing all metadata in one rename.
func (next *Catalog) commit(ctx context.Context, root string, e Entry, body *string) error {
	b, err := json.Marshal(next)
	if err != nil || len(b) > maxCatalog {
		return command.ErrLimit
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path(root)), 0700); err != nil {
		return ErrUnavailable
	}
	created := ""
	if body != nil {
		total := 0
		for _, item := range next.Entries {
			total += item.BodyBytes
		}
		if total > MaxBodies {
			return command.ErrLimit
		}
		created = bodyPath(root, e.BodyRef)
		if os.MkdirAll(filepath.Dir(created), 0700) != nil || persistence.WriteFileAtomic(created, []byte(*body), 0600) != nil {
			return ErrUnavailable
		}
	}
	if err = ctx.Err(); err == nil {
		err = persistence.WriteFileAtomic(path(root), b, 0600)
	}
	if err != nil {
		if created != "" {
			_ = os.Remove(created)
		}
		return ErrUnavailable
	}
	return nil
}

func validRef(ref string) bool {
	u, err := uuid.Parse(ref)
	return err == nil && u.String() == ref
}
func bodyPath(root, ref string) string {
	return filepath.Join(root, "workspace", "snippets", ref+".body")
}
func bodyDigest(e Entry, text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(e.BodyRef+"\x00"+text)))
}
func ReadBody(root string, e Entry) (string, error) {
	if e.Kind != Snippet || !validRef(e.BodyRef) || !filepath.IsAbs(root) {
		return "", command.ErrInvalid
	}
	path := bodyPath(root, e.BodyRef)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(e.BodyBytes) {
		return "", command.ErrStale
	}
	f, err := os.Open(path)
	if err != nil {
		return "", command.ErrStale
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxBody+1))
	if err != nil || !command.ValidText(string(b), MaxBody) || bodyDigest(e, string(b)) != e.BodyDigest {
		return "", command.ErrStale
	}
	return string(b), nil
}

// BodySearch is an ephemeral, explicit search of the local snippet store.
// Return only matching revisions. Never expand variables, copy text into
// the catalog, or send snippet data to a file index or external provider.
type BodySearch struct {
	query   string
	hits    map[string]string
	Skipped bool
}

func (e Entry) SearchableBody() bool {
	return e.Kind == Snippet && e.Enabled && !e.Private()
}
func (b *BodySearch) For(query string) bool {
	return b != nil && b.query == strings.ToLower(strings.TrimSpace(query))
}
func (b *BodySearch) Matches(e Entry) bool {
	return b != nil && e.SearchableBody() && e.Revision != "" && b.hits[e.ID] == e.Revision
}
func (c *Catalog) SearchBodies(ctx context.Context, root, query string) (*BodySearch, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || !command.ValidText(q, 512) {
		return nil, command.ErrInvalid
	}
	if c == nil || c.ReadOnly {
		return nil, ErrUnavailable
	}
	result := &BodySearch{query: q, hits: map[string]string{}}
	remaining := MaxBodies
	for _, e := range c.Entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !e.SearchableBody() {
			continue
		}
		if e.BodyBytes < 0 || e.BodyBytes > MaxBody || e.BodyBytes > remaining {
			return nil, command.ErrLimit
		}
		remaining -= e.BodyBytes
		body, err := ReadBody(root, e)
		if err != nil {
			result.Skipped = true
			continue
		}
		if strings.Contains(strings.ToLower(body), q) {
			result.hits[e.ID] = e.Revision
		}
	}
	return result, ctx.Err()
}
