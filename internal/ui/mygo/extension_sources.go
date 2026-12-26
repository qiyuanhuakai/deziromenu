package mygoui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
)

type projectDraft struct {
	files         map[string]*ui.Signal[string]
	names         []string
	file, command *ui.Signal[string]
}

func newProjectDraft(s *appcore.ExtensionSheet) *projectDraft {
	names := s.Sources.Names()
	d := &projectDraft{files: map[string]*ui.Signal[string]{}, names: names, file: ui.NewSignal(names[0]), command: ui.NewSignal("")}
	for _, name := range names {
		d.files[name] = ui.NewSignal(s.Sources.Text(name))
	}
	return d
}
func (d *projectDraft) commands() ([]extension.Command, error) {
	m, e := extension.ParseManifest([]byte(d.files["plugin.toml"].Peek()))
	if e != nil {
		return nil, e
	}
	return slices.DeleteFunc(m.All(), func(c extension.Command) bool { return c.Handler == "" }), nil
}
func (d *projectDraft) selected(cmds []extension.Command) extension.Command {
	for _, cmd := range cmds {
		if cmd.ID == d.command.Peek() {
			return cmd
		}
	}
	return cmds[0]
}

func (v extView) scriptPanel(open *ui.Signal[bool], opt panelOptions) {
	opt.width = 760
	readOnly := v.s.Page == "source"
	current := func() (extView, bool) {
		vm := v.l.vm.Get()
		if vm == nil || vm.ExtensionSheet == nil || vm.ExtensionSheet.ID != v.s.ID {
			return v, false
		}
		next := v
		next.s, next.busy = vm.ExtensionSheet, vm.ExtensionBusy
		return next, true
	}
	opt.footer = func() {
		ui.Dynamic(func() {
			active, ok := current()
			if !ok {
				return
			}
			v.row(func() {
				if active.busy {
					ui.Text(v.t("prv.busy")).Style(style.Grow(1), style.TextColor(v.palette.TextMuted))
					secondary(v.c, v.t("modal.cancel"), false).Key("stop-trial").OnClick(func() { v.op("cancel") })
					return
				}
				if readOnly {
					v.primary("copy-source", v.t("ext.copy"), func() { v.op("copy_source") })
					return
				}
				send := func(op string) {
					if v.draft.composing() || v.l.composing.Load() {
						return
					}
					v.draft.warning.Set("")
					if v.s.Page == "edit" {
						active.sendScript(op)
					} else {
						active.sendProject(op)
					}
				}
				v.button("syntax", v.t("ext.check"), func() { send("check") })
				v.button("test", v.t("ext.test"), func() { send("test") })
				ui.Box().Style(style.Grow(1))
				v.primary("save", v.t("modal.save"), func() { send("save") })
			})
		})
	}
	v.l.dialog(v.c, open, opt, func(backdrop ui.Element) {
		v.backdrop = backdrop
		if readOnly {
			v.note(v.t("ext.sourceHint"))
		}
		if v.s.Page == "edit" {
			// Apply a completed file load once, without remounting the source editor.
			ui.Dynamic(func() {
				if active, ok := current(); ok && !v.draft.composing() {
					active.reloadScript()
				}
			})
			v.editor()
		} else {
			v.sourceFiles(readOnly)
		}
		ui.Dynamic(func() {
			if warning := v.draft.warning.Get(); warning != "" {
				v.note(v.t(warning))
			}
			active, ok := current()
			if !ok {
				return
			}
			if active.s.Error != "" {
				active.showError(active.s.Error)
			}
			if active.s.Note != "" && active.s.Note != "ext.tested" {
				active.note(active.t(active.s.Note))
			}
			if active.s.Trial != nil {
				active.trialSummary()
			}
		})
		if !readOnly {
			v.note(v.t("ext.noGrant"))
		}
	})
}

func (v extView) sourceFiles(readOnly bool) {
	d := v.draft.project
	if !readOnly {
		v.tabs("Lua", "script.args")
	}
	ui.Dynamic(func() {
		if v.draft.tab.Get() == 0 {
			v.row(func() {
				ui.Text(v.t("script.file"))
				v.selectValue(d.file, v.t("script.file"), d.names, nil)
			})
			ui.Dynamic(func() {
				file := d.file.Get()
				v.codeArea(file, d.files[file], readOnly)
			})
			return
		}
		cmds, err := d.commands()
		if err != nil {
			v.note(v.t("ext.invalid"))
			return
		}
		if len(cmds) == 0 {
			v.note(v.t("script.noHandler"))
			return
		}
		d.command.Set(d.selected(cmds).ID)
		var ids, labels []string
		for _, c := range cmds {
			ids = append(ids, c.ID)
			labels = append(labels, c.Title)
		}
		v.row(func() { ui.Text(v.t("script.command")); v.selectValue(d.command, v.t("script.command"), ids, labels) })
		v.note(v.t("script.fake"))
		ui.Dynamic(func() {
			_ = d.command.Get()
			v.trialFields(d.selected(cmds))
		})
	})
}
func (v extView) sendProject(op string) {
	d := v.draft.project
	a := appcore.ExtensionAction{Op: "project_" + op, Files: map[string]string{}}
	for name, value := range d.files {
		a.Files[name] = value.Peek()
	}
	if op == "test" {
		cmds, err := d.commands()
		if err != nil {
			v.draft.warning.Set("ext.invalid")
			return
		}
		if len(cmds) == 0 {
			v.draft.warning.Set("script.noHandler")
			return
		}
		c := d.selected(cmds)
		args, ok := v.testArguments(c)
		if !ok {
			v.draft.tab.Set(1)
			return
		}
		a.ID, a.Args = c.ID, args
	}
	v.send(a)
}

func (d *extensionDraft) bindTrial(c extension.Command) {
	raw, _ := json.Marshal(c.Args)
	key := c.ID + "\n" + string(raw)
	if d.schemaKey == key {
		return
	}
	args := map[string]any{}
	if c.Kind == command.Query && len(c.Args) == 1 && c.Args[0].Name == "query" && c.Icon == "symbol:calculator" {
		args["query"] = "2+3*4"
	}
	if len(c.Args) == 1 && c.Args[0].Name == "text" && c.Args[0].Default == nil && c.Args[0].Type == "text" && !c.Args[0].Sensitive {
		args["text"] = "Hello"
	}
	fields := newExtensionDraft(&appcore.ExtensionSheet{Page: "invoke", Descriptor: command.Descriptor{Args: c.Args}, Args: args})
	d.fields, d.flags, d.values = fields.fields, fields.flags, fields.values
	d.schemaKey = key
}
func (v extView) trialFields(c extension.Command) {
	v.draft.bindTrial(c)
	if len(c.Args) == 0 {
		v.note(v.t("script.empty"))
		return
	}
	v.form()
}
func (v extView) testArguments(c extension.Command) (map[string]any, bool) {
	v.draft.bindTrial(c)
	args, err := v.draft.arguments()
	if err != nil {
		v.draft.warning.Set("ext.invalid")
		return nil, false
	}
	return args, true
}
func (v extView) trialSummary() {
	tr := v.s.Trial
	v.section(func() {
		v.row(func() {
			ui.Text(fmt.Sprintf("%s  ·  %.1f ms", v.t("script.elapsed"), float64(tr.Duration.Microseconds())/1000)).Style(style.FontWeight(style.Weight(600)))
			if v.s.Result.Type != "" {
				v.note(v.t("ext.tested") + "  ·  " + v.s.Result.Type)
			}
		})
		caps := strings.Join(tr.Declared, ", ")
		if caps == "" {
			caps = v.t("ext.none")
		}
		v.note(v.t("script.requests") + "  ·  " + caps)
		if len(tr.Requested) > 0 {
			v.note(v.t("script.denied") + "  ·  " + strings.Join(tr.Requested, ", "))
		}
		o := v.s.Result
		if o.Type != "" {
			parts := []string{o.Title, o.Text}
			for _, row := range o.Items {
				parts = append(parts, strings.TrimSpace(row.Title+"  "+row.Subtitle+"  "+strings.Join(row.Cells, "  ·  ")))
			}
			for _, field := range o.Fields {
				parts = append(parts, field.Name+"  ·  "+field.Title)
			}
			parts = append(parts, o.Names...)
			if out := strings.TrimSpace(strings.Join(parts, "\n")); out != "" {
				v.uk.inputs().TextArea(v.c, ui.NewSignal(out), v.t("ext.tested")).ReadOnly(true).Style(style.Width(style.Percent(100)), style.Height(100))
			}
		}
	})
}
