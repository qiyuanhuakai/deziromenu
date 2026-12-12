package mygoui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
)

// ThemeMode configures light, dark, or system-following appearance (Spec §3.4, §9.3).
type ThemeMode string

const (
	ThemeFollowSystem ThemeMode = "system"
	ThemeLight        ThemeMode = "light"
	ThemeDark         ThemeMode = "dark"
)

// Density configures comfortable vs compact spacing (Spec §3.4).
type Density string

const (
	DensityComfortable Density = "comfortable"
	DensityCompact     Density = "compact"
)

// AppearancePrefs mirrors user appearance settings applied onto deziro-ui Native tokens.
type AppearancePrefs struct {
	ThemeMode     ThemeMode
	Density       Density
	FontScale     float32
	ReducedMotion bool
	BlurAvailable bool
}

// DefaultAppearancePrefs returns safe defaults following the desktop theme with solid fallback.
func DefaultAppearancePrefs() AppearancePrefs {
	return AppearancePrefs{
		ThemeMode:     ThemeFollowSystem,
		Density:       DensityComfortable,
		FontScale:     1.0,
		ReducedMotion: false,
		BlurAvailable: false,
	}
}

// ResolveDark determines whether dark tokens are active given ThemeMode and system state.
func ResolveDark(mode ThemeMode, systemDark bool) bool {
	switch mode {
	case ThemeDark:
		return true
	case ThemeLight:
		return false
	default:
		return systemDark
	}
}

// BuildKit constructs a deziro-ui Native controls.Kit using theme.Tokens (never hardcoded single-theme colors).
func BuildKit(prefs AppearancePrefs, systemDark bool) (controls.Kit, theme.Tokens, bool) {
	dark := ResolveDark(prefs.ThemeMode, systemDark)
	mode := "light"
	if dark {
		mode = "dark"
	}
	tokens := theme.Select(mode)
	// Use CJK-friendly native sans stack while keeping deziro-ui tokens intact.
	tokens.FontFamilies = []string{
		"Segoe UI Variable",
		"Segoe UI",
		"Microsoft YaHei UI",
		"Noto Sans CJK SC",
		"Inter",
		"sans-serif",
	}
	if prefs.FontScale >= 0.8 && prefs.FontScale <= 1.6 {
		scaled := int(float32(tokens.FontSize) * prefs.FontScale)
		if scaled < 11 {
			scaled = 11
		}
		if scaled > 24 {
			scaled = 24
		}
		tokens.FontSize = scaled
	}
	if prefs.ReducedMotion {
		tokens.TransitionMs = 0
	}
	if prefs.Density == DensityCompact {
		tokens.RowHeight = 40
		tokens.Padding = 8
		tokens.Gap = 6
	}

	kit := controls.NewKit(tokens, dark)
	if prefs.Density == DensityCompact {
		kit = kit.WithCompactControls()
	}
	if !prefs.BlurAvailable {
		kit = kit.WithOpaqueOverlays()
	}
	return kit, tokens, dark
}

// SemanticColors derives semantic status colors from the active theme palette (Spec §9.3).
type SemanticColors struct {
	SurfaceAlt  style.Color
	BadgeBg     style.Color
	BadgeText   style.Color
	WarnBg      style.Color
	WarnBorder  style.Color
	WarnText    style.Color
	ErrorBg     style.Color
	ErrorBorder style.Color
	ErrorText   style.Color
	OkBg        style.Color
	OkText      style.Color
	AccentSoft  style.Color
}

// DeriveSemanticColors builds theme-appropriate semantic accents from the active palette.
func DeriveSemanticColors(p *ui.Theme) SemanticColors {
	if p != nil && p.Dark {
		return SemanticColors{
			SurfaceAlt:  style.Hex("#32343a"),
			BadgeBg:     style.Hex("#363942"),
			BadgeText:   p.TextMuted,
			WarnBg:      style.Hex("#3b311d"),
			WarnBorder:  style.Hex("#9a6f1d"),
			WarnText:    style.Hex("#f5d07a"),
			ErrorBg:     style.Hex("#3e2226"),
			ErrorBorder: style.Hex("#b84752"),
			ErrorText:   style.Hex("#ffb3b8"),
			OkBg:        style.Hex("#1e3528"),
			OkText:      style.Hex("#7ce0a8"),
			AccentSoft:  p.Selection,
		}
	}
	var textMuted, selection style.Color
	if p != nil {
		textMuted = p.TextMuted
		selection = p.Selection
	} else {
		textMuted = style.Hex("#707070")
		selection = style.Hex("#e6edfb")
	}
	return SemanticColors{
		SurfaceAlt:  style.Hex("#f7f8fa"),
		BadgeBg:     style.Hex("#eceff4"),
		BadgeText:   textMuted,
		WarnBg:      style.Hex("#fff7e0"),
		WarnBorder:  style.Hex("#d99a1e"),
		WarnText:    style.Hex("#7c5200"),
		ErrorBg:     style.Hex("#fdecec"),
		ErrorBorder: style.Hex("#d64545"),
		ErrorText:   style.Hex("#991b1b"),
		OkBg:        style.Hex("#e7f7ee"),
		OkText:      style.Hex("#166534"),
		AccentSoft:  selection,
	}
}

// FontScaleLabel formats a font scale value for settings UI.
func FontScaleLabel(scale float32) string {
	switch {
	case scale <= 0.92:
		return "90%"
	case scale >= 1.2:
		return "125%"
	case scale >= 1.08:
		return "110%"
	default:
		return "100%"
	}
}

// ParseThemeMode normalizes persisted theme strings.
func ParseThemeMode(raw string) ThemeMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "light":
		return ThemeLight
	case "dark":
		return ThemeDark
	default:
		return ThemeFollowSystem
	}
}

// ParseDensity normalizes persisted density strings.
func ParseDensity(raw string) Density {
	if strings.EqualFold(strings.TrimSpace(raw), "compact") {
		return DensityCompact
	}
	return DensityComfortable
}
