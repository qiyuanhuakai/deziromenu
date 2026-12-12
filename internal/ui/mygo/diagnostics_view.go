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

// renderDiagnosticsView implements Spec §3.4 & §17.3 Diagnostics View.
func (l *LauncherUI) renderDiagnosticsView(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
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
			style.Padding(14),
			style.Gap(10),
		).Children(func() {
		// Top action bar
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
			kit.Button(c, controls.ButtonOptions{Label: "← 返回启动台"}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
			})
			ui.Text("诊断与资源预算").Style(
				style.TextColor(palette.Text),
				style.FontSize(float32(tokens.FontSize+3)),
				style.FontWeight(style.Weight(700)),
				style.Grow(1),
			)
			kit.Button(c, controls.ButtonOptions{Label: "刷新"}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
			})
			kit.Button(c, controls.ButtonOptions{Label: "一键复制脱敏诊断", Primary: true}).
				Tooltip("复制不包含个人正文或完整查询的脱敏诊断摘要").
				OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionCopyDiagnostics})
				})
		})

		ui.ScrollView().Style(
			style.Grow(1),
			style.Width(style.Percent(100)),
			style.MinHeight(0),
		).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
				// 1. Versions & seekfs baseline
				l.renderSetupCard(c, palette, sem, tokens, "版本与构建基线", "", func() {
					lines := []string{
						fmt.Sprintf("应用：%s %s (%s) · 平台：%s/%s · Go：%s", ver.AppName, ver.AppVersion, ver.AppID, ver.Platform, ver.Arch, ver.GoVersion),
						fmt.Sprintf("独立版本号：协议 v%d · 配置 schema v%d · 索引格式 v%d", ver.ProtocolVersion, ver.ConfigSchemaVersion, ver.IndexFormatVersion),
						fmt.Sprintf("检索核心基线：seekfs %s · 本地分支：%s", ver.SeekfsBaseline, ver.ForkVersion),
						"渲染栈：MyGo Native UI + deziro-ui Native (-tags mygo_nowebview，零 WebView)",
					}
					for _, ln := range lines {
						ui.Text(ln).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})

				// 2. Desktop Capabilities
				l.renderSetupCard(c, palette, sem, tokens, "桌面与窗口能力检测", "", func() {
					dc := vm.Capabilities.Desktop
					if dc == nil {
						ui.Text("桌面能力信息不可用").Style(style.TextColor(palette.TextMuted))
						return
					}
					lines := []string{
						fmt.Sprintf("会话类型：%s · 桌面环境：%s · 窗口模式：%s", dc.SessionType, dc.DesktopEnv, dc.WindowMode),
						fmt.Sprintf("layer-shell：%v · GlobalShortcuts Portal：%v · 托盘：%v · 模糊：%v",
							dc.LayerShellAvailable, dc.GlobalShortcutsPortalAvailable, dc.TrayAvailable, dc.BlurAvailable),
						fmt.Sprintf("点击外部隐藏：%v · 文件定位：%v · 终端启动器：%v",
							dc.ClickOutsideHideSupported, dc.FileRevealSupported, dc.TerminalLauncherAvailable),
						fmt.Sprintf("快捷键：%s (%s) %s", dc.HotkeyBinding, HotkeyStateLabel(dc.HotkeyState), dc.HotkeyReason),
					}
					for _, ln := range lines {
						ui.Text(ln).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})

				// 2b. Windows NTFS Privileged Helper Status (IDX-005)
				l.renderSetupCard(c, palette, sem, tokens, "NTFS 特权加速助手状态（IDX-005）", "", func() {
					h := vm.NTFSHelper
					if h == nil && vm.Capabilities.Engine != nil {
						h = vm.Capabilities.Engine.NTFSHelper
					}
					ui.Text("状态摘要：" + NTFSHelperStatusText(h)).
						Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					if h != nil {
						ui.Text(fmt.Sprintf("已安装=%v · 运行中=%v · 可用=%v · 已提权=%v · 当前模式=%s · 助手版本=%s",
							h.Installed, h.Running, h.Available, h.Elevated, SourceModeLabel(h.ActiveMode), h.HelperVersion)).
							Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))
						if h.ModeSummary != "" {
							ui.Text(h.ModeSummary).Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))
						}
						if h.FallbackReason != "" {
							ui.Text("回退原因：" + h.FallbackReason).Style(style.TextColor(sem.WarnText), style.FontSize(12), style.Wrap(true))
						}
					}
				})

				// 3. Memory, Cache & GPU Budgets (§15.2)
				l.renderSetupCard(c, palette, sem, tokens, "内存、缓存与 GPU 纹理预算", "", func() {
					lim := model.DefaultResourceLimits()
					if vm.Capabilities.Engine != nil {
						lim = vm.Capabilities.Engine.ResourceLimits
					}
					var mem model.ResourceUsage
					if vm.Diagnostics != nil {
						mem = vm.Diagnostics.Memory
					}
					gpuUsed := l.textures.Bytes()
					iconBudget := lim.IconCacheBytes
					if iconBudget <= 0 {
						iconBudget = 16 << 20
					}
					gpuBudget := lim.GPUTextureBudgetBytes
					if gpuBudget <= 0 {
						gpuBudget = 32 << 20
					}
					lines := []string{
						fmt.Sprintf("Go Heap：%s · Go Sys：%s · Private/RSS：%s / %s · PSS：%s",
							FormatBytesValue(int64(mem.GoHeapBytes)),
							FormatBytesValue(int64(mem.GoSysBytes)),
							FormatBytesValue(int64(mem.PrivateBytes)),
							FormatBytesValue(int64(mem.WorkingSetBytes)),
							FormatBytesValue(int64(mem.PSSBytes))),
						fmt.Sprintf("图标解码缓存：%s / %s · GPU 图标纹理：%s / %s",
							FormatBytesValue(mem.IconCacheBytes), FormatBytesValue(iconBudget),
							FormatBytesValue(gpuUsed), FormatBytesValue(gpuBudget)),
						fmt.Sprintf("文件名缓存预算：%s · 正文缓存预算：%s · 内容磁盘预算：%s（已用 %s）",
							FormatBytesValue(lim.FilenameCacheBytes), FormatBytesValue(lim.ContentCacheBytes),
							FormatBytesValue(lim.ContentDiskBudgetBytes), FormatBytesValue(mem.IndexDiskBytes)),
						fmt.Sprintf("活跃提取 Worker：%d / 最多 %d · 文件监听数：%d",
							mem.ActiveWorkers, lim.MaxExtractWorkers, mem.WatchCount),
					}
					for _, ln := range lines {
						ui.Text(ln).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})

				// 4. Supported Content Formats (directly from backend capability, Spec TXT-002)
				l.renderSetupCard(c, palette, sem, tokens, "正文格式支持清单（由后端 Capability 声明）", "", func() {
					if vm.Capabilities.Engine == nil || len(vm.Capabilities.Engine.SupportedFormats) == 0 {
						ui.Text("等待引擎连接以报告实时提取器支持列表。P0 基线支持：纯文本/代码、HTML、文字层 PDF、OOXML (DOCX/XLSX/PPTX/DOCM/XLSM/PPTM)。").
							Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))
						return
					}
					for _, f := range vm.Capabilities.Engine.SupportedFormats {
						state := "支持"
						if !f.Supported {
							state = "不支持"
						}
						line := fmt.Sprintf("[%s] %s (%s) · %s %s %s",
							state, f.FormatID, strings.Join(f.Extensions, ", "), f.ExtractorID, f.ExtractorVersion, f.Notes)
						ui.Text(line).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})

				// 5. Sources & Recent Error Counts
				l.renderSetupCard(c, palette, sem, tokens, fmt.Sprintf("索引源状态 (%d)", len(vm.IndexStatuses)), "", func() {
					if len(vm.IndexStatuses) == 0 {
						ui.Text("暂无已配置索引源。").Style(style.TextColor(palette.TextMuted), style.FontSize(12))
					}
					for _, st := range vm.IndexStatuses {
						modeView := vm.SourceModeFor(st.SourceID)
						effLabel := modeView.EffectiveModeLabel
						if effLabel == "" {
							effLabel = SourceModeLabel(st.Mode)
						}
						line := fmt.Sprintf("[%s] 状态=%s · 模式=%s · gen=%d · 已索引=%d · 待提取=%d · 跳过=%d · 失败=%d",
							st.SourceID, SourceStateLabel(st.State), effLabel, st.Generation,
							st.Counts.Indexed, st.Counts.PendingExtract, st.Counts.Skipped, st.Counts.Failed)
						if st.FallbackReason != "" {
							line += " · 回退=" + st.FallbackReason
						}
						ui.Text(line).Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
					}
				})
			})
		})

		if vm.Toast != nil && vm.Toast.Message != "" {
			ui.Text(vm.Toast.Message).Role(ui.RoleStatus).Style(style.TextColor(sem.OkText))
		}
	})
}
