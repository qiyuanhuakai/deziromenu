package mygoui

import (
	"fmt"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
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

// AllScopes returns the 4 search scopes localized for loc.
// ScopeAll always explicitly includes the "Apps & Filenames" subtitle per Spec §3.1.
func AllScopesFor(loc i18n.Localizer) []ScopeMeta {
	return []ScopeMeta{
		{
			Scope:    model.ScopeAll,
			Label:    loc.T("search.scope.all"),
			Subtitle: loc.T("search.scope.all.subtitle"),
			Tooltip:  loc.T("search.scope.all") + " — " + loc.T("search.scope.all.subtitle"),
			Shortcut: "Ctrl+1",
		},
		{
			Scope:    model.ScopeApps,
			Label:    loc.T("search.scope.apps"),
			Subtitle: loc.T("launchpad.title"),
			Tooltip:  loc.T("search.scope.apps"),
			Shortcut: "Ctrl+2",
		},
		{
			Scope:    model.ScopeFiles,
			Label:    loc.T("search.scope.files"),
			Subtitle: loc.T("filter.kind.file"),
			Tooltip:  loc.T("search.scope.files"),
			Shortcut: "Ctrl+3",
		},
		{
			Scope:    model.ScopeContent,
			Label:    loc.T("search.scope.content"),
			Subtitle: loc.T("search.content.unconfigured.cta"),
			Tooltip:  loc.T("search.scope.content"),
			Shortcut: "Ctrl+4",
		},
	}
}

// AllScopes preserves backward compatibility for tests (defaults to zh-CN).
var AllScopes = AllScopesFor(i18n.New(model.LangZhCN, ""))

// NextScope cycles to the next or previous scope (Ctrl+Tab / Ctrl+Shift+Tab).
func NextScope(cur model.SearchScope, reverse bool) model.SearchScope {
	order := []model.SearchScope{model.ScopeAll, model.ScopeApps, model.ScopeFiles, model.ScopeContent}
	idx := 0
	for i, s := range order {
		if s == cur {
			idx = i
			break
		}
	}
	if reverse {
		idx = (idx - 1 + len(order)) % len(order)
	} else {
		idx = (idx + 1) % len(order)
	}
	return order[idx]
}

// ScopeMetaFor returns localized metadata for scope.
func ScopeMetaFor(scope model.SearchScope) ScopeMeta {
	return ScopeMetaForLoc(i18n.New(model.LangZhCN, ""), scope)
}

// ScopeMetaForLoc returns metadata for scope in loc.
func ScopeMetaForLoc(loc i18n.Localizer, scope model.SearchScope) ScopeMeta {
	for _, m := range AllScopesFor(loc) {
		if m.Scope == scope {
			return m
		}
	}
	return AllScopesFor(loc)[0]
}

// TypeGroupLabelLoc returns the localized label for a TypeGroup.
func TypeGroupLabelLoc(loc i18n.Localizer, tg model.TypeGroup) string {
	switch tg {
	case model.TypeGroupDocument:
		return loc.T("type.document")
	case model.TypeGroupImage:
		return loc.T("type.image")
	case model.TypeGroupAudio:
		return loc.T("type.audio")
	case model.TypeGroupVideo:
		return loc.T("type.video")
	case model.TypeGroupCode:
		return loc.T("type.code")
	case model.TypeGroupArchive:
		return loc.T("type.archive")
	case model.TypeGroupApp:
		return loc.T("type.app")
	case model.TypeGroupFolder:
		return loc.T("type.folder")
	default:
		return loc.T("type.other")
	}
}

// SortOrderLabelLoc returns the localized label for a SortOrder.
func SortOrderLabelLoc(loc i18n.Localizer, sort model.SortOrder) string {
	switch sort {
	case model.SortNameAsc:
		return loc.T("sort.name_asc")
	case model.SortNameDesc:
		return loc.T("sort.name_desc")
	case model.SortModifiedDesc:
		return loc.T("sort.modified_desc")
	case model.SortModifiedAsc:
		return loc.T("sort.modified_asc")
	case model.SortSizeDesc:
		return loc.T("sort.size_desc")
	case model.SortSizeAsc:
		return loc.T("sort.size_asc")
	default:
		return loc.T("sort.relevance")
	}
}

// ActionLabelLoc returns the localized label for an ActionKind.
func ActionLabelLoc(loc i18n.Localizer, action model.ActionKind) string {
	switch action {
	case model.ActionLaunch:
		return loc.T("action.launch")
	case model.ActionOpen:
		return loc.T("action.open")
	case model.ActionReveal:
		return loc.T("action.reveal")
	case model.ActionCopyPath:
		return loc.T("action.copy_path")
	case model.ActionCopyAppID:
		return loc.T("action.copy_app_id")
	case model.ActionCopyURI:
		return loc.T("action.copy_uri")
	case model.ActionCopyQuotedPath:
		return loc.T("action.copy_quoted")
	case model.ActionPin:
		return loc.T("action.pin")
	case model.ActionUnpin:
		return loc.T("action.unpin")
	case model.ActionHide:
		return loc.T("action.hide")
	case model.ActionRestore:
		return loc.T("action.restore")
	case model.ActionEdit:
		return loc.T("action.edit")
	case model.ActionDeleteManual:
		return loc.T("action.delete_manual")
	case model.ActionAddToLauncher:
		return loc.T("action.add_to_launcher")
	case model.ActionRetrySource:
		return loc.T("action.retry_source")
	case model.ActionRemoveSource:
		return loc.T("action.remove_source")
	default:
		return string(action)
	}
}

// SourceStateLabel returns localized state label for all 11 IDX-002 states.
func SourceStateLabel(state model.SourceState) string {
	switch state {
	case model.SourceStateUnconfigured:
		return "Unconfigured"
	case model.SourceStateScanning:
		return "Scanning"
	case model.SourceStateReady:
		return "Ready"
	case model.SourceStateCatchingUp:
		return "CatchingUp"
	case model.SourceStatePaused:
		return "Paused"
	case model.SourceStateOffline:
		return "Offline"
	case model.SourceStatePermissionDenied:
		return "PermissionDenied"
	case model.SourceStateDegraded:
		return "Degraded"
	case model.SourceStateRebuilding:
		return "Rebuilding"
	case model.SourceStateCorrupt:
		return "Corrupt"
	case model.SourceStateError:
		return "Error"
	default:
		return string(state)
	}
}

// SourceModeLabelLoc returns the localized indexing mode label (IDX-005).
func SourceModeLabelLoc(loc i18n.Localizer, mode model.SourceMode) string {
	switch mode {
	case model.SourceModeNTFSAccelerated:
		return loc.T("settings.indexing.mode.ntfs")
	case model.SourceModeAuto:
		return loc.T("settings.indexing.mode.auto")
	default:
		return loc.T("settings.indexing.mode.walk")
	}
}

// NTFSHelperStatusTextLoc formats the Windows NTFS privileged helper status in loc.
func NTFSHelperStatusTextLoc(loc i18n.Localizer, info *model.NTFSHelperInfo) string {
	if info == nil {
		return loc.T("settings.indexing.ntfs_fallback")
	}
	if info.Available && info.Running {
		return fmt.Sprintf("%s (%s)", loc.T("settings.indexing.ntfs_ready"), SourceModeLabelLoc(loc, info.ActiveMode))
	}
	if info.FallbackReason != "" {
		return fmt.Sprintf("%s — %s", loc.T("settings.indexing.ntfs_fallback"), info.FallbackReason)
	}
	return loc.T("settings.indexing.ntfs_fallback")
}

// HotkeyStateLabelLoc formats all 6 hotkey states in loc.
func HotkeyStateLabelLoc(loc i18n.Localizer, state model.HotkeyState) string {
	key := "hotkey.state." + string(state)
	if i18n.HasKey(loc.Locale, key) {
		return loc.T(key)
	}
	return string(state)
}

// FormatHotkeyBindingLoc formats a Gesture/Combo HotkeyBinding cleanly WITHOUT "(350ms)" clutter
// (e.g. "双击 Ctrl", "长按 Alt", "Alt+Space" / "Double Ctrl", "Hold Alt" / "Duobla Ctrl", "Tenu Alt").
func FormatHotkeyBindingLoc(loc i18n.Localizer, b model.HotkeyBinding) string {
	switch b.Trigger {
	case model.HotkeyTriggerDoubleTap:
		if b.Key != "" {
			return loc.Tf("hotkey.keycap.double", b.Key)
		}
	case model.HotkeyTriggerLongPress:
		if b.Key != "" {
			return loc.Tf("hotkey.keycap.long", b.Key)
		}
	case model.HotkeyTriggerCombo:
		if b.Combo != "" {
			return b.Combo
		}
	}
	return b.DisplayLabel(loc.Locale)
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
		return "—"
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
		return local.Format("15:04")
	}
	if local.Year() == nowLocal.Year() {
		return local.Format("01-02 15:04")
	}
	return local.Format("2006-01-02")
}

// FormatCountLoc formats ResultCount in loc.
func FormatCountLoc(loc i18n.Localizer, c model.ResultCount) string {
	if c.Kind == model.CountExact && c.Matched != nil {
		return loc.Tf("search.count.exact", *c.Matched, c.Shown)
	}
	if c.Kind == model.CountEstimated && c.Matched != nil {
		return loc.Tf("search.count.estimated", *c.Matched, c.Shown)
	}
	if c.Shown > 0 {
		return loc.Tf("search.count.unknown", c.Shown)
	}
	return ""
}

// FormatSnippetLocationLoc formats ONLY verified line numbers (plain text) or page/section (PDF/OOXML).
func FormatSnippetLocationLoc(loc i18n.Localizer, s model.Snippet) string {
	if s.LineNumber != nil && *s.LineNumber > 0 {
		return loc.Tf("badge.line", *s.LineNumber)
	}
	if s.PageNumber != nil && *s.PageNumber > 0 {
		if s.Section != "" {
			return loc.Tf("badge.page", *s.PageNumber) + " · " + s.Section
		}
		return loc.Tf("badge.page", *s.PageNumber)
	}
	if strings.TrimSpace(s.Section) != "" {
		return s.Section
	}
	return ""
}

// FormatSnippetLocation keeps compatibility for existing tests.
func FormatSnippetLocation(s model.Snippet) string {
	return FormatSnippetLocationLoc(i18n.New(model.LangZhCN, ""), s)
}

// FormatSanitizedDiagnostics renders a copy-friendly sanitized diagnostics summary (Spec §17.3).
func FormatSanitizedDiagnostics(d *model.DiagnosticsSummary) string {
	if d == nil {
		return "Diagnostics unavailable"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "=== DeziroMenu Sanitized Diagnostics ===\n")
	fmt.Fprintf(&b, "App: %s %s (%s) on %s/%s\n", d.Version.AppName, d.Version.AppVersion, d.Version.AppID, d.Version.Platform, d.Version.Arch)
	fmt.Fprintf(&b, "Versions: protocol=v%d config=v%d index=v%d go=%s\n",
		d.Version.ProtocolVersion, d.Version.ConfigSchemaVersion, d.Version.IndexFormatVersion, d.Version.GoVersion)
	fmt.Fprintf(&b, "Engine: %s owner=%s instance=%s uptime=%ds\n",
		d.Version.BackendLabel(), d.OwnerMode, d.InstanceID, d.UptimeSec)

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

	for _, p := range d.Processes {
		fmt.Fprintf(&b, "  %s (PID %d) ws=%s private=%s cpu=%.3f s\n", p.Role, p.PID, FormatBytesValue(int64(p.WorkingSetBytes)), FormatBytesValue(int64(p.PrivateBytes)), float64(p.CPUTimeMS)/1000)
	}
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
