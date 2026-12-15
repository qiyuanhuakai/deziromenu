package model

import "time"

// OwnerMode describes who owns a running engine instance (Spec §11.1, §13.3).
type OwnerMode string

const (
	OwnerModeGUI    OwnerMode = "gui"
	OwnerModeDaemon OwnerMode = "daemon"
)

// HotkeyState enumerates all 6 required global hotkey states (Spec §2.3).
type HotkeyState string

const (
	HotkeyUnavailable HotkeyState = "Unavailable"
	HotkeyRegistering HotkeyState = "Registering"
	HotkeyActive      HotkeyState = "Active"
	HotkeyUnbound     HotkeyState = "Unbound"
	HotkeyConflict    HotkeyState = "Conflict"
	HotkeyError       HotkeyState = "Error"
)

// SessionType identifies the active desktop/display environment.
type SessionType string

const (
	SessionWindows  SessionType = "windows"
	SessionX11      SessionType = "x11"
	SessionWayland  SessionType = "wayland"
	SessionHeadless SessionType = "headless"
	SessionUnknown  SessionType = "unknown"
)

// WindowMode identifies the degraded or optimal window presentation mode (Spec §2.2).
type WindowMode string

const (
	WindowModePanel        WindowMode = "panel"
	WindowModeLayerShell   WindowMode = "layer_shell"
	WindowModeX11Utility   WindowMode = "x11_utility"
	WindowModeNormalWindow WindowMode = "normal_window"
)

// FormatCapability describes an extractor format registered with the backend (Spec TXT-002).
type FormatCapability struct {
	FormatID         string   `json:"format_id"`
	Group            string   `json:"group"`
	Extensions       []string `json:"extensions"`
	ExtractorID      string   `json:"extractor_id"`
	ExtractorVersion string   `json:"extractor_version"`
	Supported        bool     `json:"supported"`
	Notes            string   `json:"notes,omitempty"`
}

// ResourceLimits holds the versioned resource bounds defined in Spec §15.2.
type ResourceLimits struct {
	MaxUIResults            int   `json:"max_ui_results"`
	DefaultPageSize         int   `json:"default_page_size"`
	MaxBatchSize            int   `json:"max_batch_size"`
	IconCacheBytes          int64 `json:"icon_cache_bytes"`
	GPUTextureBudgetBytes   int64 `json:"gpu_texture_budget_bytes"`
	FilenameCacheBytes      int64 `json:"filename_cache_bytes"`
	ContentCacheBytes       int64 `json:"content_cache_bytes"`
	MaxExtractWorkers       int   `json:"max_extract_workers"`
	WorkerIdleTimeoutSec    int   `json:"worker_idle_timeout_sec"`
	TaskLogBudgetBytes      int64 `json:"task_log_budget_bytes"`
	ContentDiskBudgetBytes  int64 `json:"content_disk_budget_bytes"`
	MaxPlainRawBytes        int64 `json:"max_plain_raw_bytes"`
	MaxPlainTextBytes       int64 `json:"max_plain_text_bytes"`
	MaxContainerRawBytes    int64 `json:"max_container_raw_bytes"`
	MaxContainerTextBytes   int64 `json:"max_container_text_bytes"`
	MaxVerifyCandidates     int   `json:"max_verify_candidates"`
	MaxVerifyRawBytes       int64 `json:"max_verify_raw_bytes"`
	MaxVerifyExtractedBytes int64 `json:"max_verify_extracted_bytes"`
	ExtractSoftTimeoutMS    int   `json:"extract_soft_timeout_ms"`
	ExtractHardTimeoutMS    int   `json:"extract_hard_timeout_ms"`
	FileQueryDeadlineMS     int   `json:"file_query_deadline_ms"`
	ContentQueryDeadlineMS  int   `json:"content_query_deadline_ms"`
	CursorTTLSec            int   `json:"cursor_ttl_sec"`
	HistoryMaxQueries       int   `json:"history_max_queries"`
	HistoryRetentionDays    int   `json:"history_retention_days"`
	HistoryMaxRecentItems   int   `json:"history_max_recent_items"`
}

// DefaultResourceLimits returns the Spec §15.2 baseline budgets.
func DefaultResourceLimits() ResourceLimits {
	return ResourceLimits{
		MaxUIResults:            500,
		DefaultPageSize:         50,
		MaxBatchSize:            200,
		IconCacheBytes:          16 << 20,
		GPUTextureBudgetBytes:   32 << 20,
		FilenameCacheBytes:      32 << 20,
		ContentCacheBytes:       32 << 20,
		MaxExtractWorkers:       1,
		WorkerIdleTimeoutSec:    30,
		TaskLogBudgetBytes:      64 << 20,
		ContentDiskBudgetBytes:  2 << 30,
		MaxPlainRawBytes:        8 << 20,
		MaxPlainTextBytes:       8 << 20,
		MaxContainerRawBytes:    32 << 20,
		MaxContainerTextBytes:   8 << 20,
		MaxVerifyCandidates:     1000,
		MaxVerifyRawBytes:       128 << 20,
		MaxVerifyExtractedBytes: 32 << 20,
		ExtractSoftTimeoutMS:    5000,
		ExtractHardTimeoutMS:    10000,
		FileQueryDeadlineMS:     10000,
		ContentQueryDeadlineMS:  20000,
		CursorTTLSec:            60,
		HistoryMaxQueries:       200,
		HistoryRetentionDays:    30,
		HistoryMaxRecentItems:   100,
	}
}

// NTFSHelperInfo reports the availability, privilege status, and effective mode of the
// optional P1/M6 Windows NTFS MFT/USN metadata helper (Spec IDX-005, AC-SEC-03).
type NTFSHelperInfo struct {
	Installed       bool       `json:"installed"`
	Running         bool       `json:"running"`
	Available       bool       `json:"available"`
	Elevated        bool       `json:"elevated"`
	PipeAddress     string     `json:"pipe_address,omitempty"`
	HelperVersion   string     `json:"helper_version,omitempty"`
	ProtocolVersion int        `json:"protocol_version,omitempty"`
	ActiveMode      SourceMode `json:"active_mode"`
	FallbackReason  string     `json:"fallback_reason,omitempty"`
	ModeSummary     string     `json:"mode_summary,omitempty"`
}

// EngineCapabilities advertises engine-side features, formats, and effective limits.
type EngineCapabilities struct {
	OwnerMode                 OwnerMode          `json:"owner_mode"`
	Platform                  string             `json:"platform"`
	Arch                      string             `json:"arch"`
	SupportedScopes           []SearchScope      `json:"supported_scopes"`
	SupportedFilters          []string           `json:"supported_filters"`
	SupportedSorts            []SortOrder        `json:"supported_sorts"`
	SupportedFormats          []FormatCapability `json:"supported_formats"`
	SupportedEncodings        []string           `json:"supported_encodings"`
	NTFSAccelerationAvailable bool               `json:"ntfs_acceleration_available"`
	NTFSHelper                *NTFSHelperInfo    `json:"ntfs_helper,omitempty"`
	WatcherBackend            string             `json:"watcher_backend"`
	ContentSearchEnabled      bool               `json:"content_search_enabled"`
	ResourceLimits            ResourceLimits     `json:"resource_limits"`
}

// DesktopCapabilities advertises runtime desktop/window/hotkey capabilities (Spec §2).
type DesktopCapabilities struct {
	SessionType                    SessionType `json:"session_type"`
	DesktopEnv                     string      `json:"desktop_env,omitempty"`
	WindowMode                     WindowMode  `json:"window_mode"`
	LayerShellAvailable            bool        `json:"layer_shell_available"`
	GlobalShortcutsPortalAvailable bool        `json:"global_shortcuts_portal_available"`
	TrayAvailable                  bool        `json:"tray_available"`
	BlurAvailable                  bool        `json:"blur_available"`
	ClickOutsideHideSupported      bool        `json:"click_outside_hide_supported"`
	FileRevealSupported            bool        `json:"file_reveal_supported"`
	TerminalLauncherAvailable      bool        `json:"terminal_launcher_available"`
	HotkeyState                    HotkeyState `json:"hotkey_state"`
	HotkeyBinding                  string      `json:"hotkey_binding,omitempty"`
	HotkeyReason                   string      `json:"hotkey_reason,omitempty"`
	GTKVersion                     string      `json:"gtk_version,omitempty"`
}

// Capability aggregates backend and desktop capabilities (Spec §12.1).
type Capability struct {
	Engine           *EngineCapabilities  `json:"engine,omitempty"`
	Desktop          *DesktopCapabilities `json:"desktop,omitempty"`
	SupportedActions []ActionKind         `json:"supported_actions,omitempty"`
	Limitations      []string             `json:"limitations,omitempty"`
}

// QueryHistoryEntry records a committed search query (Spec HIS-001).
type QueryHistoryEntry struct {
	ID                 string       `json:"id"`
	RawQuery           string       `json:"raw_query"`
	CanonicalFilterKey string       `json:"canonical_filter_key"`
	Scope              SearchScope  `json:"scope"`
	Filters            QueryFilters `json:"filters,omitempty"`
	LastUsedAt         time.Time    `json:"last_used_at"`
	UseCount           int          `json:"use_count"`
}

// RecentItem records minimal metadata for a recently acted-on target (Spec HIS-001).
// Never stores content snippets or extracted full text.
type RecentItem struct {
	ResultID    string         `json:"result_id"`
	Kind        SearchItemKind `json:"kind"`
	TargetRef   TargetRef      `json:"target_ref"`
	DisplayName string         `json:"display_name"`
	DisplayPath string         `json:"display_path,omitempty"`
	Type        TypeGroup      `json:"type"`
	LastUsedAt  time.Time      `json:"last_used_at"`
	UseCount    int            `json:"use_count"`
	Available   bool           `json:"available"`
}

// RankingStat tracks bounded usage frequency and recency for ranking boosts (Spec HIS-001).
type RankingStat struct {
	TargetKey    string    `json:"target_key"`
	UseCount     int       `json:"use_count"`
	LastUsedAt   time.Time `json:"last_used_at"`
	DecayedScore float64   `json:"decayed_score"`
}

// ResourceUsage reports live process and cache resource consumption (Spec §15.1, §17.3).
type ResourceUsage struct {
	GoHeapBytes        uint64 `json:"go_heap_bytes"`
	GoSysBytes         uint64 `json:"go_sys_bytes"`
	PrivateBytes       uint64 `json:"private_bytes,omitempty"`
	WorkingSetBytes    uint64 `json:"working_set_bytes,omitempty"`
	PSSBytes           uint64 `json:"pss_bytes,omitempty"`
	FilenameCacheBytes int64  `json:"filename_cache_bytes"`
	ContentCacheBytes  int64  `json:"content_cache_bytes"`
	IconCacheBytes     int64  `json:"icon_cache_bytes"`
	GPUTextureBytes    int64  `json:"gpu_texture_bytes"`
	IndexDiskBytes     int64  `json:"index_disk_bytes"`
	ActiveWorkers      int    `json:"active_workers"`
	OpenHandles        int    `json:"open_handles,omitempty"`
	WatchCount         int    `json:"watch_count,omitempty"`
}

// TaskDiagnostics contains counts, process IDs and closed-set codes only.
// The UI captures it manually, outside the daemon's index protocol.
type TaskDiagnostics struct {
	LuaActive       int    `json:"plugin_active"`
	PreviewActive   int    `json:"preview_active"`
	ToolActive      int    `json:"tool_active"`
	MCPActive       int    `json:"mcp_active"`
	LuaPID          int    `json:"lua_pid,omitempty"`
	PreviewPID      int    `json:"preview_pid,omitempty"`
	ToolPID         int    `json:"tool_pid,omitempty"`
	MCPPIDs         []int  `json:"mcp_pids,omitempty"`
	Partial         bool   `json:"mcp_partial,omitempty"`
	Admitted        int    `json:"admitted"`
	QueueLimit      int    `json:"max_admitted"`
	Cancelled       int    `json:"cancelled"`
	Timeouts        int    `json:"timeouts"`
	LastError       string `json:"last_error,omitempty"`
	MCPCancelled    int    `json:"mcp_cancelled"`
	MCPTimeouts     int    `json:"mcp_timeouts"`
	MCPLastError    string `json:"mcp_last_error,omitempty"`
	LuaBudgetBytes  int    `json:"lua_vm_bytes"`
	LuaInstructions int    `json:"lua_instructions"`
	FrameBytes      int    `json:"frame_bytes"`
	QueryMS         int64  `json:"query_ms"`
	ActionMS        int64  `json:"action_ms"`
	ToolMS          int64  `json:"tool_worker_ms"`
}

// DiagnosticsSummary is the sanitized diagnostic payload returned by diagnostics.summary (Spec §17.3).
type DiagnosticsSummary struct {
	Tasks             *TaskDiagnostics  `json:"tasks,omitempty"`
	Processes         []ProcessUsage    `json:"processes,omitempty"`
	Version           VersionInfo       `json:"version"`
	InstanceID        string            `json:"instance_id"`
	OwnerMode         OwnerMode         `json:"owner_mode"`
	UptimeSec         int64             `json:"uptime_sec"`
	Capabilities      Capability        `json:"capabilities"`
	Sources           []IndexStatus     `json:"sources"`
	Memory            ResourceUsage     `json:"memory"`
	RecentErrorCounts map[ErrorCode]int `json:"recent_error_counts,omitempty"`
	Sanitized         bool              `json:"sanitized"`
}

// ProcessUsage is collected only on an explicit diagnostic request. CPUTimeMS
// is cumulative CPU time, measured across all threads since process startup.
type ProcessUsage struct {
	Role            string `json:"role"`
	PID             int    `json:"pid"`
	WorkingSetBytes uint64 `json:"working_set_bytes"`
	PrivateBytes    uint64 `json:"private_bytes"`
	CPUTimeMS       uint64 `json:"cpu_time_ms"`
}
