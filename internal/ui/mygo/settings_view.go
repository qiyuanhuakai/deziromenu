package mygoui

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// bindSettingsWatches registers reactive watches ONCE per mount on LauncherUI's persistent Settings signals.
// Because signals live on LauncherUI (not recreated inside Render) and l.syncingSettings guards programmatic sync,
// clicking ANY switch, checkbox, select, or slider updates state cleanly with ZERO ScrollView teardown or scroll jump!
func (l *LauncherUI) bindSettingsWatches() {
	watchStr := func(sig *ui.Signal[string], onChange func(string)) {
		first := true
		ui.Watch(sig.Get, func(next, _ string) {
			if first {
				first = false
				return
			}
			if l.syncingSettings {
				return
			}
			onChange(next)
		})
	}
	watchBool := func(sig *ui.Signal[bool], onChange func(bool)) {
		first := true
		ui.Watch(sig.Get, func(next, _ bool) {
			if first {
				first = false
				return
			}
			if l.syncingSettings {
				return
			}
			onChange(next)
		})
	}
	watchF64 := func(sig *ui.Signal[float64], onChange func(float64)) {
		first := true
		ui.Watch(sig.Get, func(next, _ float64) {
			if first {
				first = false
				return
			}
			if l.syncingSettings {
				return
			}
			onChange(next)
		})
	}

	watchStr(l.lpFilterModeSig, func(next string) {
		l.applyLPFilterSelection(next)
	})
	watchStr(l.setMatSig, func(next string) {
		m := model.ThemeMaterial(next)
		if m.IsValid() && m != l.vm.Peek().Material {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetMaterial, Material: m})
		}
	})
	watchStr(l.setSchemeSig, func(next string) {
		cs := model.ColorScheme(next)
		if cs != l.vm.Peek().ColorScheme {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: cs})
		}
	})
	watchStr(l.setLangSig, func(next string) {
		lang := model.Language(next)
		if lang != l.vm.Peek().Language {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetLanguage, Language: lang})
		}
	})
	watchStr(l.setFontFamilySig, func(next string) {
		if next != l.vm.Peek().FontFamily {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFontFamily, FontFamily: next})
		}
	})
	// Continuous non-freezing sliders (Fix #5 & #11): during drag, update ONLY lightweight numeric label;
	// ZERO kit rebuild, ZERO font atlas regeneration, ZERO grid rebuild mid-drag — commit on trailing debounce!
	watchF64(l.setOpacityPctSig, func(next float64) {
		pct := math.Round(next)
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		target := pct / 100.0
		l.debounceSlider("opacity", 150*time.Millisecond, func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: target})
		})
	})
	watchF64(l.setIconSizeSig, func(next float64) {
		sz := int(math.Round(next))
		if sz < 28 {
			sz = 28
		}
		if sz > 64 {
			sz = 64
		}
		l.debounceSlider("icon_size", 220*time.Millisecond, func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetLaunchpadIconSize, IconSize: sz})
		})
	})
	watchF64(l.setLabelMaxCharsSig, func(next float64) {
		n := int(math.Round(next))
		if n < 6 {
			n = 6
		}
		if n > 28 {
			n = 28
		}
		l.debounceSlider("label_chars", 220*time.Millisecond, func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetLaunchpadLabelMaxChars, LabelMaxChars: n})
		})
	})
	watchF64(l.setFontSizeSig, func(next float64) {
		rounded := max(11, min(22, int(math.Round(next))))
		l.debounceSlider("font_size", 220*time.Millisecond, func() {
			l.postUI(func() {
				// Preserve live sibling slider values on UI thread so concurrent commits never overwrite each other!
				app := l.core.Snapshot().Config.Appearance
				app.FontSize = rounded
				if sz := int(math.Round(l.setIconSizeSig.Peek())); sz >= 28 && sz <= 64 {
					app.LaunchpadIconSize = sz
				}
				if lc := int(math.Round(l.setLabelMaxCharsSig.Peek())); lc >= 6 && lc <= 28 {
					app.LaunchpadLabelMaxChars = lc
				}
				if op := math.Round(l.setOpacityPctSig.Peek()) / 100.0; op >= 0 && op <= 1 {
					app.Opacity = op
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &app})
			})
		})
	})
	watchBool(l.setPasteSig, func(next bool) {
		if l.core.Snapshot().Config.Startup.AllowPaste != next {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionAllowPaste, Enabled: next})
		}
	})
	watchBool(l.setCompactSig, func(next bool) {
		if l.core.Snapshot().Config.Appearance.CompactSearch != next {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCompactMode, Enabled: next})
		}
	})
	watchBool(l.setTabSwitchSig, func(next bool) {
		app := l.core.Snapshot().Config.Appearance
		if app.TabFocusNavigation == next {
			app.TabFocusNavigation = !next
			l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &app})
		}
	})
	watchBool(l.setLowPerformanceSig, func(next bool) {
		app := l.core.Snapshot().Config.Appearance
		if app.LowPerformance != next {
			app.LowPerformance = next
			l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &app})
		}
	})
	watchBool(l.setAutostartSig, func(next bool) {
		if next != l.vm.Peek().AutostartEnabled {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetAutostart, Enabled: next})
		}
	})
	watchBool(l.setTaskbarResidentSig, func(next bool) {
		if next != l.vm.Peek().TaskbarResident {
			l.core.Dispatch(appcore.Action{
				Type:            appcore.ActionSetTaskbarResident,
				TaskbarResident: next,
				Enabled:         next,
			})
		}
	})
	watchStr(l.setTaskbarPosSig, func(next string) {
		pos := model.NormalizeTaskbarPosition(next)
		if pos != model.NormalizeTaskbarPosition(l.vm.Peek().TaskbarPosition) {
			l.core.Dispatch(appcore.Action{
				Type:            appcore.ActionSetTaskbarPosition,
				TaskbarPosition: pos,
			})
		}
	})
	watchBool(l.setFloatEnabledSig, func(next bool) {
		if next == l.vm.Peek().Config.Startup.DisableFloatingHotkey {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionEnableFloatingHotkey, Enabled: next})
		}
	})
	watchHotkey := func(target model.SurfaceMode, trigger *ui.Signal[string], threshold *ui.Signal[float64], slider, key, combo string) {
		current := func() model.HotkeyBinding {
			binding, _ := surfaceBinding(l.vm.Peek(), target)
			return binding
		}
		set := func(b model.HotkeyBinding) {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetSurfaceHotkey, Surface: target, HotkeyBinding: &b})
		}
		watchStr(trigger, func(next string) {
			b := current()
			tr := model.HotkeyTrigger(next)
			if tr == b.Trigger {
				return
			}
			b.Trigger = tr
			if tr == model.HotkeyTriggerCombo {
				if b.Combo == "" {
					b.Combo = combo
				}
			} else {
				if b.Key == "" {
					b.Key = key
				}
				if b.ThresholdMs <= 0 {
					b.ThresholdMs = 350
				}
			}
			set(b)
		})
		watchF64(threshold, func(next float64) {
			ms := max(150, min(1000, int(math.Round(next/10))*10))
			l.debounceSlider(slider, 150*time.Millisecond, func() {
				b := current()
				if ms != b.ThresholdMs && b.Trigger != model.HotkeyTriggerCombo {
					b.ThresholdMs = ms
					set(b)
				}
			})
		})
	}
	watchHotkey(model.SurfaceSearch, l.setSearchTrigSig, l.setSearchMsSig, "search_ms", "Ctrl", "Alt+Space")
	watchHotkey(model.SurfaceLaunchpad, l.setLPTrigSig, l.setLPMsSig, "lp_ms", "Alt", "Alt+L")
	watchHotkey(model.FloatingSearchHotkey, l.setFloatTrigSig, l.setFloatMsSig, "floating_ms", "Shift", model.DefaultFloatingHotkey().Combo)
	watchBool(l.setStopServiceSig, func(next bool) {
		if next != l.vm.Peek().Config.Indexing.StopPrivilegedServiceOnExit {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetStopPrivilegedServiceOnExit, Enabled: next})
		}
	})
	watchStr(l.setIndexModeSig, func(next string) {
		m := model.SourceMode(next)
		if m != l.vm.Peek().Config.Indexing.DefaultMode {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetDefaultIndexMode, SourceMode: &m})
		}
	})
	watchBool(l.setContentEnabledSig, func(next bool) {
		vm := l.vm.Peek()
		if next == vm.ContentConfigured {
			return
		}
		if next && !hasContentSelection(vm.Sources) {
			// Keep the switch off when the user cancels the folder picker.
			l.setContentEnabledSig.Set(false)
			l.chooseContentFolder(i18n.T(vm.ActiveLocale, "settings.indexing.content_folders"))
			return
		}
		l.dispatchContentPolicyUpdate()
	})
	for _, fmtName := range []string{"text", "html", "pdf", "ooxml"} {
		if sig, ok := l.setContentFmtSigs[fmtName]; ok {
			watchBool(sig, func(enabled bool) {
				if !enabled && len(l.currentContentPolicyFromSignals().FormatGroups) == 0 {
					sig.Set(true)
					return
				}
				if hasContentSelection(l.vm.Peek().Sources) {
					l.dispatchContentPolicyUpdate()
				}
			})
		}
	}
	watchBool(l.setHistEnabledSig, func(next bool) {
		if next != l.vm.Peek().Config.History.Enabled {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetHistoryEnabled, Enabled: next})
		}
	})
	watchBool(l.setIncogSig, func(next bool) {
		if next != l.vm.Peek().Incognito {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetIncognito, Enabled: next})
		}
	})
	watchBool(l.setPreviewChannelSig, func(next bool) {
		if next != (l.vm.Peek().AutoUpdate.Channel == "preview") {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetPreviewChannel, Enabled: next})
		}
	})
	watchBool(l.setAutoUpdateSig, func(next bool) {
		cur := l.vm.Peek().AutoUpdate
		if next != cur.Enabled {
			l.core.Dispatch(appcore.Action{
				Type:               appcore.ActionSetAutoUpdate,
				Enabled:            next,
				CheckIntervalHours: cur.CheckIntervalHours,
			})
		}
	})

	dispatchLowMem := func() {
		seconds, ok := parseIdleSeconds(l.setIdleSeconds.Peek())
		if !ok {
			seconds = l.vm.Peek().Config.LowMemory.IdleDelaySeconds()
		}
		cfg := model.LowMemoryConfig{
			IdleSeconds:            seconds,
			Enabled:                true,
			UnloadWorkersOnHide:    l.setLMUnloadSig.Peek(),
			DestroyWindowOnHide:    l.setLMDestroySig.Peek(),
			TrimWorkingSetOnHide:   l.setLMTrimWSSig.Peek(),
			TrimEngineMemoryOnHide: l.setLMTrimEngSig.Peek(),
			SoftwareRendering:      l.setLMSoftRenderSig.Peek(),
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetLowMemoryConfig, LowMemory: &cfg})
	}
	watchStr(l.setIdleSeconds, func(next string) {
		if _, ok := parseIdleSeconds(next); ok {
			dispatchLowMem()
		}
	})
	watchBool(l.setLMUnloadSig, func(bool) { dispatchLowMem() })
	watchBool(l.setLMDestroySig, func(bool) { dispatchLowMem() })
	watchBool(l.setLMTrimWSSig, func(bool) { dispatchLowMem() })
	watchBool(l.setLMTrimEngSig, func(bool) { dispatchLowMem() })
	watchBool(l.setLMSoftRenderSig, func(bool) { dispatchLowMem() })
}

// renderSettingsView mounts a STABLE SettingsRail + ScrollView (depends ONLY on l.settingsTab, NOT l.vm!),
// so clicking any toggle/checkbox/select/slider NEVER recreates the ScrollView or resets scroll position!
func (l *LauncherUI) renderSettingsView(c *ui.Context, uk desktopKit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	sections := []patterns.FormSection{
		{ID: "appearance", Label: loc.T("settings.group.appearance")},
		{ID: "startup", Label: loc.T("settings.group.startup")},
		{ID: "sources", Label: loc.T("settings.group.indexing")},
		{ID: "plugins", Label: loc.T("ext.title")},
		{ID: "filters", Label: loc.T("filter.bar")},
		{ID: "performance", Label: loc.T("settings.group.performance")},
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
		settingsRail(c, uk, sem, "settings-rail-wrap", loc.T("settings.title"), func() string {
			t := l.settingsTab.Get()
			if t == "" {
				return "appearance"
			}
			return t
		}, sections, l.settingsTab.Set)

		// Right STABLE ScrollView — ONLY re-mounts when user switches Settings tab!
		ui.Dynamic(func() {
			activeTab := l.settingsTab.Get()
			if activeTab == "" {
				activeTab = "appearance"
			}
			ui.ScrollView().Key("settings-pane-"+activeTab).
				Style(
					style.Grow(1),
					style.MinWidth(0),
					style.Height(style.Percent(100)),
					style.MinHeight(0),
				).Children(func() {
				ui.Column().Style(
					style.Width(style.Percent(100)),
					style.Padding(float32(mat.Tokens.Gap*2), float32(mat.Tokens.Padding+10)),
					style.Gap(float32(mat.Tokens.Gap+4)),
				).Children(func() {
					switch activeTab {
					case "appearance":
						l.renderSettingsAppearance(c, uk, mat, sem, loc)
					case "startup":
						l.renderSettingsStartup(c, uk, mat, sem, loc)
					case "sources":
						l.renderSettingsSources(c, uk, mat, sem, loc)
					case "plugins":
						l.renderSettingsPlugins(c, uk, loc)
					case "filters":
						l.renderSettingsFilters(c, uk, sem, loc)
					case "performance":
						l.renderSettingsPerformance(c, uk, sem, loc)
					case "history":
						l.renderSettingsHistory(c, uk, sem, loc)
					case "updates":
						l.renderSettingsUpdates(c, uk, sem, loc)
					}
				})
			})
		})
	})
	_ = kit
}

// -----------------------------------------------------------------------------
// 1. Appearance & Language (Select dropdowns + Opacity & Launchpad Icon Size sliders + Toggle)
// -----------------------------------------------------------------------------
// Shared by Settings and Favorites, including the scroll behavior on
// short windows and the preset's selected/hover styles.
func settingsRail(c *ui.Context, uk desktopKit, sem SemanticColors, key, title string, active func() string, sections []patterns.FormSection, pick func(string)) {
	ui.ScrollView().Key(key).Style(
		style.Width(max(210, uk.form().RailWidth()+20)),
		style.Height(style.Percent(100)), style.MinHeight(0),
		style.BorderWidth(0, 1, 0, 0), style.BorderColor(sem.Divider), style.Shrink(0),
	).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12, 10)).Children(func() {
			uk.form().Rail(c, title, active, sections, pick)
		})
	})
}

func (l *LauncherUI) settingsLabel(c *ui.Context, uk desktopKit, label string) {
	uk.form().FieldLabel(c, label, "", "").Style(style.FontSize(float32(l.vm.Peek().Config.Appearance.FontSize)))
}

func (l *LauncherUI) settingsField(c *ui.Context, uk desktopKit) ui.Element {
	row := uk.form().Row(c, patterns.FormRowOptions{})
	if l.vm.Peek().Config.Appearance.Density == "compact" {
		row.Style(style.MinHeight(32), style.Padding(3, 0), style.GapY(4))
	}
	return row
}

// Keep both controls mounted for the whole gesture. The slider tracks its
// own signal. Only the value text and optional font sample change on drag.
func (l *LauncherUI) settingsSlider(c *ui.Context, uk desktopKit, label, unit string, value *ui.Signal[float64], low, high, step float64) {
	l.settingsField(c, uk).Children(func() {
		p := ui.Untrack(c.Theme)
		size := style.FontSize(p.FontSize)
		if value == l.setFontSizeSig {
			size = style.FontSize(func() float32 { return float32(math.Round(value.Get())) })
		}
		ui.Row().Style(style.MinWidth(0), style.Wrap(true), style.Align(style.Center), style.GapX(5)).Children(func() {
			uk.form().FieldLabel(c, label, "", "").Style(size)
			ui.Text(func() string { return "(" + strconv.Itoa(int(math.Round(value.Get()))) + unit + ")" }).Style(size, style.TextColor(p.Text), style.FontWeight(style.Weight(600)))
		})
		ui.Box().Style(style.Width(200), style.Shrink(0)).Children(func() {
			ui.Untrack(func() ui.Element {
				return uk.inputs().Slider(value, low, high, step, label)
			})
		})
	})
}

func (l *LauncherUI) renderSettingsAppearance(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	isTranslucent := mat.Material != model.MaterialFlat

	uk.form().Section(c, loc.T("settings.group.appearance"), nil, nil, func() {
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setCompactSig, loc.T("cmd.compact"), "", loc.T("cmd.description"), nil).Key("compact-search")
		var matOpts []patterns.SelectOption
		for _, material := range model.ValidThemeMaterials() {
			matOpts = append(matOpts, patterns.SelectOption{Value: string(material), Label: loc.T("settings.material." + string(material))})
		}
		l.settingsField(c, uk).Children(func() {
			curMat := l.setMatSig.Peek()
			if curMat == "" {
				curMat = string(model.MaterialFlat)
			}
			uk.form().FieldLabel(c, loc.T("settings.appearance.material"), "", loc.T("settings.material."+curMat+".desc"))
			renderThemedSelect(c, uk, l.setMatSig, loc.T("settings.appearance.material"), matOpts, 240, false)
		})

		// True 0%..100% Continuous Opacity Slider (step=1, live repaint with ZERO remount/freeze!)
		if isTranslucent {
			l.settingsSlider(c, uk, loc.T("settings.appearance.opacity"), "%", l.setOpacityPctSig, 0, 100, 1)
		}

		// Color Scheme dropdown (Follow System / Light / Dark)
		schemeOpts := []patterns.SelectOption{
			{Value: string(model.ColorSchemeSystem), Label: loc.T("settings.color_scheme.system")},
			{Value: string(model.ColorSchemeLight), Label: loc.T("settings.color_scheme.light")},
			{Value: string(model.ColorSchemeDark), Label: loc.T("settings.color_scheme.dark")},
		}
		l.settingsField(c, uk).Children(func() {
			l.settingsLabel(c, uk, loc.T("settings.appearance.color_scheme"))
			renderThemedSelect(c, uk, l.setSchemeSig, loc.T("settings.appearance.color_scheme"), schemeOpts, 240, false)
		})

		// Interface Language dropdown (Follow System / zh-CN / en / eo)
		langOpts := []patterns.SelectOption{
			{Value: string(model.LangSystem), Label: loc.T("settings.language.system")},
			{Value: string(model.LangZhCN), Label: loc.T("settings.language.zh-CN")},
			{Value: string(model.LangEn), Label: loc.T("settings.language.en")},
			{Value: string(model.LangEo), Label: loc.T("settings.language.eo")},
		}
		l.settingsField(c, uk).Children(func() {
			l.settingsLabel(c, uk, loc.T("settings.appearance.language"))
			renderThemedSelect(c, uk, l.setLangSig, loc.T("settings.appearance.language"), langOpts, 240, false)
		})

		// Scrollable & Searchable UI Font Family Picker (v0.1.5 REG-027: ALL installed system fonts via uk.SearchSelect!)
		l.settingsField(c, uk).Children(func() {
			l.settingsLabel(c, uk, loc.T("settings.appearance.font_family"))
			ui.Box().Key("font-family-search-select").Style(style.Width(240), style.Shrink(0)).Children(func() {
				fontOpts := []patterns.SelectOption{
					{Value: "", Label: loc.T("settings.appearance.font_system")},
				}
				if snap := l.vm.Peek(); snap != nil {
					for _, f := range snap.AvailableFonts {
						fontOpts = append(fontOpts, patterns.SelectOption{Value: f, Label: f, FontFamily: f})
					}
				}
				uk.inputs().SearchSelect(c, patterns.SearchSelectOptions{
					Label:       loc.T("settings.appearance.font_family"),
					Placeholder: loc.T("settings.appearance.font_system"),
					NoMatches:   loc.T("search.no_results.title"),
					Value:       l.setFontFamilySig,
					Choices:     fontOpts,
				})
			})
		})

		// Continuous Launchpad Icon Size Slider (28px .. 64px, step=1, 220ms trailing debounce -> ZERO freeze!)
		l.settingsSlider(c, uk, loc.T("settings.appearance.icon_size"), "px", l.setIconSizeSig, 28, 64, 1)

		// Launchpad Icon Label Max Length Slider (Fix #2: default 12 chars, adjustable 6..28!)
		l.settingsSlider(c, uk, loc.T("settings.appearance.label_length"), "", l.setLabelMaxCharsSig, 6, 28, 1)

		// Density segmented control
		densityOpts := []controls.RadioOption{
			{Value: string(DensityComfortable), Label: loc.T("settings.density.comfortable")},
			{Value: string(DensityCompact), Label: loc.T("settings.density.compact")},
		}
		l.settingsField(c, uk).Children(func() {
			l.settingsLabel(c, uk, loc.T("settings.appearance.density"))
			// Reserve equal-width segments using the longer translated label.
			// An unconstrained row otherwise sizes both to their average width.
			width := float32(240)
			for _, choice := range densityOpts {
				text := c.ShapeText(choice.Label, style.Of(style.Font(mat.FontStack), style.FontWeight(style.Weight(600)), style.FontSize(float32(mat.Tokens.FontSize))), 0)
				width = max(width, 2*(text.Width+28)+4)
			}
			ui.Column().Style(style.Width(width), style.MaxWidth(style.Percent(100)), style.Shrink(0)).Children(func() {
				uk.form().Choices(c, loc.T("settings.appearance.density"), func() string {
					return string(ParseDensity(l.vm.Get().Config.Appearance.Density))
				}, densityOpts, true, nil, func(val string) {
					app := l.vm.Peek().Config.Appearance
					app.Density = val
					l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &app})
				})
			})
		})

		l.settingsSlider(c, uk, loc.T("settings.appearance.font_size"), " px", l.setFontSizeSig, 11, 22, 1)
	})
	_ = sem
}

// -----------------------------------------------------------------------------
// 2. Startup & Global Hotkeys (REAL live capture, NO Key dropdown, NO "已生效" badge, NO "(350ms)" on keycap!)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsStartup(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	uk.form().Section(c, loc.T("settings.group.startup"), nil, nil, func() {
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setTabSwitchSig, loc.T("settings.startup.tab_switch"), "", "", nil).Key("tab-switch-toggle")
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setPasteSig, loc.T("tpl.allowPaste"), "", loc.T("tpl.pasteHelp"), nil).Key("snippet-paste")
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setAutostartSig, loc.T("settings.startup.login"), "", "", nil)
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setTaskbarResidentSig, loc.T("settings.startup.taskbar_resident"), "", loc.T("settings.startup.taskbar_resident.desc"), nil).Key("taskbar-resident-toggle")
		ui.Show(func() bool { return l.setTaskbarResidentSig.Get() }, func() {
			uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setFloatEnabledSig, loc.T("settings.hotkey.enableFloating"), "", loc.T("settings.hotkey.floatingHint"), nil).Key("floating-hotkey-toggle")
		})

		posOpts := []patterns.SelectOption{
			{Value: "center", Label: loc.T("settings.startup.taskbar_position.center")},
			{Value: "left", Label: loc.T("settings.startup.taskbar_position.left")},
			{Value: "right", Label: loc.T("settings.startup.taskbar_position.right")},
			{Value: "auto", Label: loc.T("settings.startup.taskbar_position.auto")},
		}
		hint := ""
		if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
			hint = loc.T("settings.startup.taskbar_position.hint")
			if runtime.GOOS == "linux" {
				hint = loc.T("settings.startup.taskbar_position.x11")
			}
			if pos := l.setTaskbarPosSig.Get(); strings.HasPrefix(pos, "at:") {
				posOpts = append(posOpts, patterns.SelectOption{Value: pos, Label: fmt.Sprintf("%s · %.1f%%", loc.T("settings.startup.taskbar_position.custom"), float64(model.TaskbarPermille(pos))/10)})
			}
		}
		uk.form().Row(c, patterns.FormRowOptions{Last: true}).Children(func() {
			uk.form().FieldLabel(c, loc.T("settings.startup.taskbar_position"), "", hint)
			ui.Box().Key("taskbar-position-select").Style(style.Shrink(0)).Children(func() {
				renderThemedSelect(c, uk, l.setTaskbarPosSig, loc.T("settings.startup.taskbar_position"), posOpts, 230, false)
			})
		})
	})

	l.renderSurfaceHotkeySection(c, uk, mat, sem, loc, model.SurfaceSearch, loc.T("settings.hotkey.search"), l.setSearchTrigSig, l.setSearchMsSig)
	l.renderSurfaceHotkeySection(c, uk, mat, sem, loc, model.SurfaceLaunchpad, loc.T("settings.hotkey.launchpad"), l.setLPTrigSig, l.setLPMsSig)
	ui.Show(func() bool { return l.setTaskbarResidentSig.Get() && l.setFloatEnabledSig.Get() }, func() {
		l.renderSurfaceHotkeySection(c, uk, mat, sem, loc, model.FloatingSearchHotkey, loc.T("settings.hotkey.floating"), l.setFloatTrigSig, l.setFloatMsSig)
	})
	l.renderInAppShortcutsSection(c, uk, loc)
}

func (l *LauncherUI) renderInAppShortcutsSection(c *ui.Context, uk desktopKit, loc i18n.Localizer) {
	uk.form().Section(c, loc.T("settings.hotkeys.in_app"), nil, nil, func() {
		order := model.ActionShortcutOrder()
		for _, id := range order {
			shortcutID := id
			label := loc.T("shortcut." + shortcutID)
			recording := func() bool {
				return l.vm.Get().RecordingShortcutID == shortcutID
			}
			uk.form().Shortcuts(runtime.GOOS).Row(c, label, patterns.ShortcutRowOptions{
				Description: loc.T("hotkey.record.prompt"),
			}, func() {
				uk.form().Shortcuts(runtime.GOOS).Binding(c, patterns.ShortcutBindingOptions{
					Label:       label,
					Placeholder: loc.T("hotkey.record.listening"),
					Value: func() string {
						vm := l.vm.Get()
						norm := model.NormalizeActionShortcuts(vm.ActionShortcuts)
						return FormatHotkeyBindingLoc(loc, norm[shortcutID])
					},
					Recording: recording,
				}).Key("shortcut-rec-" + shortcutID).OnClick(func() {
					if l.vm.Peek().RecordingShortcutID == shortcutID {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionCancelHotkeyCapture})
						return
					}
					l.core.Dispatch(appcore.Action{
						Type:          appcore.ActionStartHotkeyCapture,
						ShortcutID:    shortcutID,
						HotkeyTrigger: model.HotkeyTriggerCombo,
					})
				})
			})
		}

		uk.form().Row(c, patterns.FormRowOptions{Last: true}).Children(func() {
			ui.Box().Style(style.Grow(1))
			secondary(c, loc.T("settings.hotkeys.reset_defaults"), false).Key("shortcuts-reset-defaults-btn").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionResetActionShortcuts})
			})
		})
	})
}

func surfaceBinding(vm *appcore.ViewModel, surface model.SurfaceMode) (model.HotkeyBinding, desktop.HotkeyStatus) {
	switch surface {
	case model.SurfaceLaunchpad:
		return vm.LaunchpadHotkey, vm.LaunchpadHotkeyStatus
	case model.FloatingSearchHotkey:
		return vm.Config.Startup.FloatingHotkey, vm.FloatingHotkeyStatus
	default:
		return vm.SearchHotkey, vm.SearchHotkeyStatus
	}
}

func (l *LauncherUI) renderSurfaceHotkeySection(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, surface model.SurfaceMode, title string, trigSig *ui.Signal[string], msSig *ui.Signal[float64]) {
	palette := c.Theme()

	getBinding := func() (model.HotkeyBinding, desktop.HotkeyStatus) {
		return surfaceBinding(l.vm.Get(), surface)
	}

	recording := func() bool {
		return l.vm.Get().RecordingHotkeySurface == surface
	}

	uk.form().Section(c, title, nil, nil, func() {
		// Row 1: REAL live Hotkey Recorder (click -> captures standalone Ctrl/Alt/Shift/Super/F1..F12 OR Combo!)
		// ZERO "已生效" badge! Only shows error on actual Conflict/Unavailable/Unbound!
		uk.form().Shortcuts(runtime.GOOS).Row(c, title, patterns.ShortcutRowOptions{
			Description: loc.T("hotkey.record.prompt"),
			ClearLabel:  loc.T("hotkey.record.clear"),
			CanClear: func() bool {
				b, _ := getBinding()
				if surface == model.FloatingSearchHotkey {
					return b != model.DefaultFloatingHotkey()
				}
				return b.Trigger == model.HotkeyTriggerCombo && b.Combo != ""
			},
			ErrorText: func() string {
				_, st := getBinding()
				switch st.State {
				case model.HotkeyConflict, model.HotkeyUnavailable, model.HotkeyUnbound:
					if st.Reason != "" {
						return st.Reason
					}
					return HotkeyStateLabelLoc(loc, st.State)
				default:
					return ""
				}
			},
			OnClear: func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCancelHotkeyCapture})
				b := model.DefaultSearchHotkey()
				switch surface {
				case model.SurfaceLaunchpad:
					b = model.DefaultLaunchpadHotkey()
				case model.FloatingSearchHotkey:
					b = model.DefaultFloatingHotkey()
				}
				l.core.Dispatch(appcore.Action{
					Type:          appcore.ActionSetSurfaceHotkey,
					Surface:       surface,
					HotkeyBinding: &b,
				})
			},
		}, func() {
			uk.form().Shortcuts(runtime.GOOS).Binding(c, patterns.ShortcutBindingOptions{
				Label:       title,
				Placeholder: loc.T("hotkey.record.listening"),
				Value: func() string {
					b, _ := getBinding()
					// Clean keycap label: "双击 Ctrl" / "长按 Alt" / "Alt+Space" (NO "(350ms)"!)
					return FormatHotkeyBindingLoc(loc, b)
				},
				Recording: recording,
			}).OnClick(func() {
				if l.vm.Peek().RecordingHotkeySurface == surface {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionCancelHotkeyCapture})
					return
				}
				tr := model.HotkeyTrigger(trigSig.Peek())
				if tr == "" {
					tr = model.HotkeyTriggerDoubleTap
				}
				l.core.Dispatch(appcore.Action{
					Type:          appcore.ActionStartHotkeyCapture,
					Surface:       surface,
					HotkeyTrigger: tr,
				})
			})
		})

		// Row 2: Trigger Style dropdown (Double-Tap / Long-Press / Key Combo) — NO redundant Key dropdown!
		trigOpts := []patterns.SelectOption{
			{Value: string(model.HotkeyTriggerDoubleTap), Label: loc.T("settings.hotkey.trigger.double")},
			{Value: string(model.HotkeyTriggerLongPress), Label: loc.T("settings.hotkey.trigger.long")},
			{Value: string(model.HotkeyTriggerCombo), Label: loc.T("settings.hotkey.trigger.combo")},
		}
		l.settingsField(c, uk).Children(func() {
			l.settingsLabel(c, uk, loc.T("settings.hotkey.trigger"))
			renderThemedSelect(c, uk, trigSig, loc.T("settings.hotkey.trigger"), trigOpts, 210, false)
		})

		// Row 3: Continuous Threshold Slider (150..1000ms, step=10, debounced!)
		ui.Show(func() bool { return trigSig.Get() != string(model.HotkeyTriggerCombo) }, func() {
			l.settingsSlider(c, uk, loc.T("settings.hotkey.threshold"), " ms", msSig, 150, 1000, 10)
		})

		// Last Row: Copyable Custom Desktop Shortcut Command with sleek copy icon button
		customCmd := desktop.CustomShortcutCommandForSurface(surface)
		uk.form().Row(c, patterns.FormRowOptions{Last: true}).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(loc.T("settings.hotkey.custom_cmd")).Style(style.TextColor(palette.Text), style.FontSize(12), style.FontWeight(style.Weight(500)))
				ui.Text(customCmd).Style(style.TextColor(palette.TextMuted), style.FontSize(11))
			})
			renderIconBtn("copy-cmd-"+string(surface), svgCopy, loc.T("settings.hotkey.copy_cmd"), 28, palette, sem, false, false, false, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCopySurfaceHotkeyCommand, Surface: surface})
			})
		})
	})
}

// -----------------------------------------------------------------------------
// 3. Search Locations & Indexing (NTFS Admin One-Click Launch + Clear Instructions + Sources + Content)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsSources(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	palette := c.Theme()

	if runtime.GOOS == "windows" {
		uk.form().Section(c, loc.T("settings.indexing.filename_title"), nil, nil, func() {
			ui.Dynamic(func() {
				vm := l.vm.Get()
				available := vm.NTFSHelper != nil && vm.NTFSHelper.Available
				l.settingsField(c, uk).Children(func() {
					uk.form().FieldLabel(c, loc.T("settings.indexing.ntfs_helper"), "", loc.T("settings.indexing.ntfs_disclosure"))
					patterns.StatusBadge(NTFSHelperStatusTextLoc(loc, vm.NTFSHelper), available)
				})
				if !available {
					uk.form().Row(c, patterns.FormRowOptions{Stacked: true}).Children(func() {
						ui.Text(loc.T("settings.indexing.ntfs_instructions")).Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))
						primary(c, loc.T("settings.indexing.ntfs_launch_admin"), false).Key("ntfs-launch-admin-btn").OnClick(func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchNTFSHelperElevated})
						})
					})
				}
			})
			uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setStopServiceSig, loc.T("settings.indexing.stop_service"), "", loc.T("settings.indexing.stop_service_desc"), nil).Key("stop-seekfs-on-exit")
			modeOpts := []patterns.SelectOption{
				{Value: string(model.SourceModeAuto), Label: loc.T("settings.indexing.mode.auto")},
				{Value: string(model.SourceModeNTFSAccelerated), Label: loc.T("settings.indexing.mode.ntfs")},
				{Value: string(model.SourceModeDirectoryWalk), Label: loc.T("settings.indexing.mode.walk")},
			}
			uk.form().Row(c, patterns.FormRowOptions{Last: true}).Children(func() {
				l.settingsLabel(c, uk, loc.T("settings.indexing.default_mode"))
				ui.Box().Key("ntfs-mode-select").Style(style.Shrink(0)).Children(func() {
					renderThemedSelect(c, uk, l.setIndexModeSig, loc.T("settings.indexing.mode.auto"), modeOpts, 260, false)
				})
			})
		})
	}

	// Section B: Configured Search Locations (dynamically renders sources inside section without recreating ScrollView!)
	uk.form().Section(c, loc.T("settings.indexing.sources"), nil, nil, func() {
		l.settingsField(c, uk).Children(func() {
			ui.Dynamic(func() {
				l.settingsLabel(c, uk, loc.Tf("settings.indexing.folder_count", len(l.vm.Get().Sources)))
			})
			secondary(c, "+ "+loc.T("settings.indexing.add_source"), false).OnClick(func() {
				l.pickDirectory(loc.T("settings.indexing.add_source"), func(picked string) {
					np := model.NamePolicy{Enabled: true}
					m := l.vm.Peek().Config.Indexing.DefaultMode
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

		ui.Dynamic(func() {
			vm := l.vm.Get()
			for i, src := range vm.Sources {
				src := src
				isLast := i == len(vm.Sources)-1
				title := src.DisplayName
				if title == "" {
					title = src.NativeRoot
				}
				uk.form().Row(c, patterns.FormRowOptions{Last: isLast}).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						// Leaf status telemetry per source (reads ONLY l.sourceStatusSig so live scan counts NEVER rebuild Settings!)
						ui.Dynamic(func() {
							st := (*l.sourceStatusSig.Get())[src.SourceID]
							mv := appcore.BuildSourceModeView(src, &st)
							modeTag := loc.T("scan.progress.mode.walk")
							if mv.EffectiveMode == model.SourceModeNTFSAccelerated {
								modeTag = loc.T("scan.progress.mode.ntfs")
							}
							ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Text(title).Style(style.TextColor(palette.Text), style.FontSize(12), style.FontWeight(style.Weight(500)), style.MaxLines(1), style.Ellipsis("…"))
								if st.Stage == model.IndexStageCommitting {
									l.renderMiniTag(loc.Tf("scan.progress.committing", title, st.Counts.Scanned), sem.AccentSoft, palette.Accent)
								} else if progress := appcore.NTFSProgressText(loc, st, title); progress != "" {
									l.renderMiniTag(progress, sem.AccentSoft, palette.Accent)
								} else if st.State == model.SourceStateScanning || st.State == model.SourceStateRebuilding || st.State == model.SourceStateCatchingUp {
									l.renderMiniTag(loc.Tf("scan.progress.scanning", title, st.Counts.Scanned, modeTag), sem.AccentSoft, palette.Accent)
								} else if st.State == model.SourceStatePaused {
									l.renderMiniTag(loc.Tf("scan.progress.paused", title), sem.WarningSoft, sem.Warning)
								}
							})
							countVal := st.Counts.Indexed
							if st.State == model.SourceStateScanning && st.Counts.Scanned > countVal {
								countVal = st.Counts.Scanned
							}
							sub := fmt.Sprintf("%s · %s · %d", src.NativeRoot, SourceModeLabelLoc(loc, mv.EffectiveMode), countVal)
							if st.Mode == model.SourceModeNTFSAccelerated && st.State == model.SourceStateRebuilding && st.Counts.Indexed > 0 {
								ui.Text(loc.Tf("settings.indexing.ntfs_snapshot", st.Counts.Indexed)).Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.Wrap(true))
							} else {
								ui.Text(sub).Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.MaxLines(1), style.Ellipsis("…"))
							}
							if st.ContentError != "" {
								ui.Text(loc.Tf("settings.indexing.content_error", st.ContentError)).Style(style.TextColor(sem.Warning), style.FontSize(11), style.Wrap(true))
							}
							reason := st.Reason
							if reason == "" {
								reason = st.FallbackReason
							}
							if src.PendingRepair {
								reason = loc.T("settings.indexing.repair")
							}
							if reason != "" {
								ui.Text(reason).Style(style.TextColor(sem.Warning), style.FontSize(11), style.Wrap(true))
							}
						})
					})
					ui.Row().Style(style.Align(style.Center), style.Gap(2), style.Shrink(0)).Children(func() {
						ui.Dynamic(func() {
							st := (*l.sourceStatusSig.Get())[src.SourceID]
							if st.State == model.SourceStatePaused {
								renderIconBtn("src-resume-"+src.SourceID, svgPlay, loc.T("settings.indexing.resume"), 26, palette, sem, false, false, false, func() {
									l.core.Dispatch(appcore.Action{Type: appcore.ActionResumeIndex, SourceID: src.SourceID})
								})
							} else {
								renderIconBtn("src-pause-"+src.SourceID, svgPause, loc.T("settings.indexing.pause"), 26, palette, sem, false, false, false, func() {
									l.core.Dispatch(appcore.Action{Type: appcore.ActionPauseIndex, SourceID: src.SourceID})
								})
							}
						})
						renderIconBtn("src-rebuild-"+src.SourceID, svgRefresh, loc.T("settings.indexing.rebuild"), 26, palette, sem, false, false, false, func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionRebuildIndex, SourceID: src.SourceID, RebuildScope: "all"})
						})
						destructive(c, loc.T("action.delete"), false).OnClick(func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveSource, SourceID: src.SourceID})
						})
					})
				})
			}
		})
	})

	// Section C: Content Indexing — ALL controls + live leaf content extraction progress (v0.1.6 #221)!
	uk.form().Section(c, loc.T("settings.indexing.body_title"), nil, nil, func() {
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setContentEnabledSig, loc.T("settings.indexing.content_toggle"), "", loc.T("search.content.unconfigured.desc"), nil).Key("content-enable-toggle")

		ui.Dynamic(func() {
			for _, src := range l.vm.Get().Sources {
				for _, dir := range appcore.ContentFolders(src) {
					l.settingsField(c, uk).Children(func() {
						uk.form().FieldLabel(c, dir, "", loc.T("settings.indexing.content_folders"))
						destructive(c, loc.T("action.delete"), false).OnClick(func() {
							cp := src.ContentPolicy
							cp.IncludePaths = slices.DeleteFunc(appcore.ContentFolders(src), func(p string) bool { return p == dir })
							cp.Enabled = cp.Enabled && len(cp.IncludePaths) > 0
							l.core.Dispatch(appcore.Action{Type: appcore.ActionConfigureContent, SourceID: src.SourceID, ContentPolicy: &cp})
						})
					})
				}
			}
		})

		// Live leaf content extraction progress badge (reads ONLY l.contentStatusSig — zero rebuilds!)
		ui.Dynamic(func() {
			cs := l.contentStatusSig.Get()
			if !cs.Active && cs.ProgressText == "" && cs.Extracted == 0 {
				return
			}
			txt := cs.ProgressText
			if txt == "" {
				if cs.Active {
					txt = loc.Tf("scan.progress.content_extracting", cs.Extracted, cs.Pending)
				} else {
					txt = loc.Tf("scan.progress.content_ready", cs.Extracted)
				}
			}
			l.settingsField(c, uk).Children(func() {
				fg := palette.TextMuted
				if cs.Active {
					fg = palette.Accent
				}
				ui.Text(txt).Key("settings-content-progress-text").Style(
					style.Grow(1),
					style.TextColor(fg),
					style.FontSize(12),
					style.FontWeight(style.Weight(500)),
				)
				patterns.StatusBadge(txt, !cs.Active)
			})
		})

		uk.form().Row(c, patterns.FormRowOptions{Stacked: true}).Children(func() {
			l.settingsLabel(c, uk, loc.T("diag.formats"))
			l.renderContentFormatGrid(c, uk, loc)
		})

		uk.form().Row(c, patterns.FormRowOptions{Last: true}).Children(func() {
			l.settingsLabel(c, uk, loc.T("settings.indexing.content_clear"))
			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Shrink(0)).Children(func() {
				secondary(c, "+ "+loc.T("settings.indexing.add_source"), false).Key("content-add-folder-btn").OnClick(func() {
					l.chooseContentFolder(loc.T("settings.indexing.content_folders"))
				})
				secondary(c, loc.T("settings.indexing.rebuild"), false).Key("content-rebuild-btn").OnClick(func() {
					for _, src := range l.vm.Peek().Sources {
						if !src.ContentPolicy.Enabled {
							continue
						}
						l.core.Dispatch(appcore.Action{
							Type:         appcore.ActionRebuildIndex,
							SourceID:     src.SourceID,
							RebuildScope: "content",
						})
					}
				})
				destructive(c, loc.T("settings.indexing.content_clear"), false).Key("content-clear-btn").OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionClearContentIndex})
				})
			})
		})
	})
}

// -----------------------------------------------------------------------------
// 4. Performance presets and custom resource settings
// -----------------------------------------------------------------------------
func parseIdleSeconds(text string) (int, bool) {
	n, err := strconv.ParseUint(strings.TrimSpace(text), 10, 32)
	return int(n), err == nil && n > 0 && n <= model.MaxIdleSeconds
}

func (l *LauncherUI) renderSettingsPerformance(c *ui.Context, uk desktopKit, sem SemanticColors, loc i18n.Localizer) {
	modes := []controls.RadioOption{
		{Value: string(model.PerformanceLow), Label: loc.T("performance.low")},
		{Value: string(model.PerformanceBalanced), Label: loc.T("performance.balanced")},
		{Value: string(model.PerformanceAdvanced), Label: loc.T("performance.advanced")},
	}
	uk.form().Section(c, loc.T("settings.group.performance"), nil, nil, func() {
		uk.form().Row(c, patterns.FormRowOptions{Last: true, Stacked: true}).Children(func() {
			uk.form().Choices(c, loc.T("settings.group.performance"), l.setPerformanceMode.Get, modes, true, nil, func(v string) {
				if v != l.setPerformanceMode.Peek() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSetPerformanceMode, PerformanceMode: model.PerformanceMode(v)})
				}
			})
			ui.Dynamic(func() {
				desc := loc.T("performance.balanced.desc")
				switch model.PerformanceMode(l.setPerformanceMode.Get()) {
				case model.PerformanceLow:
					desc = loc.T("performance.low.desc")
					if runtime.GOOS == "windows" {
						desc = loc.T("performance.low.windows")
					}
				case model.PerformanceAdvanced:
					desc = loc.T("performance.advanced.desc")
				}
				ui.Text(desc).Style(style.Wrap(true), style.TextColor(c.Theme().TextMuted), style.FontSize(13))
			})
		})
	})
	ui.Dynamic(func() {
		if model.PerformanceMode(l.setPerformanceMode.Get()) != model.PerformanceAdvanced {
			return
		}
		uk.form().Section(c, loc.T("performance.interface"), nil, nil, func() {
			uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setLowPerformanceSig, loc.T("settings.performance.low"), "", loc.T("settings.performance.low.desc"), nil).Key("low-performance-toggle")
			uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setLMTrimWSSig, loc.T("settings.low_memory.trim_working_set"), "", loc.T("settings.low_memory.trim_working_set.desc"), nil)
			uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setLMDestroySig, loc.T("settings.low_memory.destroy_window"), "", loc.T("settings.low_memory.destroy_window.desc"), nil)
			uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setLMSoftRenderSig, loc.T("settings.low_memory.software_render"), "", loc.T("settings.low_memory.software_render.desc"), nil)
		})
		uk.form().Section(c, loc.T("performance.search"), nil, nil, func() {
			l.settingsField(c, uk).Children(func() {
				label := loc.T("settings.performance.idle")
				uk.form().FieldLabel(c, label, "", loc.T("settings.performance.idle.desc"))
				uk.inputs().TextField(c, l.setIdleSeconds, label).Keyboard(ui.KeyboardNumber).Key("idle-release-seconds").Style(style.Width(100), style.Shrink(0)).OnFocusLeave(func() {
					if _, ok := parseIdleSeconds(l.setIdleSeconds.Peek()); !ok {
						l.setIdleSeconds.Set(strconv.Itoa(l.vm.Peek().Config.LowMemory.IdleDelaySeconds()))
					}
				})
			})
			uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setLMTrimEngSig, loc.T("settings.low_memory.trim_engine"), "", loc.T("settings.low_memory.trim_engine.desc"), nil).Key("trim-engine-on-hide")
			if runtime.GOOS == "windows" {
				uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setLMUnloadSig, loc.T("performance.unload"), "", loc.T("performance.unload.desc"), func() bool { return !l.setLMTrimEngSig.Get() }).Key("unload-workers")
			}
			uk.form().Row(c, patterns.FormRowOptions{Last: true}).Children(func() {
				uk.form().FieldLabel(c, loc.T("performance.manual"), "", "")
				secondary(c, loc.T("settings.low_memory.trim_now"), false).Key("trim-engine-memory-now-btn").OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionTrimEngineMemoryNow})
				})
			})
		})
	})
	_ = sem
}

// -----------------------------------------------------------------------------
// 5. History, Hidden Apps Manager & Data (Export Diagnostics JSON lives cleanly here!)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsHistory(c *ui.Context, uk desktopKit, sem SemanticColors, loc i18n.Localizer) {
	uk.form().Section(c, loc.T("settings.group.history"), nil, nil, func() {
		// Share the width of the longest translated action. Only grow after
		// layout so a narrow window wraps the group rather than truncating it.
		width := ui.NewSignal(max(119, c.Theme().FontSize*9))
		align := func(b ui.Element) ui.Element {
			ui.Watch(b.Size().Get, func(next, _ ui.Size) {
				if next.Width > width.Peek() {
					width.Set(next.Width)
				}
			})
			return b.Style(style.MinWidth(width.Get))
		}
		action := func(key string) ui.Element {
			return align(secondary(c, loc.T(key), false))
		}
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setHistEnabledSig, loc.T("settings.history.enabled"), "", "", nil)
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setIncogSig, loc.T("settings.history.incognito"), "", "", nil)
		l.settingsField(c, uk).Children(func() {
			ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				renderThemedCheckbox(c, l.resetRankingChk, loc.T("settings.history.reset_ranking"))
			})
			align(destructive(c, loc.T("settings.history.clear"), false)).OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type:              appcore.ActionClearHistory,
					ResetUsageRanking: l.resetRankingChk.Peek(),
				})
			})
		})

		l.settingsField(c, uk).Children(func() {
			l.settingsLabel(c, uk, loc.T("mcp.title"))
			action("settings.mcp.manage").Key("mcp-access").OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "access"}) })
		})
		l.settingsField(c, uk).Children(func() {
			ui.Dynamic(func() {
				cnt := len(l.vm.Get().HiddenApps)
				l.settingsLabel(c, uk, loc.Tf("settings.hidden.count", cnt))
			})
			action("settings.hidden.manage").OnClick(func() {
				l.hiddenFilterText.Set("")
				l.hiddenOriginFilt.Set("")
				empty := make(map[string]bool)
				l.hiddenSelectedIDs.Set(&empty)
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalHiddenApps})
			})
		})

		l.settingsField(c, uk).Children(func() {
			l.settingsLabel(c, uk, loc.T("diag.title"))
			action("settings.diag.show").Key("settings-diagnostics").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics})
			})
		})
		l.settingsField(c, uk).Children(func() {
			l.settingsLabel(c, uk, loc.T("settings.data.report"))
			action("settings.history.exportJSON").OnClick(func() {
				l.saveFile(loc.T("settings.data.export_diagnostics"), "deziromenu-diagnostics.json", func(path string) {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionExportDiagnosticsJSON, ExportPath: path})
				})
			})
		})
		uk.form().Row(c, patterns.FormRowOptions{Last: true}).Children(func() {
			l.settingsLabel(c, uk, loc.T("settings.data.config"))
			ui.Row().Style(style.Grow(1), style.Basis(func() float32 { return 2*width.Get() + 7 }), style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Gap(7), style.Wrap(true), style.Justify(style.End)).Children(func() {
				action("settings.history.export").OnClick(func() {
					l.saveFile(loc.T("settings.history.export"), "deziromenu-config.toml", func(path string) {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionExportConfig, ExportPath: path})
					})
				})
				action("settings.history.import").OnClick(func() {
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
// 6. Software Updates (Single "v0.1.2" — NEVER "vv0.1.2"! + 403-free GitHub updater!)
// -----------------------------------------------------------------------------
func (l *LauncherUI) renderSettingsUpdates(c *ui.Context, uk desktopKit, sem SemanticColors, loc i18n.Localizer) {
	palette := c.Theme()

	uk.form().Section(c, loc.T("settings.group.updates"), nil, nil, func() {
		ui.Dynamic(func() {
			vm := l.vm.Get()
			us := vm.UpdateStatus
			curVer := strings.TrimLeft(strings.TrimSpace(us.CurrentVersion), "vV")
			if curVer == "" {
				curVer = strings.TrimLeft(model.AppVersion, "vV")
			}

			uk.form().ValuePair(c, loc.T("app.name"), "v"+curVer)

			switch us.State {
			case model.UpdateStateDownloading, model.UpdateStateVerifying, model.UpdateStateInstalling:
				statusText := loc.Tf("update.downloading", us.ProgressPct)
				if us.State == model.UpdateStateVerifying {
					statusText = loc.T("update.verifying")
				} else if us.State == model.UpdateStateInstalling {
					statusText = loc.T("update.closing_processes")
				}
				uk.form().Progress(c, patterns.ProgressOptions{
					Status:   statusText,
					Amount:   fmt.Sprintf("%d%%", us.ProgressPct),
					Fraction: float64(us.ProgressPct) / 100.0,
				})
			case model.UpdateStateAvailable:
				if us.Available != nil {
					uk.form().Row(c, patterns.FormRowOptions{Stacked: true}).Children(func() {
						ui.Text(loc.Tf("update.available", strings.TrimLeft(us.Available.Version, "vV"))).Style(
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
					ui.Text(loc.Tf("update.error", us.Error)).Style(style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Wrap(true), style.TextColor(sem.Danger), style.FontSize(12))
				}
			case model.UpdateStateUpToDate:
				ui.Text(loc.T("update.up_to_date")).Style(style.TextColor(sem.Success), style.FontSize(12), style.Padding(4, 0))
			}

			uk.form().Commands(c, func() {
				secondary(c, loc.T("update.check_now"), us.State == model.UpdateStateChecking).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionCheckUpdates, ManualCheck: true})
				})
				if us.State == model.UpdateStateAvailable && us.Available != nil {
					primary(c, loc.T("update.install_now"), false).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionInstallUpdate})
					})
					secondary(c, loc.T("update.skip_version"), false).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionSkipUpdate})
					})
				}
			})
		})

		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setPreviewChannelSig, loc.T("update.preview_channel"), "", loc.T("update.preview_channel.desc"), nil)
		uk.form().ToggleField(c, patterns.FormRowOptions{}, l.setAutoUpdateSig, loc.T("update.auto_check"), "", "", nil)
	})
}

func (l *LauncherUI) currentContentPolicyFromSignals() model.ContentPolicy {
	cp := model.DefaultContentPolicy()
	cp.Enabled = l.setContentEnabledSig.Peek()
	var groups []string
	for _, g := range []string{"text", "html", "pdf", "ooxml"} {
		if sig, ok := l.setContentFmtSigs[g]; ok && sig.Peek() {
			groups = append(groups, g)
		}
	}
	cp.FormatGroups = groups
	return cp
}

func hasContentSelection(sources []model.Source) bool {
	return slices.ContainsFunc(sources, func(s model.Source) bool { return len(appcore.ContentFolders(s)) > 0 })
}

func (l *LauncherUI) chooseContentFolder(title string) {
	l.pickDirectory(title, func(dir string) {
		cp := l.currentContentPolicyFromSignals()
		cp.Enabled = true
		l.contentGuardEnd = time.Time{}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionConfigureContent, NativeRoot: dir, ContentPolicy: &cp})
	})
}

func (l *LauncherUI) dispatchContentPolicyUpdate() {
	l.contentGuardEnd = time.Now().Add(300 * time.Millisecond)
	cp := l.currentContentPolicyFromSignals()
	l.core.Dispatch(appcore.Action{Type: appcore.ActionConfigureContent, SelectedContentOnly: true, ContentPolicy: &cp})
}

func (l *LauncherUI) renderContentFormatGrid(c *ui.Context, uk desktopKit, loc i18n.Localizer) {
	formatItems := []struct {
		key   string
		label string
	}{
		{"text", loc.T("type.code") + " / TXT / MD"},
		{"html", "HTML / HTM"},
		{"pdf", "PDF"},
		{"ooxml", loc.T("type.document") + " (Office DOCX/XLSX/PPTX)"},
	}
	// Clean 2-column grid with high-contrast Light/Dark themed checkboxes (Fix #1 Image 1!)
	ui.Box().Key("content-format-grid").Style(
		style.Width(style.Percent(100)),
		style.Columns(style.Repeat(2, style.Fr(1))),
		style.Gap(8),
	).Children(func() {
		for _, item := range formatItems {
			if sig, ok := l.setContentFmtSigs[item.key]; ok {
				renderThemedCheckbox(c, sig, item.label).Key("content-fmt-" + item.key)
			}
		}
	})
}

func defaultContentFormatsForSources(sources []model.Source) []string {
	for _, s := range sources {
		if len(appcore.ContentFolders(s)) > 0 && len(s.ContentPolicy.FormatGroups) > 0 {
			return s.ContentPolicy.FormatGroups
		}
	}
	return []string{"text", "html", "pdf", "ooxml"}
}

func shortBase(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 && i+1 < len(p) {
		return p[i+1:]
	}
	return p
}
