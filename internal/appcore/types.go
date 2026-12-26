package appcore

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// ViewKind identifies the active primary screen in the single main window (Spec §3).
type ViewKind string

const (
	ViewLauncher    ViewKind = "launcher"
	ViewLibrary     ViewKind = "library"
	ViewOnboarding  ViewKind = "onboarding"
	ViewSettings    ViewKind = "settings"
	ViewDiagnostics ViewKind = "diagnostics"
)

// ModalKind identifies an active modal dialog that must NOT cause click-outside panel dismissal (Spec §2.2).
type ModalKind string

const (
	ModalNone             ModalKind = ""
	ModalAddApp           ModalKind = "add_app"
	ModalEditApp          ModalKind = "edit_app"
	ModalRemoveApp        ModalKind = "remove_manual_app"
	ModalHiddenApps       ModalKind = "hidden_apps"
	ModalManageCategories ModalKind = "manage_categories"
	ModalAddSource        ModalKind = "add_source"
	ModalNTFSConsent      ModalKind = "ntfs_consent"
	ModalContentSetup     ModalKind = "content_setup"
)

// ScopeSubtitleAll is the explicit Spec §3.1 subtitle clarifying "All" covers apps + filenames (not full-text content).
const ScopeSubtitleAll = "应用与文件名"

// AppItemView combines a discovered or manual AppEntry with its merged user AppOverride for UI rendering.
type AppItemView struct {
	Entry          model.AppEntry    `json:"entry"`
	Override       model.AppOverride `json:"override"`
	SearchItem     model.SearchItem  `json:"search_item"`
	LaunchpadLabel string            `json:"launchpad_label,omitempty"` // Primary alias if set, else Entry.DisplayName (v0.1.4)
}

// BannerMessage represents a persistent, non-focus-stealing status banner (Spec §17.3).
type BannerMessage struct {
	Severity    string           `json:"severity"` // "info", "warning", "error"
	Code        model.ErrorCode  `json:"code,omitempty"`
	Title       string           `json:"title"`
	Message     string           `json:"message"`
	ActionLabel string           `json:"action_label,omitempty"`
	ActionKind  model.ActionKind `json:"action_kind,omitempty"`
	SourceID    string           `json:"source_id,omitempty"`
}

// ToastMessage represents transient feedback (e.g., copy confirmation while keeping panel open, Spec ACT-002).
type ToastMessage struct {
	ID       uint64    `json:"id"`
	Severity string    `json:"severity"` // "info", "success", "warning", "error"
	Message  string    `json:"message"`
	At       time.Time `json:"at"`
}

// SourceModeView presents a source's requested vs actual effective indexing mode and honest
// first-build performance note for Settings Group 1 & Diagnostics (Spec IDX-005).
type SourceModeView struct {
	SourceID           string           `json:"source_id"`
	RequestedMode      model.SourceMode `json:"requested_mode"`
	EffectiveMode      model.SourceMode `json:"effective_mode"`
	EffectiveModeLabel string           `json:"effective_mode_label"`
	FallbackActive     bool             `json:"fallback_active,omitempty"`
	FallbackReason     string           `json:"fallback_reason,omitempty"`
	PerformanceNote    string           `json:"performance_note,omitempty"`
}

// ViewModel is the immutable state snapshot published by AppCore's single-writer reducer to the UI (Spec §11.3).
// UI components read ViewModel snapshots and dispatch Actions; they never mutate ViewModel fields.
type ViewModel struct {
	Access             *mcppolicy.Policy   `json:"-"`
	ShortcutConflicts  map[string]bool     `json:"-"`
	Extensions         *extension.Catalog  `json:"-"`
	ExtensionSheet     *ExtensionSheet     `json:"-"`
	FilterBar          extension.FilterBar `json:"-"`
	CanUndoRename      bool                `json:"-"`
	ExtensionBusy      bool                `json:"-"`
	TemplateBusy       bool                `json:"-"`
	Library            *library.Catalog    `json:"-"`
	FolderSheet        *FolderSheet        `json:"-"`
	LibrarySheet       *LibrarySheet       `json:"-"`
	LibraryBusy        bool                `json:"-"`
	Preview            *PreviewPanel       `json:"-"`
	FileSelectMode     bool                `json:"file_select_mode,omitempty"`
	SelectedFiles      []string            `json:"selected_files,omitempty"`
	SourceCandidate    string              `json:"-"`
	Directory          string              `json:"directory,omitempty"`
	DirectoryState     string              `json:"directory_state,omitempty"`
	ShowingModified    bool                `json:"showing_modified,omitempty"`
	Revision           uint64              `json:"revision"`
	StructuralRevision uint64              `json:"structural_revision"` // Increments ONLY on structural UI changes (not live scan/content telemetry ticks, v0.1.6)

	// Navigation & Surface State (v0.1.0 separated Search vs Launchpad)
	Surface            model.SurfaceMode  `json:"surface"`
	ActiveView         ViewKind           `json:"active_view"`
	Modal              ModalKind          `json:"modal"`
	EditingApp         *model.AppEntry    `json:"editing_app,omitempty"`
	EditingAppOverride *model.AppOverride `json:"editing_app_override,omitempty"`

	// Launchpad Surface State (macOS / tablet-style paged app grid, v0.1.0)
	Launchpad LaunchpadViewModel `json:"launchpad"`

	CommandPage      bool               `json:"-"` // opened from the primary Commands tab
	CommandMode      bool               `json:"command_mode,omitempty"`
	CommandBusy      bool               `json:"command_busy,omitempty"`
	CommandAmbiguous bool               `json:"command_ambiguous,omitempty"`
	CommandResults   []model.SearchItem `json:"-"`
	FloatingSearch   bool               `json:"floating_search,omitempty"`
	CompactExpanded  bool               `json:"compact_expanded,omitempty"`
	// Query & Scope State
	Scope         model.SearchScope `json:"scope"`
	ScopeSubtitle string            `json:"scope_subtitle,omitempty"`
	// Local acknowledgements for the two independently edited fields.
	// Background snapshots must never roll back an unacknowledged edit.
	SearchEdit        uint64             `json:"-"`
	LaunchpadEdit     uint64             `json:"-"`
	RawQuery          string             `json:"raw_query"`
	QuerySequence     uint64             `json:"query_sequence"`
	ParsedQuery       model.QueryAST     `json:"parsed_query"`
	QueryError        *model.AppError    `json:"query_error,omitempty"`
	FilterChips       model.QueryFilters `json:"filter_chips"`
	EffectiveFilters  model.QueryFilters `json:"effective_filters"`
	ScopeIncompatible []string           `json:"scope_incompatible,omitempty"`
	Sort              model.SortOrder    `json:"sort"`
	IncludePathMatch  bool               `json:"include_path_match"`
	EnableFuzzy       bool               `json:"enable_fuzzy"`

	// Empty State & App Catalog
	IsEmptyInput           bool                      `json:"is_empty_input"`
	PinnedApps             []AppItemView             `json:"pinned_apps,omitempty"`
	Categories             []model.AppCategory       `json:"categories,omitempty"`
	ActiveCategoryID       string                    `json:"active_category_id,omitempty"`
	CatalogApps            []AppItemView             `json:"catalog_apps,omitempty"`
	HiddenApps             []AppItemView             `json:"hidden_apps,omitempty"`
	RecentQueries          []model.QueryHistoryEntry `json:"recent_queries,omitempty"`
	RecentItems            []model.RecentItem        `json:"recent_items,omitempty"`
	ContentConfigured      bool                      `json:"content_configured"`
	ContentCoverageSummary string                    `json:"content_coverage_summary,omitempty"`

	// Search Results (Keyed by stable ResultID; capped at 500 UI items per Spec §3.3, §15.2)
	AppResults       []model.SearchItem `json:"app_results,omitempty"`
	AppResultsTotal  int                `json:"app_results_total"`
	AppsExpanded     bool               `json:"apps_expanded"`
	FileResults      []model.SearchItem `json:"file_results,omitempty"`
	ContentResults   []model.SearchItem `json:"content_results,omitempty"`
	FlatResults      []model.SearchItem `json:"flat_results,omitempty"`
	SelectedResultID string             `json:"selected_result_id,omitempty"`
	HasMore          bool               `json:"has_more"`
	LoadingApps      bool               `json:"loading_apps"`
	LoadingFiles     bool               `json:"loading_files"`
	LoadingContent   bool               `json:"loading_content"`
	SearchInProgress bool               `json:"search_in_progress"`
	SearchElapsedMs  int64              `json:"search_elapsed_ms"`
	Coverage         model.Coverage     `json:"coverage"`
	ResultCount      model.ResultCount  `json:"result_count"`
	ResultError      *model.AppError    `json:"result_error,omitempty"`

	// Sources & Backend State
	BackendConnected      bool                    `json:"backend_connected"`
	BackendOwnerMode      model.OwnerMode         `json:"backend_owner_mode,omitempty"`
	BackendVersion        *model.VersionInfo      `json:"backend_version,omitempty"`
	Sources               []model.Source          `json:"sources,omitempty"`
	IndexStatuses         []model.IndexStatus     `json:"index_statuses,omitempty"`
	IndexingActive        bool                    `json:"indexing_active"`
	IndexingStage         string                  `json:"indexing_stage,omitempty"` // "scanning", "committing", "paused", "ready" (v0.1.6)
	IndexingSourceLabel   string                  `json:"indexing_source_label,omitempty"`
	IndexingScannedCount  int64                   `json:"indexing_scanned_count"`
	IndexingMode          model.SourceMode        `json:"indexing_mode,omitempty"`
	IndexingSummaryText   string                  `json:"indexing_summary_text,omitempty"`
	ContentIndexingActive bool                    `json:"content_indexing_active"`
	ContentExtractedCount int64                   `json:"content_extracted_count"`
	ContentPendingCount   int64                   `json:"content_pending_count"`
	ContentIndexingStage  string                  `json:"content_indexing_stage,omitempty"`
	ContentProgressText   string                  `json:"content_progress_text,omitempty"`
	SourceModeViews       []SourceModeView        `json:"source_mode_views,omitempty"`
	NTFSHelper            *model.NTFSHelperInfo   `json:"ntfs_helper,omitempty"`
	SuggestedRoots        []desktop.SuggestedRoot `json:"suggested_roots,omitempty"`

	// Settings (4 groups), Appearance (v0.1.2 Follow-System + Opacity + IconSize + LowMemory + i18n), Dual Hotkeys, Auto-Update
	Config                 persistence.Config             `json:"config"`
	Material               model.ThemeMaterial            `json:"material"`
	ResolvedMaterial       model.ThemeMaterial            `json:"resolved_material"` // "flat" or "liquid_glass"
	Opacity                float64                        `json:"opacity"`           // [0.00, 1.00]
	LaunchpadIconSize      int                            `json:"launchpad_icon_size"`
	LaunchpadLabelMaxChars int                            `json:"launchpad_label_max_chars"`
	FontFamily             string                         `json:"font_family,omitempty"`
	AvailableFonts         []string                       `json:"available_fonts,omitempty"`
	WindowPinned           bool                           `json:"window_pinned"`
	TaskbarResident        bool                           `json:"taskbar_resident"`
	TaskbarPosition        string                         `json:"taskbar_position,omitempty"` // See model.NormalizeTaskbarPosition.
	LowMemory              model.LowMemoryConfig          `json:"low_memory"`
	ColorScheme            model.ColorScheme              `json:"color_scheme"`
	ResolvedTheme          string                         `json:"resolved_theme"` // "light" or "dark"
	Language               model.Language                 `json:"language"`
	ActiveLocale           model.Language                 `json:"active_locale"` // concrete "zh-CN", "en", or "eo"
	Incognito              bool                           `json:"incognito"`
	AutostartEnabled       bool                           `json:"autostart_enabled"`
	HotkeyStatus           desktop.HotkeyStatus           `json:"hotkey_status"`
	SearchHotkey           model.HotkeyBinding            `json:"search_hotkey"`
	SearchHotkeyStatus     desktop.HotkeyStatus           `json:"search_hotkey_status"`
	FloatingHotkeyStatus   desktop.HotkeyStatus           `json:"floating_hotkey_status"`
	LaunchpadHotkey        model.HotkeyBinding            `json:"launchpad_hotkey"`
	LaunchpadHotkeyStatus  desktop.HotkeyStatus           `json:"launchpad_hotkey_status"`
	ActionShortcuts        map[string]model.HotkeyBinding `json:"action_shortcuts,omitempty"`
	RecordingHotkeySurface model.SurfaceMode              `json:"recording_hotkey_surface,omitempty"`
	RecordingHotkeyTrigger model.HotkeyTrigger            `json:"recording_hotkey_trigger,omitempty"`
	RecordingShortcutID    string                         `json:"recording_shortcut_id,omitempty"`
	IconsReadySeq          uint64                         `json:"icons_ready_seq"`
	AutoUpdate             model.AutoUpdateConfig         `json:"auto_update"`
	UpdateStatus           model.UpdateStatus             `json:"update_status"`
	Capabilities           model.Capability               `json:"capabilities"`

	// Diagnostics
	Diagnostics              *model.DiagnosticsSummary `json:"diagnostics,omitempty"`
	SanitizedDiagnosticsText string                    `json:"sanitized_diagnostics_text,omitempty"`

	// Non-focus-stealing Feedback & Panel Visibility Signal
	Banner       *BannerMessage `json:"banner,omitempty"`
	Toast        *ToastMessage  `json:"toast,omitempty"`
	ToastSeq     uint64         `json:"toast_seq"`
	PanelVisible bool           `json:"panel_visible"`
	PanelHideSeq uint64         `json:"panel_hide_seq"`
}

// ActionType enumerates all UI -> AppCore commands (Spec §11.3).
type ActionType string

const ActionSearchDirectory ActionType = "search_directory"

const (
	// Lifecycle, Surface Separation (v0.1.0), & Navigation
	ActionCompactMode        ActionType = "compact_mode"
	ActionExpandSearch       ActionType = "expand_search"
	ActionCommandMode        ActionType = "command_mode"
	ActionPanelShown         ActionType = "panel_shown"
	ActionPanelHidden        ActionType = "panel_hidden"
	ActionOpenFloatingSearch ActionType = "open_floating_search"
	ActionOpenSearch         ActionType = "open_search"
	ActionOpenLaunchpad      ActionType = "open_launchpad"
	ActionToggleSurface      ActionType = "toggle_surface"
	ActionSetView            ActionType = "set_view"
	ActionViewBack           ActionType = "view_back"
	ActionOpenModal          ActionType = "open_modal"
	ActionCloseModal         ActionType = "close_modal"
	ActionDismissToast       ActionType = "dismiss_toast"

	// Launchpad Surface Actions (v0.1.3 folders + paging)
	ActionLaunchpadSetPage          ActionType = "launchpad_set_page"
	ActionLaunchpadSetPageSize      ActionType = "launchpad_set_page_size"
	ActionLaunchpadFilter           ActionType = "launchpad_filter"
	ActionLaunchpadSetCategory      ActionType = "launchpad_set_category"
	ActionLaunchpadSetOriginFilter  ActionType = "launchpad_set_origin_filter"
	ActionLaunchpadSetUnifiedFilter ActionType = "launchpad_set_unified_filter"
	ActionLaunchpadReorderApp       ActionType = "launchpad_reorder_app"
	ActionCreateLaunchpadFolder     ActionType = "create_launchpad_folder"
	ActionAddAppToFolder            ActionType = "add_app_to_folder"
	ActionRemoveAppFromFolder       ActionType = "remove_app_from_folder"
	ActionRenameLaunchpadFolder     ActionType = "rename_launchpad_folder"
	ActionResizeLaunchpadFolder     ActionType = "resize_launchpad_folder"
	ActionDeleteLaunchpadFolder     ActionType = "delete_launchpad_folder"
	ActionOpenLaunchpadFolder       ActionType = "open_launchpad_folder"

	// Query, Scope, Filter, Selection, Pagination
	ActionSetQuery                ActionType = "set_query"
	ActionSetScope                ActionType = "set_scope"
	ActionCycleScope              ActionType = "cycle_scope"
	ActionClearFilterChips        ActionType = "clear_filter_chips"
	ActionHideAllFilters          ActionType = "hide_all_filters"
	ActionSetFilterChips          ActionType = "set_filter_chips"
	ActionToggleFilterButton      ActionType = "toggle_filter_button"
	ActionFilterVisibility        ActionType = "filter_visibility"
	ActionResetFilterVisibility   ActionType = "reset_filter_visibility"
	ActionClearIncompatibleFilter ActionType = "clear_incompatible_filters"
	ActionSetSort                 ActionType = "set_sort"
	ActionSetSearchOptions        ActionType = "set_search_options"
	ActionSelectResult            ActionType = "select_result"
	ActionMoveSelection           ActionType = "move_selection"
	ActionToggleExpandApps        ActionType = "toggle_expand_apps"
	ActionLoadMore                ActionType = "load_more"
	ActionApplyHistoryQuery       ActionType = "apply_history_query"

	// Execution & Item Actions (ACT-001..002)
	ActionExecuteSelected ActionType = "execute_selected"
	ActionInvokeItem      ActionType = "invoke_item"

	// App Catalog Management (APP-001..005)
	ActionRefreshApps       ActionType = "refresh_apps"
	ActionSetActiveCategory ActionType = "set_active_category"
	ActionAddManualApp      ActionType = "add_manual_app"
	ActionUpdateManualApp   ActionType = "update_manual_app"
	ActionDeleteManualApp   ActionType = "delete_manual_app"
	ActionHideApp           ActionType = "hide_app"
	ActionRestoreApp        ActionType = "restore_app"
	ActionBatchHideApps     ActionType = "batch_hide_apps"
	ActionBatchRestoreApps  ActionType = "batch_restore_apps"
	ActionSetAppPin         ActionType = "set_app_pin"
	ActionReorderApp        ActionType = "reorder_app"
	ActionSetAppAlias       ActionType = "set_app_alias"
	ActionSetAppAliases     ActionType = "set_app_aliases"
	ActionSetAppOrigin      ActionType = "set_app_origin"
	ActionSetAppCategory    ActionType = "set_app_category"
	ActionAddCategory       ActionType = "add_category"
	ActionRenameCategory    ActionType = "rename_category"
	ActionMoveCategory      ActionType = "move_category"
	ActionDeleteCategory    ActionType = "delete_category"

	// Onboarding, Sources & Indexing (IDX-001..004, TXT-001..005)
	ActionCompleteOnboarding  ActionType = "complete_onboarding"
	ActionAddSource           ActionType = "add_source"
	ActionUpdateSource        ActionType = "update_source"
	ActionRemoveSource        ActionType = "remove_source"
	ActionPauseIndex          ActionType = "pause_index"
	ActionResumeIndex         ActionType = "resume_index"
	ActionRebuildIndex        ActionType = "rebuild_index"
	ActionConfigureContent    ActionType = "configure_content"
	ActionClearContentIndex   ActionType = "clear_content_index"
	ActionSetDefaultIndexMode ActionType = "set_default_index_mode"

	// Settings (4 groups), Materials, Opacity, LowMemory, i18n, Live Hotkey Capture, Auto-Update, History, Export
	ActionUpdateAppearance               ActionType = "update_appearance"
	ActionSetMaterial                    ActionType = "set_material"
	ActionSetOpacity                     ActionType = "set_opacity"
	ActionSetLaunchpadIconSize           ActionType = "set_launchpad_icon_size"
	ActionSetLaunchpadLabelMaxChars      ActionType = "set_launchpad_label_max_chars"
	ActionSetFontFamily                  ActionType = "set_font_family"
	ActionSetFontSize                    ActionType = "set_font_size"
	ActionEnableFloatingHotkey           ActionType = "enable_floating_hotkey"
	ActionSetTaskbarResident             ActionType = "set_taskbar_resident"
	ActionSetTaskbarPosition             ActionType = "set_taskbar_position"
	ActionSetActionShortcut              ActionType = "set_action_shortcut"
	ActionResetActionShortcuts           ActionType = "reset_action_shortcuts"
	ActionTrimEngineMemoryNow            ActionType = "trim_engine_memory_now"
	ActionToggleWindowPin                ActionType = "toggle_window_pin"
	ActionSetWindowPin                   ActionType = "set_window_pin"
	ActionSetPerformanceMode             ActionType = "set_performance_mode"
	ActionSetIdleSeconds                 ActionType = "set_idle_seconds"
	ActionSetLowMemoryConfig             ActionType = "set_low_memory_config"
	ActionSetTheme                       ActionType = "set_theme"
	ActionSetLanguage                    ActionType = "set_language"
	ActionUpdateHotkey                   ActionType = "update_hotkey"
	ActionSetSurfaceHotkey               ActionType = "set_surface_hotkey"
	ActionStartHotkeyCapture             ActionType = "start_hotkey_capture"
	ActionCancelHotkeyCapture            ActionType = "cancel_hotkey_capture"
	ActionCompleteHotkeyCapture          ActionType = "complete_hotkey_capture"
	ActionCopySurfaceHotkeyCommand       ActionType = "copy_surface_hotkey_command"
	ActionSetStopPrivilegedServiceOnExit ActionType = "set_stop_privileged_service_on_exit"
	ActionConfirmNTFS                    ActionType = "confirm_ntfs"
	ActionLaunchNTFSHelperElevated       ActionType = "launch_ntfs_helper_elevated"
	ActionExportDiagnosticsJSON          ActionType = "export_diagnostics_json"
	ActionSetAutostart                   ActionType = "set_autostart"
	ActionCheckUpdates                   ActionType = "check_updates"
	ActionInstallUpdate                  ActionType = "install_update"
	ActionSkipUpdate                     ActionType = "skip_update"
	ActionSetPreviewChannel              ActionType = "set_preview_channel"
	ActionSetAutoUpdate                  ActionType = "set_auto_update"
	ActionSetHistoryEnabled              ActionType = "set_history_enabled"
	ActionSetIncognito                   ActionType = "set_incognito"
	ActionDeleteHistoryQuery             ActionType = "delete_history_query"
	ActionClearHistory                   ActionType = "clear_history"
	ActionResetUsageRanking              ActionType = "reset_usage_ranking"
	ActionExportConfig                   ActionType = "export_config"
	ActionImportConfig                   ActionType = "import_config"
	ActionRefreshDiagnostics             ActionType = "refresh_diagnostics"
	ActionCopyDiagnostics                ActionType = "copy_diagnostics"
	ActionCopyCustomHotkeyCommand        ActionType = "copy_custom_hotkey_command"
	ActionStopDaemon                     ActionType = "stop_daemon"
)

// ManualAppInput carries structured inputs for adding or editing a manual app entry (Spec APP-002).
type ManualAppInput struct {
	AppID            string             `json:"app_id,omitempty"` // Set when editing an existing manual entry
	DisplayName      string             `json:"display_name"`
	Alias            string             `json:"alias,omitempty"`
	Aliases          []string           `json:"aliases,omitempty"`
	LaunchTarget     model.LaunchTarget `json:"launch_target"`
	Category         string             `json:"category,omitempty"`
	Pinned           bool               `json:"pinned,omitempty"`
	CustomIcon       string             `json:"custom_icon,omitempty"`
	OriginSystemID   string             `json:"origin_system_id,omitempty"`
	CustomLaunchSpec bool               `json:"custom_launch_spec,omitempty"` // True when user explicitly overrides default system launch
}

// OnboardingInput carries the user's selections from the first-run setup wizard (Spec §3.2).
type OnboardingInput struct {
	NameRoots           []string `json:"name_roots,omitempty"`
	ContentRoots        []string `json:"content_roots,omitempty"`
	ContentFormatGroups []string `json:"content_format_groups,omitempty"`
	Hotkey              string   `json:"hotkey,omitempty"`
}

// Action is a UI or external command dispatched into AppCore's single-writer event loop.
type Action struct {
	FolderOp        string
	FolderFrom      *FolderSheet    `json:"-"`
	Extension       ExtensionAction `json:"-"`
	Body            string          `json:"-"`
	Input           map[string]any  `json:"-"`
	LibraryOp       string
	LibraryFrom     *LibrarySheet `json:"-"`
	Entry           library.Entry
	Range, Additive bool
	Type            ActionType

	// Navigation, Surface, Folders & Modal
	Surface               model.SurfaceMode
	View                  ViewKind
	Modal                 ModalKind
	Page                  int
	PageSize              int
	GridColumns, GridRows int
	ToastSeq              uint64

	// Launchpad Folders (v0.1.3)
	FolderID     string
	DropTarget   string
	DropAfter    bool
	TargetAppID  string
	DraggedAppID string
	FolderSize   model.FolderSize

	// Query / Scope / Filters / Selection
	Query                     string
	EditSequence              uint64
	Scope                     model.SearchScope
	CycleDelta                int
	FilterChips               model.QueryFilters
	FilterKey, FilterRevision string
	Sort                      model.SortOrder
	IncludePathMatch          *bool
	EnableFuzzy               *bool
	ResultID                  string
	MoveDelta                 int
	HistoryEntryID            string

	// Item Execution
	ItemAction model.ActionKind

	// App Catalog
	AppID         string
	AppIDs        []string
	ManualApp     *ManualAppInput
	CategoryID    string
	AppOrigin     model.AppOrigin
	OriginFilter  model.AppOrigin
	UnifiedFilter string
	Name          string
	Pinned        bool
	Order         int
	Alias         string
	Aliases       []string

	// Onboarding & Sources / Content
	Onboarding          *OnboardingInput
	SourceID            string
	NativeRoot          string
	DisplayName         string
	SourceMode          *model.SourceMode
	NamePolicy          *model.NamePolicy
	ContentPolicy       *model.ContentPolicy
	SelectedContentOnly bool
	RebuildScope        string // "all", "names", "content"
	ContentDiskBudget   *int64
	MaxExtractWorkers   *int

	// Settings / Appearance / Gesture Hotkeys / Low-Memory / Auto-Update / History / Import-Export
	Appearance         *persistence.AppearanceConfig
	Material           model.ThemeMaterial
	Opacity            float64
	IconSize           int
	LabelMaxChars      int
	FontFamily         string
	FontSize           int
	TaskbarResident    bool
	TaskbarPosition    string
	ShortcutID         string
	PerformanceMode    model.PerformanceMode
	LowMemory          *model.LowMemoryConfig
	IdleSeconds        int
	ColorScheme        model.ColorScheme
	Language           model.Language
	Hotkey             string
	HotkeyBinding      *model.HotkeyBinding
	HotkeyTrigger      model.HotkeyTrigger
	HelperPath         string
	Enabled            bool
	CheckIntervalHours int
	ManualCheck        bool
	ResetUsageRanking  bool
	ExportPath         string
	ImportPath         string
	ImportBytes        []byte
	IncludeUnsanitize  bool
}

// Clone produces a deep copy of ViewModel so snapshots are completely immutable across goroutines.
func (vm *ViewModel) Clone() ViewModel { return vm.copySnapshot(true) }

// Search batches are immutable: even appends and calculator updates
// replace the backing array. The panel can share those rows with the
// publisher. Other consumers receive detached copies as before.
func (vm *ViewModel) copySnapshot(detachResults bool) ViewModel {
	if vm == nil {
		return ViewModel{}
	}
	out := *vm
	out.SelectedFiles = append([]string(nil), vm.SelectedFiles...)

	if vm.EditingApp != nil {
		cp := *vm.EditingApp
		cp.LaunchTarget = vm.EditingApp.LaunchTarget.Clone()
		out.EditingApp = &cp
	}
	if vm.EditingAppOverride != nil {
		cp := *vm.EditingAppOverride
		out.EditingAppOverride = &cp
	}
	if vm.QueryError != nil {
		cp := *vm.QueryError
		out.QueryError = &cp
	}
	if vm.ResultError != nil {
		cp := *vm.ResultError
		out.ResultError = &cp
	}
	if vm.BackendVersion != nil {
		cp := *vm.BackendVersion
		out.BackendVersion = &cp
	}
	if vm.NTFSHelper != nil {
		cp := *vm.NTFSHelper
		out.NTFSHelper = &cp
	}
	if vm.Diagnostics != nil {
		cp := *vm.Diagnostics
		cp.Processes = append([]model.ProcessUsage(nil), cp.Processes...)
		out.Diagnostics = &cp
	}
	if vm.Banner != nil {
		cp := *vm.Banner
		out.Banner = &cp
	}
	if vm.Toast != nil {
		cp := *vm.Toast
		out.Toast = &cp
	}

	out.Launchpad = vm.Launchpad.clone()
	if vm.UpdateStatus.Available != nil {
		cp := *vm.UpdateStatus.Available
		out.UpdateStatus.Available = &cp
	}
	if vm.UpdateStatus.LastCheckedAt != nil {
		cp := *vm.UpdateStatus.LastCheckedAt
		out.UpdateStatus.LastCheckedAt = &cp
	}
	out.ScopeIncompatible = append([]string(nil), vm.ScopeIncompatible...)
	// PinnedApps, CatalogApps, and HiddenApps are immutable 3-index-capped slices replaced on refresh.
	out.Categories = append([]model.AppCategory(nil), vm.Categories...)
	out.RecentQueries = append([]model.QueryHistoryEntry(nil), vm.RecentQueries...)
	out.RecentItems = append([]model.RecentItem(nil), vm.RecentItems...)
	if detachResults {
		out.CommandResults = append([]model.SearchItem(nil), vm.CommandResults...)
		out.AppResults = append([]model.SearchItem(nil), vm.AppResults...)
		out.FileResults = append([]model.SearchItem(nil), vm.FileResults...)
		out.ContentResults = append([]model.SearchItem(nil), vm.ContentResults...)
		out.FlatResults = append([]model.SearchItem(nil), vm.FlatResults...)
	} else {
		out.CommandResults = slices.Clip(vm.CommandResults)
		out.AppResults = slices.Clip(vm.AppResults)
		out.FileResults = slices.Clip(vm.FileResults)
		out.ContentResults = slices.Clip(vm.ContentResults)
		out.FlatResults = slices.Clip(vm.FlatResults)
	}
	out.Sources = append([]model.Source(nil), vm.Sources...)
	out.IndexStatuses = append([]model.IndexStatus(nil), vm.IndexStatuses...)
	out.SourceModeViews = append([]SourceModeView(nil), vm.SourceModeViews...)
	out.SuggestedRoots = append([]desktop.SuggestedRoot(nil), vm.SuggestedRoots...)
	out.AvailableFonts = append([]string(nil), vm.AvailableFonts...)
	if len(vm.ActionShortcuts) > 0 {
		sc := make(map[string]model.HotkeyBinding, len(vm.ActionShortcuts))
		for k, v := range vm.ActionShortcuts {
			sc[k] = v
		}
		out.ActionShortcuts = sc
	}

	return out
}

// SourceModeFor looks up the SourceModeView for sourceID, falling back to a default directory-walk summary.
func (vm ViewModel) SourceModeFor(sourceID string) SourceModeView {
	for _, sm := range vm.SourceModeViews {
		if sm.SourceID == sourceID {
			return sm
		}
	}
	return BuildSourceModeView(model.Source{SourceID: sourceID, Mode: model.SourceModeDirectoryWalk}, nil)
}

// In-process rendering needs the raw editor text. Serialized snapshots must
// not carry a command line, which can contain private argument values.
func (vm ViewModel) MarshalJSON() ([]byte, error) {
	type wire ViewModel
	if vm.CommandMode {
		vm.RawQuery = ""
	}
	return json.Marshal(wire(vm))
}
