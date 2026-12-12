package mygoui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// renderModals renders Manual App Add/Edit and Category Manager dialogs using authentic uikit controls.
func (l *LauncherUI) renderModals(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	if vm.Modal == appcore.ModalNone {
		return
	}
	openSig := ui.NewSignal(true)
	first := true
	ui.Watch(openSig.Get, func(open, _ bool) {
		if first {
			first = false
			return
		}
		if !open {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
		}
	})

	switch vm.Modal {
	case appcore.ModalAddApp, appcore.ModalEditApp:
		title := loc.T("modal.manual_app.add")
		if vm.Modal == appcore.ModalEditApp {
			title = loc.T("modal.manual_app.edit")
		}
		kit.DialogWithClose(c, openSig, controls.DialogOptions{
			Title: title,
		}, loc.T("nav.close"), func() {
			l.renderManualAppForm(c, uk, kit, sem, loc, vm)
		})

	case appcore.ModalManageCategories:
		kit.DialogWithClose(c, openSig, controls.DialogOptions{
			Title: loc.T("launchpad.manage_categories"),
		}, loc.T("nav.close"), func() {
			l.renderCategoryManager(c, uk, kit, sem, loc, vm)
		})
	}
	_ = mat
}

func (l *LauncherUI) renderManualAppForm(c *ui.Context, uk uikit.Kit, kit controls.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		kit.Field(c, l.appFormName, controls.FieldOptions{
			Label:       loc.T("modal.manual_app.name"),
			Placeholder: "Visual Studio Code",
		})
		kit.Field(c, l.appFormAlias, controls.FieldOptions{
			Label:       loc.T("modal.manual_app.alias"),
			Placeholder: "code, vscode",
		})

		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.End), style.Gap(8)).Children(func() {
			ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				kit.Field(c, l.appFormPath, controls.FieldOptions{
					Label:       loc.T("modal.manual_app.path"),
					Placeholder: `/usr/bin/app or C:\Tools\app.exe`,
				})
			})
			renderIconBtn("pick-app-path", svgReveal, loc.T("action.reveal"), 32, palette, sem, false, false, false, func() {
				l.pickFile(loc.T("modal.manual_app.path"), func(p string) {
					l.appFormPath.Set(p)
				})
			})
		})

		kit.Field(c, l.appFormArgs, controls.FieldOptions{
			Label:       loc.T("modal.manual_app.args"),
			Placeholder: "--flag value",
		})
		kit.Field(c, l.appFormCWD, controls.FieldOptions{
			Label:       loc.T("modal.manual_app.cwd"),
			Placeholder: "",
		})

		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(16)).Children(func() {
			uk.Checkbox(c, l.appFormTerminal, loc.T("modal.manual_app.terminal"))
			uk.Checkbox(c, l.appFormPinned, loc.T("action.pin"))
		})

		if len(vm.Categories) > 0 {
			catOpts := []uikit.SelectOption{{Value: "", Label: loc.T("launchpad.category.all")}}
			for _, cat := range vm.Categories {
				catOpts = append(catOpts, uikit.SelectOption{Value: cat.ID, Label: cat.Name})
			}
			uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true}).Children(func() {
				uk.SettingsFieldLabel(c, loc.T("modal.manual_app.category"), "", "")
				ui.Box().Style(style.Width(190)).Children(func() {
					uk.Select(c, l.appFormCategory, loc.T("modal.manual_app.category"), catOpts, false)
				})
			})
		}

		ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(8, 0, 0, 0)).Children(func() {
			uk.Button(c, uikit.ButtonOptions{Label: loc.T("modal.cancel")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
			})
			uk.Button(c, uikit.ButtonOptions{Label: loc.T("modal.save"), Primary: true}).OnClick(func() {
				name := strings.TrimSpace(l.appFormName.Peek())
				pathVal := strings.TrimSpace(l.appFormPath.Peek())
				if name == "" || pathVal == "" {
					return
				}
				var aliases []string
				for _, a := range strings.Split(l.appFormAlias.Peek(), ",") {
					if a = strings.TrimSpace(a); a != "" {
						aliases = append(aliases, a)
					}
				}
				args := strings.Fields(strings.TrimSpace(l.appFormArgs.Peek()))
				input := &appcore.ManualAppInput{
					AppID:       l.appFormEditID.Peek(),
					DisplayName: name,
					Alias:       strings.Join(aliases, ", "),
					Aliases:     aliases,
					LaunchTarget: model.LaunchTarget{
						Kind: model.LaunchTargetExecutable,
						Executable: &model.ExecutableRef{
							Path:             pathVal,
							Args:             args,
							CWD:              strings.TrimSpace(l.appFormCWD.Peek()),
							RequiresTerminal: l.appFormTerminal.Peek(),
						},
					},
					Category: l.appFormCategory.Peek(),
					Pinned:   l.appFormPinned.Peek(),
				}
				actType := appcore.ActionAddManualApp
				if vm.Modal == appcore.ModalEditApp {
					actType = appcore.ActionUpdateManualApp
				}
				l.core.Dispatch(appcore.Action{Type: actType, ManualApp: input})
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
			})
		})
	})
}

func (l *LauncherUI) renderCategoryManager(c *ui.Context, uk uikit.Kit, kit controls.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.End), style.Gap(8)).Children(func() {
			ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				kit.Field(c, l.catNewName, controls.FieldOptions{
					Label:       loc.T("launchpad.manage_categories"),
					Placeholder: "Dev / Design / Media",
				})
			})
			renderIconBtn("cat-add-btn", svgAdd, loc.T("launchpad.add_app"), 32, palette, sem, true, false, false, func() {
				n := strings.TrimSpace(l.catNewName.Peek())
				if n == "" {
					return
				}
				l.catNewName.Set("")
				l.core.Dispatch(appcore.Action{Type: appcore.ActionAddCategory, Name: n})
			})
		})

		for _, cat := range vm.Categories {
			cat := cat
			ui.Row().Style(
				style.Width(style.Percent(100)),
				style.Padding(6, 10),
				style.Radius(8),
				style.Background(sem.SurfaceAlt),
				style.Align(style.Center),
				style.Gap(8),
			).Children(func() {
				ui.Text(cat.Name).Style(style.Grow(1), style.TextColor(palette.Text), style.FontSize(13))
				renderIconBtn("cat-del-"+cat.ID, svgTrash, loc.T("action.delete"), 26, palette, sem, false, true, false, func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteCategory, CategoryID: cat.ID})
				})
			})
		}
	})
}
