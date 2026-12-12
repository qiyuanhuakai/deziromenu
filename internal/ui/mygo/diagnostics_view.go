package mygoui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// renderDiagnosticsView renders the flat, zero-nesting Diagnostics page using authentic uikit sections.
func (l *LauncherUI) renderDiagnosticsView(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	ver := model.CurrentVersionInfo()

	ui.ScrollView().Key("diagnostics-scroll").
		Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(
				style.Width(style.Percent(100)),
				style.Padding(16, 22),
				style.Gap(12),
			).Children(func() {
				// Top Action Row
				ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8)).Children(func() {
					renderIconBtn("diag-refresh", svgRefresh, loc.T("settings.indexing.rebuild"), 30, palette, sem, false, false, false, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
					})
					uk.Button(c, uikit.ButtonOptions{
						Label:   loc.T("diag.copy_sanitized"),
						Primary: true,
					}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionCopyDiagnostics})
					})
				})

				// Versions & Protocol
				uk.SettingsSectionCard(c, loc.T("diag.versions"), nil, func() {
					l.diagKV(c, uk, "App", fmt.Sprintf("%s %s (%s)", ver.AppName, ver.AppVersion, ver.AppID), false)
					l.diagKV(c, uk, "Protocol / Config / Index", fmt.Sprintf("v%d / v%d / v%d", ver.ProtocolVersion, ver.ConfigSchemaVersion, ver.IndexFormatVersion), false)
					l.diagKV(c, uk, "Platform / Baseline", fmt.Sprintf("%s/%s · seekfs %s", ver.Platform, ver.Arch, ver.SeekfsBaseline), true)
				})

				// Platform Capabilities & NTFS Helper
				uk.SettingsSectionCard(c, loc.T("diag.capabilities"), nil, func() {
					if dc := vm.Capabilities.Desktop; dc != nil {
						l.diagKV(c, uk, "Session / Window", fmt.Sprintf("%s / %s", dc.SessionType, dc.WindowMode), false)
						l.diagKV(c, uk, loc.T("settings.hotkey.search"), fmt.Sprintf("%s (%s)", FormatHotkeyBindingLoc(loc, vm.SearchHotkey), HotkeyStateLabelLoc(loc, vm.SearchHotkeyStatus.State)), false)
						l.diagKV(c, uk, loc.T("settings.hotkey.launchpad"), fmt.Sprintf("%s (%s)", FormatHotkeyBindingLoc(loc, vm.LaunchpadHotkey), HotkeyStateLabelLoc(loc, vm.LaunchpadHotkeyStatus.State)), false)
					}
					l.diagKV(c, uk, loc.T("settings.indexing.ntfs_helper"), NTFSHelperStatusTextLoc(loc, vm.NTFSHelper), true)
				})

				// Memory & Cache Budgets
				uk.SettingsSectionCard(c, loc.T("diag.memory"), nil, func() {
					gpuB := l.GPUTextureBytes()
					l.diagKV(c, uk, "UI GPU Texture Cache", FormatBytes(&gpuB), false)
					if vm.Diagnostics != nil {
						mb := int64(vm.Diagnostics.Memory.WorkingSetBytes)
						if mb == 0 {
							mb = int64(vm.Diagnostics.Memory.GoSysBytes)
						}
						l.diagKV(c, uk, "Daemon Working Set", FormatBytes(&mb), false)
					}
					l.diagKV(c, uk, loc.T("diag.formats"), strings.Join(defaultContentFormatsForSources(vm.Sources), ", "), true)
				})
			})
		})
	_ = kit
	_ = mat
}

func (l *LauncherUI) diagKV(c *ui.Context, uk uikit.Kit, k, v string, last bool) {
	palette := c.Theme()
	uk.SettingsField(c, uikit.SettingsFieldOptions{Last: last}).Children(func() {
		ui.Text(k).Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Shrink(0))
		ui.Text(v).Style(style.TextColor(palette.Text), style.FontSize(12), style.MaxLines(1), style.Ellipsis("…"))
	})
}
