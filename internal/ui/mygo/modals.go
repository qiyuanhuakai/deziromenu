package mygoui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (l *LauncherUI) loadAppModalForm(vm appcore.ViewModel) {
	if vm.Modal == appcore.ModalEditApp && vm.EditingApp != nil {
		entry := vm.EditingApp
		l.appFormEditID.Set(entry.AppID)
		l.appFormName.Set(entry.DisplayName)
		l.appFormKind.Set(string(entry.LaunchTarget.Kind))
		switch entry.LaunchTarget.Kind {
		case model.LaunchTargetExecutable:
			if entry.LaunchTarget.Executable != nil {
				l.appFormPath.Set(entry.LaunchTarget.Executable.Path)
				l.appFormArgs.Set(strings.Join(entry.LaunchTarget.Executable.Args, "\n"))
				l.appFormCWD.Set(entry.LaunchTarget.Executable.CWD)
				l.appFormTerminal.Set(entry.LaunchTarget.Executable.RequiresTerminal)
			}
		case model.LaunchTargetShortcut:
			if entry.LaunchTarget.Shortcut != nil {
				l.appFormPath.Set(entry.LaunchTarget.Shortcut.Path)
				l.appFormArgs.Set(strings.Join(entry.LaunchTarget.Shortcut.Args, "\n"))
				l.appFormCWD.Set(entry.LaunchTarget.Shortcut.CWD)
				l.appFormTerminal.Set(false)
			}
		case model.LaunchTargetSystemApp:
			if entry.LaunchTarget.SystemApp != nil {
				l.appFormPath.Set(entry.LaunchTarget.SystemApp.PlatformID)
			}
			l.appFormArgs.Set("")
			l.appFormCWD.Set("")
			l.appFormTerminal.Set(false)
		}
		if vm.EditingAppOverride != nil {
			l.appFormAlias.Set(vm.EditingAppOverride.Alias)
			l.appFormCategory.Set(vm.EditingAppOverride.Category)
			l.appFormPinned.Set(vm.EditingAppOverride.Pinned)
		} else {
			l.appFormAlias.Set("")
			l.appFormCategory.Set("")
			l.appFormPinned.Set(false)
		}
		return
	}
	l.appFormEditID.Set("")
	l.appFormName.Set("")
	l.appFormAlias.Set("")
	l.appFormKind.Set(string(model.LaunchTargetExecutable))
	l.appFormPath.Set("")
	l.appFormArgs.Set("")
	l.appFormCWD.Set("")
	l.appFormTerminal.Set(false)
	l.appFormCategory.Set("")
	l.appFormPinned.Set(false)
}

func (l *LauncherUI) renderModals(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	if vm.Modal == appcore.ModalNone {
		return
	}
	open := ui.NewSignal(true)
	openFirst := true
	ui.Watch(open.Get, func(isOpen, _ bool) {
		if openFirst {
			openFirst = false
			return
		}
		if !isOpen {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
		}
	})

	switch vm.Modal {
	case appcore.ModalAddApp, appcore.ModalEditApp:
		title := loc.T("modal.manual_app.add")
		if vm.Modal == appcore.ModalEditApp {
			title = loc.T("modal.manual_app.edit")
		}
		kit.DialogWithClose(c, open, controls.DialogOptions{Title: title}, loc.T("nav.close"), func() {
			l.renderManualAppForm(c, kit, mat, sem, loc, vm, open)
		})

	case appcore.ModalHiddenApps:
		kit.DialogWithClose(c, open, controls.DialogOptions{Title: loc.T("settings.history.restore_hidden")}, loc.T("nav.close"), func() {
			l.renderHiddenAppsModal(c, kit, mat, sem, loc, vm)
		})

	case appcore.ModalManageCategories:
		kit.DialogWithClose(c, open, controls.DialogOptions{Title: loc.T("launchpad.manage_categories")}, loc.T("nav.close"), func() {
			l.renderCategoriesModal(c, kit, mat, sem, loc, vm)
		})

	case appcore.ModalContentSetup:
		kit.DialogWithClose(c, open, controls.DialogOptions{Title: loc.T("search.content.unconfigured.cta")}, loc.T("nav.close"), func() {
			l.renderContentSetupModal(c, kit, mat, sem, loc, vm, open)
		})
	}
}

func (l *LauncherUI) renderManualAppForm(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel, open *ui.Signal[bool]) {
	palette := kit.Theme(c)
	kind := model.LaunchTargetKind(l.appFormKind.Get())
	isEdit := vm.Modal == appcore.ModalEditApp

	ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(420)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			kit.Field(c, l.appFormName, controls.FieldOptions{Label: loc.T("modal.manual_app.name")})
			kit.Field(c, l.appFormAlias, controls.FieldOptions{Label: loc.T("modal.manual_app.alias")})

			ui.Row().Style(style.Gap(6)).Children(func() {
				for _, k := range []model.LaunchTargetKind{
					model.LaunchTargetExecutable,
					model.LaunchTargetShortcut,
					model.LaunchTargetSystemApp,
				} {
					k := k
					l.renderChipButton(c, kit, palette, sem, mat, "appk-"+string(k), string(k), kind == k, func() {
						l.appFormKind.Set(string(k))
					})
				}
			})

			ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Gap(6)).Children(func() {
				ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					kit.Field(c, l.appFormPath, controls.FieldOptions{Label: loc.T("modal.manual_app.path")})
				})
				if l.hooks.PickFile != nil && kind != model.LaunchTargetSystemApp {
					kit.Button(c, controls.ButtonOptions{Label: "…"}).OnClick(func() {
						l.runWithNativeDialog(func() {
							if p, ok := l.hooks.PickFile(loc.T("modal.manual_app.path")); ok && p != "" {
								l.postUI(func() {
									l.appFormPath.Set(p)
									if strings.TrimSpace(l.appFormName.Peek()) == "" {
										l.appFormName.Set(shortBase(p))
									}
								})
							}
						})
					})
				}
			})

			if kind != model.LaunchTargetSystemApp {
				ui.Text(loc.T("modal.manual_app.args")).Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.Wrap(true))
				kit.TextArea(c, l.appFormArgs, controls.FieldOptions{
					Label:     loc.T("modal.manual_app.args"),
					Monospace: true,
				}).Style(style.Width(style.Fill), style.Height(64))

				kit.Field(c, l.appFormCWD, controls.FieldOptions{Label: loc.T("modal.manual_app.cwd")})
			}

			if kind == model.LaunchTargetExecutable {
				kit.Checkbox(c, l.appFormTerminal, controls.CheckboxOptions{Label: loc.T("modal.manual_app.terminal")})
			}

			if len(vm.Categories) > 0 {
				ui.Text(loc.T("modal.manual_app.category")).Style(style.TextColor(palette.TextMuted), style.FontSize(12))
				ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
					curCat := l.appFormCategory.Get()
					l.renderChipButton(c, kit, palette, sem, mat, "fcat-none", loc.T("launchpad.category.uncat"), curCat == "", func() {
						l.appFormCategory.Set("")
					})
					for _, cat := range vm.Categories {
						cat := cat
						l.renderChipButton(c, kit, palette, sem, mat, "fcat-"+cat.ID, cat.Name, curCat == cat.ID, func() {
							l.appFormCategory.Set(cat.ID)
						})
					}
				})
			}

			kit.Checkbox(c, l.appFormPinned, controls.CheckboxOptions{Label: loc.T("action.pin")})
		})
	})

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		kit.Button(c, controls.ButtonOptions{Label: loc.T("modal.cancel")}).OnClick(func() { open.Set(false) })
		kit.Button(c, controls.ButtonOptions{Label: loc.T("modal.save"), Primary: true}).OnClick(func() {
			rawArgs := strings.Split(l.appFormArgs.Peek(), "\n")
			var argv []string
			for _, a := range rawArgs {
				if a != "" {
					argv = append(argv, strings.TrimRight(a, "\r"))
				}
			}
			targetPath := strings.TrimSpace(l.appFormPath.Peek())
			cwd := strings.TrimSpace(l.appFormCWD.Peek())
			var lt model.LaunchTarget
			switch model.LaunchTargetKind(l.appFormKind.Peek()) {
			case model.LaunchTargetSystemApp:
				lt = model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: targetPath}}
			case model.LaunchTargetShortcut:
				lt = model.LaunchTarget{Kind: model.LaunchTargetShortcut, Shortcut: &model.ShortcutRef{Path: targetPath, Args: argv, CWD: cwd}}
			default:
				lt = model.LaunchTarget{
					Kind: model.LaunchTargetExecutable,
					Executable: &model.ExecutableRef{
						Path: targetPath, Args: argv, CWD: cwd, RequiresTerminal: l.appFormTerminal.Peek(),
					},
				}
			}
			input := &appcore.ManualAppInput{
				AppID:            l.appFormEditID.Peek(),
				DisplayName:      strings.TrimSpace(l.appFormName.Peek()),
				Alias:            strings.TrimSpace(l.appFormAlias.Peek()),
				LaunchTarget:     lt,
				Category:         l.appFormCategory.Peek(),
				Pinned:           l.appFormPinned.Peek(),
				CustomLaunchSpec: true,
			}
			actType := appcore.ActionAddManualApp
			if isEdit {
				actType = appcore.ActionUpdateManualApp
			}
			l.core.Dispatch(appcore.Action{Type: actType, ManualApp: input})
			open.Set(false)
		})
	})
}

func (l *LauncherUI) renderHiddenAppsModal(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	if len(vm.HiddenApps) == 0 {
		ui.Text(loc.T("launchpad.empty")).Style(style.TextColor(palette.TextMuted))
		return
	}
	ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(300)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			for _, app := range vm.HiddenApps {
				app := app
				ui.Row().Key("hid-"+app.Entry.AppID).
					Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(sem.SurfaceAlt), style.Align(style.Center), style.Gap(8)).
					Children(func() {
						ui.Text(app.Entry.DisplayName).Style(style.TextColor(palette.Text), style.Grow(1))
						kit.WithCompactControls().Button(c, controls.ButtonOptions{Label: loc.T("action.restore")}).OnClick(func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionRestoreApp, AppID: app.Entry.AppID})
						})
					})
			}
		})
	})
	_ = mat
}

func (l *LauncherUI) renderCategoriesModal(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Gap(6)).Children(func() {
		ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			kit.Field(c, l.catNewName, controls.FieldOptions{Label: loc.T("modal.manual_app.category")})
		})
		kit.Button(c, controls.ButtonOptions{Label: loc.T("modal.save"), Primary: true}).OnClick(func() {
			name := strings.TrimSpace(l.catNewName.Peek())
			if name != "" {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionAddCategory, Name: name})
				l.catNewName.Set("")
			}
		})
	})

	ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(260)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			for _, cat := range vm.Categories {
				cat := cat
				ui.Row().Key("mcat-"+cat.ID).
					Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(sem.SurfaceAlt), style.Align(style.Center), style.Gap(8)).
					Children(func() {
						ui.Text(cat.Name).Style(style.TextColor(palette.Text), style.Grow(1))
						kit.WithCompactControls().Button(c, controls.ButtonOptions{Label: loc.T("action.delete_manual")}).OnClick(func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteCategory, CategoryID: cat.ID})
						})
					})
			}
		})
	})
	_ = mat
}

func (l *LauncherUI) renderContentSetupModal(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel, open *ui.Signal[bool]) {
	palette := kit.Theme(c)
	ui.Text(loc.T("search.content.unconfigured.desc")).Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))

	if l.hooks.PickDirectory != nil {
		kit.Button(c, controls.ButtonOptions{Label: "+ " + loc.T("settings.indexing.add_source"), Primary: true}).OnClick(func() {
			l.runWithNativeDialog(func() {
				if dir, ok := l.hooks.PickDirectory(loc.T("settings.indexing.add_source")); ok && dir != "" {
					np := model.NamePolicy{Enabled: true}
					cp := model.DefaultContentPolicy()
					cp.Enabled = true
					l.core.Dispatch(appcore.Action{
						Type:          appcore.ActionAddSource,
						NativeRoot:    dir,
						DisplayName:   shortBase(dir),
						NamePolicy:    &np,
						ContentPolicy: &cp,
					})
				}
			})
		})
	}

	if len(vm.Sources) > 0 {
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(260)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				for _, src := range vm.Sources {
					src := src
					ui.Row().Key("cs-"+src.SourceID).
						Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(sem.SurfaceAlt), style.Align(style.Center), style.Gap(8)).
						Children(func() {
							ui.Text(fmt.Sprintf("%s (%s)", shortBase(src.NativeRoot), src.NativeRoot)).Style(style.TextColor(palette.Text), style.FontSize(12), style.Grow(1))
							kit.WithCompactControls().Button(c, controls.ButtonOptions{
								Label:   loc.T("settings.indexing.content_toggle"),
								Primary: !src.ContentPolicy.Enabled,
							}).OnClick(func() {
								cp := src.ContentPolicy
								cp.Enabled = !cp.Enabled
								if cp.Enabled && len(cp.FormatGroups) == 0 {
									cp.FormatGroups = []string{"text", "html", "pdf", "ooxml"}
								}
								l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateSource, SourceID: src.SourceID, ContentPolicy: &cp})
							})
						})
				}
			})
		})
	}

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
		kit.Button(c, controls.ButtonOptions{Label: loc.T("nav.close")}).OnClick(func() { open.Set(false) })
	})
	_ = mat
}
