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
	name, aliases, kind, symbol, source, schema, input *ui.Signal[string]
	cli                                                *ui.Signal[bool]
	permissions                                        map[string]*ui.Signal[bool]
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
	d := &scriptDraft{name: ui.NewSignal(m.Name), aliases: ui.NewSignal(strings.Join(cmd.Aliases, ", ")), kind: ui.NewSignal(cmd.Kind), symbol: ui.NewSignal(symbol), source: ui.NewSignal(s.Code), schema: ui.NewSignal(schema), input: ui.NewSignal("{}"), cli: ui.NewSignal(slices.Contains(cmd.Expose, command.CLI)), permissions: map[string]*ui.Signal[bool]{}}
	for _, cap := range scriptCapabilities {
		d.permissions[cap] = ui.NewSignal(slices.Contains(m.PermissionNames(), cap))
	}
	return d
}

func (v extView) editor() {
	d := v.draft.script
	v.row(func() {
		for tab, key := range []string{"Lua", "ext.details", "ext.permissions"} {
			keyName := key
			if key != "Lua" {
				keyName = v.t(key)
			}
			ui.Dynamic(func() {
				move := func() { v.draft.tab.Set(tab) }
				if tab == v.draft.tab.Get() {
					v.primary("active-"+key, keyName, move)
				} else {
					v.button("switch-"+key, keyName, move)
				}
			})
		}
	})
	ui.Dynamic(func() {
		switch v.draft.tab.Get() {
		case 0:
			v.uk.TextArea(v.c, d.source, "Lua").Style(style.Width(style.Percent(100)), style.Height(178))
			renderUIKitLabeledTextField(v.c, v.uk, d.input, v.t("ext.testArgs"), `{"text":"Hello"}`)
			if v.s.Note == "ext.tested" {
				result := v.s.Result
				label := result.Type + "  ·  " + result.Title
				if result.Text != "" {
					label += "  " + result.Text
				} else if len(result.Items) > 0 {
					label += "  " + result.Items[0].Title
				}
				v.note(label)
			}
		case 1:
			v.scroll("script-details", 252, func() {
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
				v.uk.SettingsLabel(v.c, v.t("ext.schema"))
				v.uk.TextArea(v.c, d.schema, v.t("ext.schema")).Placeholder(`[{"name":"text","type":"text"}]`).Style(style.Width(style.Percent(100)), style.Height(74))
				renderThemedCheckbox(v.c, d.cli, v.t("ext.expose"))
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
	v.note(v.t("ext.noGrant"))
	send := func(op string) {
		v.draft.warning.Set("")
		m := v.s.Plugin.Manifest
		m.Name = strings.TrimSpace(d.name.Peek())
		cmd := m.Commands[0]
		cmd.Title = m.Name
		cmd.Aliases = aliases(d.aliases.Peek())
		cmd.Keywords = slices.Clone(cmd.Aliases)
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
			v.draft.warning.Set("ext.invalid")
			return
		}
		cmd.Args = args
		m.Commands = []extension.Command{cmd}
		m.Permissions = nil
		for _, cap := range scriptCapabilities {
			if !d.permissions[cap].Peek() {
				continue
			}
			scope := ""
			if cap == "fs.read" || cap == "open.file" || cap == "search.files" || cap == "search.content" {
				scope = "selected_directory"
			}
			m.Permissions = append(m.Permissions, extension.Permission{Capability: cap, Scope: scope, Reason: m.Name + " · " + cap})
		}
		a := appcore.ExtensionAction{Op: op, Code: d.source.Peek(), Manifest: m}
		if op == "test" {
			value := strings.TrimSpace(d.input.Peek())
			if value != "" && json.Unmarshal([]byte(value), &a.Args) != nil {
				v.draft.warning.Set("ext.invalid")
				return
			}
			v.draft.tab.Set(0)
		}
		if m.Validate() != nil {
			v.draft.warning.Set("ext.invalid")
			return
		}
		v.send(a)
	}
	v.row(func() {
		v.button("syntax", v.t("ext.check"), func() { send("check") })
		v.button("test", v.t("ext.test"), func() { send("test") })
		ui.Box().Style(style.Grow(1))
		v.primary("save", v.t("modal.save"), func() { send("save") })
	})
}
