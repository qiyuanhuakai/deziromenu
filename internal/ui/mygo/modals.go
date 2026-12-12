package mygoui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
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
	// Reset for Add Manual App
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

func (l *LauncherUI) renderModals(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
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
		title := "手动添加应用"
		if vm.Modal == appcore.ModalEditApp {
			title = "编辑应用入口"
		}
		kit.DialogWithClose(c, open, controls.DialogOptions{Title: title}, "关闭", func() {
			l.renderManualAppForm(c, kit, tokens, sem, vm, open)
		})

	case appcore.ModalHiddenApps:
		kit.DialogWithClose(c, open, controls.DialogOptions{Title: "已隐藏的系统应用"}, "关闭", func() {
			l.renderHiddenAppsModal(c, kit, tokens, sem, vm)
		})

	case appcore.ModalManageCategories:
		kit.DialogWithClose(c, open, controls.DialogOptions{Title: "管理应用平面分类"}, "关闭", func() {
			l.renderCategoriesModal(c, kit, tokens, sem, vm)
		})

	case appcore.ModalContentSetup:
		kit.DialogWithClose(c, open, controls.DialogOptions{Title: "配置正文内容索引范围"}, "关闭", func() {
			l.renderContentSetupModal(c, kit, tokens, sem, vm, open)
		})
	}
}

func (l *LauncherUI) renderManualAppForm(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel, open *ui.Signal[bool]) {
	palette := kit.Theme(c)
	kind := model.LaunchTargetKind(l.appFormKind.Get())
	isEdit := vm.Modal == appcore.ModalEditApp

	ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(420)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			kit.Field(c, l.appFormName, controls.FieldOptions{
				Label:       "显示名称",
				Placeholder: "例如：My Tool",
			})
			kit.Field(c, l.appFormAlias, controls.FieldOptions{
				Label:       "别名（可选，用于快捷检索）",
				Placeholder: "例如：mt",
			})

			// Target Type selector
			ui.Text("目标类型").Style(style.TextColor(palette.TextMuted), style.FontSize(12))
			ui.Row().Style(style.Gap(6)).Children(func() {
				for _, opt := range []struct {
					k     model.LaunchTargetKind
					label string
				}{
					{model.LaunchTargetExecutable, "可执行文件"},
					{model.LaunchTargetShortcut, "系统快捷入口"},
					{model.LaunchTargetSystemApp, "系统应用 ID"},
				} {
					opt := opt
					l.renderChipButton(c, palette, sem, tokens, "appk-"+string(opt.k), opt.label, kind == opt.k, func() {
						l.appFormKind.Set(string(opt.k))
					})
				}
			})

			// Path + native file picker
			ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Gap(6)).Children(func() {
				ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					kit.Field(c, l.appFormPath, controls.FieldOptions{
						Label:       "目标路径或系统标识",
						Placeholder: "绝对路径或平台应用 ID",
					})
				})
				if l.hooks.PickFile != nil && kind != model.LaunchTargetSystemApp {
					kit.Button(c, controls.ButtonOptions{Label: "浏览…"}).OnClick(func() {
						l.runWithNativeDialog(func() {
							if p, ok := l.hooks.PickFile("选择可执行文件或快捷方式"); ok && p != "" {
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

			// Structured args (one per line, NEVER shell-interpolated per Spec APP-002!)
			if kind != model.LaunchTargetSystemApp {
				ui.Text("启动参数（每行一个独立参数，直接传递 argv，不经 shell 解释）").
					Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.Wrap(true))
				kit.TextArea(c, l.appFormArgs, controls.FieldOptions{
					Label:       "结构化启动参数",
					Placeholder: "--flag\nvalue with spaces",
					Monospace:   true,
				}).Style(style.Width(style.Fill), style.Height(64))

				ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Gap(6)).Children(func() {
					ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
						kit.Field(c, l.appFormCWD, controls.FieldOptions{
							Label:       "工作目录（可选）",
							Placeholder: "留空使用默认工作目录",
						})
					})
					if l.hooks.PickDirectory != nil {
						kit.Button(c, controls.ButtonOptions{Label: "目录…"}).OnClick(func() {
							l.runWithNativeDialog(func() {
								if dir, ok := l.hooks.PickDirectory("选择工作目录"); ok && dir != "" {
									l.postUI(func() { l.appFormCWD.Set(dir) })
								}
							})
						})
					}
				})
			}

			if kind == model.LaunchTargetExecutable {
				kit.Checkbox(c, l.appFormTerminal, controls.CheckboxOptions{
					Label: "在终端中运行（requires_terminal）",
				})
			}

			// Category & Pin
			if len(vm.Categories) > 0 {
				ui.Text("所属分类").Style(style.TextColor(palette.TextMuted), style.FontSize(12))
				ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
					curCat := l.appFormCategory.Get()
					l.renderChipButton(c, palette, sem, tokens, "fcat-none", "未分类", curCat == "", func() {
						l.appFormCategory.Set("")
					})
					for _, cat := range vm.Categories {
						cat := cat
						l.renderChipButton(c, palette, sem, tokens, "fcat-"+cat.ID, cat.Name, curCat == cat.ID, func() {
							l.appFormCategory.Set(cat.ID)
						})
					}
				})
			}

			kit.Checkbox(c, l.appFormPinned, controls.CheckboxOptions{
				Label: "固定到启动台顶部",
			})
		})
	})

	// Footer actions
	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
		kit.Button(c, controls.ButtonOptions{Label: "取消"}).OnClick(func() {
			open.Set(false)
		})
		kit.Button(c, controls.ButtonOptions{Label: "保存", Primary: true}).OnClick(func() {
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
				lt = model.LaunchTarget{
					Kind:      model.LaunchTargetSystemApp,
					SystemApp: &model.SystemAppRef{PlatformID: targetPath},
				}
			case model.LaunchTargetShortcut:
				lt = model.LaunchTarget{
					Kind:     model.LaunchTargetShortcut,
					Shortcut: &model.ShortcutRef{Path: targetPath, Args: argv, CWD: cwd},
				}
			default:
				lt = model.LaunchTarget{
					Kind: model.LaunchTargetExecutable,
					Executable: &model.ExecutableRef{
						Path:             targetPath,
						Args:             argv,
						CWD:              cwd,
						RequiresTerminal: l.appFormTerminal.Peek(),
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

func (l *LauncherUI) renderHiddenAppsModal(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.Text("隐藏系统应用仅写入本地隐藏覆盖记录，绝不卸载软件。点击“恢复”即可重新在启动台与搜索中显示。").
		Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))

	if len(vm.HiddenApps) == 0 {
		ui.Text("当前没有已隐藏的应用。").Style(style.TextColor(palette.TextMuted))
		return
	}

	ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(300)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			for _, app := range vm.HiddenApps {
				app := app
				ui.Row().Key("hid-"+app.Entry.AppID).
					Style(
						style.Width(style.Fill),
						style.Padding(6, 8),
						style.Radius(6),
						style.Background(sem.SurfaceAlt),
						style.Align(style.Center),
						style.Gap(8),
					).Children(func() {
					ui.Text(app.Entry.DisplayName).Style(style.TextColor(palette.Text), style.Grow(1))
					kit.Button(c, controls.ButtonOptions{Label: "恢复此应用"}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRestoreApp, AppID: app.Entry.AppID})
					})
				})
			}
		})
	})
	_ = tokens
}

func (l *LauncherUI) renderCategoriesModal(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.Text("v1 应用分类采用平面分组。删除分组仅解除分类关联，应用将回到未分类。").
		Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))

	ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Gap(6)).Children(func() {
		ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			kit.Field(c, l.catNewName, controls.FieldOptions{
				Label:       "新建分组名称",
				Placeholder: "例如：开发工具、常用办公",
			})
		})
		kit.Button(c, controls.ButtonOptions{Label: "新建", Primary: true}).OnClick(func() {
			name := strings.TrimSpace(l.catNewName.Peek())
			if name != "" {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionAddCategory, Name: name})
				l.catNewName.Set("")
			}
		})
	})

	if len(vm.Categories) == 0 {
		ui.Text("尚未创建自定义分类。").Style(style.TextColor(palette.TextMuted))
		return
	}

	ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(260)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			for _, cat := range vm.Categories {
				cat := cat
				ui.Row().Key("mcat-"+cat.ID).
					Style(
						style.Width(style.Fill),
						style.Padding(6, 8),
						style.Radius(6),
						style.Background(sem.SurfaceAlt),
						style.Align(style.Center),
						style.Gap(8),
					).Children(func() {
					ui.Text(cat.Name).Style(style.TextColor(palette.Text), style.Grow(1))
					kit.Button(c, controls.ButtonOptions{Label: "删除分组"}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteCategory, CategoryID: cat.ID})
					})
				})
			}
		})
	})
	_ = tokens
}

func (l *LauncherUI) renderContentSetupModal(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel, open *ui.Signal[bool]) {
	palette := kit.Theme(c)
	ui.Text("显式选择启用正文索引的目录。不会自动扩展到目录外的 Git worktree。").
		Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))

	if l.hooks.PickDirectory != nil {
		kit.Button(c, controls.ButtonOptions{Label: "+ 添加新目录并开启正文索引…", Primary: true}).OnClick(func() {
			l.runWithNativeDialog(func() {
				if dir, ok := l.hooks.PickDirectory("选择正文索引目录"); ok && dir != "" {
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
						Style(
							style.Width(style.Fill),
							style.Padding(6, 8),
							style.Radius(6),
							style.Background(sem.SurfaceAlt),
							style.Align(style.Center),
							style.Gap(8),
						).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
							ui.Text(fmt.Sprintf("%s (%s)", shortBase(src.NativeRoot), src.NativeRoot)).
								Style(style.TextColor(palette.Text), style.FontSize(12))
							if src.ContentPolicy.Enabled {
								ui.Text("已启用格式组：" + strings.Join(src.ContentPolicy.FormatGroups, ", ")).
									Style(style.TextColor(sem.OkText), style.FontSize(11))
							}
						})
						btnLbl := "开启正文"
						if src.ContentPolicy.Enabled {
							btnLbl = "关闭正文"
						}
						kit.Button(c, controls.ButtonOptions{Label: btnLbl, Primary: !src.ContentPolicy.Enabled}).OnClick(func() {
							cp := src.ContentPolicy
							cp.Enabled = !cp.Enabled
							if cp.Enabled && len(cp.FormatGroups) == 0 {
								cp.FormatGroups = []string{"text", "html", "pdf", "ooxml"}
							}
							l.core.Dispatch(appcore.Action{
								Type:          appcore.ActionUpdateSource,
								SourceID:      src.SourceID,
								ContentPolicy: &cp,
							})
						})
					})
				}
			})
		})
	}

	// Quick format-group summary
	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
		kit.Button(c, controls.ButtonOptions{Label: "完成"}).OnClick(func() {
			open.Set(false)
		})
	})
	_ = tokens
}
