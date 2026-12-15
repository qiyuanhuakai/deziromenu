package appcore

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

// ExtensionItemAction is metadata captured when the user opens the action menu.
// Results, snippets and file contents never pass through the matching phase.
type ExtensionItemAction struct {
	ID, Revision, Plugin, Title string
	Preview, Native             bool
}

func ExtensionItems(cat *extension.Catalog, it model.SearchItem) []ExtensionItemAction {
	if cat == nil || it.Stale || it.Offline || it.Unavailable || it.Kind != model.ItemKindApp && itemPath(it) == "" {
		return nil
	}
	var actions []ExtensionItemAction
	for _, i := range cat.Items {
		if !i.Enabled {
			continue
		}
		for _, preview := range []bool{false, true} {
			cmds := i.Manifest.ResultActions
			if preview {
				cmds = i.Manifest.Previewers
			}
			for _, cmd := range cmds {
				if !matchesItem(cmd, preview, it) {
					continue
				}
				d := i.Descriptor(cmd)
				if !d.Visible(command.UI) {
					continue
				}
				actions = append(actions, ExtensionItemAction{ID: d.ID, Revision: d.Revision, Plugin: i.Manifest.ID, Title: cmd.Title, Preview: preview, Native: cmd.Renderer == "native"})
			}
		}
	}
	return actions
}
func matchesItem(cmd extension.Command, preview bool, it model.SearchItem) bool {
	if preview && cmd.Renderer != "native" && it.Kind != model.ItemKindFile && it.Kind != model.ItemKindContentHit {
		return false
	}
	if len(cmd.Kinds) > 0 && !slices.Contains(cmd.Kinds, string(it.Kind)) {
		return false
	}
	if len(cmd.Extensions) > 0 && !slices.Contains(cmd.Extensions, strings.ToLower(filepath.Ext(itemPath(it)))) {
		return false
	}
	return true
}

func (c *Core) itemExtensionLocked(a ExtensionAction, it model.SearchItem, preview bool) (extension.Installed, extension.Command, error) {
	var zero extension.Installed
	var empty extension.Command
	if c.panelHidden || c.opts.ElevatedHost || c.vm.ActiveView != ViewLauncher || c.vm.Surface != model.SurfaceSearch || it.ResultID == "" {
		return zero, empty, command.ErrDenied
	}
	cat := c.extensions.Snapshot()
	for _, choice := range ExtensionItems(cat, it) {
		if choice.ID == a.ID && choice.Revision == a.Revision && choice.Preview == preview {
			i, cmd, ok := cat.Lookup(a.ID)
			if ok {
				return i, cmd, nil
			}
		}
	}
	return zero, empty, command.ErrStale
}

func (c *Core) openResultActionLocked(a ExtensionAction) error {
	it, ok := c.findItemByResultIDLocked(a.ItemID)
	if !ok {
		return command.ErrStale
	}
	i, cmd, err := c.itemExtensionLocked(a, it, false)
	if err != nil {
		return err
	}
	c.cancelPreviewLocked()
	c.cancelCommandLocked()
	d := i.Descriptor(cmd)
	s := &ExtensionSheet{Page: "invoke", Plugin: i, Descriptor: d, target: &it}
	c.showExtensionLocked(s)
	if len(d.Args) == 0 {
		c.startPluginLocked(s, ExtensionAction{})
	}
	return nil
}

// Only an explicit action can pass a selected path or application ID. In
// particular the indexed snippet and any application arguments stay private.
func selectedItem(it model.SearchItem, revision string) (map[string]any, string, error) {
	value := map[string]any{"kind": string(it.Kind), "name": it.DisplayName}
	if it.Kind == model.ItemKindApp {
		if it.AppID == "" {
			return nil, "", command.ErrStale
		}
		value["app_id"] = it.AppID
		return value, "", nil
	}
	path, id, e := statLocal(it)
	if e != nil {
		return nil, "", command.ErrStale
	}
	next := worker.SourceRevision(id)
	if revision != "" && revision != next {
		return nil, "", command.ErrStale
	}
	value["name"] = filepath.Base(path)
	value["path"] = path
	return value, next, nil
}

// A plugin preview applies to the one file explicitly chosen from the menu.
// Moving the selection resets to the built-in provider.
type pluginPreview struct {
	core     *Core
	item     model.SearchItem
	desc     command.Descriptor
	language string
}

func (p pluginPreview) Describe() PreviewDescriptor {
	return PreviewDescriptor{p.desc.ID, p.desc.Title}
}
func (p pluginPreview) Supports(m FileMetadata) bool { return !m.Folder && m.Extension != "" }
func (p pluginPreview) Preview(ctx context.Context, j worker.Job) (*worker.Preview, error) {
	selected, _, err := selectedItem(p.item, j.Revision)
	if err != nil {
		return nil, err
	}
	r := extension.Invocation{Request: command.Request{ID: p.desc.ID, Revision: p.desc.Revision, Caller: command.UI}, Language: p.language, Preview: true, Selected: selected}
	o, err := p.core.runPlugin(ctx, r)
	if err != nil {
		return nil, err
	}
	path, id, e := statLocal(p.item)
	if e != nil || ctx.Err() != nil || path != j.File || j.Revision != worker.SourceRevision(id) {
		return nil, command.ErrStale
	}
	data := &worker.Preview{Kind: "text", Name: filepath.Base(path), Size: id.SizeBytes, Modified: id.ModTimeUnixNano, Revision: j.Revision, Text: o.Text, Truncated: o.Truncated}
	if err = data.Validate(j); err != nil {
		return nil, err
	}
	return data, nil
}
