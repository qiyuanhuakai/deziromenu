package extension

import (
	"context"
	"io"
	"io/fs"
	"slices"
	"sync"

	"github.com/qiyuanhuakai/deziromenu/docs"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

const builtinPrefix = "builtin:"

var builtinNames = []string{"local-text", "greetings", "projects", "text-preview", "git-version"}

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
