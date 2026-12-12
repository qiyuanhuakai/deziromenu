package mygoui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// renderSettingsView renders the 100% authentic deziro-ui uikit Settings experience:
// Left uikit.SettingsRail + right flat uikit.SettingsSectionCard & SettingsField rows
// (ZERO card-inside-card nesting!) using real uikit Select dropdowns, SettingsToggleField switches,
// SettingsChoices segmented controls, Slider, Checkbox multi-select, HotkeyBindingWithOptions recorder,
// SettingsStatusBadge, and UpdateVersionRow/UpdateProgress/UpdateAction!
func (l *LauncherUI) renderSettingsView(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	activeTab := l.settingsTab.Get()
	if activeTab == "" {
		activeTab = "appearance"
	}

	sections := []uikit.SettingsSection{
		{ID: "appearance", Label: loc.T("settings.group.appearance")},
		{ID: "startup", Label: loc.T("settings.group.startup")},
		{ID: "sources", Label: loc.T("settings.group.indexing")},
		{ID: "history", Label: loc.T("settings.group.history")},
		{ID: "updates", Label: loc.T("settings.group.updates")},
	}

	ui.Row().Key("settings-layout").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Overflow(style.Clip),
		).Children(func() {
		// Left authentic deziro-ui SettingsRail
		ui.Box().Key("settings-rail-wrap").
			Style(
				style.Width(210),
				style.Height(style.Percent(100)),
				style.Padding(12, 10),
				style.BorderWidth(0, 1, 0, 0),
				style.BorderColor(sem.Divider),
				style.Shrink(0),
			).Children(func() {
			uk.SettingsRail(c, loc.T("settings.title"), func() string { return activeTab }, sections, func(id string) {
				l.settingsTab.Set(id)
			})
		})

		// Right flat scrollable Settings content pane (no card-inside-card!)
		ui.ScrollView().Key("settings-pane-" + activeTab).
			Style(
				style.Grow(1),
				style.MinWidth(0),
				style.Height(style.Percent(100)),
				style.MinHeight(0),
			).Children(func() {
			ui.Column().Style(
				style.Width(style.Percent(100)),
				style.Padding(16, 22),
				style.Gap(12),
			).Children(func() {
				switch activeTab {
				case "appearance":
					l.renderSettingsAppearance(c, uk, mat, sem, loc, vm)
				case "startup":
					l.renderSettingsStartup(c, uk, sem, loc, vm)
				case "sources":
					l.renderSettingsSources(c, uk, sem, loc, vm)
				case "history":
					l.renderSettingsHistory(c, uk, sem, loc, vm)
				case "updates":
					l.renderSettingsUpdates(c, uk, sem, loc, vm)
				}
			})
		})
	})
	_ = kit
	_ = palette
}

// -----------------------------------------------------------------------------
// 1. Appearance & Language (100% real uikit Select, SettingsChoices, Slider, SettingsToggleField)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsAppearance(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	curMat := vm.Material
	if curMat == "" {
		curMat = model.MaterialSystem
	}
	curScheme := vm.ColorScheme
	if curScheme == "" {
		curScheme = model.ColorSchemeSystem
	}
	curLang := vm.Language
	if curLang == "" {
		curLang = model.LangSystem
	}

	uk.SettingsSectionCard(c, loc.T("settings.group.appearance"), nil, func() {
		// Row 1: Surface Material — authentic uikit.Select dropdown (default: Follow System!)
		matSig := ui.NewSignal(string(curMat))
		matFirst := true
		ui.Watch(matSig.Get, func(next, _ string) {
			if matFirst {
				matFirst = false
				return
			}
			m := model.ThemeMaterial(next)
			if m.IsValid() && m != l.vm.Peek().Material {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetMaterial, Material: m})
			}
		})
		matOpts := []uikit.SelectOption{
			{Value: string(model.MaterialSystem), Label: loc.T("settings.material.system")},
			{Value: string(model.MaterialFlat), Label: loc.T("settings.material.flat")},
			{Value: string(model.MaterialLiquidGlass), Label: loc.T("settings.material.liquid_glass")},
			{Value: string(model.MaterialMica), Label: loc.T("settings.material.mica")},
			{Value: string(model.MaterialAcrylic), Label: loc.T("settings.material.acrylic")},
		}
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.appearance.material"), "", loc.T("settings.material."+string(curMat)+".desc"))
			ui.Box().Style(style.Width(210), style.Shrink(0)).Children(func() {
				uk.Select(c, matSig, loc.T("settings.appearance.material"), matOpts, false)
			})
		})

		// Row 2: Color Scheme — authentic uikit.Select dropdown (Follow System / Light / Dark)
		schemeSig := ui.NewSignal(string(curScheme))
		schemeFirst := true
		ui.Watch(schemeSig.Get, func(next, _ string) {
			if schemeFirst {
				schemeFirst = false
				return
			}
			cs := model.ColorScheme(next)
			if cs != l.vm.Peek().ColorScheme {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: cs})
			}
		})
		schemeOpts := []uikit.SelectOption{
			{Value: string(model.ColorSchemeSystem), Label: loc.T("settings.color_scheme.system")},
			{Value: string(model.ColorSchemeLight), Label: loc.T("settings.color_scheme.light")},
			{Value: string(model.ColorSchemeDark), Label: loc.T("settings.color_scheme.dark")},
		}
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.appearance.color_scheme"), "", "")
			ui.Box().Style(style.Width(210), style.Shrink(0)).Children(func() {
				uk.Select(c, schemeSig, loc.T("settings.appearance.color_scheme"), schemeOpts, false)
			})
		})

		// Row 3: Interface Language — authentic uikit.Select dropdown (Follow System / zh-CN / en / eo)
		langSig := ui.NewSignal(string(curLang))
		langFirst := true
		ui.Watch(langSig.Get, func(next, _ string) {
			if langFirst {
				langFirst = false
				return
			}
			lang := model.Language(next)
			if lang != l.vm.Peek().Language {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetLanguage, Language: lang})
			}
		})
		langOpts := []uikit.SelectOption{
			{Value: string(model.LangSystem), Label: loc.T("settings.language.system")},
			{Value: string(model.LangZhCN), Label: loc.T("settings.language.zh-CN")},
			{Value: string(model.LangEn), Label: loc.T("settings.language.en")},
			{Value: string(model.LangEo), Label: loc.T("settings.language.eo")},
		}
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.appearance.language"), "", "")
			ui.Box().Style(style.Width(210), style.Shrink(0)).Children(func() {
				uk.Select(c, langSig, loc.T("settings.appearance.language"), langOpts, false)
			})
		})

		// Row 4: Interface Density — authentic uikit.SettingsChoices segmented control
		curDensity := string(ParseDensity(vm.Config.Appearance.Density))
		densityOpts := []uikit.SelectOption{
			{Value: string(DensityComfortable), Label: loc.T("settings.density.comfortable")},
			{Value: string(DensityCompact), Label: loc.T("settings.density.compact")},
		}
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.appearance.density"), "", "")
			uk.SettingsChoices(c, loc.T("settings.appearance.density"), func() string { return curDensity }, densityOpts, true, nil, func(val string) {
				app := vm.Config.Appearance
				app.Density = val
				l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &app})
			})
		})

		// Row 5: Font Scale — authentic uikit.Slider (0.85 .. 1.30, step 0.05)
		curScale := vm.Config.Appearance.FontScale
		if curScale < 0.85 || curScale > 1.35 {
			curScale = 1.0
		}
		scaleSig := ui.NewSignal(curScale)
		scaleFirst := true
		ui.Watch(scaleSig.Get, func(next, _ float64) {
			if scaleFirst {
				scaleFirst = false
				return
			}
			rounded := math.Round(next*20) / 20
			if math.Abs(rounded-l.vm.Peek().Config.Appearance.FontScale) >= 0.04 {
				app := l.vm.Peek().Config.Appearance
				app.FontScale = rounded
				l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &app})
			}
		})
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsFieldLabel(c, fmt.Sprintf("%s (%d%%)", loc.T("settings.appearance.font_scale"), int(math.Round(curScale*100))), "", "")
			ui.Box().Style(style.Width(190), style.Shrink(0)).Children(func() {
				uk.Slider(scaleSig, 0.85, 1.30, 0.05, loc.T("settings.appearance.font_scale"))
			})
		})

		// Row 6: Reduce Motion — authentic uikit.SettingsToggleField switch
		rmSig := ui.NewSignal(vm.Config.Appearance.ReducedMotion)
		rmFirst := true
		ui.Watch(rmSig.Get, func(next, _ bool) {
			if rmFirst {
				rmFirst = false
				return
			}
			app := l.vm.Peek().Config.Appearance
			if app.ReducedMotion != next {
				app.ReducedMotion = next
				l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &app})
			}
		})
		uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true}).Children(func() {
			uk.SettingsToggleField(c, rmSig, loc.T("settings.appearance.reduced_motion"), "", "", nil)
		})
	})
	_ = mat
	_ = sem
	_ = palette
}

// -----------------------------------------------------------------------------
// 2. Startup & Dual Gesture Hotkeys (real uikit HotkeyBindingWithOptions + Select + Slider + Toggle)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsStartup(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	// Section A: Launch on Login switch
	uk.SettingsSectionCard(c, loc.T("settings.group.startup"), nil, func() {
		autoSig := ui.NewSignal(vm.AutostartEnabled)
		autoFirst := true
		ui.Watch(autoSig.Get, func(next, _ bool) {
			if autoFirst {
				autoFirst = false
				return
			}
			if next != l.vm.Peek().AutostartEnabled {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetAutostart, Enabled: next})
			}
		})
		uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true}).Children(func() {
			uk.SettingsToggleField(c, autoSig, loc.T("settings.startup.login"), "", "", nil)
		})
	})

	// Section B: Search Hotkey (flat section, zero nested card!)
	l.renderSurfaceHotkeySection(c, uk, sem, loc, model.SurfaceSearch, loc.T("settings.hotkey.search"), vm.SearchHotkey, vm.SearchHotkeyStatus)

	// Section C: Launchpad Hotkey (flat section, zero nested card!)
	l.renderSurfaceHotkeySection(c, uk, sem, loc, model.SurfaceLaunchpad, loc.T("settings.hotkey.launchpad"), vm.LaunchpadHotkey, vm.LaunchpadHotkeyStatus)
}

func (l *LauncherUI) renderSurfaceHotkeySection(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer, surface model.SurfaceMode, title string, binding model.HotkeyBinding, st desktop.HotkeyStatus) {
	palette := c.Theme()
	curTrigger := binding.Trigger
	if curTrigger == "" {
		curTrigger = model.HotkeyTriggerDoubleTap
	}
	curKey := binding.Key
	if curKey == "" {
		if surface == model.SurfaceLaunchpad {
			curKey = "Alt"
		} else {
			curKey = "Ctrl"
		}
	}
	curThreshold := binding.ThresholdMs
	if curThreshold <= 0 {
		curThreshold = 350
	}

	dispatchBinding := func(next model.HotkeyBinding) {
		l.core.Dispatch(appcore.Action{
			Type:          appcore.ActionSetSurfaceHotkey,
			Surface:       surface,
			HotkeyBinding: &next,
		})
	}

	surfaceID := string(surface)
	recording := func() bool { return l.recordingSurface.Get() == surfaceID }

	uk.SettingsSectionCard(c, title, nil, func() {
		// Row 1: Authentic uikit HotkeyRowWithOptions + HotkeyBindingWithOptions interactive keycap recorder + status badge!
		uk.HotkeyRowWithOptions(c, title, uikit.HotkeyRowOptions{
			ClearLabel: loc.T("hotkey.record.clear"),
			CanClear:   func() bool { return binding.Combo != "" && curTrigger == model.HotkeyTriggerCombo },
			ErrorText: func() string {
				if st.State == model.HotkeyConflict || st.State == model.HotkeyUnavailable {
					return st.Reason
				}
				return ""
			},
			OnClear: func() {
				l.recordingSurface.Set("")
				dispatchBinding(model.HotkeyBinding{
					Trigger:     model.HotkeyTriggerDoubleTap,
					Key:         curKey,
					ThresholdMs: 350,
				})
			},
		}, func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				uk.SettingsStatusBadge(c, HotkeyStateLabelLoc(loc, st.State), st.State == model.HotkeyActive)
				uk.HotkeyBindingWithOptions(c, uikit.HotkeyBindingOptions{
					Label:       title,
					Placeholder: loc.T("hotkey.record.listening"),
					Value: func() string {
						if curTrigger == model.HotkeyTriggerCombo && binding.Combo != "" {
							return binding.Combo
						}
						return FormatHotkeyBindingLoc(loc, binding)
					},
					Recording: recording,
				}).OnClick(func() {
					if l.recordingSurface.Peek() == surfaceID {
						l.recordingSurface.Set("")
					} else {
						l.recordingSurface.Set(surfaceID)
					}
				})
			})
		})

		// Row 2: Trigger Style dropdown (Double-Tap / Long-Press / Key Combo)
		trigSig := ui.NewSignal(string(curTrigger))
		trigFirst := true
		ui.Watch(trigSig.Get, func(next, _ string) {
			if trigFirst {
				trigFirst = false
				return
			}
			tr := model.HotkeyTrigger(next)
			if tr != curTrigger {
				b := binding
				b.Trigger = tr
				if tr == model.HotkeyTriggerCombo && b.Combo == "" {
					if surface == model.SurfaceLaunchpad {
						b.Combo = "Alt+L"
					} else {
						b.Combo = "Alt+Space"
					}
				} else if tr != model.HotkeyTriggerCombo {
					b.Key = curKey
					if b.ThresholdMs <= 0 {
						b.ThresholdMs = 350
					}
				}
				dispatchBinding(b)
			}
		})
		trigOpts := []uikit.SelectOption{
			{Value: string(model.HotkeyTriggerDoubleTap), Label: loc.T("settings.hotkey.trigger.double")},
			{Value: string(model.HotkeyTriggerLongPress), Label: loc.T("settings.hotkey.trigger.long")},
			{Value: string(model.HotkeyTriggerCombo), Label: loc.T("settings.hotkey.trigger.combo")},
		}
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.hotkey.trigger"), "", "")
			ui.Box().Style(style.Width(190), style.Shrink(0)).Children(func() {
				uk.Select(c, trigSig, loc.T("settings.hotkey.trigger"), trigOpts, false)
			})
		})

		// Row 3 & 4 (for Double-Tap / Long-Press): Modifier Key dropdown + Threshold Slider
		if curTrigger != model.HotkeyTriggerCombo {
			keySig := ui.NewSignal(curKey)
			keyFirst := true
			ui.Watch(keySig.Get, func(next, _ string) {
				if keyFirst {
					keyFirst = false
					return
				}
				if next != curKey {
					b := binding
					b.Trigger = curTrigger
					b.Key = next
					b.ThresholdMs = curThreshold
					dispatchBinding(b)
				}
			})
			keyOpts := []uikit.SelectOption{
				{Value: "Ctrl", Label: "Ctrl"},
				{Value: "Alt", Label: "Alt"},
				{Value: "Shift", Label: "Shift"},
				{Value: "Super", Label: "Super"},
			}
			uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
				uk.SettingsFieldLabel(c, loc.T("settings.hotkey.key"), "", "")
				ui.Box().Style(style.Width(190), style.Shrink(0)).Children(func() {
					uk.Select(c, keySig, loc.T("settings.hotkey.key"), keyOpts, false)
				})
			})

			msSig := ui.NewSignal(float64(curThreshold))
			msFirst := true
			ui.Watch(msSig.Get, func(next, _ float64) {
				if msFirst {
					msFirst = false
					return
				}
				ms := int(math.Round(next/50.0)) * 50
				if ms < 200 {
					ms = 200
				}
				if ms > 800 {
					ms = 800
				}
				if ms != curThreshold {
					b := binding
					b.Trigger = curTrigger
					b.Key = curKey
					b.ThresholdMs = ms
					dispatchBinding(b)
				}
			})
			uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
				uk.SettingsFieldLabel(c, fmt.Sprintf("%s (%d ms)", loc.T("settings.hotkey.threshold"), curThreshold), "", "")
				ui.Box().Style(style.Width(190), style.Shrink(0)).Children(func() {
					uk.Slider(msSig, 200, 800, 50, loc.T("settings.hotkey.threshold"))
				})
			})
		}

		// Last Row: Copyable Custom Desktop Shortcut Command with sleek copy icon button
		customCmd := st.CustomCommand
		if customCmd == "" {
			if surface == model.SurfaceLaunchpad {
				customCmd = "deziromenu --launchpad"
			} else {
				customCmd = "deziromenu --search"
			}
		}
		uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true}).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(loc.T("settings.hotkey.custom_cmd")).Style(style.TextColor(palette.Text), style.FontSize(12), style.FontWeight(style.Weight(500)))
				ui.Text(customCmd).Style(style.TextColor(palette.TextMuted), style.FontSize(11))
			})
			renderIconBtn("copy-cmd-"+surfaceID, svgCopy, loc.T("settings.hotkey.copy_cmd"), 28, palette, sem, false, false, false, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCopySurfaceHotkeyCommand, Surface: surface})
			})
		})
	})
}

// -----------------------------------------------------------------------------
// 3. Search Locations & Indexing (IDX-005 NTFS Helper + Multi-Select Content Formats)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsSources(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	// Section A: Windows NTFS Metadata Acceleration Helper (IDX-005)
	ntfsAvail := vm.NTFSHelper != nil && vm.NTFSHelper.Available
	uk.SettingsSectionCard(c, loc.T("settings.indexing.ntfs_helper"), nil, func() {
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.indexing.ntfs_helper"), "", loc.T("settings.indexing.ntfs_disclosure"))
			uk.SettingsStatusBadge(c, NTFSHelperStatusTextLoc(loc, vm.NTFSHelper), ntfsAvail)
		})

		curMode := string(vm.Config.Indexing.DefaultMode)
		if curMode == "" {
			curMode = string(model.SourceModeAuto)
		}
		modeSig := ui.NewSignal(curMode)
		modeFirst := true
		ui.Watch(modeSig.Get, func(next, _ string) {
			if modeFirst {
				modeFirst = false
				return
			}
			m := model.SourceMode(next)
			if m != l.vm.Peek().Config.Indexing.DefaultMode {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetDefaultIndexMode, SourceMode: &m})
			}
		})
		modeOpts := []uikit.SelectOption{
			{Value: string(model.SourceModeAuto), Label: loc.T("settings.indexing.mode.auto")},
			{Value: string(model.SourceModeNTFSAccelerated), Label: loc.T("settings.indexing.mode.ntfs")},
			{Value: string(model.SourceModeDirectoryWalk), Label: loc.T("settings.indexing.mode.walk")},
		}
		uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.indexing.mode.auto"), "", "")
			ui.Box().Style(style.Width(220), style.Shrink(0)).Children(func() {
				uk.Select(c, modeSig, loc.T("settings.indexing.mode.auto"), modeOpts, false)
			})
		})
	})

	// Section B: Configured Search Locations (icon buttons for Pause/Resume/Rebuild/Remove + Add Folder!)
	uk.SettingsSectionCard(c, loc.T("settings.indexing.sources"), nil, func() {
		uk.SettingsField(c, uikit.SettingsFieldOptions{Last: len(vm.Sources) == 0}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.indexing.sources"), "", "")
			uk.CompactSettingsAction(c, "+ "+loc.T("settings.indexing.add_source"), false).OnClick(func() {
				l.pickDirectory(loc.T("settings.indexing.add_source"), func(picked string) {
					np := model.NamePolicy{Enabled: true}
					m := vm.Config.Indexing.DefaultMode
					if m == "" {
						m = model.SourceModeAuto
					}
					l.core.Dispatch(appcore.Action{
						Type:        appcore.ActionAddSource,
						NativeRoot:  picked,
						DisplayName: shortBase(picked),
						SourceMode:  &m,
						NamePolicy:  &np,
					})
				})
			})
		})

		statusByID := make(map[string]model.IndexStatus, len(vm.IndexStatuses))
		for _, ist := range vm.IndexStatuses {
			statusByID[ist.SourceID] = ist
		}
		modeByID := make(map[string]appcore.SourceModeView, len(vm.SourceModeViews))
		for _, mv := range vm.SourceModeViews {
			modeByID[mv.SourceID] = mv
		}
		for i, src := range vm.Sources {
			src := src
			st := statusByID[src.SourceID]
			mv := modeByID[src.SourceID]
			isLast := i == len(vm.Sources)-1
			uk.SettingsField(c, uikit.SettingsFieldOptions{Last: isLast}).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					title := src.DisplayName
					if title == "" {
						title = src.NativeRoot
					}
					ui.Text(title).Style(style.TextColor(palette.Text), style.FontSize(12), style.FontWeight(style.Weight(500)), style.MaxLines(1), style.Ellipsis("…"))
					sub := fmt.Sprintf("%s · %s · %d", src.NativeRoot, SourceModeLabelLoc(loc, mv.EffectiveMode), st.Counts.Indexed)
					ui.Text(sub).Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.MaxLines(1), style.Ellipsis("…"))
				})
				ui.Row().Style(style.Align(style.Center), style.Gap(2), style.Shrink(0)).Children(func() {
					if st.State == model.SourceStatePaused {
						renderIconBtn("src-resume-"+src.SourceID, svgPlay, loc.T("settings.indexing.resume"), 26, palette, sem, false, false, false, func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionResumeIndex, SourceID: src.SourceID})
						})
					} else {
						renderIconBtn("src-pause-"+src.SourceID, svgPause, loc.T("settings.indexing.pause"), 26, palette, sem, false, false, false, func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionPauseIndex, SourceID: src.SourceID})
						})
					}
					renderIconBtn("src-rebuild-"+src.SourceID, svgRefresh, loc.T("settings.indexing.rebuild"), 26, palette, sem, false, false, false, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRebuildIndex, SourceID: src.SourceID, RebuildScope: "all"})
					})
					renderIconBtn("src-remove-"+src.SourceID, svgTrash, loc.T("action.delete"), 26, palette, sem, false, true, false, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveSource, SourceID: src.SourceID})
					})
				})
			})
		}
	})

	// Section C: Content Indexing + Multi-Select Format Checkboxes (real uikit.Checkbox!)
	uk.SettingsSectionCard(c, loc.T("settings.indexing.content_toggle"), nil, func() {
		ceSig := ui.NewSignal(vm.ContentConfigured)
		ceFirst := true
		ui.Watch(ceSig.Get, func(next, _ bool) {
			if ceFirst {
				ceFirst = false
				return
			}
			for _, src := range l.vm.Peek().Sources {
				cp := src.ContentPolicy
				cp.Enabled = next
				l.core.Dispatch(appcore.Action{
					Type:          appcore.ActionConfigureContent,
					SourceID:      src.SourceID,
					ContentPolicy: &cp,
				})
			}
		})
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsToggleField(c, ceSig, loc.T("settings.indexing.content_toggle"), "", "", nil)
		})

		// Multi-select content formats using authentic uikit.Checkbox
		allFmts := []string{"txt", "md", "pdf", "docx", "xlsx", "pptx", "code"}
		activeFmts := defaultContentFormatsForSources(vm.Sources)
		uk.SettingsField(c, uikit.SettingsFieldOptions{Stacked: true}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("diag.formats"), "", "")
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10)).Children(func() {
				for _, fmtName := range allFmts {
					fmtName := fmtName
					enabled := slices.Contains(activeFmts, fmtName)
					fSig := ui.NewSignal(enabled)
					fFirst := true
					ui.Watch(fSig.Get, func(checked, _ bool) {
						if fFirst {
							fFirst = false
							return
						}
						for _, src := range l.vm.Peek().Sources {
							cp := src.ContentPolicy
							if checked && !slices.Contains(cp.FormatGroups, fmtName) {
								cp.FormatGroups = append(cp.FormatGroups, fmtName)
							} else if !checked {
								cp.FormatGroups = removeSliceItem(cp.FormatGroups, fmtName)
							}
							l.core.Dispatch(appcore.Action{
								Type:          appcore.ActionConfigureContent,
								SourceID:      src.SourceID,
								ContentPolicy: &cp,
							})
						}
					})
					uk.Checkbox(c, fSig, strings.ToUpper(fmtName))
				}
			})
		})

		uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true}).Children(func() {
			uk.SettingsFieldLabel(c, loc.T("settings.indexing.content_clear"), "", "")
			uk.SettingsRemoveButton(c, loc.T("settings.indexing.content_clear"), false, false).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionClearContentIndex})
			})
		})
	})
}

func defaultContentFormatsForSources(sources []model.Source) []string {
	for _, s := range sources {
		if len(s.ContentPolicy.FormatGroups) > 0 {
			return s.ContentPolicy.FormatGroups
		}
	}
	return []string{"txt", "md", "pdf", "docx", "xlsx", "pptx", "code"}
}

func shortBase(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 && i+1 < len(p) {
		return p[i+1:]
	}
	return p
}

// -----------------------------------------------------------------------------
// 4. History & Data (uikit SettingsToggleField + Checkbox + SettingsDataActions)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsHistory(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	uk.SettingsSectionCard(c, loc.T("settings.group.history"), nil, func() {
		histSig := ui.NewSignal(vm.Config.History.Enabled)
		histFirst := true
		ui.Watch(histSig.Get, func(next, _ bool) {
			if histFirst {
				histFirst = false
				return
			}
			if next != l.vm.Peek().Config.History.Enabled {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetHistoryEnabled, Enabled: next})
			}
		})
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsToggleField(c, histSig, loc.T("settings.history.enabled"), "", "", nil)
		})

		incogSig := ui.NewSignal(vm.Incognito)
		incogFirst := true
		ui.Watch(incogSig.Get, func(next, _ bool) {
			if incogFirst {
				incogFirst = false
				return
			}
			if next != l.vm.Peek().Incognito {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetIncognito, Enabled: next})
			}
		})
		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.SettingsToggleField(c, incogSig, loc.T("settings.history.incognito"), "", "", nil)
		})

		uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
			uk.Checkbox(c, l.resetRankingChk, loc.T("settings.history.reset_ranking"))
			uk.SettingsRemoveButton(c, loc.T("settings.history.clear"), false, false).OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type:              appcore.ActionClearHistory,
					ResetUsageRanking: l.resetRankingChk.Peek(),
				})
			})
		})

		uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true, Stacked: true}).Children(func() {
			uk.SettingsDataActions(c, func() {
				uk.SettingsDataAction(c, loc.T("settings.history.restore_hidden"), "", false).OnClick(func() {
					for _, h := range l.vm.Peek().HiddenApps {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRestoreApp, AppID: h.Entry.AppID})
					}
				})
				uk.SettingsDataAction(c, loc.T("settings.history.export"), "export", false).OnClick(func() {
					l.saveFile(loc.T("settings.history.export"), "deziromenu-config.toml", func(path string) {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionExportConfig, ExportPath: path})
					})
				})
				uk.SettingsDataAction(c, loc.T("settings.history.import"), "import", false).OnClick(func() {
					l.pickFile(loc.T("settings.history.import"), func(path string) {
						l.core.Dispatch(appcore.Action{
							Type:       appcore.ActionImportConfig,
							ImportPath: path,
						})
					})
				})
			})
		})
	})
	_ = sem
}

// -----------------------------------------------------------------------------
// 5. Software Updates (Authentic uikit.UpdateVersionRow, UpdateProgress, UpdateAction)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsUpdates(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	us := vm.UpdateStatus
	curVer := us.CurrentVersion
	if curVer == "" {
		curVer = model.AppVersion
	}

	uk.SettingsSectionCard(c, loc.T("settings.group.updates"), nil, func() {
		// Authentic uikit UpdateVersionRow
		uk.UpdateVersionRow(c, loc.T("app.name"), "v"+curVer)

		// Live Update status & progress
		switch us.State {
		case model.UpdateStateDownloading, model.UpdateStateVerifying, model.UpdateStateInstalling:
			statusText := loc.Tf("update.downloading", us.ProgressPct)
			if us.State == model.UpdateStateVerifying {
				statusText = loc.T("update.verifying")
			} else if us.State == model.UpdateStateInstalling {
				statusText = loc.T("update.ready")
			}
			uk.UpdateProgress(c, uikit.UpdateProgressOptions{
				Status:   statusText,
				Amount:   fmt.Sprintf("%d%%", us.ProgressPct),
				Fraction: float64(us.ProgressPct) / 100.0,
			})
		case model.UpdateStateAvailable:
			if us.Available != nil {
				uk.SettingsField(c, uikit.SettingsFieldOptions{Stacked: true}).Children(func() {
					ui.Text(loc.Tf("update.available", us.Available.Version)).Style(
						style.TextColor(palette.Accent),
						style.FontSize(13),
						style.FontWeight(style.Weight(600)),
					)
					if us.Available.ReleaseNotes != "" {
						ui.Text(us.Available.ReleaseNotes).Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.MaxLines(6))
					}
					if us.Available.InstallHint != "" {
						ui.Text(loc.Tf("update.aur_hint", us.Available.InstallHint)).Style(style.TextColor(palette.TextMuted), style.FontSize(11))
					}
				})
			}
		case model.UpdateStateError:
			if us.Error != "" {
				uk.HotkeyError(c, loc.Tf("update.error", us.Error))
			}
		case model.UpdateStateUpToDate:
			ui.Text(loc.T("update.up_to_date")).Style(style.TextColor(sem.Success), style.FontSize(12), style.Padding(4, 0))
		}

		// Authentic uikit UpdateActions row
		uk.UpdateActions(c, func() {
			uk.UpdateAction(c, uikit.UpdateCheck, loc.T("update.check_now"), us.State == model.UpdateStateChecking).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCheckUpdates, ManualCheck: true})
			})
			if us.State == model.UpdateStateAvailable && us.Available != nil {
				uk.UpdateAction(c, uikit.UpdateInstall, loc.T("update.install_now"), false).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionInstallUpdate})
				})
				uk.CompactSettingsAction(c, loc.T("update.skip_version"), false).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSkipUpdate})
				})
			}
		})

		// Auto-check toggle switch
		auSig := ui.NewSignal(vm.AutoUpdate.Enabled)
		auFirst := true
		ui.Watch(auSig.Get, func(next, _ bool) {
			if auFirst {
				auFirst = false
				return
			}
			if next != l.vm.Peek().AutoUpdate.Enabled {
				l.core.Dispatch(appcore.Action{
					Type:               appcore.ActionSetAutoUpdate,
					Enabled:            next,
					CheckIntervalHours: vm.AutoUpdate.CheckIntervalHours,
				})
			}
		})
		uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true}).Children(func() {
			uk.SettingsToggleField(c, auSig, loc.T("update.auto_check"), "", "", nil)
		})
	})
}
