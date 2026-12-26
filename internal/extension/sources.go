package extension

import (
	"context"
	"path"
	"strings"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

// Sources is an in-memory view of exactly the files reviewed or installed.
// Non-code assets survive a fork without becoming extra filesystem grants.
type Sources struct {
	files    map[string][]byte
	entry    string
	id       string
	editable bool
}

func (m *Manager) Sources(ctx context.Context, i Installed, review bool) (*Sources, error) {
	var pkg *Package
	var err error
	if review {
		pkg, err = reviewedPackage(ctx, i.Version)
	} else {
		current, ok := m.Snapshot().Find(i.Manifest.ID)
		if !ok || current.Revision != i.Revision {
			return nil, command.ErrStale
		}
		pkg, err = m.load(ctx, current.Version, true)
	}
	if err != nil {
		return nil, err
	}
	return &Sources{files: pkg.files, entry: pkg.Manifest.Entry, id: pkg.Manifest.ID, editable: !review && i.User && i.Project}, nil
}

func isCode(name string) bool { return name == "plugin.toml" || path.Ext(name) == ".lua" }

func (s *Sources) Names() []string {
	names := []string{s.entry, "plugin.toml"}
	for _, name := range sortedKeys(s.files) {
		if name != s.entry && path.Ext(name) == ".lua" {
			names = append(names, name)
		}
	}
	return names
}
func (s *Sources) Text(name string) string {
	if isCode(name) {
		return string(s.files[name])
	}
	return ""
}

// Fork never reuses an installed ID, aliases, keyboard bindings or grants.
// The manifest remains editable, including UI actions, settings and filters.
func (s *Sources) Fork(suffix string) (*Sources, Manifest, error) {
	m, err := ParseManifest(s.files["plugin.toml"])
	if err != nil {
		return nil, Manifest{}, err
	}
	m.ID = "script." + uuid.NewString()
	name := []rune(m.Name)
	for len(name) > 0 && !command.ValidLabel(string(name)+" · "+suffix, 256) {
		name = name[:len(name)-1]
	}
	m.Name = string(name) + " · " + suffix
	for _, group := range [][]Command{m.Commands, m.Providers, m.Previewers, m.ResultActions} {
		for n := range group {
			group[n].Aliases = nil
			group[n].Expose = nil // UI only until edited explicitly
		}
	}
	b, err := m.Bytes()
	if err != nil {
		return nil, Manifest{}, err
	}
	if _, err = ParseManifest(b); err != nil {
		return nil, Manifest{}, err
	}
	files := make(map[string][]byte, len(s.files))
	for path, data := range s.files {
		files[path] = data
	}
	files["plugin.toml"] = b
	return &Sources{files: files, entry: s.entry, id: m.ID, editable: true}, m, nil
}

// Build may replace known code files only. Entry paths, sizes, permissions,
// manifest metadata and executable source are validated again before save.
func (s *Sources) Build(changes map[string]string) (*Package, error) {
	if s == nil || !s.editable || !strings.HasPrefix(s.id, "script.") {
		return nil, command.ErrDenied
	}
	for name, data := range changes {
		if _, exists := s.files[name]; !exists || !isCode(name) || len(data) > MaxSource {
			return nil, ErrPackage
		}
	}
	files := make(map[string][]byte, len(s.files))
	total := 0
	for name, data := range s.files {
		if text, ok := changes[name]; ok {
			data = []byte(text)
		}
		total += len(data)
		if total > MaxPackage {
			return nil, command.ErrLimit
		}
		files[name] = data
	}
	p, err := assemble(files)
	if err != nil {
		return nil, err
	}
	if p.Manifest.ID != s.id {
		return nil, command.ErrDenied
	}
	p.project = true
	return p, nil
}
