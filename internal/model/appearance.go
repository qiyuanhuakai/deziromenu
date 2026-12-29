package model

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// DefaultGlassOpacity matches the DeziroUI Liquid Glass window recipe.
// It applies only when no value is stored. Explicit 0% remains transparent.
const DefaultGlassOpacity = 0.65

// ThemeMaterial selects a surface independently of the system color scheme.
type ThemeMaterial string

const (
	MaterialFlat        ThemeMaterial = "flat"         // 平白
	MaterialLiquidGlass ThemeMaterial = "liquid_glass" // 液态玻璃
	MaterialSciFi       ThemeMaterial = "scifi"        // 科幻
	MaterialCove        ThemeMaterial = "cove"         // 澄湾
	MaterialFolio       ThemeMaterial = "folio"        // 折页
)

// ValidThemeMaterials lists the supported themes in display order.
func ValidThemeMaterials() []ThemeMaterial {
	return []ThemeMaterial{MaterialFlat, MaterialLiquidGlass, MaterialSciFi, MaterialCove, MaterialFolio}
}

func (m ThemeMaterial) IsValid() bool {
	return slices.Contains(ValidThemeMaterials(), m)
}

// Translucent identifies themes that need an alpha surface, independently of desktop blur.
func (m ThemeMaterial) Translucent() bool {
	return m == MaterialLiquidGlass || m == MaterialCove
}

// Migrate translates stored theme IDs, retaining the opacity of the old
// translucent acrylic surface. Leave unknown values for config validation.
func (m ThemeMaterial) Migrate() ThemeMaterial {
	switch m {
	case "", "system", "mica", "macos":
		return MaterialFlat
	case "acrylic", "liquid-glass":
		return MaterialLiquidGlass
	default:
		return m
	}
}

// ColorScheme controls light/dark appearance switching.
type ColorScheme string

const (
	ColorSchemeSystem ColorScheme = "system"
	ColorSchemeLight  ColorScheme = "light"
	ColorSchemeDark   ColorScheme = "dark"
)

// IsValid reports whether c is a recognized ColorScheme.
func (c ColorScheme) IsValid() bool {
	switch c {
	case ColorSchemeSystem, ColorSchemeLight, ColorSchemeDark:
		return true
	default:
		return false
	}
}

// Language controls the UI display locale (Simplified Chinese, English, Esperanto, or OS follow).
type Language string

const (
	LangSystem Language = "system"
	LangZhCN   Language = "zh-CN"
	LangEn     Language = "en"
	LangEo     Language = "eo"
)

// ValidLanguages returns all supported language preference values.
func ValidLanguages() []Language {
	return []Language{LangSystem, LangZhCN, LangEn, LangEo}
}

// IsValid reports whether l is a recognized Language.
func (l Language) IsValid() bool {
	switch l {
	case LangSystem, LangZhCN, LangEn, LangEo:
		return true
	default:
		return false
	}
}

// SurfaceMode distinguishes the two separated top-level launcher surfaces (v0.1.0).
type SurfaceMode string

const (
	SurfaceSearch    SurfaceMode = "search"    // Card-list Spotlight/Deziro search window
	SurfaceLaunchpad SurfaceMode = "launchpad" // macOS / tablet-style paged app grid
)

// IsValid reports whether s is a recognized SurfaceMode.
func (s SurfaceMode) IsValid() bool {
	return s == SurfaceSearch || s == SurfaceLaunchpad
}

// FloatingSearchHotkey is another way to activate Search, never a third
// persisted surface or a page in the launcher.
const FloatingSearchHotkey SurfaceMode = "floating-search"

func (s SurfaceMode) IsHotkeyTarget() bool { return s.IsValid() || s == FloatingSearchHotkey }

func DefaultFloatingHotkey() HotkeyBinding {
	return HotkeyBinding{Trigger: HotkeyTriggerCombo, Combo: "Ctrl+Alt+Space"}
}

// HotkeyTrigger specifies how a global hotkey activates a surface.
type HotkeyTrigger string

const (
	HotkeyTriggerCombo     HotkeyTrigger = "combo"
	HotkeyTriggerDoubleTap HotkeyTrigger = "double_tap"
	HotkeyTriggerLongPress HotkeyTrigger = "long_press"
)

// IsValid reports whether t is a recognized HotkeyTrigger.
func (t HotkeyTrigger) IsValid() bool {
	switch t {
	case HotkeyTriggerCombo, HotkeyTriggerDoubleTap, HotkeyTriggerLongPress:
		return true
	default:
		return false
	}
}

// HotkeyBinding configures a Combo, Double-Tap, or Long-Press global hotkey (v0.1.0).
type HotkeyBinding struct {
	Trigger     HotkeyTrigger `json:"trigger" toml:"trigger"`
	Key         string        `json:"key,omitempty" toml:"key"`                   // e.g. "Ctrl", "Alt", "Shift", "Super"
	Combo       string        `json:"combo,omitempty" toml:"combo"`               // e.g. "Alt+Space"
	ThresholdMs int           `json:"threshold_ms,omitempty" toml:"threshold_ms"` // Double-tap window or long-press hold ms
}

// DefaultSearchHotkey returns the v0.1.0 default Search hotkey: Double-Tap Ctrl (350ms).
func DefaultSearchHotkey() HotkeyBinding {
	return HotkeyBinding{
		Trigger:     HotkeyTriggerDoubleTap,
		Key:         "Ctrl",
		ThresholdMs: 350,
	}
}

// DefaultLaunchpadHotkey returns the v0.1.0 default Launchpad hotkey: Double-Tap Alt (350ms).
func DefaultLaunchpadHotkey() HotkeyBinding {
	return HotkeyBinding{
		Trigger:     HotkeyTriggerDoubleTap,
		Key:         "Alt",
		ThresholdMs: 350,
	}
}

// Configurable in-app action shortcut identifiers (v0.1.5).
const (
	ShortcutActions      = "actions"
	ShortcutFocusSearch  = "focus_search"
	ShortcutScopeAll     = "scope_all"
	ShortcutScopeApps    = "scope_apps"
	ShortcutScopeFiles   = "scope_files"
	ShortcutScopeContent = "scope_content"
	ShortcutRevealItem   = "reveal_item"
	ShortcutPreview      = "preview"
	ShortcutCopyPath     = "copy_path"
	ShortcutOpenSettings = "open_settings"
	ShortcutTogglePin    = "toggle_pin"
	ShortcutNextScope    = "next_scope"
)

// ActionShortcutOrder returns all configurable in-app shortcut IDs in deterministic UI display order.
func ActionShortcutOrder() []string {
	return []string{
		ShortcutFocusSearch,
		ShortcutActions,
		ShortcutPreview,
		ShortcutScopeAll,
		ShortcutScopeApps,
		ShortcutScopeFiles,
		ShortcutScopeContent,
		ShortcutRevealItem,
		ShortcutCopyPath,
		ShortcutOpenSettings,
		ShortcutTogglePin,
		ShortcutNextScope,
	}
}

// DefaultActionShortcuts returns the default configurable in-app action shortcut map (v0.1.5).
func DefaultActionShortcuts() map[string]HotkeyBinding {
	combo := func(c string) HotkeyBinding {
		return HotkeyBinding{Trigger: HotkeyTriggerCombo, Combo: c}
	}
	return map[string]HotkeyBinding{
		ShortcutFocusSearch:  combo("Ctrl+L"),
		ShortcutActions:      combo("Ctrl+K"),
		ShortcutPreview:      combo("Alt+P"),
		ShortcutScopeAll:     combo("Ctrl+1"),
		ShortcutScopeApps:    combo("Ctrl+2"),
		ShortcutScopeFiles:   combo("Ctrl+3"),
		ShortcutScopeContent: combo("Ctrl+4"),
		ShortcutRevealItem:   combo("Ctrl+Enter"),
		ShortcutCopyPath:     combo("Ctrl+Shift+C"),
		ShortcutOpenSettings: combo("Ctrl+,"),
		ShortcutTogglePin:    combo("Ctrl+Shift+P"),
		ShortcutNextScope:    combo("Ctrl+Tab"),
	}
}

// NormalizeActionShortcuts merges user-configured bindings with DefaultActionShortcuts,
// ensuring every known shortcut ID is present and valid.
func NormalizeActionShortcuts(in map[string]HotkeyBinding) map[string]HotkeyBinding {
	out := DefaultActionShortcuts()
	for id, b := range in {
		if _, known := out[id]; !known {
			continue
		}
		if b.Trigger == "" && strings.TrimSpace(b.Combo) != "" {
			b.Trigger = HotkeyTriggerCombo
		}
		if err := b.Validate(); err == nil {
			out[id] = b
		}
	}
	// Preserve existing shortcuts when a new default is introduced.
	for _, id := range []string{ShortcutActions, ShortcutPreview} {
		if _, configured := in[id]; configured {
			continue
		}
		used := map[string]bool{}
		for k, b := range out {
			if k != id {
				used[strings.ToLower(b.Combo)] = true
			}
		}
		candidates := []string{out[id].Combo}
		if id == ShortcutPreview {
			candidates = append(candidates, "Ctrl+Alt+P", "Alt+V")
		}
		candidates = append(candidates, "Ctrl+Shift+K", "Alt+K", "Ctrl+Alt+K", "Ctrl+Shift+J", "Alt+J", "Ctrl+Alt+J", "Alt+M", "Ctrl+Alt+M", "Ctrl+Shift+M", "Ctrl+Alt+H", "Ctrl+Shift+H")
		for _, candidate := range candidates {
			if !used[strings.ToLower(candidate)] {
				out[id] = HotkeyBinding{Trigger: HotkeyTriggerCombo, Combo: candidate}
				break
			}
		}
	}

	return out
}

// Validate checks structural validity and sensible timing bounds for HotkeyBinding.
func (h HotkeyBinding) Validate() error {
	switch h.Trigger {
	case HotkeyTriggerCombo:
		if strings.TrimSpace(h.Combo) == "" {
			return fmt.Errorf("combo hotkey requires non-empty combo string")
		}
		return nil
	case HotkeyTriggerDoubleTap:
		if strings.TrimSpace(h.Key) == "" {
			return fmt.Errorf("double_tap hotkey requires non-empty key")
		}
		if h.ThresholdMs < 150 || h.ThresholdMs > 1000 {
			return fmt.Errorf("double_tap threshold_ms %d out of bounds [150, 1000]", h.ThresholdMs)
		}
		return nil
	case HotkeyTriggerLongPress:
		if strings.TrimSpace(h.Key) == "" {
			return fmt.Errorf("long_press hotkey requires non-empty key")
		}
		if h.ThresholdMs < 200 || h.ThresholdMs > 2000 {
			return fmt.Errorf("long_press threshold_ms %d out of bounds [200, 2000]", h.ThresholdMs)
		}
		return nil
	default:
		return fmt.Errorf("unknown hotkey trigger %q", h.Trigger)
	}
}

// DisplayString returns a compact human-readable representation (e.g. "Double Ctrl", "Hold Alt", "Alt+Space").
// Never appends "(350ms)" threshold clutter to the keycap text.
func (h HotkeyBinding) DisplayString() string {
	return h.DisplayLabel(LangEn)
}

// DisplayLabel formats the hotkey keycap cleanly in the target locale without threshold suffixes.
// Examples: zh-CN -> "双击 Ctrl" / "长按 Alt" / "Alt+Space"; en -> "Double Ctrl" / "Hold Alt"; eo -> "Duobla Ctrl" / "Tenu Alt".
func (h HotkeyBinding) DisplayLabel(locale Language) string {
	switch h.Trigger {
	case HotkeyTriggerDoubleTap:
		key := strings.TrimSpace(h.Key)
		if key == "" {
			key = "Ctrl"
		}
		switch locale {
		case LangZhCN:
			return "双击 " + key
		case LangEo:
			return "Duobla " + key
		default:
			return "Double " + key
		}
	case HotkeyTriggerLongPress:
		key := strings.TrimSpace(h.Key)
		if key == "" {
			key = "Alt"
		}
		switch locale {
		case LangZhCN:
			return "长按 " + key
		case LangEo:
			return "Tenu " + key
		default:
			return "Hold " + key
		}
	case HotkeyTriggerCombo:
		return strings.TrimSpace(h.Combo)
	default:
		return ""
	}
}

type PerformanceMode string

const (
	PerformanceLow      PerformanceMode = "low"
	PerformanceBalanced PerformanceMode = "balanced"
	PerformanceAdvanced PerformanceMode = "advanced"
)

func (m PerformanceMode) Valid() bool {
	return m == PerformanceLow || m == PerformanceBalanced || m == PerformanceAdvanced
}

// LowMemoryConfig stores custom settings even when a preset is selected.
type LowMemoryConfig struct {
	UnloadWorkersOnHide    bool `json:"unload_workers_on_hide" toml:"unload_workers_on_hide"`
	IdleSeconds            int  `json:"idle_seconds" toml:"idle_seconds"`
	Enabled                bool `json:"enabled" toml:"enabled"`
	DestroyWindowOnHide    bool `json:"destroy_window_on_hide" toml:"destroy_window_on_hide"`
	TrimWorkingSetOnHide   bool `json:"trim_working_set_on_hide" toml:"trim_working_set_on_hide"`
	TrimEngineMemoryOnHide bool `json:"trim_engine_memory_on_hide" toml:"trim_engine_memory_on_hide"`
	SoftwareRendering      bool `json:"software_rendering" toml:"software_rendering"`
}

const DefaultIdleSeconds = 15
const MaxIdleSeconds = 86400

func (c LowMemoryConfig) IdleDelaySeconds() int {
	if c.IdleSeconds < 1 || c.IdleSeconds > MaxIdleSeconds {
		return DefaultIdleSeconds
	}
	return c.IdleSeconds
}
func DefaultLowMemoryConfig() LowMemoryConfig {
	return LowMemoryConfig{IdleSeconds: DefaultIdleSeconds}
}

// AutoUpdateConfig persists user preferences for GitHub Releases update checking (v0.1.0).
type AutoUpdateConfig struct {
	Channel            string `json:"channel" toml:"channel"`
	Enabled            bool   `json:"enabled" toml:"enabled"`
	CheckIntervalHours int    `json:"check_interval_hours" toml:"check_interval_hours"`
	SkippedVersion     string `json:"skipped_version,omitempty" toml:"skipped_version"`
}

// DefaultAutoUpdateConfig returns the default auto-update settings.
func DefaultAutoUpdateConfig() AutoUpdateConfig {
	return AutoUpdateConfig{
		Enabled:            true,
		CheckIntervalHours: 24,
	}
}

// UpdateState represents the lifecycle state of the auto-updater.
type UpdateState string

const (
	UpdateStateIdle           UpdateState = "idle"
	UpdateStateChecking       UpdateState = "checking"
	UpdateStateUpToDate       UpdateState = "up_to_date"
	UpdateStateAvailable      UpdateState = "available"
	UpdateStateDownloading    UpdateState = "downloading"
	UpdateStateVerifying      UpdateState = "verifying"
	UpdateStateReadyToInstall UpdateState = "ready_to_install"
	UpdateStateInstalling     UpdateState = "installing"
	UpdateStateError          UpdateState = "error"
)

// UpdateInfo describes a newer GitHub Release matched to the host platform and architecture.
type UpdateInfo struct {
	Version        string    `json:"version"`
	TagName        string    `json:"tag_name"`
	ReleaseURL     string    `json:"release_url"`
	PublishedAt    time.Time `json:"published_at,omitempty"`
	ReleaseNotes   string    `json:"release_notes,omitempty"`
	AssetName      string    `json:"asset_name,omitempty"`
	AssetURL       string    `json:"asset_url,omitempty"`
	AssetSize      int64     `json:"asset_size,omitempty"`
	ChecksumURL    string    `json:"checksum_url,omitempty"`
	ExpectedSHA256 string    `json:"expected_sha256,omitempty"`
	PackageKind    string    `json:"package_kind,omitempty"` // "exe_installer", "deb", "rpm", "aur"
	InstallHint    string    `json:"install_hint,omitempty"`
}

// UpdateStatus reports live auto-updater status for ViewModel and Settings UI.
type UpdateStatus struct {
	State          UpdateState `json:"state"`
	CurrentVersion string      `json:"current_version"`
	Available      *UpdateInfo `json:"available,omitempty"`
	DownloadedPath string      `json:"downloaded_path,omitempty"`
	ProgressPct    int         `json:"progress_pct,omitempty"`
	LastCheckedAt  *time.Time  `json:"last_checked_at,omitempty"`
	Error          string      `json:"error,omitempty"`
}
