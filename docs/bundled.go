// Package docs provides the small, read-only plugins shipped with DeziroMenu.
package docs

import (
	"embed"
	"io/fs"
)

// The SDK and the built-in catalog have a single source of truth.
//
//go:embed plugin-sdk/examples/*/plugin.toml plugin-sdk/examples/*/main.lua plugin-sdk/examples/local-text/modules/clean.lua
var examples embed.FS

func PluginExamples() fs.FS {
	root, err := fs.Sub(examples, "plugin-sdk/examples")
	if err != nil {
		panic(err)
	}
	return root
}
