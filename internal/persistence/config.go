package persistence

import (
	"bytes"
	"fmt"
	"math"
	"os"

	"github.com/BurntSushi/toml"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// StartupConfig maps to Settings Group 2 (Spec §3.4, v0.1.0 gesture hotkeys, v0.1.5 taskbar position & action shortcuts).
type StartupConfig struct {
	AllowPaste            bool                           `toml:"allow_snippet_paste,omitempty" json:"allow_snippet_paste,omitempty"`
	LaunchOnLogin         bool                           `toml:"launch_on_login" json:"launch_on_login"`
	TaskbarResident       bool                           `toml:"taskbar_resident" json:"taskbar_resident"`
	TaskbarPosition       string                         `toml:"taskbar_position" json:"taskbar_position"` // See model.NormalizeTaskbarPosition.
	Hotkey                string                         `toml:"hotkey" json:"hotkey"`                     // Legacy mirror of SearchHotkey display
	SearchHotkey          model.HotkeyBinding            `toml:"search_hotkey" json:"search_hotkey"`
	FloatingHotkey        model.HotkeyBinding            `toml:"floating_hotkey" json:"floating_hotkey"`
	DisableFloatingHotkey bool                           `toml:"disable_floating_hotkey" json:"disable_floating_hotkey"`
	LaunchpadHotkey       model.HotkeyBinding            `toml:"launchpad_hotkey" json:"launchpad_hotkey"`
	ActionShortcuts       map[string]model.HotkeyBinding `toml:"action_shortcuts" json:"action_shortcuts"`
}

// AppearanceConfig maps to Settings Group 3 (Spec §3.4, v0.1.4 materials + opacity + icon size + font + label length + i18n).
type AppearanceConfig struct {
	CompactSearch          bool                `toml:"compact_search,omitempty" json:"compact_search,omitempty"`
	Theme                  string              `toml:"theme" json:"theme"` // Legacy alias synced with ColorScheme
	ColorScheme            model.ColorScheme   `toml:"color_scheme" json:"color_scheme"`
	Material               model.ThemeMaterial `toml:"material" json:"material"`
	Language               model.Language      `toml:"language" json:"language"`
	FontFamily             string              `toml:"font_family" json:"font_family"`                             // "" = follow system
	Opacity                float64             `toml:"opacity" json:"opacity"`                                     // 0.00..1.00 (default 0.65)
	LaunchpadIconSize      int                 `toml:"launchpad_icon_size" json:"launchpad_icon_size"`             // 28..64 (default 40)
	LaunchpadLabelMaxChars int                 `toml:"launchpad_label_max_chars" json:"launchpad_label_max_chars"` // 6..28 (default 12)
	Density                string              `toml:"density" json:"density"`                                     // "comfortable", "compact"
	FontSize               int                 `toml:"font_size" json:"font_size"`
	TabFocusNavigation     bool                `toml:"tab_focus_navigation" json:"tab_focus_navigation"`
	FontScale              float64             `toml:"font_scale,omitempty" json:"font_scale,omitempty"`
	LowPerformance         bool                `toml:"low_performance" json:"low_performance"`
	ReducedMotion          bool                `toml:"reduced_motion,omitempty" json:"reduced_motion,omitempty"`
}

// HistoryConfig maps to Settings Group 4 (Spec §3.4, §10).
type HistoryConfig struct {
	Enabled        bool `toml:"enabled" json:"enabled"`
	MaxQueries     int  `toml:"max_queries" json:"max_queries"`
	RetentionDays  int  `toml:"retention_days" json:"retention_days"`
	MaxRecentItems int  `toml:"max_recent_items" json:"max_recent_items"`
}

// IndexingConfig maps to Settings Group 1 (Spec §3.4, §15.2).
type IndexingConfig struct {
	StopPrivilegedServiceOnExit bool             `toml:"stop_privileged_service_on_exit" json:"stop_privileged_service_on_exit"`
	DefaultsSeeded              bool             `toml:"defaults_seeded" json:"defaults_seeded"`
	DefaultMode                 model.SourceMode `toml:"default_mode" json:"default_mode"`
	ContentDiskBudgetBytes      int64            `toml:"content_disk_budget_bytes" json:"content_disk_budget_bytes"`
	MaxExtractWorkers           int              `toml:"max_extract_workers" json:"max_extract_workers"`
	GlobalNameExcludeGlobs      []string         `toml:"global_name_exclude_globs" json:"global_name_exclude_globs,omitempty"`
	GlobalContentExcludeGlobs   []string         `toml:"global_content_exclude_globs" json:"global_content_exclude_globs,omitempty"`
}

// AdvancedConfig holds versioned internal scheduling/cache parameters hidden from basic settings (Spec §3.4, §15.2).
type AdvancedConfig struct {
	FileDebounceMS        int   `toml:"file_debounce_ms" json:"file_debounce_ms"`
	ContentDebounceMS     int   `toml:"content_debounce_ms" json:"content_debounce_ms"`
	FilenameCacheBytes    int64 `toml:"filename_cache_bytes" json:"filename_cache_bytes"`
	ContentCacheBytes     int64 `toml:"content_cache_bytes" json:"content_cache_bytes"`
	IconCacheBytes        int64 `toml:"icon_cache_bytes" json:"icon_cache_bytes"`
	GPUTextureBudgetBytes int64 `toml:"gpu_texture_budget_bytes" json:"gpu_texture_budget_bytes"`
}

// Config is the root TOML configuration schema (Spec §14.2, §17.1).
type Config struct {
	PerformanceMode  model.PerformanceMode  `toml:"performance_mode" json:"performance_mode"`
	SchemaVersion    int                    `toml:"schema_version" json:"schema_version"`
	SetupComplete    bool                   `toml:"setup_complete" json:"setup_complete"`
	Startup          StartupConfig          `toml:"startup" json:"startup"`
	Appearance       AppearanceConfig       `toml:"appearance" json:"appearance"`
	History          HistoryConfig          `toml:"history" json:"history"`
	Indexing         IndexingConfig         `toml:"indexing" json:"indexing"`
	AutoUpdate       model.AutoUpdateConfig `toml:"auto_update" json:"auto_update"`
	LowMemory        model.LowMemoryConfig  `toml:"low_memory" json:"low_memory"`
	FilterVisibility map[string]bool        `toml:"filter_visibility,omitempty" json:"filter_visibility,omitempty"`
	Advanced         AdvancedConfig         `toml:"advanced" json:"advanced"`
}

// DefaultConfig returns a valid schema_version=1 configuration using Spec §15.2 budgets and v0.1.2 defaults.
func DefaultConfig() Config {
	limits := model.DefaultResourceLimits()
	searchHK := model.DefaultSearchHotkey()
	launchpadHK := model.DefaultLaunchpadHotkey()
	return Config{
		PerformanceMode: model.PerformanceBalanced,
		SchemaVersion:   model.ConfigSchemaVersion,
		SetupComplete:   false,
		Startup: StartupConfig{
			LaunchOnLogin:   false,
			TaskbarResident: false,
			TaskbarPosition: "center",
			Hotkey:          searchHK.DisplayString(),
			SearchHotkey:    searchHK,
			LaunchpadHotkey: launchpadHK,
			FloatingHotkey:  model.DefaultFloatingHotkey(),
			ActionShortcuts: model.DefaultActionShortcuts(),
		},
		Appearance: AppearanceConfig{
			Theme:                  string(model.ColorSchemeSystem),
			ColorScheme:            model.ColorSchemeSystem,
			Material:               model.MaterialFlat,
			Language:               model.LangSystem,
			FontFamily:             "",
			Opacity:                model.DefaultGlassOpacity,
			LaunchpadIconSize:      40,
			LaunchpadLabelMaxChars: 12,
			Density:                "comfortable",
			FontSize:               13,
			ReducedMotion:          false,
		},
		History: HistoryConfig{
			Enabled:        true,
			MaxQueries:     limits.HistoryMaxQueries,
			RetentionDays:  limits.HistoryRetentionDays,
			MaxRecentItems: limits.HistoryMaxRecentItems,
		},
		Indexing: IndexingConfig{
			DefaultsSeeded:            false,
			DefaultMode:               model.SourceModeAuto,
			ContentDiskBudgetBytes:    limits.ContentDiskBudgetBytes,
			MaxExtractWorkers:         limits.MaxExtractWorkers,
			GlobalNameExcludeGlobs:    nil,
			GlobalContentExcludeGlobs: append([]string(nil), model.DefaultContentExcludeGlobs...),
		},
		AutoUpdate: model.DefaultAutoUpdateConfig(),
		LowMemory:  model.DefaultLowMemoryConfig(),
		Advanced: AdvancedConfig{
			FileDebounceMS:        80,
			ContentDebounceMS:     150,
			FilenameCacheBytes:    limits.FilenameCacheBytes,
			ContentCacheBytes:     limits.ContentCacheBytes,
			IconCacheBytes:        limits.IconCacheBytes,
			GPUTextureBudgetBytes: limits.GPUTextureBudgetBytes,
		},
	}
}

// Validate normalizes/clamps safe bounds and rejects invalid configuration values.
func (c *Config) Validate() error {
	if c.SchemaVersion > model.ConfigSchemaVersion {
		return fmt.Errorf("config schema_version %d is newer than supported version %d (refusing downgrade overwrite)",
			c.SchemaVersion, model.ConfigSchemaVersion)
	}
	// Sync ColorScheme and legacy Theme field.
	if c.Appearance.ColorScheme == "" && c.Appearance.Theme != "" {
		c.Appearance.ColorScheme = model.ColorScheme(c.Appearance.Theme)
	}
	if c.Appearance.ColorScheme == "" {
		c.Appearance.ColorScheme = model.ColorSchemeSystem
	}
	if !c.Appearance.ColorScheme.IsValid() {
		return fmt.Errorf("invalid appearance.color_scheme %q", c.Appearance.ColorScheme)
	}
	c.Appearance.Theme = string(c.Appearance.ColorScheme)

	c.Appearance.Material = c.Appearance.Material.Migrate()
	if !c.Appearance.Material.IsValid() {
		return fmt.Errorf("invalid appearance.material %q", c.Appearance.Material)
	}

	if c.Appearance.Language == "" {
		c.Appearance.Language = model.LangSystem
	}
	if !c.Appearance.Language.IsValid() {
		return fmt.Errorf("invalid appearance.language %q", c.Appearance.Language)
	}
	if math.IsNaN(c.Appearance.Opacity) || math.IsInf(c.Appearance.Opacity, 0) {
		c.Appearance.Opacity = model.DefaultGlassOpacity
	}
	if c.Appearance.Opacity < 0.00 {
		c.Appearance.Opacity = 0.00
	}
	if c.Appearance.Opacity > 1.00 {
		c.Appearance.Opacity = 1.00
	}
	if c.Appearance.LaunchpadIconSize <= 0 {
		c.Appearance.LaunchpadIconSize = 40
	}
	if c.Appearance.LaunchpadIconSize < 28 {
		c.Appearance.LaunchpadIconSize = 28
	}
	if c.Appearance.LaunchpadIconSize > 64 {
		c.Appearance.LaunchpadIconSize = 64
	}
	if c.Appearance.LaunchpadLabelMaxChars <= 0 {
		c.Appearance.LaunchpadLabelMaxChars = 12
	}
	if c.Appearance.LaunchpadLabelMaxChars < 6 {
		c.Appearance.LaunchpadLabelMaxChars = 6
	}
	if c.Appearance.LaunchpadLabelMaxChars > 28 {
		c.Appearance.LaunchpadLabelMaxChars = 28
	}

	// Normalize v0.1.0 gesture hotkeys.
	if c.Startup.SearchHotkey.Trigger == "" {
		c.Startup.SearchHotkey = model.DefaultSearchHotkey()
	}
	if err := c.Startup.SearchHotkey.Validate(); err != nil {
		return fmt.Errorf("invalid startup.search_hotkey: %w", err)
	}
	if c.Startup.LaunchpadHotkey.Trigger == "" {
		c.Startup.LaunchpadHotkey = model.DefaultLaunchpadHotkey()
	}
	if err := c.Startup.LaunchpadHotkey.Validate(); err != nil {
		return fmt.Errorf("invalid startup.launchpad_hotkey: %w", err)
	}
	if c.Startup.FloatingHotkey.Trigger == "" {
		c.Startup.FloatingHotkey = model.DefaultFloatingHotkey()
	}
	if err := c.Startup.FloatingHotkey.Validate(); err != nil {
		return fmt.Errorf("invalid startup.floating_hotkey: %w", err)
	}
	if c.Startup.Hotkey == "" {
		c.Startup.Hotkey = c.Startup.SearchHotkey.DisplayString()
	}
	c.Startup.TaskbarPosition = model.NormalizeTaskbarPosition(c.Startup.TaskbarPosition)
	c.Startup.ActionShortcuts = model.NormalizeActionShortcuts(c.Startup.ActionShortcuts)

	if c.AutoUpdate.CheckIntervalHours <= 0 {
		c.AutoUpdate.CheckIntervalHours = 24
	}

	if !c.PerformanceMode.Valid() {
		c.PerformanceMode = model.PerformanceBalanced
	}
	c.LowMemory.IdleSeconds = c.LowMemory.IdleDelaySeconds()
	switch c.Appearance.Density {
	case "", "comfortable", "compact":
		if c.Appearance.Density == "" {
			c.Appearance.Density = "comfortable"
		}
	default:
		return fmt.Errorf("invalid appearance.density %q", c.Appearance.Density)
	}
	if c.Appearance.FontSize == 0 && c.Appearance.FontScale <= 0 {
		c.Appearance.FontSize = 13
	}
	if c.Appearance.FontScale > 0 {
		c.Appearance.FontSize = int(min(2.0, c.Appearance.FontScale)*13 + 0.5)
		c.Appearance.FontScale = 0
	}
	c.Appearance.FontSize = max(11, min(22, c.Appearance.FontSize))
	if c.Appearance.ReducedMotion {
		c.Appearance.LowPerformance = true
		c.Appearance.ReducedMotion = false
	}
	if c.History.MaxQueries <= 0 {
		c.History.MaxQueries = 200
	}
	if c.History.RetentionDays <= 0 {
		c.History.RetentionDays = 30
	}
	if c.History.MaxRecentItems <= 0 {
		c.History.MaxRecentItems = 100
	}
	if c.Indexing.MaxExtractWorkers <= 0 {
		c.Indexing.MaxExtractWorkers = 1
	}
	if c.Indexing.MaxExtractWorkers > 2 {
		c.Indexing.MaxExtractWorkers = 2
	}
	if c.Indexing.DefaultMode == "" {
		c.Indexing.DefaultMode = model.SourceModeAuto
	}
	if c.Indexing.ContentDiskBudgetBytes <= 0 {
		c.Indexing.ContentDiskBudgetBytes = model.DefaultResourceLimits().ContentDiskBudgetBytes
	}
	return nil
}

// LoadConfig reads and validates TOML config from path, migrating legacy schema_version=0 safely
// (preserving a backup of the pre-migration file before atomic replacement, Spec §17.1).
func LoadConfig(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultConfig(), nil
		}
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}

	cfg := DefaultConfig()
	cfg.SchemaVersion = 0 // Detect missing schema_version explicitly.
	md, err := toml.Decode(string(raw), &cfg)
	if err != nil {
		return Config{}, fmt.Errorf("decode config %q: %w", path, err)
	}
	// Preserve explicit choices from installations predating the presets.
	if !md.IsDefined("performance_mode") && (cfg.Appearance.LowPerformance || cfg.Appearance.ReducedMotion || cfg.LowMemory != model.DefaultLowMemoryConfig()) {
		cfg.PerformanceMode = model.PerformanceAdvanced
	}
	// Preserve legacy v0/v0.0.1 appearance.theme when color_scheme is not explicitly set (AC-REL-01).
	if !md.IsDefined("appearance", "color_scheme") && md.IsDefined("appearance", "theme") && cfg.Appearance.Theme != "" {
		cfg.Appearance.ColorScheme = model.ColorScheme(cfg.Appearance.Theme)
	}
	// Preserve custom legacy startup.hotkey when search_hotkey is not explicitly set.
	if !md.IsDefined("startup", "search_hotkey") && md.IsDefined("startup", "hotkey") && cfg.Startup.Hotkey != "" {
		if cfg.Startup.Hotkey != "Alt+Space" && cfg.Startup.Hotkey != cfg.Startup.SearchHotkey.DisplayString() {
			cfg.Startup.SearchHotkey = model.HotkeyBinding{
				Trigger: model.HotkeyTriggerCombo,
				Combo:   cfg.Startup.Hotkey,
			}
		}
	}

	if cfg.SchemaVersion > model.ConfigSchemaVersion {
		return Config{}, fmt.Errorf("config schema_version %d is newer than supported version %d",
			cfg.SchemaVersion, model.ConfigSchemaVersion)
	}

	needsMigration := cfg.SchemaVersion < model.ConfigSchemaVersion
	if needsMigration {
		// Preserve previous version before writing migrated file (Spec §17.1).
		backupPath := fmt.Sprintf("%s.bak-v%d", path, cfg.SchemaVersion)
		if err := WriteFileAtomic(backupPath, raw, 0o600); err != nil {
			return Config{}, fmt.Errorf("backup config before migration: %w", err)
		}
		cfg.SchemaVersion = model.ConfigSchemaVersion
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	if needsMigration {
		if err := SaveConfig(path, cfg); err != nil {
			return Config{}, fmt.Errorf("save migrated config: %w", err)
		}
	}
	return cfg, nil
}

// SaveConfig validates and atomically writes cfg as TOML to path.
func SaveConfig(path string, cfg Config) error {
	if cfg.SchemaVersion == 0 {
		cfg.SchemaVersion = model.ConfigSchemaVersion
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return fmt.Errorf("encode config TOML: %w", err)
	}
	return WriteFileAtomic(path, buf.Bytes(), 0o600)
}

// Presets are resolved at use time, so trying one never overwrites Advanced.
func (c Config) EffectiveLowMemory() model.LowMemoryConfig {
	switch c.PerformanceMode {
	case model.PerformanceLow:
		return model.LowMemoryConfig{Enabled: true, IdleSeconds: 3, TrimWorkingSetOnHide: true, TrimEngineMemoryOnHide: true, UnloadWorkersOnHide: true}
	case model.PerformanceAdvanced:
		lm := c.LowMemory
		lm.IdleSeconds = lm.IdleDelaySeconds()
		lm.UnloadWorkersOnHide = lm.UnloadWorkersOnHide && lm.TrimEngineMemoryOnHide
		return lm
	default:
		return model.LowMemoryConfig{IdleSeconds: model.DefaultIdleSeconds, TrimEngineMemoryOnHide: true}
	}
}

func (c Config) ReduceEffects() bool {
	return c.PerformanceMode == model.PerformanceLow || c.PerformanceMode == model.PerformanceAdvanced && c.Appearance.LowPerformance
}
