package mygoui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
)

func pluginDisplayName(i extension.Installed, loc i18n.Localizer) string {
	if key := i.BuiltinKey(); key != "" {
		return loc.T("builtin." + key)
	}
	return i.Manifest.Name
}

func extensionActionLabel(catalog *extension.Catalog, choice appcore.ExtensionItemAction, loc i18n.Localizer) string {
	i, ok := catalog.Find(choice.Plugin)
	if !ok {
		return choice.Title
	}
	title := choice.Title
	if i.BuiltinKey() == "batch-rename" {
		return pluginDisplayName(i, loc)
	}
	if i.BuiltinKey() == "text-preview" {
		if choice.Native {
			return loc.T("builtin.text-preview")
		}
		if strings.HasSuffix(choice.ID, ".filename") {
			title = loc.T("builtin.text-preview.filename")
		}
	}
	return title + "  ·  " + pluginDisplayName(i, loc)
}

func (v extView) filterChanges(m extension.Manifest) {
	if len(m.Filters) > 0 {
		var labels []string
		for _, f := range m.Filters {
			labels = append(labels, f.Title)
		}
		v.note(v.t("filter.adds") + " · " + strings.Join(labels, " / "))
	}
	if len(m.HideFilters) > 0 {
		var labels []string
		for _, key := range m.HideFilters {
			labels = append(labels, filterLabel(key, v.loc))
		}
		v.note(v.t("filter.hides") + " · " + strings.Join(labels, " / "))
	}
}

// SettingsSectionCard normally separates SettingsField rows. Free-form
// controls and cards need their own space, including when labels wrap.
func settingsStack(children func()) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(children)
}

func (l *LauncherUI) openPluginSettings() {
	l.settingsTab.Set("plugins")
	l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
}

func (l *LauncherUI) renderSettingsPlugins(c *ui.Context, uk desktopKit, loc i18n.Localizer) {
	p := c.Theme()
	uk.form().Section(c, loc.T("ext.title"), nil, nil, func() {
		settingsStack(func() {
			helperText(p, loc.T("ext.settingsHint"))
			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Width(style.Percent(100))).Children(func() {
				primary(c, loc.T("ext.manageList"), false).Key("plugin-manager").OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "list"}) })
				secondary(c, loc.T("ext.new"), false).Key("plugin-new").OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "new"}) })
				secondary(c, loc.T("guide.title"), false).Key("plugin-guide").OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "guide"}) })
			})
		})
	})
	uk.form().Section(c, loc.T("builtin.title"), nil, nil, func() {
		ui.Dynamic(func() {
			vm := l.vm.Get()
			if vm == nil {
				return
			}
			v := extView{palette: p, l: l, c: c, uk: uk, loc: loc, busy: vm.ExtensionBusy}
			settingsStack(func() { v.builtins(vm.Extensions) })
		})
	})
	uk.form().Section(c, loc.T("ext.installed"), nil, nil, func() {
		ui.Dynamic(func() {
			vm := l.vm.Get()
			if vm == nil || vm.Extensions == nil || len(vm.Extensions.Items) == 0 {
				helperText(p, loc.T("ext.noneInstalled"))
				return
			}
			for _, i := range vm.Extensions.Items {
				state := loc.T("ext.disabled")
				if i.Enabled {
					state = loc.T("ext.enabled")
				}
				l.settingsField(c, uk).Children(func() {
					uk.form().FieldLabel(c, pluginDisplayName(i, loc), "", i.Manifest.Version+" · "+state)
					secondary(c, loc.T("builtin.manage"), vm.ExtensionBusy).Key("installed-" + i.Manifest.ID).OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "manage", ID: i.Manifest.ID}) })
				})
			}
		})
	})
}
