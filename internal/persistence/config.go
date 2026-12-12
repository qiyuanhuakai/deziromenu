package persistence

import (
	"bytes"
	"fmt"
	"os"

	"github.com/BurntSushi/toml"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// StartupConfig maps to Settings Group 2 (Spec §3.4).
type StartupConfig struct {
	LaunchOnLogin bool   `toml:"launch_on_login" json:"launch_on_login"`
	Hotkey        string `toml:"hotkey" json:"hotkey"`
}

// AppearanceConfig maps to Settings Group 3 (Spec §3.4).
type AppearanceConfig struct {
	Theme         string  `toml:"theme" json:"theme"` // "system", "light", "dark"
	Density       string  `toml:"density" json:"density"` // "comfortable", "compact"
	FontScale     float64 `toml:"font_scale" json:"font_scale"`
	ReducedMotion bool    `toml:"reduced_motion" json:"reduced_motion"`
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
	DefaultMode               model.SourceMode `toml:"default_mode" json:"default_mode"`
	ContentDiskBudgetBytes    int64            `toml:"content_disk_budget_bytes" json:"content_disk_budget_bytes"`
	MaxExtractWorkers         int              `toml:"max_extract_workers" json:"max_extract_workers"`
	GlobalNameExcludeGlobs    []string         `toml:"global_name_exclude_globs" json:"global_name_exclude_globs,omitempty"`
	GlobalContentExcludeGlobs []string         `toml:"global_content_exclude_globs" json:"global_content_exclude_globs,omitempty"`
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
	SchemaVersion int              `toml:"schema_version" json:"schema_version"`
	SetupComplete bool             `toml:"setup_complete" json:"setup_complete"`
	Startup       StartupConfig    `toml:"startup" json:"startup"`
	Appearance    AppearanceConfig `toml:"appearance" json:"appearance"`
	History       HistoryConfig    `toml:"history" json:"history"`
	Indexing      IndexingConfig   `toml:"indexing" json:"indexing"`
	Advanced      AdvancedConfig   `toml:"advanced" json:"advanced"`
}

// DefaultConfig returns a valid schema_version=1 configuration using Spec §15.2 budgets.
func DefaultConfig() Config {
	limits := model.DefaultResourceLimits()
	return Config{
		SchemaVersion: model.ConfigSchemaVersion,
		SetupComplete: false,
		Startup: StartupConfig{
			LaunchOnLogin: false,
			Hotkey:        "Alt+Space",
		},
		Appearance: AppearanceConfig{
			Theme:         "system",
			Density:       "comfortable",
			FontScale:     1.0,
			ReducedMotion: false,
		},
		History: HistoryConfig{
			Enabled:        true,
			MaxQueries:     limits.HistoryMaxQueries,
			RetentionDays:  limits.HistoryRetentionDays,
			MaxRecentItems: limits.HistoryMaxRecentItems,
		},
		Indexing: IndexingConfig{
			DefaultMode:               model.SourceModeDirectoryWalk,
			ContentDiskBudgetBytes:    limits.ContentDiskBudgetBytes,
			MaxExtractWorkers:         limits.MaxExtractWorkers,
			GlobalNameExcludeGlobs:    nil,
			GlobalContentExcludeGlobs: append([]string(nil), model.DefaultContentExcludeGlobs...),
		},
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
	switch c.Appearance.Theme {
	case "", "system", "light", "dark":
		if c.Appearance.Theme == "" {
			c.Appearance.Theme = "system"
		}
	default:
		return fmt.Errorf("invalid appearance.theme %q", c.Appearance.Theme)
	}
	switch c.Appearance.Density {
	case "", "comfortable", "compact":
		if c.Appearance.Density == "" {
			c.Appearance.Density = "comfortable"
		}
	default:
		return fmt.Errorf("invalid appearance.density %q", c.Appearance.Density)
	}
	if c.Appearance.FontScale <= 0 {
		c.Appearance.FontScale = 1.0
	}
	if c.Appearance.FontScale < 0.75 {
		c.Appearance.FontScale = 0.75
	}
	if c.Appearance.FontScale > 2.0 {
		c.Appearance.FontScale = 2.0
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
		c.Indexing.DefaultMode = model.SourceModeDirectoryWalk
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
	if _, err := toml.Decode(string(raw), &cfg); err != nil {
		return Config{}, fmt.Errorf("decode config %q: %w", path, err)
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
