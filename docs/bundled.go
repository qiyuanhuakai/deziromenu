// Package docs provides the small, read-only plugins shipped with DeziroMenu.
package docs

import (
	"embed"
	"io/fs"
)

// The SDK and the built-in catalog have a single source of truth.
//
//go:embed plugin-sdk/examples/batch-rename
//go:embed plugin-sdk/examples/text-tools
//go:embed plugin-sdk/examples/date-time
//go:embed plugin-sdk/examples/path-convert
//go:embed plugin-sdk/examples/lines
//go:embed plugin-sdk/examples/copy-names
//go:embed plugin-sdk/examples/markdown-link
//go:embed plugin-sdk/examples/colors
//go:embed plugin-sdk/examples/image-copy
//go:embed plugin-sdk/examples/project-tools
//go:embed plugin-sdk/examples/text-preview plugin-sdk/examples/calculator
var examples embed.FS

func PluginExamples() fs.FS {
	root, err := fs.Sub(examples, "plugin-sdk/examples")
	if err != nil {
		panic(err)
	}
	return root
}
