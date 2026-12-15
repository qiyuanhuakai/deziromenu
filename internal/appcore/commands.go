package appcore

import (
	"context"
	"errors"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"strings"
	"time"
)

func builtinCommands(lang model.Language) []command.Descriptor {
	var list []command.Descriptor
	for _, entry := range []struct{ id, key, terms string }{
		{"core.mcp", "mcp.title", "mcp access permissions 本地 授权"},
		{"core.extensions", "ext.title", "Lua plugins permissions scripts 插件 命令 扩展 脚本"},
		{"core.scripts.new", "ext.new", "Lua script 新建 脚本"},
		{"core.quicklinks.new", "tpl.newLink", "create link url web 链接"},
		{"core.snippets.new", "tpl.newSnippet", "create text snippet 片段"},
		{"core.library", "lib.title", "favorites bookmarks saved search 收藏 搜索预设"},
		{"core.settings", "settings.title", "preferences options config 偏好 配置"},
		{"core.diagnostics", "nav.diagnostics", "status debug 日志"},
		{"core.launchpad", "launchpad.title", "apps grid 应用网格"},
		{"core.apps.add", "launchpad.add_app", "manual application 手动程序"},
		{"core.apps.hidden", "hidden.title", "restore 恢复"},
		{"core.sources.add", "settings.indexing.add_source", "index location 索引 位置"},
		{"core.search.files", "cmd.search.files", "filename directory 目录"},
		{"core.search.apps", "cmd.search.apps", "applications 程序"},
		{"core.search.content", "cmd.search.content", "text 全文"},
		{"core.layout.compact", "cmd.compact", "layout 布局"},
		{"core.layout.full", "cmd.full", "layout 布局"},
		{"core.version", "cmd.version", "about 关于"},
	} {
		d := command.Descriptor{ID: entry.id, Title: i18n.T(lang, entry.key), Subtitle: i18n.T(lang, "cmd.builtin"), Keywords: strings.Fields(entry.terms), Kind: command.View, Source: "builtin", Expose: []string{command.UI, command.CLI}, Revision: "1"}
		if d.ID == "core.version" || d.ID == "core.settings" {
			d.Expose = append(d.Expose, command.MCP)
		}
		if d.ID == "core.version" {
			d.Kind = command.Action
		}
		list = append(list, d)
	}
	return list
}
func (c *Core) rebuildCommandsLocked() {
	entries := append(builtinCommands(c.vm.ActiveLocale), c.libraryCommands()...)
	entries = append(entries, c.vm.Extensions.Public()...)
	reg, err := command.New(entries, c.executeCommand)
	if err != nil {
		c.setErrorToastLocked(err)
		return
	}
	c.registry.Store(reg)
}
func (c *Core) executeCommand(ctx context.Context, d command.Descriptor, r command.Request) (command.Outcome, error) {
	if err := ctx.Err(); err != nil {
		return command.Outcome{}, err
	}
	if d.Source == "plugin" {
		return c.externalPlugin(ctx, d, r)
	}
	if d.Source == "library" {
		return c.executeLibrary(ctx, r)
	}
	if d.ID == "core.version" {
		return command.Outcome{Type: "text", Title: d.Title, Text: "DeziroMenu v" + model.AppVersion}, nil
	}
	if r.Caller != command.UI {
		return command.Outcome{}, command.ErrInteractive
	}
	// Only the reducer may navigate. A worker outcome cannot request these transitions.
	return command.Outcome{Type: "navigate"}, nil
}

func (c *Core) searchCommandsLocked() (string, bool) {
	vm := &c.vm
	vm.CommandMode = false
	vm.CommandResults = nil
	vm.CommandAmbiguous = false
	if vm.Scope != model.ScopeAll {
		return vm.RawQuery, false
	}
	reg := c.registry.Load()
	route := reg.Route(vm.RawQuery)
	if !route.Command {
		return route.Text, false
	}
	vm.CommandMode = true
	vm.IsEmptyInput = false
	vm.QueryError = nil
	vm.ParsedQuery = model.QueryAST{}
	vm.SearchInProgress = false
	var entries []command.Descriptor
	if len(route.Matches) > 0 {
		for _, id := range route.Matches {
			if d, ok := reg.GetCommand(id); ok && d.Visible(command.UI) {
				entries = append(entries, d)
			}
		}
		vm.CommandAmbiguous = len(entries) > 1
	} else {
		entries = reg.SearchCommands(command.UI, route.Text, 0)
	}
	n := int64(len(entries))
	vm.CommandResults = commandItems(entries[:min(maxUIResultCap, len(entries))])
	vm.ResultCount = model.ResultCount{Matched: &n, Kind: model.CountExact}
	vm.Coverage = model.Coverage{Complete: true, State: model.CoverageComplete}
	c.rebuildFlatResultsLocked()
	return "", true
}
func commandItems(entries []command.Descriptor) []model.SearchItem {
	out := make([]model.SearchItem, 0, len(entries))
	for _, d := range entries {
		sub := d.Subtitle
		if len(d.Aliases) > 0 {
			sub = strings.Join(d.Aliases, " / ") + " · " + sub
		}
		if d.Source != "builtin" {
			sub += " · " + d.Source
		}
		out = append(out, model.SearchItem{
			ResultID: "command:" + d.ID + ":" + d.Revision, Provider: d.Source, Kind: model.ItemKindCommand,
			TargetRef:   model.TargetRef{Kind: model.ItemKindCommand, OpaqueTargetID: d.ID},
			DisplayName: d.Title, DisplayPath: sub, IconRef: d.Icon, Pinned: d.Pinned,
			AvailableActions: []model.ActionKind{model.ActionOpen},
		})
	}
	return out
}

func (c *Core) Descriptor(id string) (command.Descriptor, bool) {
	return c.registry.Load().GetCommand(id)
}

type commandReply struct {
	seq   uint64
	req   command.Request
	value command.Outcome
}

func (c *Core) cancelCommandLocked() {
	if c.commandCancel != nil {
		c.commandCancel()
		c.commandCancel = nil
	}
	c.commandSeq++
	c.vm.CommandBusy = false
}
func (c *Core) invokeCommandLocked(item model.SearchItem, act model.ActionKind) error {
	if act != "" && act != model.ActionOpen {
		return command.ErrUnsupported
	}
	d, ok := c.Descriptor(item.TargetRef.OpaqueTargetID)
	if !ok || item.ResultID != "command:"+d.ID+":"+d.Revision {
		c.setToastLocked("error", i18n.T(c.vm.ActiveLocale, "cmd.changed"))
		return command.ErrStale
	}
	req := command.Request{ID: d.ID, Revision: d.Revision, Caller: command.UI}
	route := c.registry.Load().Route(c.vm.RawQuery)
	if route.Parameter != "" && len(d.Args) > 0 {
		req.Args = map[string]any{d.Args[0].Name: route.Parameter}
	}
	if d.Source == "plugin" {
		return c.openPluginLocked(d, req, nil)
	}
	if d.Source == "library" {
		e, ok := c.vm.Library.Find(req.ID)
		if !ok {
			return command.ErrStale
		}
		return c.runLibraryLocked(e, req)
	}
	c.beginCommandLocked(req)
	return nil
}
func (c *Core) beginCommandLocked(req command.Request) {
	c.cancelCommandLocked()
	seq := c.commandSeq
	ctx, cancel := context.WithTimeout(c.loopCtx, 6*time.Second)
	c.commandCancel = cancel
	c.vm.CommandBusy = true
	reg := c.registry.Load()
	go func() {
		defer cancel()
		value, err := reg.Invoke(ctx, req)
		c.emitInternal(internalEvent{kind: evCommand, command: commandReply{seq, req, value}, err: err})
	}()
}
func (c *Core) finishCommandLocked(reply commandReply, err error) {
	if c.commandSeq != reply.seq {
		return
	}
	c.cancelCommandLocked()
	d, ok := c.Descriptor(reply.req.ID)
	if !ok || d.Revision != reply.req.Revision {
		err = command.ErrStale
	}
	if d.Source == "library" && err != nil && errors.Is(err, command.ErrStale) && !c.panelHidden {
		if e, ok := c.vm.Library.Find(d.ID); ok {
			c.showLibraryLocked("edit", e, "lib.relocate")
			return
		}
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			c.setToastLocked("error", i18n.T(c.vm.ActiveLocale, "cmd.failed")+" · "+menuError(err))
		}
		return
	}
	if reply.value.Type == "executed" {
		return
	}
	if d.Source != "builtin" || reply.value.Type != "navigate" {
		c.setToastLocked("info", reply.value.Text)
		return
	}
	var a Action
	switch d.ID {
	case "core.mcp":
		a = Action{Type: ActionExtension, Extension: ExtensionAction{Op: "access"}}
	case "core.extensions":
		a = Action{Type: ActionExtension}
	case "core.scripts.new":
		a = Action{Type: ActionExtension, Extension: ExtensionAction{Op: "new"}}
	case "core.quicklinks.new":
		a = Action{Type: ActionLibrary, LibraryOp: "new_link"}
	case "core.snippets.new":
		a = Action{Type: ActionLibrary, LibraryOp: "new_snippet"}
	case "core.library":
		a = Action{Type: ActionLibrary}
	case "core.settings":
		a = Action{Type: ActionSetView, View: ViewSettings}
	case "core.diagnostics":
		a = Action{Type: ActionSetView, View: ViewDiagnostics}
	case "core.launchpad":
		a = Action{Type: ActionOpenLaunchpad}
	case "core.apps.add":
		a = Action{Type: ActionOpenModal, Modal: ModalAddApp}
	case "core.apps.hidden":
		a = Action{Type: ActionOpenModal, Modal: ModalHiddenApps}
	case "core.sources.add":
		a = Action{Type: ActionOpenModal, Modal: ModalAddSource}
	case "core.layout.compact", "core.layout.full":
		a = Action{Type: ActionCompactMode, Enabled: d.ID == "core.layout.compact"}
	case "core.search.files", "core.search.apps", "core.search.content":
		c.vm.RawQuery = ""
		c.vm.FilterChips = model.QueryFilters{}
		a = Action{Type: ActionSetScope, Scope: model.SearchScope(strings.TrimPrefix(d.ID, "core.search."))}
	default:
		return
	}
	_ = c.handleActionLocked(a)
}
func menuError(err error) string {
	for _, v := range []error{command.ErrInvalid, command.ErrInteractive, command.ErrStale, command.ErrLimit, command.ErrUnsupported, command.ErrDenied} {
		if errors.Is(err, v) {
			return v.Error()
		}
	}
	return "ERROR"
}
func (vm *ViewModel) CompactCollapsed() bool {
	return vm != nil && vm.Config.Appearance.CompactSearch && vm.Surface == model.SurfaceSearch && vm.ActiveView == ViewLauncher && vm.Modal == ModalNone && vm.IsEmptyInput && !vm.CompactExpanded
}
