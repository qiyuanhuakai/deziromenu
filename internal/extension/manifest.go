// Package extension owns installed scripts and plugins. No code in this
// package loads a Lua VM. Execution is delegated to a one-job worker.
package extension

import (
	"bytes"
	"errors"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/release"
)

const (
	APIVersion  = 1
	MaxManifest = 64 << 10
	MaxSource   = 256 << 10
	MaxLua      = 2 << 20
	MaxPackage  = 32 << 20
	MaxEntries  = 1024
	MaxPlugins  = 100
	MaxKV       = 2 << 20
)

var (
	ErrManifest = errors.New("INVALID_MANIFEST")
	ErrPackage  = errors.New("INVALID_PACKAGE")
	ErrReadOnly = errors.New("EXTENSIONS_READ_ONLY")
	localName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)
	modulePath  = regexp.MustCompile(`^(modules/([A-Za-z_][A-Za-z0-9_-]*/)*)?[A-Za-z_][A-Za-z0-9_-]*\.lua$`)
	fileExt     = regexp.MustCompile(`^\.[a-z0-9_-]{1,16}$`)
)

type Manifest struct {
	ID            string        `toml:"id" json:"id"`
	Name          string        `toml:"name" json:"name"`
	Version       string        `toml:"version" json:"version"`
	API           int           `toml:"api_version" json:"api_version"`
	Runtime       string        `toml:"runtime" json:"runtime"`
	Entry         string        `toml:"entry" json:"entry"`
	Platforms     []string      `toml:"platforms" json:"platforms"`
	License       string        `toml:"license" json:"license"`
	Icon          string        `toml:"icon" json:"icon,omitempty"`
	Commands      []Command     `toml:"commands" json:"commands"`
	Providers     []Command     `toml:"providers" json:"providers,omitempty"`
	Previewers    []Command     `toml:"previewers" json:"previewers,omitempty"`
	ResultActions []Command     `toml:"result_actions" json:"result_actions,omitempty"`
	Filters       []Filter      `toml:"filters,omitempty" json:"filters,omitempty"`
	HideFilters   []string      `toml:"hide_filters,omitempty" json:"hide_filters,omitempty"`
	Settings      []command.Arg `toml:"settings" json:"settings,omitempty"`
	Permissions   []Permission  `toml:"permissions" json:"permissions,omitempty"`
}
type Permission struct {
	Capability string `toml:"capability" json:"capability"`
	Scope      string `toml:"scope" json:"scope,omitempty"`
	Reason     string `toml:"reason" json:"reason"`
}
type Command struct {
	Keypad     *Keypad       `toml:"keypad,omitempty" json:"keypad,omitempty"`
	ID         string        `toml:"id" json:"id"`
	Title      string        `toml:"title" json:"title"`
	Subtitle   string        `toml:"subtitle" json:"subtitle,omitempty"`
	Icon       string        `toml:"icon_ref" json:"icon_ref,omitempty"`
	Keywords   []string      `toml:"keywords" json:"keywords,omitempty"`
	Aliases    []string      `toml:"aliases" json:"aliases,omitempty"`
	Kind       string        `toml:"kind" json:"kind"`
	Handler    string        `toml:"handler,omitempty" json:"handler,omitempty"`
	Renderer   string        `toml:"renderer,omitempty" json:"renderer,omitempty"`
	Args       []command.Arg `toml:"args" json:"args,omitempty"`
	Selection  string        `toml:"selection,omitempty" json:"selection,omitempty"`
	Extensions []string      `toml:"extensions" json:"extensions,omitempty"`
	Kinds      []string      `toml:"kinds" json:"kinds,omitempty"`
	Expose     []string      `toml:"expose" json:"expose,omitempty"`
}

func ParseManifest(b []byte) (Manifest, error) {
	var m Manifest
	if len(b) == 0 || len(b) > MaxManifest || !utf8.Valid(b) {
		return m, ErrManifest
	}
	md, err := toml.Decode(string(b), &m)
	if err != nil || len(md.Undecoded()) != 0 {
		return Manifest{}, ErrManifest
	}
	return m, m.Validate()
}
func (m Manifest) Bytes() ([]byte, error) {
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(m); err != nil || b.Len() > MaxManifest {
		return nil, ErrManifest
	}
	return b.Bytes(), nil
}
func (m Manifest) All() []Command {
	out := slices.Clone(m.Commands)
	out = append(out, m.Providers...)
	out = append(out, m.Previewers...)
	return append(out, m.ResultActions...)
}
func (m Manifest) PermissionNames() []string {
	var names []string
	for _, p := range m.Permissions {
		names = append(names, p.Capability)
	}
	return names
}
func (m Manifest) Command(id string) (Command, bool) {
	for _, v := range m.All() {
		if v.ID == id {
			return v, true
		}
	}
	return Command{}, false
}
func (m Manifest) Validate() error {
	if m.API != APIVersion {
		return errors.New("PLUGIN_API_MISMATCH")
	}
	if m.Runtime != "moelua" || len(m.ID) > 104 || !command.ValidID(m.ID) || strings.ToLower(m.ID) != m.ID || strings.HasPrefix(m.ID, "core.") || strings.HasPrefix(m.ID, "user.") || strings.HasPrefix(m.ID, "plugin.") || !modulePath.MatchString(m.Entry) || strings.Contains(m.Entry, "/") || m.Entry == "deziromenu.lua" {
		return ErrManifest
	}
	if _, err := release.Parse(m.Version); err != nil || strings.TrimSpace(m.Name) == "" || !command.ValidLabel(m.Name, 256) || !command.ValidLabel(m.License, 256) || !command.ValidLabel(m.Icon, 128) {
		return ErrManifest
	}
	if len(m.Platforms) > 0 && !slices.Contains(m.Platforms, runtime.GOOS) {
		return command.ErrUnsupported
	}
	for _, platform := range m.Platforms {
		if platform != "linux" && platform != "windows" {
			return ErrManifest
		}
	}
	all := m.All()
	if m.validateFilters() != nil || (len(all) == 0 && len(m.Filters)+len(m.HideFilters) == 0) || len(all) > 48 || len(m.Permissions) > 20 || command.ValidateSchema(m.Settings) != nil {
		return ErrManifest
	}
	seen := map[string]bool{}
	for _, v := range all {
		if !v.Keypad.validate(v) {
			return ErrManifest
		}
		if v.Selection != "" && (!slices.Contains([]string{"single", "multiple", "any"}, v.Selection) || !slices.ContainsFunc(m.ResultActions, func(a Command) bool { return a.ID == v.ID })) {
			return ErrManifest
		}
		// A native preview is a declarative shortcut to the host viewer.
		// It cannot run Lua or request data back from the viewer.
		if v.Renderer != "" {
			if v.Renderer != "native" || v.Handler != "" || len(v.Kinds) == 0 || len(v.Expose) != 0 || !slices.ContainsFunc(m.Previewers, func(p Command) bool { return p.ID == v.ID }) {
				return ErrManifest
			}
		} else if !localName.MatchString(v.Handler) {
			return ErrManifest
		}
		if !localName.MatchString(v.ID) || seen[v.ID] || strings.TrimSpace(v.Title) == "" || !command.ValidLabel(v.Title, 384) || !command.ValidLabel(v.Subtitle, 768) || !command.ValidLabel(v.Icon, 128) || len(v.Aliases) > 12 || len(v.Keywords) > 32 || len(v.Extensions) > 32 || len(v.Kinds) > 6 || len(v.Expose) > 3 || command.ValidateSchema(v.Args) != nil {
			return ErrManifest
		}
		seen[v.ID] = true
		if v.Kind != command.Action && v.Kind != command.View && v.Kind != command.Query {
			return ErrManifest
		}
		for _, a := range v.Aliases {
			if !command.ValidAlias(a) {
				return ErrManifest
			}
		}
		for _, k := range v.Keywords {
			if !command.ValidLabel(k, 128) {
				return ErrManifest
			}
		}
		for _, x := range v.Extensions {
			if !fileExt.MatchString(x) {
				return ErrManifest
			}
		}
		for _, k := range v.Kinds {
			if !slices.Contains([]string{"app", "file", "folder", "content_hit"}, k) {
				return ErrManifest
			}
		}
		for _, x := range v.Expose {
			if x != command.UI && x != command.CLI && x != command.MCP {
				return ErrManifest
			}
		}
	}
	for _, p := range m.Providers {
		if p.Kind != command.Query {
			return ErrManifest
		}
	}
	for _, p := range m.Previewers {
		if len(p.Extensions) == 0 && p.Renderer != "native" || p.Kind != command.View || len(p.Args) > 0 {
			return ErrManifest
		}
	}
	for _, p := range m.ResultActions {
		if len(p.Kinds) == 0 || p.Kind != command.Action {
			return ErrManifest
		}
	}
	used := map[string]bool{}
	for _, p := range m.Permissions {
		if used[p.Capability] || strings.TrimSpace(p.Reason) == "" || !command.ValidLabel(p.Reason, 512) {
			return ErrManifest
		}
		used[p.Capability] = true
		switch p.Capability {
		case "ui.render", "storage.private", "open.url", "open.app", "search.apps", "clipboard.read", "clipboard.write", "mcp.expose":
			if p.Scope != "" && p.Scope != "invocation" {
				return ErrManifest
			}
		case "fs.read", "open.file", "search.files", "search.content":
			if p.Scope != "selected_directory" && p.Scope != "selected_file" {
				return ErrManifest
			}
		case "fs.rename", "fs.image_copy", "project.open":
			if p.Scope != "selection" || len(m.ResultActions) == 0 {
				return ErrManifest
			}
		case "process.run":
			if p.Scope != "configured_tool" {
				return ErrManifest
			}
		default:
			return command.ErrUnsupported
		}
	}
	return nil
}

// AcceptsCount keeps existing SDK v1 actions single-target by default.
func (c Command) AcceptsCount(n int) bool {
	if n < 1 || n > 200 {
		return false
	}
	switch c.Selection {
	case "any":
		return true
	case "multiple":
		return n > 1
	default:
		return n == 1
	}
}
