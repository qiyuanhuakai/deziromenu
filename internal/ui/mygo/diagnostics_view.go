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

// renderDiagnosticsView renders Spec §3.4 & §17.3 Diagnostics using deziro-ui themed cards & i18n.
func (l *LauncherUI) renderDiagnosticsView(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ver := model.CurrentVersionInfo()
	if vm.Diagnostics != nil {
		ver = vm.Diagnostics.Version
	}

	ui.Column().Key("diagnostics-view").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(16),
			style.Gap(12),
		).Children(func() {
		header := ui.Row().Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Align(style.Center), style.Gap(10))
		mat.ApplyCardSurface(header, false, palette.Accent, sem.AccentSoft, false)
		header.Children(func() {
			kit.Button(c, controls.ButtonOptions{Label: "← " + loc.T("nav.back")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
			})
			ui.Text(loc.T("diag.title")).Style(
				style.TextColor(palette.Text),
				style.FontSize(float32(mat.Tokens.FontSize+3)),
				style.FontWeight(style.Weight(700)),
				style.Grow(1),
			)
			kit.Button(c, controls.ButtonOptions{Label: loc.T("launchpad.refresh")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
			})
			kit.Button(c, controls.ButtonOptions{Label: loc.T("diag.copy_sanitized"), Primary: true}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCopyDiagnostics})
			})
		})

		ui.ScrollView().Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
				// 1. Versions & Build
				l.renderSetupCard(c, palette, sem, mat, loc.T("diag.versions"), "", func() {
					lines := []string{
						fmt.Sprintf("%s v%s (%s) · %s/%s · %s", ver.AppName, ver.AppVersion, ver.AppID, ver.Platform, ver.Arch, ver.GoVersion),
						fmt.Sprintf("protocol=v%d · config=v%d · index=v%d · seekfs=%s", ver.ProtocolVersion, ver.ConfigSchemaVersion, ver.IndexFormatVersion, ver.SeekfsBaseline),
						fmt.Sprintf("UI: MyGo Native + deziro-ui (%s / %s / %s) · -tags mygo_nowebview (zero WebView)", vm.Material, vm.ResolvedTheme, vm.ActiveLocale),
					}
					for _, ln := range lines {
						ui.Text(ln).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})

				// 2. Capabilities & NTFS Helper
				l.renderSetupCard(c, palette, sem, mat, loc.T("diag.capabilities"), "", func() {
					if dc := vm.Capabilities.Desktop; dc != nil {
						ui.Text(fmt.Sprintf("session=%s · env=%s · window=%s · layer_shell=%v · portal=%v · tray=%v · blur=%v",
							dc.SessionType, dc.DesktopEnv, dc.WindowMode, dc.LayerShellAvailable,
							dc.GlobalShortcutsPortalAvailable, dc.TrayAvailable, dc.BlurAvailable)).
							Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
					h := vm.NTFSHelper
					if h == nil && vm.Capabilities.Engine != nil {
						h = vm.Capabilities.Engine.NTFSHelper
					}
					ui.Text(loc.T("settings.indexing.ntfs_helper")+": "+NTFSHelperStatusTextLoc(loc, h)).
						Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
				})

				// 3. Memory & Budgets
				l.renderSetupCard(c, palette, sem, mat, loc.T("diag.memory"), "", func() {
					lim := model.DefaultResourceLimits()
					if vm.Capabilities.Engine != nil {
						lim = vm.Capabilities.Engine.ResourceLimits
					}
					var mem model.ResourceUsage
					if vm.Diagnostics != nil {
						mem = vm.Diagnostics.Memory
					}
					lines := []string{
						fmt.Sprintf("GoHeap=%s · Private=%s · WS=%s · PSS=%s",
							FormatBytesValue(int64(mem.GoHeapBytes)), FormatBytesValue(int64(mem.PrivateBytes)),
							FormatBytesValue(int64(mem.WorkingSetBytes)), FormatBytesValue(int64(mem.PSSBytes))),
						fmt.Sprintf("IconCache=%s/%s · GPUTextures=%s/%s · IndexDisk=%s",
							FormatBytesValue(mem.IconCacheBytes), FormatBytesValue(lim.IconCacheBytes),
							FormatBytesValue(l.textures.Bytes()), FormatBytesValue(lim.GPUTextureBudgetBytes),
							FormatBytesValue(mem.IndexDiskBytes)),
					}
					for _, ln := range lines {
						ui.Text(ln).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})

				// 4. Supported Content Formats
				l.renderSetupCard(c, palette, sem, mat, loc.T("diag.formats"), "", func() {
					if vm.Capabilities.Engine == nil || len(vm.Capabilities.Engine.SupportedFormats) == 0 {
						ui.Text("P0: text/code, HTML, PDF (text layer), OOXML (DOCX/XLSX/PPTX/DOCM/XLSM/PPTM)").
							Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))
						return
					}
					for _, f := range vm.Capabilities.Engine.SupportedFormats {
						ui.Text(fmt.Sprintf("%s (%s) · %s %s", f.FormatID, strings.Join(f.Extensions, ", "), f.ExtractorID, f.ExtractorVersion)).
							Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})

				// 5. Sources
				l.renderSetupCard(c, palette, sem, mat, fmt.Sprintf("%s (%d)", loc.T("diag.sources"), len(vm.IndexStatuses)), "", func() {
					for _, st := range vm.IndexStatuses {
						modeView := vm.SourceModeFor(st.SourceID)
						line := fmt.Sprintf("[%s] %s · %s · gen=%d · indexed=%d · failed=%d",
							st.SourceID, SourceStateLabel(st.State), SourceModeLabelLoc(loc, modeView.EffectiveMode),
							st.Generation, st.Counts.Indexed, st.Counts.Failed)
						if st.FallbackReason != "" {
							line += " · " + st.FallbackReason
						}
						ui.Text(line).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})
			})
		})
	})
}
