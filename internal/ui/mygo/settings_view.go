package mygoui

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// renderSettingsView renders DeziroMenu v0.1.0 Settings using 100% deziro-ui themed controls and i18n:
// Appearance & Language (4 materials, light/dark, zh-CN/en/eo), Startup & Gesture Hotkeys,
// Search Locations & Indexing (incl. IDX-005 NTFS helper), History & Data, and Software Updates.
func (l *LauncherUI) renderSettingsView(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	activeGroup := l.settingsTab.Get()

	groups := []struct {
		id    string
		label string
	}{
		{"appearance", loc.T("settings.group.appearance")},
		{"startup", loc.T("settings.group.startup")},
		{"sources", loc.T("settings.group.indexing")},
		{"history", loc.T("settings.group.history")},
		{"updates", loc.T("settings.group.updates")},
	}

	ui.Column().Key("settings-view").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(16),
			style.Gap(12),
		).Children(func() {
		// Top Header Bar
		header := ui.Row().Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Align(style.Center), style.Gap(10))
		mat.ApplyCardSurface(header, false, palette.Accent, sem.AccentSoft, false)
		header.Children(func() {
			kit.Button(c, controls.ButtonOptions{Label: "← " + loc.T("nav.back")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
			})
			if l.logoBitmap != nil {
				ui.Image(l.logoBitmap).Style(style.Width(24), style.Height(24), style.Shrink(0))
			}
			ui.Text(loc.T("settings.title")).Style(
				style.TextColor(palette.Text),
				style.FontSize(float32(mat.Tokens.FontSize+3)),
				style.FontWeight(style.Weight(700)),
				style.Grow(1),
			)
			kit.Button(c, controls.ButtonOptions{Label: loc.T("nav.diagnostics")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics})
			})
		})

		// Settings Group Tabs (deziro-ui themed buttons)
		ui.Row().Role(ui.RoleTabList).Label(loc.T("settings.title")).FocusGroup(ui.Horizontal).
			Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
			for _, g := range groups {
				g := g
				active := activeGroup == g.id
				kit.Button(c, controls.ButtonOptions{
					Label:   g.label,
					Primary: active,
				}).Key("set-tab-"+g.id).Role(ui.RoleTab).AccessSelected(active).Checked(active).OnClick(func() {
					l.settingsTab.Set(g.id)
				})
			}
		})

		// Scrollable Group Content Panel
		panel := ui.ScrollView().Style(
			style.Grow(1),
			style.Width(style.Percent(100)),
			style.MinHeight(0),
		)
		mat.ApplyCardSurface(panel, false, palette.Accent, sem.AccentSoft, false)
		panel.Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(16), style.Gap(14)).Children(func() {
				switch activeGroup {
				case "startup":
					l.renderSettingsStartup(c, kit, mat, sem, loc, vm)
				case "sources":
					l.renderSettingsSources(c, kit, mat, sem, loc, vm)
				case "history":
					l.renderSettingsHistory(c, kit, mat, sem, loc, vm)
				case "updates":
					l.renderSettingsUpdates(c, kit, mat, sem, loc, vm)
				default:
					l.renderSettingsAppearance(c, kit, mat, sem, loc, vm)
				}
			})
		})

		if vm.Toast != nil && vm.Toast.Message != "" {
			ui.Text(vm.Toast.Message).Role(ui.RoleStatus).Style(style.TextColor(sem.OkText))
		}
	})
}

// Appearance & Language: 4 Deziro Materials (Flat, Liquid Glass, Mica, Acrylic), Light/Dark, i18n (zh-CN/en/eo), Density, Font, Motion.
func (l *LauncherUI) renderSettingsAppearance(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	appCfg := vm.Config.Appearance
	updateApp := func(mutate func(*persistence.AppearanceConfig)) {
		next := appCfg
		mutate(&next)
		l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &next})
	}

	// 1. 4 Material Themes (FlatWhite 平白, Liquid Glass 液态玻璃, Mica 云母, Acrylic 亚克力)
	ui.Text(loc.T("settings.appearance.material")).Style(
		style.TextColor(palette.Text),
		style.FontWeight(style.Weight(600)),
		style.FontSize(float32(mat.Tokens.FontSize+1)),
	)
	ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10)).Children(func() {
		materialCards := []struct {
			id      model.ThemeMaterial
			swatchA style.Color
			swatchB style.Color
		}{
			{model.MaterialFlat, style.Hex("#ffffff"), style.Hex("#dde1e8")},
			{model.MaterialLiquidGlass, style.Hex("#453b98"), style.Hex("#8be2d3")},
			{model.MaterialMica, style.Hex("#d6e0f5"), style.Hex("#4c5d85")},
			{model.MaterialAcrylic, style.Hex("#b8ccf2"), style.Hex("#356ac8")},
		}
		for _, mc := range materialCards {
			mc := mc
			active := vm.Material == mc.id
			card := ui.Column().
				Key("mat-card-"+string(mc.id)).
				Role(ui.RoleButton).
				Label(loc.T("settings.material."+string(mc.id))).
				AccessSelected(active).
				FocusRing(true).
				Style(
					style.Width(172),
					style.Padding(12),
					style.Gap(6),
					style.Cursor(style.CursorPointer),
				).
				OnClick(func() {
					l.core.Dispatch(appcore.Action{
						Type:     appcore.ActionSetMaterial,
						Material: mc.id,
					})
				})
			mat.ApplyCardSurface(card, active, palette.Accent, sem.AccentSoft, true)
			card.Children(func() {
				// Material preview swatch bar
				ui.Box().PassThrough(true).Style(
					style.Width(style.Percent(100)),
					style.Height(22),
					style.Radius(6),
					ui.GradientFill(ui.LinearGradient{From: mc.swatchA, To: mc.swatchB, Angle: 120}),
					style.BorderWidth(1),
					style.BorderColor(mat.CardBorder),
				)
				ui.Text(loc.T("settings.material."+string(mc.id))).PassThrough(true).Style(
					style.TextColor(palette.Text),
					style.FontWeight(style.Weight(600)),
				)
				ui.Text(loc.T("settings.material."+string(mc.id)+".desc")).PassThrough(true).Style(
					style.TextColor(palette.TextMuted),
					style.FontSize(11),
					style.Wrap(true),
				)
			})
		}
	})

	// 2. Color Scheme (Follow System / Light / Dark)
	ui.Text(loc.T("settings.appearance.color_scheme")).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
	ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
		for _, sc := range []model.ColorScheme{model.ColorSchemeSystem, model.ColorSchemeLight, model.ColorSchemeDark} {
			sc := sc
			active := vm.ColorScheme == sc
			kit.Button(c, controls.ButtonOptions{
				Label:   loc.T("settings.color_scheme." + string(sc)),
				Primary: active,
			}).Key("cs-"+string(sc)).AccessSelected(active).OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type:        appcore.ActionSetTheme,
					ColorScheme: sc,
				})
			})
		}
	})

	// 3. Language (System / 简体中文 / English / Esperanto)
	ui.Text(loc.T("settings.appearance.language")).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
	ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
		for _, lang := range model.ValidLanguages() {
			lang := lang
			active := vm.Language == lang
			kit.Button(c, controls.ButtonOptions{
				Label:   loc.T("settings.language." + string(lang)),
				Primary: active,
			}).Key("lang-"+string(lang)).AccessSelected(active).OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type:     appcore.ActionSetLanguage,
					Language: lang,
				})
			})
		}
	})

	// 4. Density, Font Scale & Reduced Motion
	ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(16)).Children(func() {
		ui.Column().Style(style.Gap(6)).Children(func() {
			ui.Text(loc.T("settings.appearance.density")).Style(style.TextColor(palette.TextMuted), style.FontWeight(style.Weight(600)))
			ui.Row().Style(style.Gap(6)).Children(func() {
				for _, d := range []string{"comfortable", "compact"} {
					d := d
					l.renderChipButton(c, kit, palette, sem, mat, "den-"+d, loc.T("settings.density."+d), appCfg.Density == d, func() {
						updateApp(func(cfg *persistence.AppearanceConfig) { cfg.Density = d })
					})
				}
			})
		})

		ui.Column().Style(style.Gap(6)).Children(func() {
			ui.Text(loc.T("settings.appearance.font_scale")).Style(style.TextColor(palette.TextMuted), style.FontWeight(style.Weight(600)))
			ui.Row().Style(style.Gap(6)).Children(func() {
				for _, sc := range []struct {
					val   float64
					label string
				}{
					{0.9, "90%"},
					{1.0, "100%"},
					{1.1, "110%"},
					{1.25, "125%"},
				} {
					sc := sc
					active := appCfg.FontScale >= sc.val-0.03 && appCfg.FontScale <= sc.val+0.03
					l.renderChipButton(c, kit, palette, sem, mat, "fs-"+sc.label, sc.label, active, func() {
						updateApp(func(cfg *persistence.AppearanceConfig) { cfg.FontScale = sc.val })
					})
				}
			})
		})
	})

	rmSig := ui.NewSignal(appCfg.ReducedMotion)
	kit.Checkbox(c, rmSig, controls.CheckboxOptions{
		Label: loc.T("settings.appearance.reduced_motion"),
	})
	rmFirst := true
	ui.Watch(rmSig.Get, func(on, _ bool) {
		if rmFirst {
			rmFirst = false
			return
		}
		updateApp(func(cfg *persistence.AppearanceConfig) { cfg.ReducedMotion = on })
	})
}

// Startup & Gesture Hotkeys (Separate Search & Launchpad configurators supporting Double-Tap, Long-Press, Combo + threshold ms).
func (l *LauncherUI) renderSettingsStartup(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)

	autoSig := ui.NewSignal(vm.AutostartEnabled)
	kit.Checkbox(c, autoSig, controls.CheckboxOptions{
		Label: loc.T("settings.startup.login"),
	})
	autoFirst := true
	ui.Watch(autoSig.Get, func(on, _ bool) {
		if autoFirst {
			autoFirst = false
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetAutostart, Enabled: on})
	})

	// Search Surface Hotkey Configurator (Default: Double-Tap Ctrl, 350ms)
	l.renderHotkeyConfigurator(c, kit, mat, sem, loc,
		model.SurfaceSearch,
		loc.T("settings.hotkey.search"),
		vm.SearchHotkey,
		vm.SearchHotkeyStatus,
		l.searchComboDraft,
	)

	// Launchpad Surface Hotkey Configurator (Default: Double-Tap Alt, 350ms)
	l.renderHotkeyConfigurator(c, kit, mat, sem, loc,
		model.SurfaceLaunchpad,
		loc.T("settings.hotkey.launchpad"),
		vm.LaunchpadHotkey,
		vm.LaunchpadHotkeyStatus,
		l.launchpadComboDraft,
	)
	_ = palette
}

func (l *LauncherUI) renderHotkeyConfigurator(
	c *ui.Context,
	kit controls.Kit,
	mat MaterialSpec,
	sem SemanticColors,
	loc i18n.Localizer,
	surface model.SurfaceMode,
	title string,
	binding model.HotkeyBinding,
	status desktop.HotkeyStatus,
	comboDraft *ui.Signal[string],
) {
	palette := kit.Theme(c)
	prefix := "hk-" + string(surface) + "-"

	applyBinding := func(next model.HotkeyBinding) {
		if next.Trigger == model.HotkeyTriggerDoubleTap && (next.ThresholdMs < 150 || next.ThresholdMs > 1000) {
			next.ThresholdMs = 350
		}
		if next.Trigger == model.HotkeyTriggerLongPress && (next.ThresholdMs < 200 || next.ThresholdMs > 2000) {
			next.ThresholdMs = 450
		}
		if next.Trigger != model.HotkeyTriggerCombo && next.Key == "" {
			next.Key = "Ctrl"
		}
		if next.Trigger == model.HotkeyTriggerCombo && strings.TrimSpace(next.Combo) == "" {
			next.Combo = "Alt+Space"
		}
		b := next
		l.core.Dispatch(appcore.Action{
			Type:          appcore.ActionSetSurfaceHotkey,
			Surface:       surface,
			HotkeyBinding: &b,
		})
	}

	card := ui.Column().Key(prefix + "card").Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(8))
	mat.ApplyCardSurface(card, false, palette.Accent, sem.AccentSoft, false)
	card.Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(title).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
			l.renderTag(palette, sem, mat, HotkeyStateLabelLoc(loc, status.State), sem.AccentSoft, palette.Accent)
			ui.Text(FormatHotkeyBindingLoc(loc, binding)).Style(style.TextColor(palette.TextMuted), style.FontSize(12))
		})
		if status.Reason != "" {
			ui.Text(status.Reason).Style(style.TextColor(sem.WarnText), style.FontSize(11), style.Wrap(true))
		}

		// Trigger selector: Double-Tap / Long-Press / Combo
		ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text(loc.T("settings.hotkey.trigger") + ":").Style(style.TextColor(palette.TextMuted), style.FontSize(12))
			for _, tr := range []struct {
				val model.HotkeyTrigger
				key string
			}{
				{model.HotkeyTriggerDoubleTap, "settings.hotkey.trigger.double"},
				{model.HotkeyTriggerLongPress, "settings.hotkey.trigger.long"},
				{model.HotkeyTriggerCombo, "settings.hotkey.trigger.combo"},
			} {
				tr := tr
				active := binding.Trigger == tr.val
				l.renderChipButton(c, kit, palette, sem, mat, prefix+"tr-"+string(tr.val), loc.T(tr.key), active, func() {
					next := binding
					next.Trigger = tr.val
					if tr.val == model.HotkeyTriggerDoubleTap {
						next.ThresholdMs = 350
						if next.Key == "" {
							next.Key = "Ctrl"
						}
					} else if tr.val == model.HotkeyTriggerLongPress {
						next.ThresholdMs = 450
						if next.Key == "" {
							next.Key = "Ctrl"
						}
					} else if next.Combo == "" {
						next.Combo = comboDraft.Peek()
					}
					applyBinding(next)
				})
			}
		})

		if binding.Trigger == model.HotkeyTriggerCombo {
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Box().Style(style.Width(200)).Children(func() {
					kit.Field(c, comboDraft, controls.FieldOptions{
						Label:       loc.T("settings.hotkey.trigger.combo"),
						Placeholder: "Alt+Space",
					})
				})
				kit.Button(c, controls.ButtonOptions{Label: loc.T("modal.save"), Primary: true}).OnClick(func() {
					next := binding
					next.Trigger = model.HotkeyTriggerCombo
					next.Combo = strings.TrimSpace(comboDraft.Peek())
					applyBinding(next)
				})
			})
		} else {
			// Modifier Key selector (Ctrl / Alt / Shift / Super)
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Text(loc.T("settings.hotkey.key") + ":").Style(style.TextColor(palette.TextMuted), style.FontSize(12))
				for _, k := range []string{"Ctrl", "Alt", "Shift", "Super"} {
					k := k
					active := strings.EqualFold(binding.Key, k)
					l.renderChipButton(c, kit, palette, sem, mat, prefix+"k-"+k, k, active, func() {
						next := binding
						next.Key = k
						applyBinding(next)
					})
				}
			})

			// Threshold selector (ms)
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Text(loc.T("settings.hotkey.threshold") + ":").Style(style.TextColor(palette.TextMuted), style.FontSize(12))
				presets := []int{250, 350, 450, 600, 800}
				for _, ms := range presets {
					ms := ms
					active := binding.ThresholdMs == ms
					l.renderChipButton(c, kit, palette, sem, mat, fmt.Sprintf("%sms-%d", prefix, ms), fmt.Sprintf("%d ms", ms), active, func() {
						next := binding
						next.ThresholdMs = ms
						applyBinding(next)
					})
				}
			})
		}

		// Copyable fallback desktop command (Wayland / conflict fallback)
		cmd := status.CustomCommand
		if cmd == "" {
			if surface == model.SurfaceLaunchpad {
				cmd = "deziromenu --launchpad"
			} else {
				cmd = "deziromenu --search"
			}
		}
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(loc.T("settings.hotkey.custom_cmd")+": "+cmd).
				Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.Grow(1), style.Wrap(true))
			kit.WithCompactControls().Button(c, controls.ButtonOptions{Label: loc.T("settings.hotkey.copy_cmd")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type:    appcore.ActionCopySurfaceHotkeyCommand,
					Surface: surface,
				})
			})
		})
	})
}

// Search Locations & Indexing (including IDX-005 NTFS Helper status & Windows mode toggle).
func (l *LauncherUI) renderSettingsSources(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)

	// IDX-005 NTFS Helper Status Card
	ntfsCard := ui.Column().Key("ntfs-helper-card").Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(6))
	mat.ApplyCardSurface(ntfsCard, false, palette.Accent, sem.AccentSoft, false)
	ntfsCard.Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(loc.T("settings.indexing.ntfs_helper")).Style(
				style.TextColor(palette.Text),
				style.FontWeight(style.Weight(600)),
			)
			helperTag := loc.T("settings.indexing.ntfs_fallback")
			tagBg, tagFg := sem.BadgeBg, palette.TextMuted
			if vm.NTFSHelper != nil && vm.NTFSHelper.Available && vm.NTFSHelper.Running {
				helperTag = loc.T("settings.indexing.ntfs_ready")
				tagBg, tagFg = sem.OkBg, sem.OkText
			}
			l.renderTag(palette, sem, mat, helperTag, tagBg, tagFg)
		})
		ui.Text(NTFSHelperStatusTextLoc(loc, vm.NTFSHelper)).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
		ui.Text(loc.T("settings.indexing.ntfs_disclosure")).Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.Wrap(true))

		if runtime.GOOS == "windows" {
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
				for _, opt := range []struct {
					mode model.SourceMode
					key  string
				}{
					{model.SourceModeDirectoryWalk, "settings.indexing.mode.walk"},
					{model.SourceModeAuto, "settings.indexing.mode.auto"},
					{model.SourceModeNTFSAccelerated, "settings.indexing.mode.ntfs"},
				} {
					opt := opt
					active := vm.Config.Indexing.DefaultMode == opt.mode
					l.renderChipButton(c, kit, palette, sem, mat, "def-mode-"+string(opt.mode), loc.T(opt.key), active, func() {
						m := opt.mode
						l.core.Dispatch(appcore.Action{Type: appcore.ActionSetDefaultIndexMode, SourceMode: &m})
					})
				}
			})
		}
	})

	// Source Action Buttons
	ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
		kit.Button(c, controls.ButtonOptions{Label: "+ " + loc.T("settings.indexing.add_source"), Primary: true}).OnClick(func() {
			if l.hooks.PickDirectory != nil {
				l.runWithNativeDialog(func() {
					if dir, ok := l.hooks.PickDirectory(loc.T("settings.indexing.add_source")); ok && dir != "" {
						np := model.NamePolicy{Enabled: true}
						cp := model.DefaultContentPolicy()
						l.core.Dispatch(appcore.Action{
							Type:          appcore.ActionAddSource,
							NativeRoot:    dir,
							DisplayName:   shortBase(dir),
							NamePolicy:    &np,
							ContentPolicy: &cp,
						})
					}
				})
			}
		})
		kit.Button(c, controls.ButtonOptions{Label: loc.T("search.content.unconfigured.cta")}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalContentSetup})
		})
		kit.Button(c, controls.ButtonOptions{Label: loc.T("settings.indexing.pause")}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionPauseIndex})
		})
		kit.Button(c, controls.ButtonOptions{Label: loc.T("settings.indexing.resume")}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionResumeIndex})
		})
		kit.Button(c, controls.ButtonOptions{Label: loc.T("settings.indexing.content_clear")}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionClearContentIndex})
		})
	})

	statusByID := make(map[string]model.IndexStatus, len(vm.IndexStatuses))
	for _, st := range vm.IndexStatuses {
		statusByID[st.SourceID] = st
	}

	for _, src := range vm.Sources {
		src := src
		st := statusByID[src.SourceID]
		modeView := vm.SourceModeFor(src.SourceID)
		effLabel := SourceModeLabelLoc(loc, modeView.EffectiveMode)

		srcCard := ui.Column().Key("src-card-"+src.SourceID).Style(style.Width(style.Percent(100)), style.Padding(10), style.Gap(6))
		mat.ApplyCardSurface(srcCard, false, palette.Accent, sem.AccentSoft, false)
		srcCard.Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Wrap(true), style.Gap(6)).Children(func() {
				title := src.DisplayName
				if title == "" {
					title = shortBase(src.NativeRoot)
				}
				ui.Text(title).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
				l.renderTag(palette, sem, mat, SourceStateLabel(st.State), sem.BadgeBg, palette.Accent)
				modeBg, modeFg := sem.BadgeBg, palette.TextMuted
				if modeView.EffectiveMode == model.SourceModeNTFSAccelerated {
					modeBg, modeFg = sem.OkBg, sem.OkText
				}
				l.renderTag(palette, sem, mat, effLabel, modeBg, modeFg)
				if src.ContentPolicy.Enabled {
					l.renderTag(palette, sem, mat, loc.T("search.scope.content"), sem.OkBg, sem.OkText)
				}
			})
			ui.Text(src.NativeRoot).Style(style.TextColor(palette.TextMuted), style.FontSize(12))
			if modeView.FallbackActive && modeView.FallbackReason != "" {
				ui.Text(modeView.FallbackReason).Style(style.TextColor(sem.WarnText), style.FontSize(11), style.Wrap(true))
			}

			compact := kit.WithCompactControls()
			ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
				if runtime.GOOS == "windows" {
					wantNTFS := src.Mode != model.SourceModeNTFSAccelerated
					btnLbl := loc.T("settings.indexing.mode.ntfs")
					if !wantNTFS {
						btnLbl = loc.T("settings.indexing.mode.walk")
					}
					compact.Button(c, controls.ButtonOptions{Label: btnLbl}).OnClick(func() {
						nextMode := model.SourceModeDirectoryWalk
						if wantNTFS {
							nextMode = model.SourceModeNTFSAccelerated
						}
						l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateSource, SourceID: src.SourceID, SourceMode: &nextMode})
					})
				}
				compact.Button(c, controls.ButtonOptions{Label: loc.T("settings.indexing.content_toggle")}).OnClick(func() {
					cp := src.ContentPolicy
					cp.Enabled = !cp.Enabled
					if cp.Enabled && len(cp.FormatGroups) == 0 {
						cp.FormatGroups = []string{"text", "html", "pdf", "ooxml"}
					}
					l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateSource, SourceID: src.SourceID, ContentPolicy: &cp})
				})
				compact.Button(c, controls.ButtonOptions{Label: loc.T("settings.indexing.rebuild")}).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionRebuildIndex, SourceID: src.SourceID, RebuildScope: "all"})
				})
				compact.Button(c, controls.ButtonOptions{Label: loc.T("action.remove_source")}).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveSource, SourceID: src.SourceID})
				})
			})
		})
	}
}

// History & Data
func (l *LauncherUI) renderSettingsHistory(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)

	histSig := ui.NewSignal(vm.Config.History.Enabled)
	kit.Checkbox(c, histSig, controls.CheckboxOptions{Label: loc.T("settings.history.enabled")})
	histFirst := true
	ui.Watch(histSig.Get, func(on, _ bool) {
		if histFirst {
			histFirst = false
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetHistoryEnabled, Enabled: on})
	})

	incSig := ui.NewSignal(vm.Incognito)
	kit.Checkbox(c, incSig, controls.CheckboxOptions{Label: loc.T("settings.history.incognito")})
	incFirst := true
	ui.Watch(incSig.Get, func(on, _ bool) {
		if incFirst {
			incFirst = false
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetIncognito, Enabled: on})
	})

	kit.Checkbox(c, l.resetRankingChk, controls.CheckboxOptions{Label: loc.T("settings.history.reset_ranking")})

	ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
		kit.Button(c, controls.ButtonOptions{Label: loc.T("settings.history.clear")}).OnClick(func() {
			l.core.Dispatch(appcore.Action{
				Type:              appcore.ActionClearHistory,
				ResetUsageRanking: l.resetRankingChk.Peek(),
			})
		})
		kit.Button(c, controls.ButtonOptions{Label: loc.T("settings.history.reset_ranking")}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionResetUsageRanking})
		})
		kit.Button(c, controls.ButtonOptions{
			Label: fmt.Sprintf("%s (%d)", loc.T("settings.history.restore_hidden"), len(vm.HiddenApps)),
		}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalHiddenApps})
		})
		kit.Button(c, controls.ButtonOptions{Label: loc.T("settings.data.export")}).OnClick(func() {
			if l.hooks.SaveFile != nil {
				l.runWithNativeDialog(func() {
					if path, ok := l.hooks.SaveFile(loc.T("settings.data.export"), "deziromenu-config.json"); ok && path != "" {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionExportConfig, ExportPath: path})
					}
				})
			}
		})
		kit.Button(c, controls.ButtonOptions{Label: loc.T("settings.data.import")}).OnClick(func() {
			if l.hooks.PickFile != nil {
				l.runWithNativeDialog(func() {
					if path, ok := l.hooks.PickFile(loc.T("settings.data.import")); ok && path != "" {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionImportConfig, ImportPath: path})
					}
				})
			}
		})
	})
	_ = palette
	_ = mat
	_ = sem
}

// Software Updates (GitHub Releases Auto-Updater, v0.1.0)
func (l *LauncherUI) renderSettingsUpdates(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	st := vm.UpdateStatus
	curVer := st.CurrentVersion
	if curVer == "" {
		curVer = model.AppVersion
	}

	card := ui.Column().Key("update-card").Style(style.Width(style.Percent(100)), style.Padding(14), style.Gap(10))
	mat.ApplyCardSurface(card, false, palette.Accent, sem.AccentSoft, false)
	card.Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).Children(func() {
			if l.logoBitmap != nil {
				ui.Image(l.logoBitmap).Style(style.Width(36), style.Height(36), style.Shrink(0))
			}
			ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
				ui.Text(loc.Tf("update.current_version", curVer)).Style(
					style.TextColor(palette.Text),
					style.FontWeight(style.Weight(600)),
				)
				ui.Text(updateStatusLine(loc, st)).Style(
					style.TextColor(palette.TextMuted),
					style.FontSize(12),
					style.Wrap(true),
				)
			})
			kit.Button(c, controls.ButtonOptions{
				Label:   loc.T("update.check_now"),
				Primary: st.State != model.UpdateStateAvailable && st.State != model.UpdateStateReadyToInstall,
				Busy:    st.State == model.UpdateStateChecking || st.State == model.UpdateStateDownloading || st.State == model.UpdateStateVerifying,
			}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCheckUpdates, ManualCheck: true})
			})
		})

		autoUpdSig := ui.NewSignal(vm.AutoUpdate.Enabled)
		kit.Checkbox(c, autoUpdSig, controls.CheckboxOptions{Label: loc.T("update.auto_check")})
		autoUpdFirst := true
		ui.Watch(autoUpdSig.Get, func(on, _ bool) {
			if autoUpdFirst {
				autoUpdFirst = false
				return
			}
			l.core.Dispatch(appcore.Action{
				Type:               appcore.ActionSetAutoUpdate,
				Enabled:            on,
				CheckIntervalHours: vm.AutoUpdate.CheckIntervalHours,
			})
		})

		if st.Available != nil {
			if st.Available.ReleaseNotes != "" {
				ui.Text(st.Available.ReleaseNotes).Style(
					style.TextColor(palette.TextMuted),
					style.FontSize(12),
					style.Wrap(true),
				)
			}
			if st.Available.PackageKind == "aur" && st.Available.InstallHint != "" {
				ui.Text(loc.Tf("update.aur_hint", st.Available.InstallHint)).Style(
					style.TextColor(sem.OkText),
					style.FontSize(12),
					style.Wrap(true),
				)
			}
			ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
				if st.Available.PackageKind != "aur" {
					kit.Button(c, controls.ButtonOptions{
						Label:   loc.T("update.install_now"),
						Primary: true,
					}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionInstallUpdate})
					})
				}
				kit.Button(c, controls.ButtonOptions{Label: loc.T("update.skip_version")}).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSkipUpdate})
				})
			})
		}

		if st.Error != "" {
			ui.Text(loc.Tf("update.error", st.Error)).Role(ui.RoleAlert).Style(style.TextColor(sem.ErrorText), style.Wrap(true))
		}
	})
}

func updateStatusLine(loc i18n.Localizer, st model.UpdateStatus) string {
	switch st.State {
	case model.UpdateStateChecking:
		return loc.T("update.checking")
	case model.UpdateStateUpToDate:
		return loc.T("update.up_to_date")
	case model.UpdateStateAvailable:
		if st.Available != nil {
			return loc.Tf("update.available", st.Available.Version)
		}
		return loc.T("update.up_to_date")
	case model.UpdateStateDownloading:
		return loc.Tf("update.downloading", st.ProgressPct)
	case model.UpdateStateVerifying:
		return loc.T("update.verifying")
	case model.UpdateStateReadyToInstall, model.UpdateStateInstalling:
		return loc.T("update.ready")
	case model.UpdateStateError:
		return loc.Tf("update.error", st.Error)
	default:
		return loc.T("update.up_to_date")
	}
}
