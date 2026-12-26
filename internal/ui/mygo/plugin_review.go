package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"slices"
)

// Package selection and the confirmation buttons always belong to the host.
func (v extView) packageButtons() { v.row(v.packageActions) }
func (v extView) packageActions() {
	for _, kind := range []string{"archive", "directory", "development"} {
		label := v.t("ext." + kind)
		v.button("ext-"+kind, label, func() {
			pick := v.l.pickDirectory
			if kind == "archive" {
				pick = v.l.pickFile
			}
			pick(label, func(path string) {
				if path != "" && v.draft == v.l.extensionDraft {
					v.send(appcore.ExtensionAction{Op: "inspect", Path: path, Development: kind == "development"})
				}
			})
		})
	}
}
func (v extView) review() {
	i := v.s.Plugin
	m := i.Manifest
	if i.Previous != nil {
		v.note(i.Previous.Manifest.Name + "  ·  " + i.Previous.Manifest.Version + "  →  " + m.Version)
	}
	v.note(m.ID + "  ·  " + m.License)
	v.note(i.Source)
	if i.Dev {
		v.note(v.t("ext.devWarning"))
	}
	v.filterChanges(m)
	if len(m.Permissions) == 0 {
		v.note(v.t("ext.noPermissions"))
	} else {

		for _, p := range m.Permissions {
			name := p.Capability
			if p.Scope != "" {
				name += "  ·  " + p.Scope
			}
			color := v.palette.Text
			switch p.Capability {
			case "project.open", "fs.image_copy", "fs.rename", "clipboard.read", "open.app", "open.file", "process.run", "mcp.expose", "fs.read", "search.content":
				color = v.palette.Accent
				name = v.t("ext.risk") + "  ·  " + name
			}
			if i.Previous != nil && !slices.ContainsFunc(i.Previous.Manifest.Permissions, func(q extension.Permission) bool { return q.Capability == p.Capability && q.Scope == p.Scope }) {
				name = v.t("ext.newPermission") + "  ·  " + name
				color = v.palette.Accent
			}
			ui.Text(name).Style(style.TextColor(color), style.FontWeight(style.Weight(600)))
			v.note("“" + p.Reason + "”")
		}
	}
	v.note(v.t("ext.reviewWarning"))
	ui.Text("SHA-256  "+i.Digest).Selectable().Style(style.Width(style.Percent(100)), style.BreakAll(true), style.TextColor(v.palette.TextMuted), style.FontSize(max(12, v.palette.FontSize-2)))
}
func (v extView) reviewActions() {
	label := v.t("ext.install")
	if v.s.Plugin.Previous != nil {
		label = v.t("ext.replace")
	}
	v.row(func() {
		v.button("view-source", v.t("ext.source"), func() { v.op("source") })
		ui.Box().Style(style.Grow(1))
		v.button("decline", v.t("modal.cancel"), func() { v.op("back") })
		v.primary("install", label, func() { v.op("accept_package") })
	})
}
