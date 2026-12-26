package extension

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
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

const (
	Once       = "once"
	Session    = "session"
	Always     = "always"
	Deny       = "deny"
	maxCatalog = 12 << 20
	maxDisk    = 256 << 20
)

var digestName = regexp.MustCompile("^[0-9a-f]{64}$")

type Version struct {
	Manifest Manifest `json:"manifest"`
	Digest   string   `json:"digest"`
	Source   string   `json:"source,omitempty"`
	Dev      bool     `json:"development,omitempty"`
	User     bool     `json:"user_script,omitempty"`
	Project  bool     `json:"editable_project,omitempty"`
}
type Grant struct {
	ToolDigest string      `json:"tool_sha256,omitempty"`
	Capability string      `json:"capability"`
	Caller     string      `json:"caller"`
	Duration   string      `json:"duration"`
	Scope      capfs.Scope `json:"scope,omitempty"`
}
type Installed struct {
	Version
	Shortcuts []Shortcut     `json:"shortcuts,omitempty"`
	Previous  *Version       `json:"previous,omitempty"`
	Enabled   bool           `json:"enabled"`
	Revision  string         `json:"revision"`
	Settings  map[string]any `json:"settings,omitempty"`
	Grants    []Grant        `json:"grants,omitempty"`
}
type Catalog struct {
	Schema   int         `json:"schema_version"`
	Items    []Installed `json:"items"`
	ReadOnly bool        `json:"-"`
}

// SameRevisions compares the command identities used to validate an
// in-flight response. Every committed edit (including revocation) assigns
// a new revision. Spending a one-shot grant only replaces the in-memory
// snapshot, without invalidating the lease that just acquired it.
func (c *Catalog) SameRevisions(other *Catalog) bool {
	if c == other {
		return true
	}
	return c != nil && other != nil && c.Schema == other.Schema && c.ReadOnly == other.ReadOnly && slices.EqualFunc(c.Items, other.Items, func(a, b Installed) bool {
		return a.Revision != "" && a.Revision == b.Revision && a.Enabled == b.Enabled && a.Manifest.ID == b.Manifest.ID
	})
}

func (c *Catalog) Find(id string) (Installed, bool) {
	if c != nil {
		for _, v := range c.Items {
			if v.Manifest.ID == id {
				return v, true
			}
		}
	}
	return Installed{}, false
}
func (i Installed) Descriptor(v Command) command.Descriptor {
	expose := v.Expose
	if len(expose) == 0 {
		expose = []string{command.UI}
	}
	return command.Descriptor{ID: "plugin." + i.Manifest.ID + "." + v.ID, Source: "plugin", Revision: i.Revision, Title: v.Title, Subtitle: v.Subtitle, Icon: v.Icon, Kind: v.Kind, Args: v.Args, Keywords: v.Keywords, Aliases: v.Aliases, Permissions: i.Manifest.PermissionNames(), Expose: expose, Platforms: i.Manifest.Platforms}
}
func (c *Catalog) Lookup(id string) (Installed, Command, bool) {
	if c != nil && strings.HasPrefix(id, "plugin.") {
		part, local := id[len("plugin."):], strings.LastIndexByte(id, '.')-len("plugin.")
		if local > 0 {
			if i, ok := c.Find(part[:local]); ok && i.Enabled {
				cmd, ok := i.Manifest.Command(part[local+1:])
				return i, cmd, ok
			}
		}
	}
	return Installed{}, Command{}, false
}
func (c *Catalog) Public() []command.Descriptor {
	var out []command.Descriptor
	if c != nil {
		for _, i := range c.Items {
			if i.Enabled {
				for _, cmd := range slices.Concat(i.Manifest.Commands, i.Manifest.Providers) {
					out = append(out, i.Descriptor(cmd))
				}
			}
		}
	}
	return out
}

type Manager struct {
	dir       string
	workers   *worker.Supervisor
	protected []string
	mu        sync.Mutex // single disk writer
	current   atomic.Pointer[Catalog]
	active    sync.Mutex // never held during I/O
	leases    map[*Lease]context.CancelFunc
}

func (m *Manager) Snapshot() *Catalog { return m.current.Load() }
func (m *Manager) object(digest string) string {
	return filepath.Join(m.dir, "objects", digest+".dzplugin")
}
func (m *Manager) data(id string) string {
	return filepath.Join(m.dir, "private", fmt.Sprintf("%x.json", sha256.Sum256([]byte(id))))
}
func (m *Manager) index() string { return filepath.Join(m.dir, "catalog.json") }

func readJSON(name string, max int, v any) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(max) {
		return command.ErrLimit
	}
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(max+1)))
	if err != nil || len(b) > max {
		return ErrReadOnly
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(&struct{}{}) != io.EOF {
		return ErrReadOnly
	}
	return nil
}
func Open(stateDir string, protected []string, workers *worker.Supervisor) *Manager {
	m := &Manager{dir: filepath.Join(stateDir, "extensions"), workers: workers, leases: make(map[*Lease]context.CancelFunc)}
	m.protected = append(slices.Clone(protected), m.dir)
	c := &Catalog{Schema: 1}
	if !filepath.IsAbs(stateDir) {
		c.ReadOnly = true
		m.current.Store(c)
		return m
	}
	if err := readJSON(m.index(), maxCatalog, c); err != nil && !errors.Is(err, os.ErrNotExist) || !validCatalog(c, true) {
		c = &Catalog{Schema: 1, ReadOnly: true}
	}
	m.current.Store(c)
	return m
}
func validVersion(v Version) bool {
	return v.Manifest.Validate() == nil && digestName.MatchString(v.Digest) && v.User == strings.HasPrefix(v.Manifest.ID, "script.") &&
		(!v.Project || v.User) && (!v.User || !v.Dev && v.Source == "" && (v.Project || v.Manifest.Entry == "main.lua" && len(v.Manifest.Commands) == 1 && len(v.Manifest.All()) == 1)) &&
		(!v.Dev || filepath.IsAbs(v.Source)) && command.ValidText(v.Source, 32768)
}
func validCatalog(c *Catalog, disk bool) bool {
	if c.Schema != 1 || len(c.Items) > MaxPlugins {
		return false
	}
	seen := map[string]bool{}
	for _, i := range c.Items {
		id := i.Manifest.ID
		if seen[id] || !validVersion(i.Version) || uuid.Validate(i.Revision) != nil || len(i.Grants) > 60 || !i.Enabled && len(i.Grants) != 0 {
			return false
		}
		if p := i.Previous; p != nil && (!validVersion(*p) || p.Manifest.ID != id || p.User != i.User) {
			return false
		}
		seen[id] = true
		grants := map[string]bool{}
		for _, g := range i.Grants {
			key := g.Caller + "." + g.Capability
			if grants[key] || disk && g.Duration != Always || !validGrant(i.Manifest, g) {
				return false
			}
			grants[key] = true
		}
		if len(i.Settings) > 0 {
			for _, a := range i.Manifest.Settings {
				if _, ok := i.Settings[a.Name]; ok && a.Sensitive {
					return false
				}
			}
			if _, e := command.ValidateArgs(i.Manifest.Settings, i.Settings); e != nil {
				return false
			}
		}
	}
	return c.validShortcuts()
}
func validGrant(man Manifest, g Grant) bool {
	// Changes to selected files are reviewed and approved per operation.
	if g.Capability == "fs.rename" || g.Capability == "fs.image_copy" || g.Capability == "project.open" {
		return false
	}
	// An older, inert process grant must never acquire executable
	// authority as a side effect of upgrading the app.
	if g.Capability == "process.run" && g.ToolDigest != "" && (g.Caller != command.UI || len(g.ToolDigest) != 64) {
		return false
	}
	if g.Capability != "process.run" && g.ToolDigest != "" {
		return false
	}
	if g.Caller != command.UI && g.Caller != command.CLI && g.Caller != command.MCP {
		return false
	}
	if g.Capability == "clipboard.read" && g.Duration == Always {
		return false
	}
	if g.Duration != Once && g.Duration != Session && g.Duration != Always {
		return false
	}
	for _, p := range man.Permissions {
		if p.Capability != g.Capability {
			continue
		}
		switch p.Scope {
		case "selected_file", "selected_directory", "configured_tool":
			return filepath.IsAbs(g.Scope.Root) && g.Scope.Identity != "" && g.Scope.Directory == (p.Scope == "selected_directory")
		default:
			return g.Scope == (capfs.Scope{})
		}
	}
	return false
}
func (m *Manager) load(ctx context.Context, v Version, dev bool) (*Package, error) {
	name := m.object(v.Digest)
	if dev && v.Dev {
		name = v.Source
	}
	p, e := Load(ctx, name, dev && v.Dev)
	if e != nil {
		return nil, e
	}
	a, _ := json.Marshal(p.Manifest)
	b, _ := json.Marshal(v.Manifest)
	if p.Digest != v.Digest || !bytes.Equal(a, b) {
		return nil, command.ErrStale
	}
	return p, nil
}
func (m *Manager) ReadScript(ctx context.Context, i Installed) (string, error) {
	if !i.User || i.Project {
		return "", command.ErrDenied
	}
	if current, ok := m.Snapshot().Find(i.Manifest.ID); !ok || current.Revision != i.Revision {
		return "", command.ErrStale
	} else {
		i = current
	}
	p, e := m.load(ctx, i.Version, false)
	if e != nil {
		return "", e
	}
	return string(p.files[i.Manifest.Entry]), nil
}
func (m *Manager) Install(ctx context.Context, p *Package, revision string) error {
	if m.Snapshot().ReadOnly {
		return ErrReadOnly
	}
	if p == nil {
		return ErrPackage
	}
	// Recompute from the reviewed bytes. A caller cannot replace metadata in-place.
	checked, e := assemble(p.files)
	if e != nil || p.Digest != checked.Digest || checked.Manifest.ID != p.Manifest.ID {
		return ErrPackage
	}
	if e = checked.Validate(ctx, m.workers); e != nil {
		return e
	}
	v := Version{Manifest: checked.Manifest, Digest: p.Digest, Source: p.source, Dev: p.dev, User: p.source == "", Project: p.project}
	if !validVersion(v) {
		return ErrManifest
	}
	if v.Dev {
		if _, e = m.load(ctx, v, true); e != nil {
			return e
		}
	}
	b, e := checked.archive()
	if e != nil {
		return e
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.Snapshot().Find(v.Manifest.ID)
	if m.Snapshot().ReadOnly {
		return ErrReadOnly
	}
	if old.Revision != revision || ok && old.User != v.User {
		return command.ErrStale
	}
	if ok && old.Digest == v.Digest && old.Dev == v.Dev && old.Source == v.Source {
		return command.ErrInvalid
	}
	if !ok && len(m.Snapshot().Items) >= MaxPlugins {
		return command.ErrLimit
	}
	next := Installed{Version: v}
	if ok {
		old.Dev = false
		next.Previous = &old.Version
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = persistence.EnsurePrivateDir(m.dir); e != nil {
		return e
	}
	if e = persistence.EnsurePrivateDir(filepath.Join(m.dir, "objects")); e != nil {
		return e
	}
	if e = m.makeRoom(len(b), v.Digest); e != nil {
		return e
	}
	if e = persistence.WriteFileAtomic(m.object(v.Digest), b, 0600); e != nil {
		return e
	}
	if e = m.commit(ctx, v.Manifest.ID, &next); e != nil {
		m.discard(v.Digest)
	}
	return e
}
func (m *Manager) referenced(d string) bool {
	for _, i := range m.Snapshot().Items {
		if i.Digest == d || i.Previous != nil && i.Previous.Digest == d {
			return true
		}
	}
	return false
}
func (m *Manager) discard(d string) {
	if digestName.MatchString(d) && !m.referenced(d) {
		_ = os.Remove(m.object(d))
	}
}
func (m *Manager) makeRoom(size int, digest string) error {
	dir := filepath.Join(m.dir, "objects")
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	list, e := d.ReadDir(2*MaxPlugins + 17)
	if e != nil && e != io.EOF {
		return e
	}
	if len(list) > 2*MaxPlugins+16 {
		return command.ErrLimit
	}
	for _, item := range list {
		key, ok := strings.CutSuffix(item.Name(), ".dzplugin")
		if !ok || !digestName.MatchString(key) || key == digest {
			continue
		}
		if !m.referenced(key) {
			m.discard(key)
			continue
		}
		if info, e := item.Info(); e == nil {
			if info.Size() > int64(maxDisk-size) {
				return command.ErrLimit
			}
			size += int(info.Size())
		} else {
			return e
		}
	}
	return nil
}
func (m *Manager) commit(ctx context.Context, id string, next *Installed) error {
	old := m.Snapshot()
	if old.ReadOnly {
		return ErrReadOnly
	}
	c := &Catalog{Schema: 1, Items: slices.Clone(old.Items)}
	idx := slices.IndexFunc(c.Items, func(i Installed) bool { return i.Manifest.ID == id })
	if next != nil {
		next.Revision = uuid.NewString()
		if idx >= 0 {
			c.Items[idx] = *next
		} else {
			c.Items = append(c.Items, *next)
		}
	} else if idx >= 0 {
		c.Items = slices.Delete(c.Items, idx, idx+1)
	} else {
		return command.ErrStale
	}
	if !validCatalog(c, false) {
		return command.ErrInvalid
	}
	disk := Catalog{Schema: 1, Items: slices.Clone(c.Items)}
	for k, i := range disk.Items {
		disk.Items[k].Grants = nil
		for _, g := range i.Grants {
			if g.Duration == Always {
				disk.Items[k].Grants = append(disk.Items[k].Grants, g)
			}
		}
	}
	b, e := json.Marshal(disk)
	if e != nil || len(b) > maxCatalog {
		return command.ErrLimit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := persistence.WriteFileAtomic(m.index(), b, 0600); err != nil {
		return err
	}
	m.active.Lock()
	m.current.Store(c)
	for l, stop := range m.leases {
		if l.inst.Manifest.ID == id {
			stop()
		}
	}
	m.active.Unlock()
	if i, ok := old.Find(id); ok {
		m.discard(i.Digest)
		if i.Previous != nil {
			m.discard(i.Previous.Digest)
		}
	}
	return nil
}
