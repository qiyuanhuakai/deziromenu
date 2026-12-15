package library

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"golang.org/x/net/html"
)

const MaxBookmarkBytes = 8 << 20

// Only the menu owner can turn the reviewed, immutable batch into a write.
// Display rows deliberately omit URL paths, queries and fragments.
type BookmarkRow struct {
	Title, Group, Origin string
	Existing, Private    bool
}
type BookmarkPlan struct {
	Rows                                []BookmarkRow
	Added, Existing, Repeated, Rejected int
	base                                *Catalog
	entries                             []Entry
}

func bookmarkURL(raw string) (key, origin string, private bool) {
	if raw == "" || len(raw) > 8192 || strings.ContainsAny(raw, "{}\\") || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || strings.HasSuffix(u.Host, ":") {
		return
	}
	original := u.Host
	u.Host = strings.ToLower(original)
	if u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80" {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	if u.Path == "" {
		u.Path = "/"
	}
	canon := u.String()
	if _, e := link(canon, func(string) (string, error) { return "", command.ErrInvalid }); e != nil {
		return
	}
	decoded, err := url.PathUnescape(canon)
	if err != nil || strings.IndexFunc(decoded, unicode.IsControl) >= 0 {
		return
	}
	return canon, u.Scheme + "://" + u.Host, u.RawQuery != "" || u.Fragment != ""
}
func bookmarkLabel(v string, n int) string {
	v = strings.Join(strings.Fields(v), " ")
	if !utf8.ValidString(v) || len(v) > n || strings.IndexFunc(v, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return ""
	}
	return v
}

// Parse only anchor text, HREF and the immediate Netscape folder. Never fetch
// icons, run scripts, follow links or open browser profile databases.
func (c *Catalog) ReviewBookmarks(ctx context.Context, data string) (*BookmarkPlan, error) {
	if c == nil || c.ReadOnly {
		return nil, ErrUnavailable
	}
	if len(data) > MaxBookmarkBytes {
		return nil, command.ErrLimit
	}
	if !utf8.ValidString(data) || strings.IndexByte(data, 0) >= 0 {
		return nil, command.ErrInvalid
	}
	p := &BookmarkPlan{base: c}
	old := map[string]Entry{}
	for _, e := range c.Entries {
		if e.Kind == Quicklink && len(e.Args) == 0 {
			if k, _, _ := bookmarkURL(e.Template); k != "" {
				if _, ok := old[k]; !ok {
					old[k] = e
				}
			}
		}
	}
	seen := map[string]bool{}
	z := html.NewTokenizer(strings.NewReader(data))
	z.SetMaxBuf(512 << 10)
	var folders []string
	var mode, value, href, group string
	total := 0
	finish := func() error {
		switch mode {
		case "h3":
			group = bookmarkLabel(value, 128)
		case "a":
			total++
			if total > 8192 {
				return command.ErrLimit
			}
			k, origin, private := bookmarkURL(href)
			title := bookmarkLabel(value, 384)
			if title == "" {
				title = bookmarkLabel(origin, 384)
			}
			if k == "" || title == "" {
				p.Rejected++
				break
			}
			if seen[k] {
				p.Repeated++
				break
			}
			if len(seen) >= MaxItems {
				return command.ErrLimit
			}
			seen[k] = true
			row := BookmarkRow{Title: title, Origin: origin, Private: private}
			if len(folders) > 0 {
				row.Group = folders[len(folders)-1]
			}
			entry, exists := old[k]
			if exists {
				row.Existing = true
				row.Private = entry.Private()
				row.Group = entry.Group
				p.Existing++
			} else {
				entry = Entry{Kind: Quicklink, Template: k, Group: row.Group, Enabled: true, Sensitive: private}
				p.Added++
			}
			entry.Title = title
			p.Rows = append(p.Rows, row)
			p.entries = append(p.entries, entry)
		}
		mode, value, href = "", "", ""
		return nil
	}
	for {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		typ := z.Next()
		switch typ {
		case html.ErrorToken:
			if errors.Is(z.Err(), html.ErrBufferExceeded) {
				return nil, command.ErrLimit
			}
			if z.Err() != io.EOF {
				return nil, command.ErrInvalid
			}
			if e := finish(); e != nil {
				return nil, e
			}
			if total == 0 {
				return nil, command.ErrInvalid
			}
			return p, nil
		case html.TextToken:
			if mode != "" && len(value) < 512 {
				v := z.Text()
				value += string(v[:min(len(v), 512-len(value))])
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, attrs := z.TagName()
			tag := string(name)
			switch tag {
			case "a", "h3", "dt", "dd", "dl":
				if e := finish(); e != nil {
					return nil, e
				}
			default:
				continue
			}
			if typ == html.EndTagToken {
				if tag == "dl" && len(folders) > 0 {
					folders = folders[:len(folders)-1]
				}
				continue
			}
			switch tag {
			case "dl":
				if len(folders) >= 64 {
					return nil, command.ErrLimit
				}
				folders = append(folders, group)
				group = ""
			case "h3":
				mode = tag
			case "a":
				mode = tag
				found := false
				for attrs {
					k, v, more := z.TagAttr()
					attrs = more
					if string(k) == "href" {
						if found {
							href = ""
							break
						}
						found = true
						href = string(v)
					}
				}
			}
		}
	}
}

// Commit all reviewed entries with one atomic catalog replacement. For
// duplicates only the title can change. A failed batch publishes nothing.
func (c *Catalog) ImportBookmarks(ctx context.Context, root string, p *BookmarkPlan, update bool) (*Catalog, error) {
	if c == nil || c.ReadOnly || !filepath.IsAbs(root) {
		return c, ErrUnavailable
	}
	if p == nil || p.base != c {
		return c, command.ErrStale
	}
	if len(p.entries) == 0 {
		return c, command.ErrInvalid
	}
	next := &Catalog{Schema: c.Schema, Entries: slices.Clone(c.Entries)}
	ids := map[string]int{}
	for i, e := range c.Entries {
		ids[e.ID] = i
	}
	now := time.Now().UTC()
	for _, e := range p.entries {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		idx := -1
		if e.ID != "" {
			if !update {
				continue
			}
			var ok bool
			idx, ok = ids[e.ID]
			if !ok || c.Entries[idx].Revision != e.Revision {
				return c, command.ErrStale
			}
			if c.Entries[idx].Title == e.Title {
				continue
			}
		} else {
			if len(next.Entries) >= MaxItems {
				return c, command.ErrLimit
			}
			e.ID = "user." + uuid.NewString()
		}
		e.ModifiedAt = now
		if e.Validate() != nil || e.Kind != Quicklink {
			return c, command.ErrInvalid
		}
		e.Revision = revision(e)
		if idx < 0 {
			next.Entries = append(next.Entries, e)
		} else {
			next.Entries[idx] = e
		}
	}
	raw, err := json.Marshal(next)
	if err != nil || len(raw) > maxCatalog {
		return c, command.ErrLimit
	}
	if err = ctx.Err(); err != nil {
		return c, err
	}
	if persistence.EnsurePrivateDir(filepath.Dir(path(root))) != nil {
		return c, ErrUnavailable
	}
	if err = ctx.Err(); err != nil {
		return c, err
	}
	if persistence.WriteFileAtomic(path(root), raw, 0600) != nil {
		return c, ErrUnavailable
	}
	return next, nil
}
