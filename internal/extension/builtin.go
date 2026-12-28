package extension

import (
	"context"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"

	"github.com/qiyuanhuakai/deziromenu/docs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

const builtinPrefix = "builtin:"

var builtinNames = []string{
	"calculator", "text-preview", "batch-rename", "text-tools",
	"date-time", "copy-names", "image-copy", "project-tools",
}

// Retired examples remain in the SDK. An existing installation is still
// managed in place. Only these exact old revisions get the built-in label.
var previousTools = map[string]string{
	"lines":         "bb9296352d33aab384cf57ac1b52295048c72853e1b05309ef581cb7df157dd6",
	"markdown-link": "24664790b895dfb2cfdb2a86467fb3f4b3421d7a622d58894628def9018004aa",
	"path-convert":  "952e24ed16c0518f1b6b185ee39c1215fd397a8b26f791f5349fc0875a6bc2ca",
	"colors":        "b8458f086aaa155283f2525bff1a70e9b8a712519b9c6a3cfab6d50c0dc3120b",
	"text-tools":    "9e58959c8fa6a55c190d674922e8655f170da7480adf34c79bea74a2b9ab6666",
	"copy-names":    "5e28f733602a41129163064351d7186a1571b34ed7a4233be7eb1d543b8a613f",
}

type Builtin struct {
	Key, ID, Name, Digest string
}

// A command lookup should not parse the whole catalog. Resolve just the
// matching package once, retaining metadata only, never a running worker.
var builtinMetadata = func() map[string]func() (Builtin, error) {
	index := make(map[string]func() (Builtin, error), len(builtinNames))
	for _, key := range builtinNames {
		index[key] = sync.OnceValues(func() (Builtin, error) {
			p, err := loadBuiltin(context.Background(), key)
			if err != nil {
				return Builtin{}, err
			}
			return Builtin{key, p.Manifest.ID, p.Manifest.Name, p.Digest}, nil
		})
	}
	return index
}()

func Builtins() ([]Builtin, error) {
	all := make([]Builtin, 0, len(builtinNames))
	for _, key := range builtinNames {
		b, err := builtinMetadata[key]()
		if err != nil {
			return nil, err
		}
		all = append(all, b)
	}
	return all, nil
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
	key, ok := strings.CutPrefix(i.Manifest.ID, "example.")
	if !ok || i.Digest == "" {
		return ""
	}
	if previousTools[key] == i.Digest {
		return key
	}
	if lookup := builtinMetadata[key]; lookup != nil {
		b, err := lookup()
		if err == nil && b.Digest == i.Digest {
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
