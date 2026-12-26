package appcore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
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
	for _, d := range c.vm.Extensions.Public() {
		if i, cmd, ok := c.vm.Extensions.Lookup(d.ID); ok && cmd.ID == "run" {
			if key := i.BuiltinKey(); key != "" {
				d.Title = i18n.T(c.vm.ActiveLocale, "builtin."+key)
				d.Subtitle = i18n.T(c.vm.ActiveLocale, "builtin."+key+".detail")
				if key == "calculator" {
					d.Title = i18n.T(c.vm.ActiveLocale, "builtin.calculator.run")
					d.Subtitle = i18n.T(c.vm.ActiveLocale, "builtin.calculator")
				}
			}
		}
		entries = append(entries, d)
	}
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

// Only store the previous search input, never command parameters or result
// payloads. Re-run it against the current sources on return. A typed ">" or
// alias still uses the regular search field and can be erased normally.
type savedSearchInput struct {
	query, directory string
	selected         string
	scope            model.SearchScope
	filters          model.QueryFilters
	sort             model.SortOrder
	path, fuzzy      bool
}

func (vm *ViewModel) saveSearchInput() *savedSearchInput {
	return &savedSearchInput{selected: vm.SelectedResultID, query: vm.RawQuery, directory: vm.Directory, scope: vm.Scope, filters: vm.FilterChips, sort: vm.Sort, path: vm.IncludePathMatch, fuzzy: vm.EnableFuzzy}
}

func (c *Core) switchCommandPageLocked() error {
	vm := &c.vm
	vm.ActiveView, vm.Surface = ViewLauncher, model.SurfaceSearch
	vm.Launchpad.OpenFolderID = ""
	q := "> "
	var selected string
	if vm.CommandMode {
		q = ""
		if old := c.commandReturn; old != nil {
			selected = old.selected
			q, vm.Scope, vm.FilterChips = old.query, old.scope, old.filters
			vm.Sort, vm.IncludePathMatch, vm.EnableFuzzy = old.sort, old.path, old.fuzzy
			c.setDirectoryLocked(old.directory)
		}
		c.commandReturn = nil
	} else {
		c.commandReturn = vm.saveSearchInput()
		c.setDirectoryLocked("")
		vm.Scope, vm.FilterChips = model.ScopeAll, model.QueryFilters{}
	}
	vm.ScopeSubtitle = c.scopeSubtitleLocked(vm.Scope)
	if selected != "" {
		vm.RawQuery, vm.SelectedResultID, vm.CompactExpanded = q, selected, false
		c.userMovedSelect = true
		c.recomputeQueryLocked()
		return nil
	}
	return c.handleActionLocked(Action{Type: ActionSetQuery, Query: q})
}

func (c *Core) searchCommandsLocked() (string, bool) {
	vm := &c.vm
	if vm.Scope != model.ScopeAll || !strings.HasPrefix(vm.RawQuery, "> ") {
		c.commandReturn = nil
	}
	vm.CommandPage = c.commandReturn != nil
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
		entries = c.uiCommandMatches(route.Text, 0)
		if strings.TrimSpace(route.Text) == "" && vm.Library != nil && c.config.History.Enabled && !vm.Incognito {
			c.rankRecentLinksLocked(entries)
		}
	}
	n := int64(len(entries))
	vm.CommandResults = commandItems(entries[:min(maxUIResultCap, len(entries))])
	vm.ResultCount = model.ResultCount{Matched: &n, Kind: model.CountExact}
	vm.Coverage = model.Coverage{Complete: true, State: model.CoverageComplete}
	c.rebuildFlatResultsLocked()
	if len(entries) == 1 && len(route.Matches) == 1 && strings.TrimSpace(route.Parameter) != "" {
		c.scheduleCalculationLocked(entries[0], route.Parameter)
	}
	return "", true
}

// No implicit provider execution for general searches, unknown code or
// ambiguous aliases. Pressing Enter still opens the normal provider page.
func (c *Core) scheduleCalculationLocked(d command.Descriptor, expr string) {
	vm := &c.vm
	if c.panelHidden || vm.ActiveView != ViewLauncher || vm.Surface != model.SurfaceSearch || vm.Modal != ModalNone || c.loopCtx == nil || d.Source != "plugin" {
		return
	}
	i, cmd, ok := vm.Extensions.Lookup(d.ID)
	if !ok || cmd.ID != "run" || i.BuiltinKey() != "calculator" {
		return
	}
	seq, lang := c.commandSeq, string(vm.ActiveLocale)
	ctx, cancel := context.WithTimeout(c.loopCtx, 3*time.Second)
	c.commandCancel = cancel
	go func() {
		defer cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(160 * time.Millisecond):
		}
		title, err := c.extensions.CalculateInline(ctx, d.ID, d.Revision, expr, lang)
		if err != nil || ctx.Err() != nil {
			return
		}
		req := command.Request{ID: d.ID, Revision: d.Revision, Caller: command.UI}
		c.emitInternal(internalEvent{kind: evCalculation, command: commandReply{seq, req, command.Outcome{Title: title}}})
	}()
}
func (c *Core) finishCalculationLocked(r commandReply) bool {
	vm := &c.vm
	if c.commandSeq != r.seq || c.panelHidden || vm.ActiveView != ViewLauncher || vm.Surface != model.SurfaceSearch || vm.Modal != ModalNone || !vm.CommandMode || len(vm.CommandResults) != 1 || vm.CommandResults[0].ResultID != "command:"+r.req.ID+":"+r.req.Revision {
		return false
	}
	vm.CommandResults = slices.Clone(vm.CommandResults)
	vm.CommandResults[0].DisplayPath = vm.CommandResults[0].DisplayName
	vm.CommandResults[0].DisplayName = r.value.Title
	c.rebuildFlatResultsLocked()
	return true
}

// Keep a starred command in its pinned position without showing a second
// identical row. Retain the real command ID, arguments and permissions. A
// renamed favorite or an explicit alias remains independently addressable.
func (c *Core) uiCommandMatches(q string, limit int) []command.Descriptor {
	entries := c.registry.Load().SearchCommands(command.UI, q, limit)
	if len(entries) < 2 || c.vm.Library == nil {
		return entries
	}
	var pos map[string]int
	for i := range c.vm.Library.Entries {
		e := &c.vm.Library.Entries[i]
		if e.Kind != library.Favorite || !e.Enabled {
			continue
		}
		if pos == nil {
			pos = make(map[string]int, len(entries))
			for j := range entries {
				pos[entries[j].ID] = j
			}
		}
		a, found := pos[e.ID]
		b, matched := pos[e.Target]
		if !found || !matched || entries[b].Revision != e.Identity || entries[b].Source == "library" || entries[b].Title != e.Title {
			continue
		}
		original := entries[b]
		original.Pinned = original.Pinned || e.Pinned
		original.Aliases = append(original.Aliases, e.Aliases...)
		entries[min(a, b)] = original
		entries[max(a, b)] = command.Descriptor{}
		pos[e.Target] = min(a, b)
	}
	if pos != nil {
		entries = slices.DeleteFunc(entries, func(d command.Descriptor) bool { return d.ID == "" })
	}
	return entries
}

// Only re-order the empty command catalog, within each pin group.
func (c *Core) rankRecentLinksLocked(entries []command.Descriptor) {
	var last map[string]time.Time
	var stats map[string]model.RankingStat
	for _, e := range c.vm.Library.Entries {
		if e.Kind != library.Quicklink || !e.Enabled || !e.RecordHistory || e.Private() {
			continue
		}
		if stats == nil {
			stats = c.history.Snapshot(nil).RankingStats
			last = make(map[string]time.Time)
		}
		if use, ok := stats["quicklink:"+e.ID]; ok {
			last[e.ID] = use.LastUsedAt
		}
	}
	if len(last) == 0 {
		return
	}
	slices.SortStableFunc(entries, func(a, b command.Descriptor) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		return last[b.ID].Compare(last[a.ID])
	})
}

func commandItems(entries []command.Descriptor) []model.SearchItem {
	out := make([]model.SearchItem, 0, len(entries))
	for _, d := range entries {
		sub := d.Subtitle
		if len(d.Aliases) > 0 {
			prefix := strings.Join(d.Aliases, " / ")
			if sub != "" {
				prefix += " · "
			}
			sub = prefix + sub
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
		// The query naming the command is consumed. Merely saving the
		// preference leaves the command list visible, preventing collapse.
		// A settings toggle, in contrast, preserves a real search.
		c.vm.Surface, c.vm.ActiveView = model.SurfaceSearch, ViewLauncher
		c.vm.Launchpad.OpenFolderID = ""
		c.setDirectoryLocked("")
		c.vm.FilterChips = model.QueryFilters{}
		_ = c.handleActionLocked(Action{Type: ActionCompactMode, Enabled: d.ID == "core.layout.compact"})
		a = Action{Type: ActionSetQuery}
	case "core.search.files", "core.search.apps", "core.search.content":
		c.vm.Surface, c.vm.ActiveView = model.SurfaceSearch, ViewLauncher
		c.setDirectoryLocked("")
		c.vm.FilterChips = model.QueryFilters{}
		c.vm.Scope = model.SearchScope(strings.TrimPrefix(d.ID, "core.search."))
		c.vm.ScopeSubtitle = c.scopeSubtitleLocked(c.vm.Scope)
		a = Action{Type: ActionSetQuery}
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
	return vm != nil && (vm.Config.Appearance.CompactSearch || vm.FloatingSearch) && vm.Surface == model.SurfaceSearch && vm.ActiveView == ViewLauncher && vm.Modal == ModalNone && vm.IsEmptyInput && !vm.CompactExpanded
}
