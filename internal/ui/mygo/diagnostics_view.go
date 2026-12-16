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
					renderIconBtn("diag-refresh", svgRefresh, loc.T("diag.refresh"), 30, palette, sem, false, false, false, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
					})
					primary(c, loc.T("diag.copy_sanitized"), false).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionCopyDiagnostics})
					})
				})

				if vm.Diagnostics != nil && len(vm.Diagnostics.Processes) > 0 {
					uk.SettingsSectionCard(c, loc.T("diag.processes"), nil, func() {
						tableRow := func(name, ws, private, cpu string, header, last bool) {
							uk.SettingsField(c, uikit.SettingsFieldOptions{Last: last}).Children(func() {
								color := palette.Text
								if header {
									color = palette.TextMuted
								}
								ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center)).Children(func() {
									ui.Text(name).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(color), style.MaxLines(1), style.Ellipsis("…"))
									for _, value := range []string{ws, private, cpu} {
										ui.Row().Style(style.Width(style.Percent(19)), style.Shrink(0), style.Justify(style.End)).Children(func() {
											ui.Text(value).Style(style.TextColor(color), style.FontSize(12), style.MaxLines(1), style.Ellipsis("…"))
										})
									}
								})
							})
						}
						tableRow(loc.T("diag.process"), loc.T("diag.resident"), loc.T("diag.private"), loc.T("diag.cpu"), true, false)
						for i, p := range vm.Diagnostics.Processes {
							label := diagnosticProcessLabel(loc, p.Role, ver.Platform)
							tableRow(fmt.Sprintf("%s · %d", label, p.PID), FormatBytesValue(int64(p.WorkingSetBytes)), FormatBytesValue(int64(p.PrivateBytes)), fmt.Sprintf("%.2f s", float64(p.CPUTimeMS)/1000), false, i+1 == len(vm.Diagnostics.Processes))
						}
					})
				}
				if vm.Diagnostics != nil && vm.Diagnostics.Tasks != nil {
					d := vm.Diagnostics.Tasks
					uk.SettingsSectionCard(c, loc.T("diag.tasks"), nil, func() {
						show := func(key string, n, pid int) {
							s := loc.Tf("diag.active", n)
							if pid > 0 {
								s += fmt.Sprintf(" · PID %d", pid)
							}
							l.diagKV(c, uk, loc.T(key), s, false)
						}
						show("diag.lua", d.LuaActive, d.LuaPID)
						show("diag.preview", d.PreviewActive, d.PreviewPID)
						show("diag.tools", d.ToolActive, d.ToolPID)
						m := loc.Tf("diag.active", d.MCPActive)
						if len(d.MCPPIDs) > 0 {
							m += fmt.Sprintf(" · PID %v", d.MCPPIDs)
						}
						if d.Partial {
							m += " …"
						}
						l.diagKV(c, uk, "MCP · stdio", m, false)
						l.diagKV(c, uk, loc.T("diag.vm"), fmt.Sprintf("%s · %d", FormatBytesValue(int64(d.LuaBudgetBytes)), d.LuaInstructions), false)
						l.diagKV(c, uk, loc.T("diag.queue"), fmt.Sprintf("%d / %d · %s", d.Admitted, d.QueueLimit, FormatBytesValue(int64(d.FrameBytes))), false)
						l.diagKV(c, uk, loc.T("diag.deadlines"), fmt.Sprintf("%d / %d / %d ms", d.QueryMS, d.ActionMS, d.ToolMS), false)
						stats := func(key string, tc, cc int, err string, last bool) {
							if err == "" {
								err = "—"
							}
							l.diagKV(c, uk, loc.T(key), fmt.Sprintf("%d / %d · %s", tc, cc, err), last)
						}
						stats("diag.failures", d.Timeouts, d.Cancelled, d.LastError, false)
						stats("diag.mcpFailures", d.MCPTimeouts, d.MCPCancelled, d.MCPLastError, true)
					})
				}
				// Versions & Protocol
				uk.SettingsSectionCard(c, loc.T("diag.versions"), nil, func() {
					l.diagKV(c, uk, loc.T("diag.app"), fmt.Sprintf("%s %s (%s)", ver.AppName, ver.AppVersion, ver.AppID), false)
					l.diagKV(c, uk, loc.T("diag.protocol"), fmt.Sprintf("v%d / v%d", ver.ProtocolVersion, ver.ConfigSchemaVersion), false)
					l.diagKV(c, uk, loc.T("diag.backend"), fmt.Sprintf("%s/%s · %s", ver.Platform, ver.Arch, ver.BackendLabel()), true)
				})

				// Platform Capabilities & NTFS Helper
				uk.SettingsSectionCard(c, loc.T("diag.capabilities"), nil, func() {
					if dc := vm.Capabilities.Desktop; dc != nil {
						l.diagKV(c, uk, loc.T("diag.session"), fmt.Sprintf("%s / %s", dc.SessionType, dc.WindowMode), false)
						l.diagKV(c, uk, loc.T("settings.hotkey.search"), fmt.Sprintf("%s (%s)", FormatHotkeyBindingLoc(loc, vm.SearchHotkey), HotkeyStateLabelLoc(loc, vm.SearchHotkeyStatus.State)), false)
						l.diagKV(c, uk, loc.T("settings.hotkey.launchpad"), fmt.Sprintf("%s (%s)", FormatHotkeyBindingLoc(loc, vm.LaunchpadHotkey), HotkeyStateLabelLoc(loc, vm.LaunchpadHotkeyStatus.State)), false)
						if vm.TaskbarResident && !vm.Config.Startup.DisableFloatingHotkey {
							l.diagKV(c, uk, loc.T("settings.hotkey.floating"), fmt.Sprintf("%s (%s)", FormatHotkeyBindingLoc(loc, vm.Config.Startup.FloatingHotkey), HotkeyStateLabelLoc(loc, vm.FloatingHotkeyStatus.State)), false)
						}
					}
					if ver.Platform == "windows" {
						l.diagKV(c, uk, loc.T("settings.indexing.ntfs_helper"), NTFSHelperStatusTextLoc(loc, vm.NTFSHelper), true)
					}
				})

				// Memory & Cache Budgets
				uk.SettingsSectionCard(c, loc.T("diag.memory"), nil, func() {
					gpuB := l.GPUTextureBytes()
					l.diagKV(c, uk, loc.T("diag.gpu"), FormatBytes(&gpuB), false)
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
		ui.Text(v).Tooltip(v).Style(style.TextColor(palette.Text), style.FontSize(12), style.MaxLines(1), style.Ellipsis("…"), style.MinWidth(0))
	})
}

func diagnosticProcessLabel(loc i18n.Localizer, role, platform string) string {
	switch role {
	case "deziromenu":
		return loc.T("diag.gui")
	case "deziromenud":
		if platform == "windows" {
			return loc.T("diag.bridge")
		}
		return loc.T("diag.indexer")
	case "seekfs.session":
		return loc.T("diag.session_controller")
	case "seekfs.ntfs":
		return loc.T("diag.ntfs")
	case "seekfs.walk":
		return loc.T("diag.walk")
	case "seekfs.external":
		return loc.T("diag.external")
	}
	return role
}
