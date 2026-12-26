package mygoui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
)

func (v extView) builtins(catalog *extension.Catalog) {
	items, err := extension.Builtins()
	if err != nil {
		v.note(v.t("builtin.unavailable"))
		return
	}
	v.note(v.t("builtin.intro"))
	if v.draft == nil {
		v.draft = &extensionDraft{tab: ui.NewSignal(0)}
	}
	v.tabs("builtin.all", "builtin.files", "builtin.text", "builtin.tools")
	icons := map[string]*ui.SVG{
		"calculator": svgCalculator, "text-preview": svgRestoreEye, "batch-rename": svgEdit, "text-tools": svgDocText,
		"date-time": svgClock, "path-convert": svgReveal, "lines": svgTags, "copy-names": svgCopy,
		"markdown-link": svgLinkURI, "colors": svgSwatches, "image-copy": svgPicture, "project-tools": svgCommand,
	}
	ui.Dynamic(func() {
		group := v.draft.tab.Get()
		for _, sample := range items {
			if group != 0 && builtinGroup(sample.Key) != group {
				continue
			}
			v.section(func() {
				ui.Row().Key("builtin-"+sample.Key).Style(style.Width(style.Percent(100)), style.Gap(12), style.Align(style.Center)).Children(func() {
					glyph := icons[sample.Key]
					if glyph == nil {
						glyph = svgCommand
					}
					ui.Icon(glyph).Style(style.Width(20), style.Height(20), style.TextColor(v.palette.Accent), style.Shrink(0))
					installed, exists := catalog.Find(sample.ID)
					same := exists && installed.Digest == sample.Digest
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
						title := v.t("builtin." + sample.Key)
						if same {
							status := "ext.disabled"
							if installed.Enabled {
								status = "ext.enabled"
							}
							title += " · " + v.t(status)
						}
						ui.Text(title).Style(style.FontSize(v.palette.FontSize+1), style.TextColor(v.palette.Text), style.FontWeight(style.Weight(600)))
						v.note(v.t("builtin." + sample.Key + ".detail"))
						if exists && !same {
							v.note(v.t("builtin.changed"))
						}
					})
					ui.Column().Style(style.Shrink(0), style.Gap(6), style.Align(style.End)).Children(func() {
						if exists && !same {
							v.button("existing-"+sample.Key, v.t("builtin.manage"), func() { v.send(appcore.ExtensionAction{Op: "manage", ID: sample.ID}) })
						}
						if same {
							v.button("manage-"+sample.Key, v.t("builtin.manage"), func() { v.send(appcore.ExtensionAction{Op: "manage", ID: sample.ID}) })
						} else {
							v.button("review-"+sample.Key, v.t("builtin.inspect"), func() { v.send(appcore.ExtensionAction{Op: "inspect_builtin", ID: sample.Key}) })
						}
					})
				})
			})
		}
	})
}

func builtinGroup(key string) int {
	switch key {
	case "text-preview", "batch-rename", "copy-names", "image-copy", "project-tools":
		return 1
	case "text-tools", "lines", "markdown-link", "path-convert":
		return 2
	default:
		return 3
	}
}

func (v extView) steps(topic string, first int) {
	for i := first; i <= 3; i++ {
		ui.Row().Key(fmt.Sprintf("step-%d", i)).Style(style.Align(style.Center), style.Gap(12), style.Width(style.Percent(100)), style.Padding(5, 0)).Children(func() {
			ui.Box().Style(style.Width(25), style.Height(25), style.Radius(13), style.Shrink(0), style.Align(style.Center), style.Justify(style.Center), style.Background(v.palette.Accent.Alpha(.12))).Children(func() {
				ui.Text(fmt.Sprint(i)).Style(style.FontSize(13), style.TextColor(v.palette.Accent), style.FontWeight(style.Weight(600)))
			})
			ui.Text(v.t(fmt.Sprintf("guide.%s.%d", topic, i))).Style(style.Grow(1), style.MinWidth(0), style.FontSize(v.palette.FontSize), style.TextColor(v.palette.Text))
		})
	}
}
func (v extView) guide() {
	v.tabs("lib.quicklink", "lib.snippet", "guide.script", "guide.plugin")
	ui.Dynamic(func() {
		tab := v.draft.tab.Get()
		topic := []string{"link", "snippet", "lua", "plugin"}[tab]
		v.steps(topic, 1)
		if topic == "plugin" {
			v.note(v.t("guide.more"))
		}
		v.row(func() {
			switch topic {
			case "link", "snippet":
				label := "tpl.newLink"
				if topic == "snippet" {
					label = "tpl.newSnippet"
				}
				v.primary("guide-create", v.t(label), func() { v.l.libraryOp("new_"+topic, library.Entry{}) })
			case "lua":
				v.primary("guide-lua", v.t("ext.new"), func() { v.op("new") })
			case "plugin":
				v.primary("guide-project", v.t("guide.create"), func() {
					v.l.pickDirectory(v.t("guide.create"), func(path string) {
						if path != "" && v.l.extensionDraft == v.draft {
							v.send(appcore.ExtensionAction{Op: "create_project", Path: path})
						}
					})
				})
				v.button("guide-builtins", v.t("builtin.title"), func() { v.op("builtins") })
			}
		})
	})
}

func (v extView) project() {
	v.uk.inputs().TextField(v.c, ui.NewSignal(v.s.ProjectPath), v.t("guide.created")).ReadOnly(true).Style(style.Width(style.Percent(100)))
	v.steps("plugin", 2)
	v.row(func() {
		v.primary("project-review", v.t("guide.review"), func() { v.op("inspect") })
	})
}

func (f *libraryDraft) emptyExample() bool {
	return f.title.Get() == "" && f.aliases.Get() == "" && f.template.url.Get() == "" && f.template.body.Get() == "" && f.template.args.Get() == ""
}

func (f *libraryDraft) fillExample(loc i18n.Localizer) {
	if !ui.Untrack(f.emptyExample) {
		return
	}
	switch f.kind {
	case library.Quicklink:
		f.title.Set(loc.T("guide.nameLink"))
		f.aliases.Set("wiki")
		f.template.url.Set("https://en.wikipedia.org/w/index.php?search={query}")
	case library.Snippet:
		f.title.Set(loc.T("guide.nameSnippet"))
		f.aliases.Set("hi")
		f.template.body.Set(loc.T("guide.sampleText"))
	}
}

func (f *libraryDraft) example(c *ui.Context, loc i18n.Localizer) {
	p := ui.Untrack(c.Theme)
	topic := "link"
	if f.kind == library.Snippet {
		topic = "snippet"
	}
	ui.Row().Key("template-example").Style(style.Width(style.Percent(100)), style.Background(p.Surface), style.Align(style.Center), style.Radius(10), style.Padding(10, 12), style.Gap(9)).Children(func() {
		ui.Icon(svgGuide).Style(style.TextColor(p.Accent), style.Width(19), style.Height(19), style.Shrink(0))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			code := ui.NewMemo(func() bool { return f.kind == library.Snippet && library.NumberedSnippet(f.template.body.Get()) })
			ui.Dynamic(func() {
				if code.Get() {
					helperText(p, loc.T("tpl.codeHint"))
					helperText(p, loc.T("tpl.codeRun"))
					return
				}
				helperText(p, loc.T("guide."+topic+".2"))
				helperText(p, loc.T("guide."+topic+".3"))
			})
		})
		ui.Dynamic(func() {
			if f.kind == library.Snippet {
				secondary(c, loc.T("tpl.sampleCode"), !f.emptyExample()).Key("snippet-code-example").OnClick(func() {
					if !ui.Untrack(f.emptyExample) {
						return
					}
					f.title.Set(loc.T("tpl.sampleName"))
					f.aliases.Set("fn")
					f.template.body.Set("function ${1:greet}(${2:name}) {\n  return ${3|show,log|}($2)$0\n}")
				})
			}
			secondary(c, loc.T("guide.sample"), !f.emptyExample()).OnClick(func() { f.fillExample(loc) })
		})
	})
}
