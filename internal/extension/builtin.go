package extension

import (
	"context"
	"io"
	"io/fs"
	"slices"
	"sync"

	"github.com/qiyuanhuakai/deziromenu/docs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

const builtinPrefix = "builtin:"

var builtinNames = []string{"calculator", "text-preview", "batch-rename", "text-tools", "date-time", "path-convert", "lines", "copy-names", "markdown-link", "colors", "image-copy", "project-tools"}

type Builtin struct {
	Key, ID, Name, Digest string
}

// Keep only metadata between visits. No worker, file IO or plugin code is
// needed to browse the catalog. Matching IDs alone never confer trust.
var builtinIndex = sync.OnceValues(func() ([]Builtin, error) {
	var all []Builtin
	for _, key := range builtinNames {
		p, err := loadBuiltin(context.Background(), key)
		if err != nil {
			return nil, err
		}
		all = append(all, Builtin{key, p.Manifest.ID, p.Manifest.Name, p.Digest})
	}
	return all, nil
})

func Builtins() ([]Builtin, error) {
	items, err := builtinIndex()
	return slices.Clone(items), err
}

func loadBuiltin(ctx context.Context, key string) (*Package, error) {
	if !slices.Contains(builtinNames, key) {
		return nil, ErrPackage
	}
	root, err := fs.Sub(docs.PluginExamples(), key)
	if err != nil {
		return nil, err
	}
	inv := newInventory()
	err = fs.WalkDir(root, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return inv.add(ctx, path, d.IsDir(), info.Size(), func() (io.ReadCloser, error) { return root.Open(path) })
	})
	if err != nil {
		return nil, err
	}
	p, err := assemble(inv.files)
	if err != nil {
		return nil, err
	}
	if p.Manifest.ID != "example."+key {
		return nil, ErrManifest
	}
	p.source = builtinPrefix + key
	return p, nil
}

func InspectBuiltin(ctx context.Context, key string, workers *worker.Supervisor) (Version, error) {
	p, err := loadBuiltin(ctx, key)
	if err != nil {
		return Version{}, err
	}
	return inspectPackage(ctx, p, workers)
}

// An installed package can use any ID or name. Only known code is
// presented using DeziroMenu's bundled translations.
func (i Installed) BuiltinKey() string {
	if i.Manifest.ID == "example.calculator" && i.Digest == previousCalculator {
		return "calculator"
	}
	all, _ := builtinIndex()
	for _, b := range all {
		if b.ID == i.Manifest.ID && b.Digest == i.Digest {
			return b.Key
		}
	}
	return ""
}

// CalculateInline never invokes installed code or starts a permission lease.
// Only the exact enabled calculator bundled with this build is eligible. A
// preview cannot consume a one-use grant or issue any host calls.
func (m *Manager) CalculateInline(ctx context.Context, id, revision, expression, language string) (string, error) {
	eligible := func() bool {
		i, cmd, ok := m.Snapshot().Lookup(id)
		return ok && i.Revision == revision && i.BuiltinKey() == "calculator" && cmd.ID == "run" && cmd.Kind == command.Query && i.Descriptor(cmd).Visible(command.UI)
	}
	if !eligible() || m.workers == nil || !command.ValidText(expression, 4096) {
		return "", command.ErrStale
	}
	p, err := loadBuiltin(ctx, "calculator")
	if err != nil {
		return "", err
	}
	j := p.Job("calculate")
	j.Args = map[string]any{"query": expression}
	j.Context = map[string]any{"language": language, "caller": command.UI, "operation": "query"}
	r, err := m.workers.Run(ctx, "query", j, nil)
	if err != nil {
		return "", err
	}
	if !eligible() || ctx.Err() != nil {
		return "", command.ErrStale
	}
	if r.Outcome.Type != "detail" || r.Outcome.Validate() != nil || r.Outcome.Title == "" {
		return "", command.ErrInvalid
	}
	return r.Outcome.Title, nil
}
