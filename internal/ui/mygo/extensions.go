package mygoui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
)

type extensionDraft struct {
	project   *projectDraft
	schemaKey string

	parent                          *extensionDraft
	scrolls                         map[string]*ui.ScrollState
	focus                           string
	ranges                          map[string][2]int
	inputs                          map[string]fieldEditor
	access                          *accessDraft
	rows                            []command.Row
	id                              string
	tab, offset                     *ui.Signal[int]
	warning, caller, duration, path *ui.Signal[string]
	keep                            *ui.Signal[bool]
	script                          *scriptDraft
	fields                          []command.Arg
	values                          map[string]*ui.Signal[string]
	flags                           map[string]*ui.Signal[bool]
}

func newExtensionDraft(s *appcore.ExtensionSheet) *extensionDraft {
	d := &extensionDraft{id: s.ID, tab: ui.NewSignal(0), offset: ui.NewSignal(0), warning: ui.NewSignal(""), caller: ui.NewSignal(command.UI), duration: ui.NewSignal(extension.Once), path: ui.NewSignal(""), keep: ui.NewSignal(false), values: map[string]*ui.Signal[string]{}, flags: map[string]*ui.Signal[bool]{}}
	args := s.Args
	switch s.Page {
	case "approve":
		if s.Note == "mcp.expose" {
			d.caller.Set(command.MCP)
		}
	case "shortcut":
		d.path.Set(s.Plugin.Combo(s.Descriptor.ID))
	case "edit":
		d.script = newScriptDraft(s)
	case "source", "workspace":
		d.project = newProjectDraft(s)
	case "invoke", "query":
		d.fields = s.Descriptor.Args
	case "result":
		d.fields = s.Result.Fields
	case "settings":
		d.fields = s.Plugin.Manifest.Settings
		args = s.Plugin.Settings
	}
	for _, a := range d.fields {
		v := a.Default
		if x, ok := args[a.Name]; ok {
			v = x
		}
		if a.Type == "boolean" {
			flag, _ := v.(bool)
			d.flags[a.Name] = ui.NewSignal(flag)
			continue
		}
		text := ""
		if v != nil {
			text = fmt.Sprint(v)
		}
		d.values[a.Name] = ui.NewSignal(text)
	}
	return d
}
func (l *LauncherUI) extensionOp(s *appcore.ExtensionSheet, a appcore.ExtensionAction) {
	if s != nil {
		a.Sheet = s.ID
	}
	l.core.Dispatch(appcore.Action{Type: appcore.ActionExtension, Extension: a})
}

type extView struct {
	palette  *ui.Theme
	backdrop ui.Element
	l        *LauncherUI
	c        *ui.Context
	uk       desktopKit
	loc      i18n.Localizer
	s        *appcore.ExtensionSheet
	draft    *extensionDraft
	busy     bool
}

func (v extView) t(key string) string            { return v.loc.T(key) }
func (v extView) send(a appcore.ExtensionAction) { v.l.extensionOp(v.s, a) }
func (v extView) op(op string)                   { v.send(appcore.ExtensionAction{Op: op}) }
func (v extView) change(op string) {
	v.send(appcore.ExtensionAction{Op: "change", Change: extension.Change{Operation: op}})
}
func (v extView) note(text string) {
	helperText(v.palette, text)
}
func (v extView) row(children func()) {
	ui.Row().Style(style.Gap(6), style.Wrap(true), style.Align(style.Center), style.Width(style.Percent(100))).Children(children)
}
func (v extView) section(children func()) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(9), style.Background(v.palette.Surface), style.BorderWidth(1), style.BorderColor(v.palette.Border), style.Radius(11)).Children(children)
}

func (v extView) tabs(keys ...string) {
	ui.Row().Role(ui.RoleToolbar).FocusGroup(ui.Horizontal).Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(4), style.Padding(4), style.Radius(10), style.Background(DeriveSemanticColors(v.palette.Dark, v.palette).SurfaceAlt)).Children(func() {
		for i, key := range keys {
			title := key
			if key != "Lua" {
				title = v.t(key)
			}
			ui.Dynamic(func() {
				selected := v.draft.tab.Get() == i
				textButton(v.c, title, v.busy, selected, false).AccessSelected(selected).Key("tab-"+key).Style(style.Grow(1), style.Padding(0, 10)).OnClick(func() { v.draft.tab.Set(i) })
			})
		}
	})
}

func (v extView) scroll(key string, height float32, children func()) {
	ui.ScrollView().TrackScroll(v.draft.scroll(key)).Key(key).Style(style.Height(height), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8), style.Padding(1, 6, 5, 1)).Children(children)
	})
}
func (v extView) button(key, label string, click func()) {
	secondary(v.c, label, v.busy).Key(key).OnClick(func() {
		if !v.busy {
			click()
		}
	})
}
func (v extView) primary(key, label string, click func()) {
	if v.busy {
		v.button(key, label, click)
		return
	}
	primary(v.c, label, false).Key(key).OnClick(click)
}
func (v extView) selectValue(sig *ui.Signal[string], label string, keys []string, labels []string) {
	options := make([]patterns.SelectOption, 0, len(keys))
	for i, key := range keys {
		title := key
		if len(labels) > i {
			title = labels[i]
		}
		options = append(options, patterns.SelectOption{Value: key, Label: title})
	}
	renderThemedSelect(v.c, v.uk, sig, label, options, 207, v.busy)
}
func (v extView) picker(signal *ui.Signal[string], dir bool) {
	ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Width(style.Percent(100))).Children(func() {
		v.uk.inputs().TextField(v.c, signal, v.t("ext.path")).Style(style.Grow(1), style.MinWidth(0))
		v.button("pick", v.t("ext.path"), func() {
			pick := v.l.pickFile
			if dir {
				pick = v.l.pickDirectory
			}
			pick(v.t("ext.path"), func(path string) {
				if v.l.extensionDraft == v.draft && path != "" {
					signal.Set(path)
				}
			})
		})
	})
}

func (l *LauncherUI) extensionDialog(c *ui.Context, uk desktopKit, loc i18n.Localizer, open *ui.Signal[bool], vm appcore.ViewModel) {
	s := vm.ExtensionSheet
	if s == nil {
		return
	}
	if l.extensionDraft == nil || l.extensionDraft.id != s.ID {
		l.extensionDraft = l.extensionDraft.navigate(s)
	}
	v := extView{palette: c.Theme(), l: l, c: c, uk: uk, loc: loc, s: s, draft: l.extensionDraft, busy: vm.ExtensionBusy}
	title := loc.T("ext.title")
	switch s.Page {
	case "selection_preview":
		title = pluginDisplayName(s.Plugin, loc)
	case "rename_preview", "rename_report":
		title = v.renameTitle()
	case "builtins":
		title = loc.T("builtin.title")
	case "templates":
		title = loc.T("ext.templates")
	case "source":
		title = loc.T("ext.source")
	case "workspace":
		title = loc.T("ext.workspace")
	case "guide":
		title = loc.T("guide.title")
	case "project":
		title = loc.T("guide.created")
	case "edit":
		title = loc.T("ext.new")
		if s.Plugin.Revision != "" {
			title = loc.T("action.edit") + " · Lua"
		}
	case "access":
		title = loc.T("mcp.title")
	case "shortcut":
		title = loc.T("ext.shortcut")
	case "review":
		title = loc.T("ext.review")
	case "permissions", "approve":
		title = loc.T("ext.permissions")
	case "query":
		title = loc.T("ext.query")
	case "confirm_action":
		title = loc.T("ext.verifyTitle")
	case "result":
		title = loc.T("ext.titleView")
		if s.Result.Title != "" {
			title = s.Result.Title
		}
	case "invoke":
		title = loc.T("ext.run")
	}
	opt := panelOptions{scroll: v.draft.scroll("panel"), key: "ext-" + s.ID, title: title, closeLabel: loc.T("nav.close"), backLabel: loc.T("nav.back"),
		close: func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal}) }}
	if s.Page == "rename_preview" || s.Page == "rename_report" {
		opt.width = 740
		opt.footer = v.renameFooter(vm.CanUndoRename)
	}
	if s.Page == "selection_preview" {
		opt.footer = func() {
			v.row(func() {
				v.button("decline", v.t("modal.cancel"), func() { v.op("back") })
				ui.Box().Style(style.Grow(1))
				key := "ext.copyImage"
				if s.SelectionReview().Tool != "" {
					key = "ext.allowProject"
				}
				v.primary("apply-selection", v.t(key), func() { v.op("apply_selection") })
			})
		}
	}
	if s.CanGoBack() {
		opt.back = func() { v.op("back") }
	}
	if s.Page == "query" && vm.Extensions != nil && !vm.Extensions.ReadOnly && len(s.Descriptor.Args) == 1 {
		v.queryPanel(open, opt)
		return
	}
	if (s.Page == "edit" || s.Page == "source" || s.Page == "workspace") && vm.Extensions != nil && !vm.Extensions.ReadOnly {
		v.scriptPanel(open, opt)
		return
	}
	if stableExtensionPage(s) && vm.Extensions != nil && !vm.Extensions.ReadOnly {
		v.formPanel(open, opt)
		return
	}
	if vm.Extensions != nil && !vm.Extensions.ReadOnly {
		switch s.Page {
		case "review":
			opt.footer = v.reviewActions
		case "confirm_action":
			opt.footer = func() {
				v.row(func() {
					v.button("decline", v.t("modal.cancel"), func() { v.op("back") })
					if s.Confirm.Kind == "clipboard.write_text" && slices.Contains(s.Plugin.Manifest.PermissionNames(), "clipboard.write") {
						v.primary("accept", v.t("ext.copyOnce"), func() { v.op("copy_once") })
					} else {
						v.primary("accept", v.t("ext.run"), func() { v.op("accept_action") })
					}
				})
			}
		case "remove_prompt":
			opt.footer = func() {
				v.row(func() {
					v.button("decline", v.t("modal.cancel"), func() { v.op("back") })
					v.primary("remove", v.t("action.delete"), func() {
						v.send(appcore.ExtensionAction{Op: "change", Change: extension.Change{Operation: "remove", KeepData: v.draft.keep.Peek()}})
					})
				})
			}
		case "approve":
			opt.footer = v.approvalActions
		case "result":
			if v.fixedChoices() {
				opt.footer = v.resultChoices
			}
		}
	}
	l.dialog(c, open, opt, func(backdrop ui.Element) {
		v.backdrop = backdrop
		if s.Page == "privileged" {
			v.note(v.t("ext.elevated"))
			return
		}
		if s.Page != "access" && (vm.Extensions == nil || vm.Extensions.ReadOnly) {
			v.note(v.t("ext.readonly"))
			return
		}
		if v.busy || s.Plugin.Manifest.ID != "" && s.Page != "edit" {
			v.row(func() {
				if s.Page != "edit" && s.Page != "access" && s.Plugin.Manifest.ID != "" {
					label := pluginDisplayName(s.Plugin, loc) + "  ·  " + s.Plugin.Manifest.Version
					if s.Page == "invoke" || s.Page == "result" || s.Page == "query" {
						label = pluginDisplayName(s.Plugin, loc)
						if s.Descriptor.Title != "" && s.Descriptor.Title != label && s.Descriptor.Title != s.Plugin.Manifest.Name {
							label = s.Descriptor.Title + "  ·  " + label
						}
					}
					ui.Text(label).Tooltip(label).Style(style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"), style.FontWeight(style.Weight(600)))
				}
				if v.busy {
					secondary(c, v.t("modal.cancel"), false).OnClick(func() { v.op("cancel") })
				}
			})
		}
		if s.Error != "" {
			v.showError(s.Error)
		}
		ui.Dynamic(func() {
			if warning := v.draft.warning.Get(); warning != "" {
				v.note(v.t(warning))
			}
		})
		if s.Note != "" && s.Page != "approve" {
			v.note(v.t(s.Note))
		}
		switch s.Page {
		case "selection_preview":
			v.selectionPage()
		case "rename_preview", "rename_report":
			v.renamePage()
		case "builtins":
			v.builtins(vm.Extensions)
		case "templates":
			v.note(v.t("ext.templatesHint"))
			for _, key := range []string{"table", "query", "form"} {
				v.button("template-"+key, v.t("script.template."+key), func() { v.send(appcore.ExtensionAction{Op: "new", ID: key}) })
			}
		case "guide":
			v.guide()
		case "project":
			v.project()
		case "list":
			if vm.CanUndoRename {
				v.button("review-undo", v.t("rename.undo"), func() { v.op("undo_rename") })
			}
			v.list(vm.Extensions)
		case "access":
			v.access(vm)
		case "shortcut":
			v.note(s.Descriptor.Title + "  ·  " + s.Descriptor.ID)
			v.note(v.t("ext.shortcutHint"))
			v.uk.inputs().TextField(v.c, v.draft.path, "Ctrl+Alt+P").Style(style.Width(style.Percent(100)))
			if vm.ShortcutConflicts[s.Descriptor.ID] {
				v.note(v.t("ext.shortcutBusy"))
				v.note(`deziromenu --query "> ` + s.Descriptor.ID + `"`)
			}
			v.row(func() {
				save := func(combo string) {
					v.send(appcore.ExtensionAction{Op: "change", Change: extension.Change{Operation: "shortcut", Shortcut: extension.Shortcut{Combo: combo}}})
				}
				v.button("clear-key", v.t("action.delete"), func() { save("") })
				v.primary("save-key", v.t("modal.save"), func() { save(v.draft.path.Peek()) })
			})
		case "review":
			v.review()
		case "manage":
			v.manage()
		case "permissions":
			v.permissions()
		case "approve":
			v.approval()
		case "confirm_action":
			v.note(s.Plugin.Manifest.ID)
			v.note(v.t("ext.verifyAction"))
			ui.Text(s.Confirm.Kind).Style(style.FontWeight(style.Weight(600)), style.TextColor(v.palette.Accent))
			target := s.Confirm.Target
			if s.Confirm.Kind == "clipboard.write_text" {
				target = s.Confirm.Text
			}
			v.uk.inputs().TextArea(v.c, ui.NewSignal(target), v.t("ext.scope")).ReadOnly(true).Style(style.Width(style.Percent(100)), style.FontSize(v.palette.FontSize), style.Height(v.outputHeight(target)))
		case "remove_prompt":
			v.note(v.t("ext.remove"))
			renderThemedCheckbox(c, v.draft.keep, v.t("ext.keep"))
		case "invoke", "settings", "result":
			v.renderPage()
		}
	})
}
func (v extView) list(catalog *extension.Catalog) {
	v.row(func() {
		v.primary("ext-new", v.t("ext.new"), func() { v.op("new") })
		v.button("ext-templates", v.t("ext.templates"), func() { v.op("templates") })
		v.button("ext-builtin", v.t("builtin.title"), func() { v.op("builtins") })
		v.button("ext-guide", v.t("guide.title"), func() { v.op("guide") })
	})
	v.row(func() {
		v.packageActions()
		v.button("ext-import", v.t("ext.import"), func() {
			v.l.pickFile(v.t("ext.import"), func(path string) {
				if v.l.extensionDraft == v.draft && path != "" {
					v.send(appcore.ExtensionAction{Op: "import", Path: path})
				}
			})
		})
	})
	ui.Text(v.t("ext.installed")).Style(style.FontSize(v.palette.FontSize+1), style.FontWeight(style.Weight(600)), style.TextColor(v.palette.Text))
	if len(catalog.Items) == 0 {
		v.note(v.t("ext.empty"))
		return
	}

	for _, group := range []string{"ext.packaged", "ext.personal", "ext.external"} {
		items := groupPlugins(catalog, group)
		if len(items) == 0 {
			continue
		}
		v.note(v.t(group))
		for _, i := range items {
			ui.Row().Key(i.Manifest.ID).Style(style.Gap(6), style.Height(55), style.Align(style.Center), style.Width(style.Percent(100))).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.Text(pluginDisplayName(i, v.loc)).Style(style.MaxLines(1), style.Ellipsis("…"), style.FontWeight(style.Weight(600)))
					state := v.t("ext.disabled")
					if i.Enabled {
						state = v.t("ext.enabled")
					}
					v.note(i.Manifest.Version + "  ·  " + state)
				})
				v.button("manage", v.t("nav.settings"), func() { v.send(appcore.ExtensionAction{Op: "manage", ID: i.Manifest.ID}) })
			})
		}
	}
}
func (v extView) manage() {
	i := v.s.Plugin
	v.note(i.Manifest.ID + " · " + i.Manifest.License + " · SHA-256 " + i.Digest[:12])
	v.filterChanges(i.Manifest)
	if i.Source != "" {
		v.note(i.Source)
	}
	if !i.User {
		if i.Dev {
			v.button("ext-refresh", v.t("ext.refresh"), func() { v.send(appcore.ExtensionAction{Op: "inspect", Path: i.Source, Development: true}) })
		}
		if i.BuiltinKey() == "" {
			v.packageButtons()
		}
	}
	v.row(func() {
		if !i.Project {
			v.button("view-source", v.t("ext.source"), func() { v.op("source") })
		}
		v.button("copy-source", v.t("ext.copy"), func() { v.op("copy_source") })
	})
	if len(i.Manifest.ResultActions) > 0 || len(i.Manifest.Previewers) > 0 {
		v.note(v.t("ext.actionHint"))
	}
	if !i.Enabled {
		v.note(v.t("ext.trust"))
	}
	v.row(func() {
		if i.Enabled {
			v.button("disable", v.t("lib.disable"), func() { v.change("disable") })
		} else {
			v.primary("enable", v.t("lib.enable"), func() { v.change("enable") })
		}
		if i.User {
			v.button("edit", v.t("action.edit"), func() { v.op("edit") })
		}
		v.button("permissions", v.t("ext.permissions")+fmt.Sprintf(" (%d)", len(i.Grants)), func() { v.op("permissions") })
		if len(i.Manifest.Settings) > 0 {
			v.button("settings", v.t("nav.settings"), func() { v.op("settings") })
		}
		if i.Previous != nil {
			v.button("rollback", v.t("ext.rollback"), func() { v.change("rollback") })
		}
		v.button("delete", v.t("action.delete"), func() { v.op("remove_prompt") })
	})
	cmds := slices.Concat(i.Manifest.Commands, i.Manifest.Providers)
	if len(cmds) == 0 {
		return
	}
	v.scroll("ext-commands", min(186, float32(len(cmds)*66)), func() {
		for _, cmd := range cmds {
			d := i.Descriptor(cmd)
			if key := i.BuiltinKey(); key != "" && cmd.ID == "run" {
				d.Title = pluginDisplayName(i, v.loc)
			}
			if i.BuiltinKey() == "calculator" && cmd.ID == "run" {
				d.Title = v.t("builtin.calculator.run")
			}
			ui.Row().Key(d.ID).Style(style.Height(52), style.Gap(7), style.Align(style.Center), style.Width(style.Percent(100))).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.Text(d.Title).Tooltip(d.Title).Style(style.FontWeight(style.Weight(600)), style.MaxLines(1), style.Ellipsis("…"))
					v.note(strings.Join(append([]string{d.Kind}, d.Aliases...), "  ·  "))
				})
				if i.Enabled && d.Visible(command.UI) {
					combo := i.Combo(d.ID)
					if combo == "" {
						combo = v.t("ext.shortcut")
					} else if snap := v.l.vm.Peek(); snap != nil && snap.ShortcutConflicts[d.ID] {
						combo = "⚠ " + combo
					}
					v.button("hotkey", combo, func() { v.send(appcore.ExtensionAction{Op: "shortcut", ID: d.ID}) })
					v.primary("run", v.t("ext.run"), func() { v.send(appcore.ExtensionAction{Op: "run", ID: d.ID}) })
				}
			})
		}
	})
}
func (v extView) permissions() {
	i := v.s.Plugin
	if len(i.Manifest.Permissions) == 0 {
		v.note(v.t("ext.none"))
		return
	}
	v.scroll("permissions", min(258, float32(len(i.Manifest.Permissions)*99)), func() {
		for _, p := range i.Manifest.Permissions {
			ui.Column().Key(p.Capability).Style(style.Gap(3), style.Width(style.Percent(100))).Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Width(style.Percent(100))).Children(func() {
					ui.Text(p.Capability).Style(style.Grow(1), style.FontWeight(style.Weight(600)))
					if i.Enabled && p.Scope != "selection" && p.Capability != "storage.private" && p.Capability != "ui.render" {
						v.button("grant", v.t("ext.approve"), func() {
							v.send(appcore.ExtensionAction{Op: "approve", Change: extension.Change{Capability: p.Capability}})
						})
					}
				})
				v.note(p.Reason)
				var grants []string
				for _, g := range i.Grants {
					if g.Capability == p.Capability {
						grants = append(grants, g.Caller+" · "+v.t("ext."+g.Duration)+" "+g.Scope.Root)
					}
				}
				if p.Capability == "storage.private" || p.Capability == "ui.render" {
					grants = []string{v.t("ext.private")}
				}
				if p.Scope == "selection" {
					grants = []string{v.t("ext.eachTime")}
				}
				if len(grants) == 0 {
					grants = []string{v.t("ext.none")}
				}
				v.note(strings.Join(grants, "\n"))
			})
		}
	})
	if len(i.Grants) > 0 {
		v.button("revoke", v.t("ext.revoke"), func() { v.change("revoke") })
	}
}
func (v extView) approval() {
	d := v.draft
	var p extension.Permission
	for _, item := range v.s.Plugin.Manifest.Permissions {
		if item.Capability == v.s.Note {
			p = item
		}
	}
	v.note(v.s.Plugin.Manifest.ID + " · SHA-256 " + v.s.Plugin.Digest[:16])
	ui.Text(p.Capability).Style(style.FontWeight(style.Weight(700)), style.TextColor(v.palette.Accent))
	v.note(v.t("ext.scopeWarning"))
	if p.Capability == "process.run" {
		v.note(v.t("ext.gitOnly"))
	}
	v.note("“" + p.Reason + "”")
	if p.Scope == "selected_directory" || p.Scope == "selected_file" || p.Scope == "configured_tool" {
		v.picker(d.path, p.Scope == "selected_directory")
	}
	v.row(func() {
		callers := []string{command.UI}
		labels := []string{v.t("ext.ui")}
		for _, cmd := range v.s.Plugin.Manifest.All() {
			for _, caller := range cmd.Expose {
				if caller != command.MCP && !slices.Contains(callers, caller) {
					callers = append(callers, caller)
					labels = append(labels, strings.ToUpper(caller))
				}
			}
		}
		if p.Capability == "process.run" {
			callers = []string{command.UI}
			labels = []string{v.t("ext.ui")}
		}
		if p.Capability == "mcp.expose" {
			callers = []string{command.MCP}
			labels = []string{"MCP"}
		}
		v.selectValue(d.caller, v.t("ext.caller"), callers, labels)
		durations := []string{extension.Once, extension.Session, extension.Always}
		names := []string{v.t("ext.once"), v.t("ext.session"), v.t("ext.always")}
		if p.Capability == "clipboard.read" {
			durations = durations[:2]
			names = names[:2]
		}
		v.selectValue(d.duration, v.t("ext.duration"), durations, names)
	})
}
func (v extView) approvalActions() {
	d := v.draft
	grant := func(duration string) {
		v.send(appcore.ExtensionAction{Op: "change", Change: extension.Change{Operation: "grant", Capability: v.s.Note, Caller: d.caller.Peek(), Duration: duration, Path: d.path.Peek()}})
	}
	v.row(func() {
		v.button("deny", v.t("ext.deny"), func() { grant(extension.Deny) })
		v.primary("approve", v.t("ext.approve"), func() { grant(d.duration.Peek()) })
	})
}
