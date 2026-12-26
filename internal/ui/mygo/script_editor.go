package mygoui

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
)

type scriptDraft struct {
	sourceVersion                               uint64
	sourceAtLoad                                string
	name, aliases, kind, symbol, source, schema *ui.Signal[string]
	cli                                         *ui.Signal[bool]
	permissions                                 map[string]*ui.Signal[bool]
}

var scriptCapabilities = []string{"storage.private", "fs.read", "search.files", "search.content", "search.apps", "open.file", "open.url", "open.app", "clipboard.read", "clipboard.write"}

func newScriptDraft(s *appcore.ExtensionSheet) *scriptDraft {
	m := s.Plugin.Manifest
	cmd := m.Commands[0]
	symbol := cmd.Icon
	if symbol == "" {
		symbol = "symbol:command"
	}
	schema := "[]"
	if len(cmd.Args) > 0 {
		b, _ := json.Marshal(cmd.Args)
		schema = string(b)
	}
	d := &scriptDraft{sourceVersion: s.SourceVersion, name: ui.NewSignal(m.Name), aliases: ui.NewSignal(strings.Join(cmd.Aliases, ", ")), kind: ui.NewSignal(cmd.Kind), symbol: ui.NewSignal(symbol), source: ui.NewSignal(s.Code), schema: ui.NewSignal(schema), cli: ui.NewSignal(slices.Contains(cmd.Expose, command.CLI)), permissions: map[string]*ui.Signal[bool]{}}
	for _, cap := range scriptCapabilities {
		d.permissions[cap] = ui.NewSignal(slices.Contains(m.PermissionNames(), cap))
	}
	return d
}

func (v extView) reloadScript() {
	d := v.draft.script
	if d.sourceVersion != v.s.SourceVersion {
		d.sourceVersion = v.s.SourceVersion
		if d.source.Peek() == d.sourceAtLoad {
			d.source.Set(v.s.Code)
			v.draft.warning.Set("")
			v.draft.tab.Set(0)
		} else {
			v.draft.warning.Set("ext.draftChanged")
		}
		d.sourceAtLoad = ""
	}
}

func (v extView) editor() {
	d := v.draft.script
	v.tabs("Lua", "ext.details", "ext.permissions", "ext.externalEdit", "script.args")

	ui.Dynamic(func() {
		switch v.draft.tab.Get() {
		case 0:
			if v.s.Plugin.Revision == "" {
				v.note(v.t("guide.lua.2") + " " + v.t("guide.lua.3"))
			}
			v.codeArea("main.lua", d.source, false)
		case 4:
			m, ok := d.manifest(v.s.Plugin.Manifest)
			if !ok {
				v.note(v.t("ext.invalid"))
				return
			}
			v.trialFields(m.Commands[0])
		case 1:
			v.scroll("script-details", 252, func() {
				v.note(v.t("filter.luaHint"))
				renderUIKitLabeledTextField(v.c, v.uk, d.name, v.t("lib.name"), "Lua")
				renderUIKitLabeledTextField(v.c, v.uk, d.aliases, v.t("lib.aliases"), "demo, lua")
				v.row(func() {
					v.selectValue(d.kind, v.t("ext.kind"), []string{command.Action, command.View, command.Query}, nil)
					icons := []string{"command", "text", "copy", "search", "file", "apps", "settings"}
					keys := make([]string, len(icons))
					for k, i := range icons {
						keys[k] = "symbol:" + i
					}
					v.selectValue(d.symbol, v.t("ext.symbol"), keys, icons)
				})
				v.uk.form().Label(v.c, v.t("ext.schema"))
				v.uk.inputs().TextArea(v.c, d.schema, v.t("ext.schema")).Placeholder(`[{"name":"text","type":"text"}]`).Style(style.Width(style.Percent(100)), style.Height(74))
				renderThemedCheckbox(v.c, d.cli, v.t("ext.expose"))
			})
		case 3:
			v.note(v.t("ext.externalHint"))
			v.row(func() {
				v.button("script-export", v.t("ext.saveCopy"), func() {
					v.l.saveFile(v.t("ext.saveCopy"), "command.lua", func(path string) {
						if v.l.extensionDraft == v.draft {
							v.send(appcore.ExtensionAction{Op: "export_source", Code: d.source.Peek(), Path: path})
						}
					})
				})
				v.button("script-reread", v.t("ext.reload"), func() {
					v.l.pickFile(v.t("ext.reload"), func(path string) {
						if v.l.extensionDraft == v.draft {
							d.sourceAtLoad = d.source.Peek()
							v.send(appcore.ExtensionAction{Op: "load_source", Path: path})
						}
					})
				})
			})
		case 2:
			v.scroll("script-permissions", 252, func() {
				v.note(v.t("ext.trust"))
				for _, cap := range scriptCapabilities {
					renderThemedCheckbox(v.c, d.permissions[cap], cap)
				}
			})
		}
	})
}

func (d *scriptDraft) manifest(m extension.Manifest) (extension.Manifest, bool) {
	m.Name = strings.TrimSpace(d.name.Peek())
	cmd := m.Commands[0]
	cmd.Title = m.Name
	cmd.Aliases = aliases(d.aliases.Peek())
	if len(cmd.Keywords) == 0 || slices.Equal(cmd.Keywords, m.Commands[0].Aliases) {
		cmd.Keywords = slices.Clone(cmd.Aliases)
	}
	cmd.Icon = d.symbol.Peek()
	cmd.Kind = d.kind.Peek()
	cmd.Expose = []string{command.UI}
	if d.cli.Peek() {
		cmd.Expose = append(cmd.Expose, command.CLI)
	}
	schema := strings.TrimSpace(d.schema.Peek())
	if schema == "" {
		schema = "[]"
	}
	var args []command.Arg
	dec := json.NewDecoder(strings.NewReader(schema))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(schema)) || dec.Decode(&args) != nil || command.ValidateSchema(args) != nil || m.Name == "" {
		return m, false
	}
	cmd.Args = args
	m.Commands = []extension.Command{cmd}
	old := m.Permissions
	m.Permissions = nil
	for _, p := range old {
		if d.permissions[p.Capability] == nil {
			m.Permissions = append(m.Permissions, p)
		}
	}
	for _, cap := range scriptCapabilities {
		if !d.permissions[cap].Peek() {
			continue
		}
		if n := slices.IndexFunc(old, func(p extension.Permission) bool { return p.Capability == cap }); n >= 0 {
			m.Permissions = append(m.Permissions, old[n])
			continue
		}
		scope := ""
		if cap == "fs.read" || cap == "open.file" || cap == "search.files" || cap == "search.content" {
			scope = "selected_directory"
		}
		m.Permissions = append(m.Permissions, extension.Permission{Capability: cap, Scope: scope, Reason: m.Name + " · " + cap})
	}
	return m, m.Validate() == nil
}

func (v extView) sendScript(op string) {
	d := v.draft.script
	m, ok := d.manifest(v.s.Plugin.Manifest)
	if !ok {
		v.draft.warning.Set("ext.invalid")
		return
	}
	a := appcore.ExtensionAction{Op: op, Code: d.source.Peek(), Manifest: m}
	if op == "test" {
		args, ok := v.testArguments(m.Commands[0])
		if !ok {
			v.draft.tab.Set(4)
			return
		}
		a.Args = args
	}
	v.send(a)
}
