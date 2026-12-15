// Package mcppolicy holds the local user's access decisions, outside portable
// exports. Only the menu owner writes them. The stdio server is a reader.
package mcppolicy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

const (
	Schema   = 1
	MaxSize  = 128 << 10
	MaxRoots = 24
	MaxItems = 128
	Commands = "commands"
	Links    = "quicklinks"
	Snippets = "snippets"
)

var ErrPolicy = errors.New("MCP_POLICY_UNAVAILABLE")

type Root struct {
	ID      string      `json:"id"`
	Scope   capfs.Scope `json:"scope"`
	Files   bool        `json:"files"`
	Content bool        `json:"content"`
}

type Item struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Category string `json:"category"`
	Execute  bool   `json:"execute,omitempty"`
}
type Policy struct {
	Schema     int    `json:"schema_version"`
	Revision   string `json:"revision"`
	Paused     bool   `json:"paused,omitempty"`
	Apps       bool   `json:"apps,omitempty"`
	AllowStart bool   `json:"allow_index_start,omitempty"`
	Limit      int    `json:"limit"`
	Roots      []Root `json:"roots,omitempty"`
	Items      []Item `json:"items,omitempty"`
	ReadOnly   bool   `json:"-"`
}

func Default() Policy { return Policy{Schema: Schema, Limit: 20} }
func (p Policy) Active() bool {
	return !p.Paused && !p.ReadOnly && (p.Apps || len(p.Items) != 0 || len(p.Roots) != 0)
}
func (p Policy) Issue(id, revision, category string) (Item, bool) {
	if !p.Active() {
		return Item{}, false
	}
	for _, i := range p.Items {
		if i.ID == id && i.Revision == revision && i.Category == category {
			return i, true
		}
	}
	return Item{}, false
}
func (p Policy) valid() bool {
	if p.ReadOnly || p.Schema != Schema || uuid.Validate(p.Revision) != nil || p.Limit < 1 || p.Limit > 50 || len(p.Roots) > MaxRoots || len(p.Items) > MaxItems {
		return false
	}
	seen := map[string]bool{}
	for _, r := range p.Roots {
		if uuid.Validate(r.ID) != nil || seen[r.ID] || !r.Files && !r.Content || !r.Scope.Directory || r.Scope.Identity == "" || !filepath.IsAbs(r.Scope.Root) {
			return false
		}
		seen[r.ID] = true
	}
	for _, i := range p.Items {
		if !command.ValidID(i.ID) || seen[i.ID] || !command.ValidLabel(i.Revision, 128) || i.Revision == "" || !slices.Contains([]string{Commands, Links, Snippets}, i.Category) || i.Execute && i.Category != Commands {
			return false
		}
		seen[i.ID] = true
	}
	return true
}
func file(state string) string { return filepath.Join(state, "mcp_access.json") }

func Load(state string) Policy {
	p, e := load(state)
	if e != nil {
		p = Default()
		p.ReadOnly = true
	}
	return p
}
func load(state string) (Policy, error) {
	if !filepath.IsAbs(state) {
		return Policy{}, ErrPolicy
	}
	name := file(state)
	st, e := os.Lstat(name)
	if os.IsNotExist(e) {
		return Default(), nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Size() > MaxSize || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return Policy{}, ErrPolicy
	}
	f, e := os.Open(name)
	if e != nil {
		return Policy{}, ErrPolicy
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(st, actual) {
		return Policy{}, ErrPolicy
	}
	b, e := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if e != nil || int64(len(b)) != st.Size() {
		return Policy{}, ErrPolicy
	}
	var p Policy
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(&struct{}{}) != io.EOF || !p.valid() {
		return Policy{}, ErrPolicy
	}
	return p, nil
}

// Save checks the previous snapshot to avoid silently reviving grants if the
// user removed or edited the policy outside the running application.
func Save(state string, previous, next Policy) (Policy, error) {
	if previous.ReadOnly || !filepath.IsAbs(state) {
		return previous, ErrPolicy
	}
	current := Load(state)
	if !reflect.DeepEqual(current, previous) {
		return previous, command.ErrStale
	}
	next.Revision = uuid.NewString()
	if len(next.Items) == 0 {
		next.Items = nil
	}
	if len(next.Roots) == 0 {
		next.Roots = nil
	}
	if !next.valid() {
		return previous, command.ErrInvalid
	}
	raw, e := json.Marshal(next)
	if e != nil || len(raw) > MaxSize {
		return previous, command.ErrLimit
	}
	if persistence.EnsurePrivateDir(state) != nil || persistence.WriteFileAtomic(file(state), raw, 0600) != nil {
		return previous, ErrPolicy
	}
	return next, nil
}

func (p Policy) Current(state string) bool {
	return p.Active() && reflect.DeepEqual(Load(state), p)
}

// Call cancels real work on revocation, with no resident watcher or idle timer.
// Callers recheck Current before publishing any output.
func (p Policy) Call(ctx context.Context, state string) (context.Context, context.CancelFunc, error) {
	if !p.Current(state) {
		return nil, nil, command.ErrDenied
	}
	run, cancel := context.WithTimeout(ctx, 8*time.Second)
	go func() {
		t := time.NewTicker(120 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-run.Done():
				return
			case <-t.C:
				if !p.Current(state) {
					cancel()
					return
				}
			}
		}
	}()
	return run, cancel, nil
}

func (p Policy) Directory(id string, content bool) (Root, error) {
	if p.Active() {
		var selected Root
		for _, r := range p.Roots {
			if id != "" && id != r.ID || content && !r.Content || !content && !r.Files {
				continue
			}
			if selected.ID != "" {
				return Root{}, command.ErrInvalid
			}
			selected = r
		}
		if selected.ID != "" {
			return selected, nil
		}
	}
	return Root{}, command.ErrDenied
}
