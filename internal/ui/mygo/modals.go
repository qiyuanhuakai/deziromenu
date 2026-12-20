package mygoui

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (l *LauncherUI) renderModals(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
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
			if vm.Modal == appcore.ModalExtensions && vm.ExtensionSheet != nil {
				l.extensionOp(vm.ExtensionSheet, appcore.ExtensionAction{Op: "back"})
				return
			}
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
		}
	})

	switch vm.Modal {
	case appcore.ModalExtensions:
		l.extensionDialog(c, uk, loc, openSig, vm)
	case appcore.ModalLibrary:
		l.libraryDialog(c, uk, loc, openSig, vm)
	case appcore.ModalOpenFiles:
		l.confirmation(c, openSig, loc, confirmation{
			title: loc.T("files.open"), message: loc.Tf("files.confirm", len(vm.SelectedFiles)),
			cancel: loc.T("modal.cancel"), accept: loc.T("action.open"),
			action: appcore.Action{Type: appcore.ActionConfirmOpenFiles},
		})
	case appcore.ModalFolderTools:
		l.folderDialog(c, uk, loc, openSig, vm)
	case appcore.ModalAddSource:
		l.sourceDialog(c, uk, loc, openSig, vm)
	case appcore.ModalRemoveApp:
		if app := vm.EditingApp; app != nil && app.SourceKind == model.AppSourceManual {
			l.confirmation(c, openSig, loc, confirmation{
				title: loc.T("manual.remove"), message: loc.Tf("manual.prompt", app.DisplayName),
				cancel: loc.T("modal.cancel"), accept: loc.T("manual.confirm"), destructive: true,
				action: appcore.Action{Type: appcore.ActionDeleteManualApp, AppID: app.AppID},
			})
		}
	case appcore.ModalNTFSConsent:
		l.confirmation(c, openSig, loc, confirmation{
			title: loc.T("ntfs.consent.title"), message: loc.T("ntfs.consent.message"),
			cancel: loc.T("ntfs.consent.no"), accept: loc.T("ntfs.consent.yes"),
			action: appcore.Action{Type: appcore.ActionConfirmNTFS},
		})

	case appcore.ModalAddApp, appcore.ModalEditApp:
		title := loc.T("modal.manual_app.add")
		if vm.Modal == appcore.ModalEditApp {
			title = loc.T("modal.manual_app.edit")
		}
		l.editorPanel(c, openSig, patterns.DialogViewOptions{
			Title:      title,
			CloseLabel: loc.T("nav.close"),
			Layout:     patterns.EditorDialog,
		}, func() {
			l.renderManualAppForm(c, uk, mat, sem, loc, vm)
		}, nil)

	case appcore.ModalHiddenApps:
		l.editorPanel(c, openSig, patterns.DialogViewOptions{
			Title:      loc.T("hidden.title"),
			CloseLabel: loc.T("nav.close"),
			Layout:     patterns.EditorDialog,
		}, func() {
			l.renderHiddenAppsManager(c, uk, sem, loc, vm)
		}, nil)

	case appcore.ModalManageCategories:
		l.editorPanel(c, openSig, patterns.DialogViewOptions{
			Title:      loc.T("launchpad.manage_categories"),
			CloseLabel: loc.T("nav.close"),
			Layout:     patterns.EditorDialog,
		}, func() {
			l.renderCategoryManager(c, uk, sem, loc, vm)
		}, nil)

	case appcore.ModalContentSetup:
		l.editorPanel(c, openSig, patterns.DialogViewOptions{
			Title:      loc.T("settings.indexing.content_toggle"),
			CloseLabel: loc.T("nav.close"),
			Layout:     patterns.EditorDialog,
		}, func() {
			l.renderContentSetupModal(c, uk, sem, loc)
		}, nil)
	}
}

type confirmation struct {
	title, message, cancel, accept string
	destructive                    bool
	action                         appcore.Action
}

// Keep the DeziroUI dialog material and the same button metrics as editors.
// Only an explicit confirmation dispatches the command. Closing the surface,
// Escape and the initially focused cancel action all use the dismissal path.
func (l *LauncherUI) confirmation(c *ui.Context, open *ui.Signal[bool], loc i18n.Localizer, opt confirmation) {
	l.dialog(c, open, panelOptions{
		key: string(opt.action.Type), title: opt.title, closeLabel: loc.T("nav.close"), width: 508,
		footer: func() {
			controls.DialogActions(controls.DialogActionsOptions{
				CancelLabel: opt.cancel, ConfirmLabel: opt.accept, FocusCancel: true,
				OnCancel:  func() { open.Set(false) },
				OnConfirm: func() { l.core.Dispatch(opt.action) },
			}, controls.DialogActionsAppearance{
				Row: func(row ui.Element) {
					row.Style(style.Width(style.Percent(100)), style.Wrap(true), style.Shrink(0))
				},
				Button: func(b ui.Element, label string, confirm bool) {
					styleTextButton(c, b, label, confirm && !opt.destructive, confirm && opt.destructive)
				},
			})
		},
	}, func(ui.Element) {
		p := ui.Untrack(c.Theme)
		ui.Text(opt.message).Style(style.Width(style.Percent(100)), style.Wrap(true), style.TextColor(p.Text), style.FontSize(p.FontSize))
	})
}

func renderUIKitLabeledTextField(c *ui.Context, uk desktopKit, value *ui.Signal[string], label, placeholder string) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
		uk.form().Label(c, label).Style(style.FontSize(func() float32 { return c.Theme().FontSize }))
		uk.inputs().TextField(c, value, label).Placeholder(placeholder).Style(style.Width(style.Percent(100)), fieldType(c), style.MinHeight(func() float32 { return controlHeight(c.Theme()) }))
	})
}

// renderManualAppForm provides an effortless portable-app workflow using 100% authentic native widgets:
// prominent "选择程序 (.exe / .lnk)" button auto-filling Display Name + Path + Working Directory,
// TextField inputs, Checkbox, Select, and SettingsDisclosure("高级选项")!
func (l *LauncherUI) renderManualAppForm(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		// Prominent 1-click native file picker for portable apps (.exe / .lnk / scripts)
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
			primary(c, loc.T("modal.manual_app.choose_file"), false).Key("modal-pick-app-file").OnClick(func() {
				l.pickFile(loc.T("modal.manual_app.choose_file"), func(picked string) {
					l.appFormPath.Set(picked)
					if strings.TrimSpace(l.appFormName.Peek()) == "" {
						base := filepath.Base(picked)
						ext := filepath.Ext(base)
						name := strings.TrimSuffix(base, ext)
						if name != "" {
							l.appFormName.Set(name)
						}
					}
					if strings.TrimSpace(l.appFormCWD.Peek()) == "" {
						l.appFormCWD.Set(filepath.Dir(picked))
					}
				})
			})
		})

		renderUIKitLabeledTextField(c, uk, l.appFormName, loc.T("modal.manual_app.name"), "Visual Studio Code")
		renderUIKitLabeledTextField(c, uk, l.appFormPath, loc.T("modal.manual_app.path"), `C:\Portable\Tool\app.exe`)
		renderUIKitLabeledTextField(c, uk, l.appFormAlias, loc.T("modal.manual_app.alias"), loc.T("modal.alias.placeholder"))

		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(12)).Children(func() {
			ui.Box().Style(style.Width(120), style.Shrink(0)).Children(func() {
				renderThemedCheckbox(c, l.appFormPinned, loc.T("action.pin"))
			})
			if len(vm.Categories) > 0 {
				catOpts := []patterns.SelectOption{{Value: "", Label: loc.T("launchpad.category.all")}}
				for _, cat := range vm.Categories {
					catOpts = append(catOpts, patterns.SelectOption{Value: cat.ID, Label: cat.Name})
				}
				ui.Box().Style(style.Grow(1))
				renderThemedSelect(c, uk, l.appFormCategory, loc.T("modal.manual_app.category"), catOpts, 210, false)
			}
		})

		// Windows shortcuts use the launch settings stored in the link.
		ui.Show(func() bool { return !windowsShortcutPath(l.appFormPath.Get()) }, func() {
			uk.form().Disclosure(c, loc.T("modal.manual_app.advanced"), l.appFormAdvOpen, func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8), style.Padding(6, 0)).Children(func() {
					renderUIKitLabeledTextField(c, uk, l.appFormArgs, loc.T("modal.manual_app.args"), "--flag value")
					renderUIKitLabeledTextField(c, uk, l.appFormCWD, loc.T("modal.manual_app.cwd"), "")
					if runtime.GOOS == "windows" {
						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).Children(func() {
							uk.form().Label(c, loc.T("modal.manual_app.terminal_mode")).Style(style.Grow(1))
							renderThemedSelect(c, uk, l.appFormConsole, loc.T("modal.manual_app.terminal_mode"), []patterns.SelectOption{
								{Value: "auto", Label: loc.T("action.detect")},
								{Value: "show", Label: loc.T("modal.manual_app.terminal")},
								{Value: "hide", Label: loc.T("modal.manual_app.hide_terminal")},
							}, 235, false)
						})
					} else {
						renderThemedCheckbox(c, l.appFormTerminal, loc.T("modal.manual_app.terminal"))
					}
				})
			})
		})

		ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(6, 0, 0, 0)).Children(func() {
			secondary(c, loc.T("modal.cancel"), false).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
			})
			primary(c, loc.T("modal.save"), false).OnClick(func() {
				name := strings.TrimSpace(l.appFormName.Peek())
				pathVal := strings.TrimSpace(l.appFormPath.Peek())
				if name == "" || pathVal == "" {
					return
				}
				aliases := splitAliases(l.appFormAlias.Peek())
				args := parseLaunchArgs(strings.TrimSpace(l.appFormArgs.Peek()))
				show, hide := l.appFormTerminal.Peek(), false
				if runtime.GOOS == "windows" {
					show, hide = l.appFormConsole.Peek() == "show", l.appFormConsole.Peek() == "hide"
				}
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
							RequiresTerminal: show,
							HideTerminal:     hide,
						},
					},
					Category: l.appFormCategory.Peek(),
					Pinned:   l.appFormPinned.Peek(),
				}
				if windowsShortcutPath(pathVal) {
					input.LaunchTarget = model.LaunchTarget{Kind: model.LaunchTargetShortcut, Shortcut: &model.ShortcutRef{Path: pathVal}}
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
	_ = sem
}

func windowsShortcutPath(path string) bool {
	return runtime.GOOS == "windows" && strings.EqualFold(filepath.Ext(strings.TrimSpace(path)), ".lnk")
}

// renderHiddenAppsManager renders a searchable, origin-filterable, multi-select Hidden Apps Manager modal
// with the same icons and label aliases as the launchpad.
func (l *LauncherUI) renderHiddenAppsManager(c *ui.Context, uk desktopKit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Shrink(0)).Children(func() {
			themedSearchField(c, uk, loc.T("search.clear"), l.hiddenFilterText, controls.SearchFieldOptions{Label: loc.T("hidden.search"), Placeholder: loc.T("hidden.search")})
		})

		ui.Dynamic(func() {
			activeOrig := l.hiddenOriginFilt.Get()
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
				filters := []struct{ val, label string }{{"", loc.T("launchpad.origin.all")}}
				for _, origin := range []model.AppOrigin{model.AppOriginWindows, model.AppOriginWSL, model.AppOriginLinux} {
					for _, h := range vm.HiddenApps {
						if h.Entry.Origin == origin {
							name := map[model.AppOrigin]string{model.AppOriginWindows: "Windows", model.AppOriginWSL: "WSL", model.AppOriginLinux: "Linux"}[origin]
							filters = append(filters, struct{ val, label string }{string(origin), name})
							break
						}
					}
				}
				if len(filters) <= 2 && activeOrig == "" {
					return
				}
				for _, opt := range filters {
					opt := opt
					l.renderCompactChip("hid-orig-"+opt.val, opt.label, activeOrig == opt.val, palette, sem, func() {
						l.hiddenOriginFilt.Set(opt.val)
					})
				}
			})
		})

		ui.Dynamic(func() {
			q := strings.ToLower(strings.TrimSpace(l.hiddenFilterText.Get()))
			orig := l.hiddenOriginFilt.Get()
			selMap := *l.hiddenSelectedIDs.Get()

			var filtered []appcore.AppItemView
			for _, h := range vm.HiddenApps {
				if orig != "" && string(h.Entry.Origin) != orig {
					continue
				}
				if q != "" && !strings.Contains(strings.ToLower(h.Entry.DisplayName), q) && !strings.Contains(strings.ToLower(effectiveLaunchpadLabel(h)), q) && !strings.Contains(strings.ToLower(h.Entry.AppID), q) {
					continue
				}
				filtered = append(filtered, h)
			}

			if len(filtered) == 0 {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(24, 0), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
					ui.Text(loc.T("hidden.empty")).Style(style.TextColor(palette.TextMuted), style.FontSize(13))
				})
			} else {
				cols := 4
				if l.winWidth.Get() < 600 {
					cols = 3
				}
				height := min(260, ((len(filtered)+cols-1)/cols)*94)
				ui.ScrollView().Key("hidden-apps-scroll").Style(style.Width(style.Percent(100)), style.Height(height)).Children(func() {
					ui.Box().Key("hidden-apps-grid").Style(style.Width(style.Percent(100)), style.Columns(style.Repeat(cols, style.Fr(1))), style.Gap(6), style.Padding(2)).Children(func() {
						for _, h := range filtered {
							id, lbl := h.Entry.AppID, effectiveLaunchpadLabel(h)
							checked := selMap[id]
							bg, border := sem.SurfaceAlt, sem.Divider
							if checked {
								bg, border = sem.AccentSoft, palette.Accent
							}
							tile := ui.ButtonBase().Key("hidden-"+id).Role(ui.RoleToggleButton).Checked(checked).Label(lbl).Tooltip(h.Entry.DisplayName).Style(
								style.Height(88), style.MinWidth(0), style.Radius(12), style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
								style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(palette.SurfaceHover)),
							).OnClick(func() { toggleSelection(l.hiddenSelectedIDs, id) })
							uk.AttachContextMenu(c, tile, l.contextMenuSignal("hidden:"+id), func() []controls.ContextAction {
								return []controls.ContextAction{{Label: loc.T("action.restore"), Run: func() {
									if (*l.hiddenSelectedIDs.Peek())[id] {
										toggleSelection(l.hiddenSelectedIDs, id)
									}
									l.core.Dispatch(appcore.Action{Type: appcore.ActionRestoreApp, AppID: id})
								}}}
							})
							tile.Children(func() {
								ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6), style.Padding(4)).Children(func() {
									l.renderAppIconBox(h.SearchItem, lbl, 36, palette, sem)
									ui.Text(truncateLabelRunes(lbl, 12)).Style(style.TextColor(palette.Text), style.FontSize(12), style.MaxWidth(style.Percent(100)), style.MaxLines(1), style.Ellipsis("…"))
								})
								if checked {
									ui.Text("✓").Style(style.Position(style.Absolute), style.Top(4), style.Right(6), style.TextColor(palette.Accent), style.FontWeight(style.Weight(700)))
								} else if h.Entry.Origin == model.AppOriginWSL {
									ui.Text(loc.T("badge.wsl")).Style(style.Position(style.Absolute), style.Top(4), style.Right(6), style.TextColor(palette.TextMuted), style.FontSize(9))
								}
							})
						}
					})
				})
			}

			selCount := len(selMap)
			ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(6, 0, 0, 0)).Children(func() {
				secondary(c, loc.T("hidden.restore_all"), len(vm.HiddenApps) == 0).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionBatchRestoreApps})
					empty := make(map[string]bool)
					l.hiddenSelectedIDs.Set(&empty)
				})
				if selCount > 0 {
					primary(c, loc.Tf("hidden.restore_selected", selCount), false).OnClick(func() {
						ids := make([]string, 0, selCount)
						for id, ok := range selMap {
							if ok {
								ids = append(ids, id)
							}
						}
						if len(ids) > 0 {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionBatchRestoreApps, AppIDs: ids})
						}
						empty := make(map[string]bool)
						l.hiddenSelectedIDs.Set(&empty)
					})
				} else {
					secondary(c, loc.Tf("hidden.restore_selected", selCount), true)
				}
			})
		})
	})
}

// renderAliasModal renders a sleek DialogView for editing an app's custom search aliases.
func (l *LauncherUI) renderAliasModal(c *ui.Context, uk desktopKit, loc i18n.Localizer) {
	if !l.aliasModalOpen.Get() {
		return
	}
	l.editorPanel(c, l.aliasModalOpen, patterns.DialogViewOptions{
		Title:      loc.T("modal.alias.title"),
		CloseLabel: loc.T("nav.close"),
		Layout:     patterns.EditorDialog,
	}, func() {
		palette := c.Theme()
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			ui.Text(l.aliasModalName.Get()).Style(
				style.TextColor(palette.Text),
				style.FontSize(13),
				style.FontWeight(style.Weight(600)),
			)
			renderUIKitLabeledTextField(c, uk, l.aliasModalInput, loc.T("modal.alias.label"), loc.T("modal.alias.placeholder"))
			ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
				secondary(c, loc.T("modal.cancel"), false).OnClick(func() {
					l.aliasModalOpen.Set(false)
				})
				primary(c, loc.T("modal.save"), false).OnClick(func() {
					appID := l.aliasModalAppID.Peek()
					if appID != "" {
						l.core.Dispatch(appcore.Action{
							Type:    appcore.ActionSetAppAliases,
							AppID:   appID,
							Aliases: splitAliases(l.aliasModalInput.Peek()),
						})
					}
					l.aliasModalOpen.Set(false)
				})
			})
		})
	}, nil)
}

// renderCategoryManager uses 100% authentic TextField, Button, SettingsRemoveButton.
func (l *LauncherUI) renderCategoryManager(c *ui.Context, uk desktopKit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	ui.Column().Key("modal-category-mgr").Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.End), style.Gap(8)).Children(func() {
			ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				renderUIKitLabeledTextField(c, uk, l.catNewName, loc.T("launchpad.manage_categories"), "Dev / Design / Media")
			})
			uk.toolbar().IconButton(c, svgAdd, loc.T("launchpad.manage_categories"), true, false).Key("cat-add-btn").OnClick(func() {
				n := strings.TrimSpace(l.catNewName.Peek())
				if n == "" {
					return
				}
				l.catNewName.Set("")
				l.core.Dispatch(appcore.Action{Type: appcore.ActionAddCategory, Name: n})
			})
		})

		if len(vm.Categories) == 0 {
			ui.Box().Style(style.Width(style.Percent(100)), style.Padding(16, 0), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
				ui.Text(loc.T("launchpad.category.uncat")).Style(style.TextColor(palette.TextMuted), style.FontSize(12))
			})
		} else {
			ui.ScrollView().Key("cat-mgr-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(240)).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					for _, cat := range vm.Categories {
						cat := cat
						ui.Row().Key("cat-row-"+cat.ID).Style(
							style.Width(style.Percent(100)),
							style.Padding(6, 10),
							style.Radius(8),
							style.Background(sem.SurfaceAlt),
							style.Align(style.Center),
							style.Gap(8),
						).Children(func() {
							ui.Text(cat.Name).Style(style.Grow(1), style.TextColor(palette.Text), style.FontSize(13))
							destructive(c, loc.T("action.delete"), false).OnClick(func() {
								l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteCategory, CategoryID: cat.ID})
							})
						})
					}
				})
			})
		}
	})
}

// renderContentSetupModal renders Content Indexing setup inside a themed DialogView.
func (l *LauncherUI) renderContentSetupModal(c *ui.Context, uk desktopKit, sem SemanticColors, loc i18n.Localizer) {
	ui.Column().Key("modal-content-setup").Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setContentEnabledSig, loc.T("settings.indexing.content_toggle"), "", loc.T("search.content.unconfigured.desc"), nil)
		l.renderContentFormatGrid(c, uk, loc)
	})
	_ = sem
}

func splitAliases(raw string) []string {
	var out []string
	// Support both English comma "," and Chinese comma "，"
	replacer := strings.NewReplacer("，", ",", ";", ",", "；", ",")
	for _, part := range strings.Split(replacer.Replace(raw), ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
