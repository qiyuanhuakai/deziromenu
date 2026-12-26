package extension

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/gittool"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// Change is an operation from the trusted host. Neither plugins nor external
// callers can request changes to authority via the execution protocol.
type Change struct {
	Shortcut                           Shortcut
	ID, Revision, Operation            string
	Capability, Caller, Duration, Path string
	Settings                           map[string]any
	KeepData                           bool
}

func (m *Manager) Change(ctx context.Context, r Change) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Snapshot().ReadOnly {
		return ErrReadOnly
	}
	i, ok := m.Snapshot().Find(r.ID)
	if !ok || i.Revision != r.Revision {
		return command.ErrStale
	}
	i.Grants = slices.Clone(i.Grants)
	switch r.Operation {
	case "enable":
		if _, err := m.load(ctx, i.Version, true); err != nil {
			return err
		}
		i.Enabled = true
	case "disable":
		i.Enabled = false
		i.Shortcuts = nil
		i.Grants = nil
	case "shortcut":
		if !i.bindable(r.Shortcut.ID) {
			return command.ErrDenied
		}
		i.Shortcuts = slices.DeleteFunc(slices.Clone(i.Shortcuts), func(v Shortcut) bool { return v.ID == r.Shortcut.ID })
		if strings.TrimSpace(r.Shortcut.Combo) != "" {
			r.Shortcut.Combo = NormalizeCombo(r.Shortcut.Combo)
			if r.Shortcut.Combo == "" {
				return command.ErrInvalid
			}
			i.Shortcuts = append(i.Shortcuts, r.Shortcut)
		}
	case "revoke":
		i.Grants = nil
	case "grant":
		if !i.Enabled || (r.Capability == "mcp.expose") != (r.Caller == command.MCP) {
			return command.ErrDenied
		}
		i.Grants = slices.DeleteFunc(i.Grants, func(g Grant) bool { return g.Capability == r.Capability && g.Caller == r.Caller })
		if r.Duration != Deny {
			g := Grant{Capability: r.Capability, Caller: r.Caller, Duration: r.Duration}
			if g.Capability == "process.run" {
				if g.Caller != command.UI {
					return command.ErrDenied
				}
				var e error
				g.Scope, g.ToolDigest, e = gittool.Probe(ctx, r.Path, m.protected)
				if e != nil {
					return e
				}
			} else if r.Path != "" {
				var e error
				g.Scope, e = capfs.Capture(r.Path, m.protected)
				if e != nil {
					return e
				}
			}
			if !validGrant(i.Manifest, g) {
				return command.ErrDenied
			}
			if _, err := m.load(ctx, i.Version, true); err != nil {
				return err
			}
			i.Grants = append(i.Grants, g)
		}
	case "rollback":
		if i.Previous == nil {
			return command.ErrInvalid
		}
		if _, e := m.load(ctx, *i.Previous, false); e != nil {
			return e
		}
		old := i.Version
		old.Dev = false
		i = Installed{Version: *i.Previous, Previous: &old}
	case "settings":
		values, e := command.ValidateArgs(i.Manifest.Settings, r.Settings)
		if e != nil {
			return e
		}
		for _, a := range i.Manifest.Settings {
			if a.Sensitive {
				if _, ok := values[a.Name]; ok {
					return command.ErrUnsupported
				}
			}
		}
		i.Settings = values
	case "remove":
		if err := m.commit(ctx, r.ID, nil); err != nil {
			return err
		}
		if !r.KeepData {
			if e := os.Remove(m.data(r.ID)); e != nil && !errors.Is(e, fs.ErrNotExist) {
				return e
			}
		}
		return nil
	default:
		return command.ErrUnsupported
	}
	return m.commit(ctx, r.ID, &i)
}

type Lease struct {
	m      *Manager
	inst   Installed
	caller string
	ctx    context.Context
	grants map[string]Grant
}

func (m *Manager) begin(ctx context.Context, id, revision, caller string) (*Lease, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if caller != command.UI && caller != command.CLI && caller != command.MCP {
		return nil, command.ErrDenied
	}
	return m.acquire(ctx, id, revision, caller, true)
}

// ConfirmSelection revalidates the approved command without executing plugin
// code a second time or consuming unrelated single-use permissions. A change
// of version, disabling, or revocation cancels the remaining host operation.
func (m *Manager) ConfirmSelection(ctx context.Context, d command.Descriptor, capability string, run func(context.Context)) error {
	i, cmd, ok := m.Snapshot().Lookup(d.ID)
	if !ok || i.Revision != d.Revision || !i.Descriptor(cmd).Visible(command.UI) || !slices.ContainsFunc(i.Manifest.ResultActions, func(c Command) bool { return c.ID == cmd.ID }) ||
		!slices.ContainsFunc(i.Manifest.Permissions, func(p Permission) bool { return p.Capability == capability && p.Scope == "selection" }) {
		return command.ErrStale
	}
	l, err := m.acquire(ctx, i.Manifest.ID, i.Revision, command.UI, false)
	if err != nil {
		return err
	}
	defer l.close()
	if err = l.verify(ctx); err != nil {
		return err
	}
	run(l.ctx)
	return nil
}

func (m *Manager) acquire(ctx context.Context, id, revision, caller string, grants bool) (*Lease, error) {
	// Consume matching one-shot grants in one critical section with
	// catalog changes. Concurrent callers cannot spend the same grant and
	// granting another capability cannot revive or erase unrelated grants.
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.active.Lock()
	defer m.active.Unlock()
	i, ok := m.Snapshot().Find(id)
	if !ok || !i.Enabled || i.Revision != revision {
		return nil, command.ErrStale
	}
	if len(m.leases) >= 8 {
		return nil, command.ErrLimit
	}
	run, cancel := context.WithCancel(ctx)
	l := &Lease{m: m, inst: i, ctx: run, caller: caller, grants: map[string]Grant{}}
	used := false
	for _, g := range i.Grants {
		if grants && g.Caller == caller {
			l.grants[g.Capability] = g
			used = used || g.Duration == Once
		}
	}
	if used {
		c := *m.Snapshot()
		c.Items = slices.Clone(c.Items)
		for idx, item := range c.Items {
			if item.Manifest.ID == id {
				c.Items[idx].Grants = slices.DeleteFunc(slices.Clone(i.Grants), func(g Grant) bool { return g.Duration == Once && g.Caller == caller })
				break
			}
		}
		m.current.Store(&c)
	}
	m.leases[l] = cancel
	return l, nil
}
func (l *Lease) close() {
	m := l.m
	m.active.Lock()
	defer m.active.Unlock()
	if stop := m.leases[l]; stop != nil {
		stop()
		delete(m.leases, l)
	}
}
func (l *Lease) check(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := l.ctx.Err(); e != nil {
		return e
	}
	if i, ok := l.m.Snapshot().Find(l.inst.Manifest.ID); !ok || !i.Enabled || i.Revision != l.inst.Revision {
		return command.ErrStale
	}
	return nil
}
func (l *Lease) verify(ctx context.Context) error {
	if e := l.check(ctx); e != nil {
		return e
	}
	if l.inst.Dev {
		if _, e := l.m.load(ctx, l.inst.Version, true); e != nil {
			if ctx.Err() == nil {
				l.invalidate()
			}
			return command.ErrStale
		}
	}
	return l.check(ctx)
}
func (l *Lease) invalidate() {
	// No watcher. Detect changes on use and prevent the old grants reappearing
	// when a developer later restores the original source.
	_ = l.m.Change(context.Background(), Change{ID: l.inst.Manifest.ID, Revision: l.inst.Revision, Operation: "disable"})
}

type kv struct {
	Schema int               `json:"schema_version"`
	Values map[string]string `json:"values"`
}

func (l *Lease) storage(ctx context.Context, key string, value *string) (any, error) {
	if !localName.MatchString(key) || value != nil && !command.ValidText(*value, 64<<10) {
		return nil, command.ErrInvalid
	}
	if !slices.Contains(l.inst.Manifest.PermissionNames(), "storage.private") {
		return nil, command.ErrDenied
	}
	m := l.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := l.check(ctx); e != nil {
		return nil, e
	}
	file := m.data(l.inst.Manifest.ID)
	data := kv{Schema: 1, Values: map[string]string{}}
	if err := readJSON(file, MaxKV, &data); err != nil && !errors.Is(err, fs.ErrNotExist) || data.Schema != 1 || data.Values == nil {
		return nil, ErrReadOnly
	}
	if value == nil {
		if v, ok := data.Values[key]; ok {
			return v, nil
		}
		return nil, nil
	}
	data.Values[key] = *value
	b, e := json.Marshal(data)
	if e != nil || len(b) > MaxKV || len(data.Values) > 1024 {
		return nil, command.ErrLimit
	}
	if e = persistence.EnsurePrivateDir(filepath.Dir(file)); e != nil {
		return nil, e
	}
	// Include data retained on removal in the budget.
	d, e := os.Open(filepath.Dir(file))
	if e != nil {
		return nil, e
	}
	entries, e := d.ReadDir(257)
	_ = d.Close()
	if e != nil && e != io.EOF || len(entries) > 256 {
		return nil, command.ErrLimit
	}
	total := int64(len(b))
	for _, ent := range entries {
		if ent.Name() == filepath.Base(file) || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		info, e := ent.Info()
		if e != nil || info.Size() > 64<<20-total {
			return nil, command.ErrLimit
		}
		total += info.Size()
	}
	if e = l.check(ctx); e != nil {
		return nil, e
	}
	return true, persistence.WriteFileAtomic(file, b, 0600)
}
