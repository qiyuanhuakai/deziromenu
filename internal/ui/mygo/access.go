package mygoui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
)

type accessDraft struct {
	mode, filter, limit *ui.Signal[string]
}

func (v extView) grant(a appcore.AccessChange) {
	v.send(appcore.ExtensionAction{Op: "access_change", Access: a})
}
func (v extView) access(vm appcore.ViewModel) {
	p := vm.Access
	if p == nil || p.ReadOnly {
		v.note(v.t("mcp.unavailable"))
		return
	}
	if vm.Incognito {
		v.note(v.t("mcp.incognito"))
		return
	}
	if v.draft.access == nil {
		v.draft.access = &accessDraft{mode: ui.NewSignal("files"), filter: ui.NewSignal(""), limit: ui.NewSignal(strconv.Itoa(p.Limit))}
	}
	d := v.draft.access
	if p.Paused {
		v.note(v.t("mcp.paused"))
	} else {
		v.note(v.t("mcp.intro"))
	}
	ui.Dynamic(func() {
		tab := v.draft.tab.Get()
		v.row(func() {
			for i, label := range []string{"mcp.scope", "mcp.menu", "mcp.grants"} {
				f := v.button
				if i == tab {
					f = v.primary
				}
				f(label, v.t(label), func() { v.draft.tab.Set(i) })
			}
		})
		switch tab {
		case 0:
			v.note(v.t("mcp.directory"))
			v.picker(v.draft.path, true)
			v.row(func() {
				v.selectValue(d.mode, v.t("mcp.scope"), []string{"files", "content", "both"}, []string{v.t("mcp.files"), v.t("mcp.content"), v.t("mcp.both")})
				v.primary("grant-root", v.t("mcp.allow"), func() {
					mode := d.mode.Peek()
					v.grant(appcore.AccessChange{Op: "root", Path: v.draft.path.Peek(), Files: mode == "files" || mode == "both", Content: mode == "content" || mode == "both"})
				})
			})
			v.row(func() {
				v.uk.SettingsLabel(v.c, v.t("mcp.limit"))
				v.uk.TextField(v.c, d.limit, "1–50").Style(style.Width(78))
				v.button("save-limit", v.t("modal.save"), func() {
					n, e := strconv.Atoi(d.limit.Peek())
					if e != nil || n < 1 || n > 50 {
						v.draft.warning.Set("ext.invalid")
						return
					}
					v.draft.warning.Set("")
					v.grant(appcore.AccessChange{Op: "limit", Limit: n})
				})
			})
			v.accessToggle("apps", "mcp.apps", p.Apps)
			if len(p.Roots) > 0 {
				v.accessToggle("start", "mcp.start", p.AllowStart)
			}
		case 1:
			v.note(v.t("mcp.items"))
			v.uk.TextField(v.c, d.filter, v.t("sel.filter")).Style(style.Width(style.Percent(100)))
			ui.Dynamic(func() {
				q := strings.ToLower(strings.TrimSpace(d.filter.Get()))
				var found []appcore.AccessChoice
				for _, choice := range v.s.AccessChoices {
					if strings.Contains(strings.ToLower(choice.Title+" "+choice.Item.ID), q) {
						found = append(found, choice)
					}
					if len(found) > 25 {
						break
					}
				}
				if len(found) > 25 {
					v.note(v.t("ext.more"))
				}
				v.scroll("mcp-results", 230, func() {
					for _, choice := range found[:min(len(found), 25)] {
						i := choice.Item
						current, granted := p.Issue(i.ID, i.Revision, i.Category)
						detail := v.t("mcp."+i.Category) + " · " + i.ID
						v.accessRow(i.ID, choice.Title, detail, func() {
							if granted {
								v.button("remove", v.t("mcp.remove"), func() { v.grant(appcore.AccessChange{Op: "remove_item", ID: i.ID}) })
							}
							if !granted || current.Execute {
								v.button("list", v.t("mcp.list"), func() { v.grant(appcore.AccessChange{Op: "item", ID: i.ID, Revision: i.Revision}) })
							}
							if i.Category == mcppolicy.Commands && !current.Execute {
								v.button("run", v.t("mcp.run"), func() { v.grant(appcore.AccessChange{Op: "item", ID: i.ID, Revision: i.Revision, Execute: true}) })
							}
						})
					}
				})
			})
		case 2:
			if len(p.Roots) == 0 && len(p.Items) == 0 && !p.Apps {
				v.note(v.t("ext.none"))
			}
			v.scroll("mcp-grants", 231, func() {
				if p.Apps {
					v.accessToggle("apps", "mcp.apps", true)
				}
				for _, r := range p.Roots {
					kind := "mcp.both"
					if !r.Content {
						kind = "mcp.files"
					} else if !r.Files {
						kind = "mcp.content"
					}
					v.accessRow(r.ID, r.Scope.Root, v.t(kind), func() {
						v.button("remove", v.t("mcp.remove"), func() { v.grant(appcore.AccessChange{Op: "remove_root", ID: r.ID}) })
					})
				}
				for _, i := range p.Items {
					title := v.t("mcp.stale")
					for _, choice := range v.s.AccessChoices {
						if choice.Item.ID == i.ID && choice.Item.Revision == i.Revision {
							title = choice.Title
							break
						}
					}
					kind := "mcp.list"
					if i.Execute {
						kind = "mcp.run"
					}
					v.accessRow(i.ID, title, v.t(kind)+" · "+i.ID, func() {
						v.button("remove", v.t("mcp.remove"), func() { v.grant(appcore.AccessChange{Op: "remove_item", ID: i.ID}) })
					})
				}
			})
		}
		v.row(func() {
			if p.Active() || p.Paused {
				key := "mcp.pause"
				if p.Paused {
					key = "mcp.resume"
				}
				v.button("pause", v.t(key), func() { v.grant(appcore.AccessChange{Op: "pause", Enabled: !p.Paused}) })
				v.button("clear-access", v.t("mcp.clear"), func() { v.grant(appcore.AccessChange{Op: "clear"}) })
			}
		})
	})
}
func (v extView) accessToggle(op, key string, on bool) {
	label := "lib.enable"
	if on {
		label = "lib.disable"
	}
	v.accessRow("access-"+op, v.t(key), "", func() {
		v.button("toggle-"+op, v.t(label), func() { v.grant(appcore.AccessChange{Op: op, Enabled: !on}) })
	})
}
func (v extView) accessRow(id, title, detail string, actions func()) {
	ui.Row().Key("row-"+id).Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(title).Tooltip(fmt.Sprintf("%s %s", title, detail)).Style(style.MaxLines(1), style.Ellipsis("…"), style.FontWeight(style.Weight(600)))
			if detail != "" {
				v.note(detail)
			}
		})
		actions()
	})
}
