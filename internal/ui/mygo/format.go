package mygoui

import (
	"fmt"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ScopeMeta holds display title, subtitle, tooltip, and shortcut hint for each scope (Spec §3.1).
type ScopeMeta struct {
	Scope    model.SearchScope
	Label    string
	Subtitle string
	Tooltip  string
	Shortcut string
}

// AllScopes defines the 4 required search scopes in display order.
// ScopeAll explicitly labels "应用与文件名" per Spec §3.1 so users never mistake it for full-text content search.
var AllScopes = []ScopeMeta{
	{
		Scope:    model.ScopeAll,
		Label:    "综合",
		Subtitle: "应用与文件名",
		Tooltip:  "综合范围：仅搜索应用与文件名（内容检索请切换到“内容”范围）",
		Shortcut: "Ctrl+1",
	},
	{
		Scope:    model.ScopeApps,
		Label:    "应用",
		Subtitle: "已安装与手动应用",
		Tooltip:  "应用范围：仅搜索可见应用入口与平面分类",
		Shortcut: "Ctrl+2",
	},
	{
		Scope:    model.ScopeFiles,
		Label:    "文件",
		Subtitle: "文件名与路径",
		Tooltip:  "文件范围：搜索已索引文件名与文件夹，支持类型/大小/时间过滤",
		Shortcut: "Ctrl+3",
	},
	{
		Scope:    model.ScopeContent,
		Label:    "内容",
		Subtitle: "已配置目录正文",
		Tooltip:  "内容范围：仅在用户显式启用的内容目录内搜索正文",
		Shortcut: "Ctrl+4",
	},
}

// NextScope cycles to the next or previous scope (Ctrl+Tab / Ctrl+Shift+Tab).
func NextScope(cur model.SearchScope, reverse bool) model.SearchScope {
	idx := 0
	for i, s := range AllScopes {
		if s.Scope == cur {
			idx = i
			break
		}
	}
	if reverse {
		idx = (idx - 1 + len(AllScopes)) % len(AllScopes)
	} else {
		idx = (idx + 1) % len(AllScopes)
	}
	return AllScopes[idx].Scope
}

// ScopeMetaFor returns metadata for scope, defaulting to ScopeAll.
func ScopeMetaFor(scope model.SearchScope) ScopeMeta {
	for _, m := range AllScopes {
		if m.Scope == scope {
			return m
		}
	}
	return AllScopes[0]
}

// TypeGroupLabel returns the Chinese UI label for a TypeGroup (Spec QRY-002).
func TypeGroupLabel(tg model.TypeGroup) string {
	switch tg {
	case model.TypeGroupDocument:
		return "文档"
	case model.TypeGroupImage:
		return "图片"
	case model.TypeGroupAudio:
		return "音频"
	case model.TypeGroupVideo:
		return "视频"
	case model.TypeGroupCode:
		return "代码"
	case model.TypeGroupArchive:
		return "压缩包"
	case model.TypeGroupApp:
		return "应用"
	case model.TypeGroupFolder:
		return "文件夹"
	default:
		return "其他"
	}
}

// SortOrderLabel returns the UI label for a SortOrder (Spec QRY-004).
func SortOrderLabel(sort model.SortOrder) string {
	switch sort {
	case model.SortNameAsc:
		return "名称 A-Z"
	case model.SortNameDesc:
		return "名称 Z-A"
	case model.SortModifiedDesc:
		return "最近修改"
	case model.SortModifiedAsc:
		return "最早修改"
	case model.SortSizeDesc:
		return "大小降序"
	case model.SortSizeAsc:
		return "大小升序"
	default:
		return "相关度"
	}
}

// ActionLabel returns the localized label for an ActionKind (Spec §8 ACT-001/002).
func ActionLabel(action model.ActionKind) string {
	switch action {
	case model.ActionLaunch:
		return "启动"
	case model.ActionOpen:
		return "打开"
	case model.ActionReveal:
		return "定位"
	case model.ActionCopyPath:
		return "复制路径"
	case model.ActionCopyAppID:
		return "复制应用标识"
	case model.ActionCopyURI:
		return "复制 URI"
	case model.ActionCopyQuotedPath:
		return "复制带引号路径"
	case model.ActionPin:
		return "固定"
	case model.ActionUnpin:
		return "取消固定"
	case model.ActionHide:
		return "隐藏此应用"
	case model.ActionRestore:
		return "恢复此应用"
	case model.ActionEdit:
		return "编辑"
	case model.ActionDeleteManual:
		return "删除手动项"
	case model.ActionAddToLauncher:
		return "添加到启动台"
	case model.ActionRetrySource:
		return "重试连接"
	case model.ActionRemoveSource:
		return "移除源"
	default:
		return string(action)
	}
}

// SourceStateLabel returns localized state label for all 11 IDX-002 states.
func SourceStateLabel(state model.SourceState) string {
	switch state {
	case model.SourceStateUnconfigured:
		return "未配置"
	case model.SourceStateScanning:
		return "首次扫描中"
	case model.SourceStateReady:
		return "就绪"
	case model.SourceStateCatchingUp:
		return "追赶变化中"
	case model.SourceStatePaused:
		return "已暂停"
	case model.SourceStateOffline:
		return "离线"
	case model.SourceStatePermissionDenied:
		return "无权访问"
	case model.SourceStateDegraded:
		return "监听降级"
	case model.SourceStateRebuilding:
		return "重建中"
	case model.SourceStateCorrupt:
		return "索引损坏"
	case model.SourceStateError:
		return "错误"
	default:
		return string(state)
	}
}

// SourceModeLabel returns the clear localized indexing mode label (Spec IDX-005).
func SourceModeLabel(mode model.SourceMode) string {
	switch mode {
	case model.SourceModeNTFSAccelerated:
		return "NTFS 特权加速模式"
	case model.SourceModeAuto:
		return "自动（优先 NTFS，否则目录扫描）"
	default:
		return "普通目录扫描模式"
	}
}

// NTFSHelperStatusText formats the Windows NTFS privileged helper availability status (Spec IDX-005).
func NTFSHelperStatusText(info *model.NTFSHelperInfo) string {
	if info == nil {
		return "未启用（普通目录扫描模式）"
	}
	if info.Available && info.Running {
		return fmt.Sprintf("已就绪（%s，权限提升=%v）", SourceModeLabel(info.ActiveMode), info.Elevated)
	}
	if info.Installed && !info.Running {
		if info.FallbackReason != "" {
			return fmt.Sprintf("已安装但未运行（回退原因：%s）", info.FallbackReason)
		}
		return "已安装但未运行（当前回退为普通目录扫描模式）"
	}
	if info.FallbackReason != "" {
		return fmt.Sprintf("不可用（%s）", info.FallbackReason)
	}
	return "未安装或不可用（当前使用普通目录扫描模式）"
}

// HotkeyStateLabel formats all 6 required hotkey states (Spec §2.3).
func HotkeyStateLabel(state model.HotkeyState) string {
	switch state {
	case model.HotkeyActive:
		return "已生效"
	case model.HotkeyRegistering:
		return "注册中"
	case model.HotkeyConflict:
		return "快捷键冲突"
	case model.HotkeyUnbound:
		return "未绑定"
	case model.HotkeyUnavailable:
		return "当前桌面不可用"
	case model.HotkeyError:
		return "注册失败"
	default:
		return string(state)
	}
}

// FormatBytes formats an explicit byte size pointer, distinguishing nil (unknown) from 0 (Spec §12.3).
func FormatBytes(size *int64) string {
	if size == nil {
		return ""
	}
	return FormatBytesValue(*size)
}

// FormatBytesValue formats a non-negative byte count into a compact human string.
func FormatBytesValue(v int64) string {
	if v < 0 {
		return "未知"
	}
	const (
		kiB = 1024
		miB = 1024 * kiB
		giB = 1024 * miB
	)
	switch {
	case v >= giB:
		return fmt.Sprintf("%.2f GiB", float64(v)/float64(giB))
	case v >= miB:
		return fmt.Sprintf("%.1f MiB", float64(v)/float64(miB))
	case v >= kiB:
		return fmt.Sprintf("%.1f KiB", float64(v)/float64(kiB))
	default:
		return fmt.Sprintf("%d B", v)
	}
}

// FormatModTime formats an optional modification time.
func FormatModTime(t *time.Time, now time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	local := t.Local()
	nowLocal := now.Local()
	if local.Year() == nowLocal.Year() && local.YearDay() == nowLocal.YearDay() {
		return "今天 " + local.Format("15:04")
	}
	if local.Year() == nowLocal.Year() {
		return local.Format("01-02 15:04")
	}
	return local.Format("2006-01-02")
}

// FormatCount formats ResultCount per Spec §3.3 ("50+" or "已显示 50 条" when exact count unknown).
func FormatCount(c model.ResultCount) string {
	if c.Kind == model.CountExact && c.Matched != nil {
		if *c.Matched > int64(c.Shown) {
			return fmt.Sprintf("已显示 %d / 共 %d 条", c.Shown, *c.Matched)
		}
		return fmt.Sprintf("共 %d 条", *c.Matched)
	}
	if c.Kind == model.CountEstimated && c.Matched != nil && *c.Matched > int64(c.Shown) {
		return fmt.Sprintf("已显示 %d / 约 %d+ 条", c.Shown, *c.Matched)
	}
	if c.Shown > 0 {
		return fmt.Sprintf("已显示 %d 条", c.Shown)
	}
	return ""
}

// FormatSnippetLocation formats ONLY verified line numbers (plain text) or page/section (PDF/OOXML) per Spec TXT-004.
func FormatSnippetLocation(s model.Snippet) string {
	if s.LineNumber != nil && *s.LineNumber > 0 {
		return fmt.Sprintf("第 %d 行", *s.LineNumber)
	}
	if s.PageNumber != nil && *s.PageNumber > 0 {
		if s.Section != "" {
			return fmt.Sprintf("第 %d 页 · %s", *s.PageNumber, s.Section)
		}
		return fmt.Sprintf("第 %d 页", *s.PageNumber)
	}
	if strings.TrimSpace(s.Section) != "" {
		return s.Section
	}
	return ""
}

// FormatSanitizedDiagnostics renders a copy-friendly sanitized diagnostics summary (Spec §17.3).
func FormatSanitizedDiagnostics(d *model.DiagnosticsSummary) string {
	if d == nil {
		return "诊断信息暂不可用"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "=== DeziroMenu Sanitized Diagnostics ===\n")
	fmt.Fprintf(&b, "App: %s %s (%s) on %s/%s\n", d.Version.AppName, d.Version.AppVersion, d.Version.AppID, d.Version.Platform, d.Version.Arch)
	fmt.Fprintf(&b, "Versions: protocol=v%d config=v%d index=v%d go=%s\n",
		d.Version.ProtocolVersion, d.Version.ConfigSchemaVersion, d.Version.IndexFormatVersion, d.Version.GoVersion)
	fmt.Fprintf(&b, "Engine: seekfs=%s fork=%s owner=%s instance=%s uptime=%ds\n",
		d.Version.SeekfsBaseline, d.Version.ForkVersion, d.OwnerMode, d.InstanceID, d.UptimeSec)

	if d.Capabilities.Desktop != nil {
		dc := d.Capabilities.Desktop
		fmt.Fprintf(&b, "Desktop: session=%s env=%s window=%s layer_shell=%v portal=%v tray=%v blur=%v hotkey=%s(%s)\n",
			dc.SessionType, dc.DesktopEnv, dc.WindowMode, dc.LayerShellAvailable,
			dc.GlobalShortcutsPortalAvailable, dc.TrayAvailable, dc.BlurAvailable,
			dc.HotkeyState, dc.HotkeyBinding)
	}
	if d.Capabilities.Engine != nil {
		ec := d.Capabilities.Engine
		fmt.Fprintf(&b, "EngineCaps: watcher=%s ntfs_accel=%v content_enabled=%v formats=%d\n",
			ec.WatcherBackend, ec.NTFSAccelerationAvailable, ec.ContentSearchEnabled, len(ec.SupportedFormats))
		if ec.NTFSHelper != nil {
			h := ec.NTFSHelper
			fmt.Fprintf(&b, "NTFSHelper: installed=%v running=%v available=%v elevated=%v mode=%s reason=%q\n",
				h.Installed, h.Running, h.Available, h.Elevated, h.ActiveMode, h.FallbackReason)
		}
		lim := ec.ResourceLimits
		fmt.Fprintf(&b, "Budgets: ui_max=%d icon=%s gpu=%s filename_cache=%s content_cache=%s content_disk=%s workers=%d\n",
			lim.MaxUIResults, FormatBytesValue(lim.IconCacheBytes), FormatBytesValue(lim.GPUTextureBudgetBytes),
			FormatBytesValue(lim.FilenameCacheBytes), FormatBytesValue(lim.ContentCacheBytes),
			FormatBytesValue(lim.ContentDiskBudgetBytes), lim.MaxExtractWorkers)
	}
	fmt.Fprintf(&b, "Memory: go_heap=%s private=%s ws=%s pss=%s icon_cache=%s gpu_tex=%s index_disk=%s workers=%d watches=%d\n",
		FormatBytesValue(int64(d.Memory.GoHeapBytes)),
		FormatBytesValue(int64(d.Memory.PrivateBytes)),
		FormatBytesValue(int64(d.Memory.WorkingSetBytes)),
		FormatBytesValue(int64(d.Memory.PSSBytes)),
		FormatBytesValue(d.Memory.IconCacheBytes),
		FormatBytesValue(d.Memory.GPUTextureBytes),
		FormatBytesValue(d.Memory.IndexDiskBytes),
		d.Memory.ActiveWorkers, d.Memory.WatchCount)

	fmt.Fprintf(&b, "Sources (%d):\n", len(d.Sources))
	for _, s := range d.Sources {
		fmt.Fprintf(&b, "  - [%s] state=%s mode=%s gen=%d indexed=%d pending=%d skipped=%d failed=%d\n",
			s.SourceID, s.State, s.Mode, s.Generation, s.Counts.Indexed, s.Counts.PendingExtract, s.Counts.Skipped, s.Counts.Failed)
	}
	if len(d.RecentErrorCounts) > 0 {
		fmt.Fprintf(&b, "RecentErrorCounts:\n")
		for code, count := range d.RecentErrorCounts {
			fmt.Fprintf(&b, "  - %s: %d\n", code, count)
		}
	}
	return b.String()
}
