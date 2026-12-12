package mygoui

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// renderModals renders Portable-First Manual App Add/Edit, Searchable Multi-Select Hidden Apps Manager,
// and Category Manager dialogs using authentic deziro-ui uikit & controls widgets.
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

	case appcore.ModalHiddenApps:
		kit.DialogWithClose(c, openSig, controls.DialogOptions{
			Title: loc.T("hidden.title"),
		}, loc.T("nav.close"), func() {
			l.renderHiddenAppsManager(c, uk, sem, loc, vm)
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

// renderManualAppForm provides an effortless portable-app workflow:
// prominent "选择程序 (.exe / .lnk)" button auto-filling Display Name + Path + Working Directory,
// clean Aliases/Category/Pin fields, and collapsible controls.Kit.Disclosure("高级选项") for Args/CWD/Terminal!
func (l *LauncherUI) renderManualAppForm(c *ui.Context, uk uikit.Kit, kit controls.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		// Prominent 1-click native file picker for portable apps (.exe / .lnk / scripts)
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
			uk.Button(c, uikit.ButtonOptions{
				Label:   loc.T("modal.manual_app.choose_file"),
				Primary: true,
			}).OnClick(func() {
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

		kit.Field(c, l.appFormName, controls.FieldOptions{
			Label:       loc.T("modal.manual_app.name"),
			Placeholder: "Visual Studio Code",
		})
		kit.Field(c, l.appFormPath, controls.FieldOptions{
			Label:       loc.T("modal.manual_app.path"),
			Placeholder: `C:\Portable\Tool\app.exe`,
		})
		kit.Field(c, l.appFormAlias, controls.FieldOptions{
			Label:       loc.T("modal.manual_app.alias"),
			Placeholder: loc.T("modal.alias.placeholder"),
		})

		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(12)).Children(func() {
			uk.Checkbox(c, l.appFormPinned, loc.T("action.pin"))
			if len(vm.Categories) > 0 {
				catOpts := []uikit.SelectOption{{Value: "", Label: loc.T("launchpad.category.all")}}
				for _, cat := range vm.Categories {
					catOpts = append(catOpts, uikit.SelectOption{Value: cat.ID, Label: cat.Name})
				}
				ui.Box().Style(style.Grow(1))
				ui.Box().Style(style.Width(180)).Children(func() {
					uk.Select(c, l.appFormCategory, loc.T("modal.manual_app.category"), catOpts, false)
				})
			}
		})

		// Collapsible authentic deziro-ui Disclosure ("高级选项") tucking away Args / CWD / Terminal!
		kit.Disclosure(c, loc.T("modal.manual_app.advanced"), l.appFormAdvOpen, func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8), style.Padding(6, 0)).Children(func() {
				kit.Field(c, l.appFormArgs, controls.FieldOptions{
					Label:       loc.T("modal.manual_app.args"),
					Placeholder: "--flag value",
				})
				kit.Field(c, l.appFormCWD, controls.FieldOptions{
					Label:       loc.T("modal.manual_app.cwd"),
					Placeholder: "",
				})
				uk.Checkbox(c, l.appFormTerminal, loc.T("modal.manual_app.terminal"))
			})
		})

		ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(6, 0, 0, 0)).Children(func() {
			uk.Button(c, uikit.ButtonOptions{Label: loc.T("modal.cancel")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
			})
			uk.Button(c, uikit.ButtonOptions{Label: loc.T("modal.save"), Primary: true}).OnClick(func() {
				name := strings.TrimSpace(l.appFormName.Peek())
				pathVal := strings.TrimSpace(l.appFormPath.Peek())
				if name == "" || pathVal == "" {
					return
				}
				aliases := splitAliases(l.appFormAlias.Peek())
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
	_ = sem
}

// renderHiddenAppsManager renders a searchable, origin-filterable, multi-select Hidden Apps Manager modal
// using authentic uikit.SearchField + checkboxes + Restore Selected / Restore All + single-row restore!
func (l *LauncherUI) renderHiddenAppsManager(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		// Authentic uikit.SearchField for filtering hidden apps
		uikit.SearchField(c, l.hiddenFilterText, loc.T("hidden.search"), loc.T("hidden.search"))

		// Origin filter pills (All / Windows / WSL / Manual)
		ui.Dynamic(func() {
			activeOrig := l.hiddenOriginFilt.Get()
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
				for _, opt := range []struct {
					val, key string
				}{
					{"", "launchpad.origin.all"},
					{string(model.AppOriginWindows), "launchpad.origin.windows"},
					{string(model.AppOriginWSL), "launchpad.origin.wsl"},
					{string(model.AppOriginManual), "launchpad.origin.manual"},
				} {
					opt := opt
					l.renderCompactChip("hid-orig-"+opt.val, loc.T(opt.key), activeOrig == opt.val, palette, sem, func() {
						l.hiddenOriginFilt.Set(opt.val)
					})
				}
			})
		})

		// Filtered list of hidden apps inside bounded scroll region
		ui.Dynamic(func() {
			q := strings.ToLower(strings.TrimSpace(l.hiddenFilterText.Get()))
			orig := l.hiddenOriginFilt.Get()
			selMap := *l.hiddenSelectedIDs.Get()

			var filtered []appcore.AppItemView
			for _, h := range vm.HiddenApps {
				if orig != "" && string(h.Entry.Origin) != orig {
					continue
				}
				if q != "" && !strings.Contains(strings.ToLower(h.Entry.DisplayName), q) && !strings.Contains(strings.ToLower(h.Entry.AppID), q) {
					continue
				}
				filtered = append(filtered, h)
			}

			if len(filtered) == 0 {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(24, 0), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
					ui.Text(loc.T("hidden.empty")).Style(style.TextColor(palette.TextMuted), style.FontSize(13))
				})
			} else {
				ui.ScrollView().Key("hidden-apps-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(280)).Children(func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
						for _, h := range filtered {
							h := h
							checked := selMap[h.Entry.AppID]
							chkSig := ui.NewSignal(checked)
							first := true
							ui.Watch(chkSig.Get, func(next, _ bool) {
								if first {
									first = false
									return
								}
								cur := *l.hiddenSelectedIDs.Peek()
								upd := make(map[string]bool, len(cur)+1)
								for k, v := range cur {
									upd[k] = v
								}
								if next {
									upd[h.Entry.AppID] = true
								} else {
									delete(upd, h.Entry.AppID)
								}
								l.hiddenSelectedIDs.Set(&upd)
							})

							ui.Row().Key("hid-row-"+h.Entry.AppID).Style(
								style.Width(style.Percent(100)),
								style.Padding(6, 10),
								style.Radius(8),
								style.Background(sem.SurfaceAlt),
								style.Align(style.Center),
								style.Gap(8),
							).Children(func() {
								uk.Checkbox(c, chkSig, h.Entry.DisplayName)
								ui.Box().Style(style.Grow(1))
								if h.Entry.Origin == model.AppOriginWSL {
									l.renderMiniTag(loc.T("badge.wsl"), sem.BadgeBg, palette.TextMuted)
								}
								uk.CompactSettingsAction(c, loc.T("action.restore"), false).OnClick(func() {
									l.core.Dispatch(appcore.Action{Type: appcore.ActionRestoreApp, AppID: h.Entry.AppID})
								})
							})
						}
					})
				})
			}

			// Batch action footer: Restore Selected (N) & Restore All
			selCount := len(selMap)
			ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(6, 0, 0, 0)).Children(func() {
				uk.Button(c, uikit.ButtonOptions{
					Label:    loc.T("hidden.restore_all"),
					Disabled: len(vm.HiddenApps) == 0,
				}).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionBatchRestoreApps})
					empty := make(map[string]bool)
					l.hiddenSelectedIDs.Set(&empty)
				})
				uk.Button(c, uikit.ButtonOptions{
					Label:    loc.Tf("hidden.restore_selected", selCount),
					Primary:  selCount > 0,
					Disabled: selCount == 0,
				}).OnClick(func() {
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
			})
		})
	})
}

// renderAliasModal renders a sleek dialog for editing an app's custom search aliases (right-click -> "设置别名").
func (l *LauncherUI) renderAliasModal(c *ui.Context, uk uikit.Kit, kit controls.Kit, sem SemanticColors, loc i18n.Localizer) {
	if !l.aliasModalOpen.Get() {
		return
	}
	kit.DialogWithClose(c, l.aliasModalOpen, controls.DialogOptions{
		Title: loc.T("modal.alias.title"),
	}, loc.T("nav.close"), func() {
		palette := c.Theme()
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			ui.Text(l.aliasModalName.Get()).Style(
				style.TextColor(palette.Text),
				style.FontSize(13),
				style.FontWeight(style.Weight(600)),
			)
			kit.Field(c, l.aliasModalInput, controls.FieldOptions{
				Label:       loc.T("modal.alias.label"),
				Placeholder: loc.T("modal.alias.placeholder"),
			})
			ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
				uk.Button(c, uikit.ButtonOptions{Label: loc.T("modal.cancel")}).OnClick(func() {
					l.aliasModalOpen.Set(false)
				})
				uk.Button(c, uikit.ButtonOptions{Label: loc.T("modal.save"), Primary: true}).OnClick(func() {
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
	})
	_ = sem
}

func (l *LauncherUI) renderCategoryManager(c *ui.Context, uk uikit.Kit, kit controls.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(380), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.End), style.Gap(8)).Children(func() {
			ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				kit.Field(c, l.catNewName, controls.FieldOptions{
					Label:       loc.T("launchpad.manage_categories"),
					Placeholder: "Dev / Design / Media",
				})
			})
			uk.IconButton(c, "add", loc.T("launchpad.add_app"), true, false).Key("cat-add-btn").OnClick(func() {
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
				uk.SettingsRemoveButton(c, loc.T("action.delete"), true, false).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteCategory, CategoryID: cat.ID})
				})
			})
		}
	})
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
