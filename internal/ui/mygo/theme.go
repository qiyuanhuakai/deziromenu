package mygoui

import (
	"bytes"
	_ "embed"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/desktop"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ThemeMode configures light, dark, or system-following appearance.
type ThemeMode = model.ColorScheme

const (
	ThemeFollowSystem ThemeMode = model.ColorSchemeSystem
	ThemeLight        ThemeMode = model.ColorSchemeLight
	ThemeDark         ThemeMode = model.ColorSchemeDark
)

// Density configures comfortable vs compact spacing.
type Density string

const (
	DensityComfortable Density = "comfortable"
	DensityCompact     Density = "compact"
)

// AppearancePrefs mirrors user appearance settings applied to the native DeziroUI themes.
type AppearancePrefs struct {
	Material          model.ThemeMaterial
	ThemeMode         ThemeMode
	Density           Density
	FontSize          int
	FontFamily        string  // "" = Follow System (deziroFontStack); non-empty prepended to font stack!
	Opacity           float64 // 0.00..1.00 (0% = clear, 100% = opaque)
	OpacitySet        bool    // distinguishes explicit 0.00 (0%) from unset zero value
	LaunchpadIconSize int     // 28..64 (default 40)
	LowPerformance    bool
}

// ResolveFontStack returns the interface font stack with any user-selected FontFamily prioritized first.
func ResolveFontStack(customFamily string) string {
	customFamily = strings.TrimSpace(customFamily)
	if customFamily == "" {
		return deziroFontStack
	}
	return customFamily + ", " + deziroFontStack
}

// DefaultAppearancePrefs returns FlatWhite with the system color scheme.
func DefaultAppearancePrefs() AppearancePrefs {
	return AppearancePrefs{
		Material:          model.MaterialFlat,
		ThemeMode:         ThemeFollowSystem,
		Density:           DensityComfortable,
		FontSize:          13,
		Opacity:           model.DefaultGlassOpacity,
		OpacitySet:        true,
		LaunchpadIconSize: 40,
		LowPerformance:    false,
	}
}

// ResolveDark determines whether dark mode is active given ColorScheme and system state.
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

// ResolveMaterial also handles snapshots from before the two-theme migration.
func ResolveMaterial(mat model.ThemeMaterial) model.ThemeMaterial {
	if mat.Migrate() == model.MaterialLiquidGlass {
		return model.MaterialLiquidGlass
	}
	return model.MaterialFlat
}

// deziroFontStack provides crisp CJK + Latin + Esperanto diacritic rendering on Windows and Linux.
const deziroFontStack = "Segoe UI Variable, Segoe UI, Microsoft YaHei UI, Noto Sans CJK SC, Inter, sans-serif"

// Keep the unmodified MIT recipes from ui-native v0.8.0. FromRecipe in
// v0.8.1 matches their visual rules and supplies the full desktop controls.
//
//go:embed themes/macos.json
var flatRecipe []byte

//go:embed themes/liquid-glass.json
var glassRecipe []byte

var loadCompiledThemes = sync.OnceValue(func() map[model.ThemeMaterial]controls.CompiledTheme {
	compiled := make(map[model.ThemeMaterial]controls.CompiledTheme, 2)
	for mat, data := range map[model.ThemeMaterial][]byte{
		model.MaterialFlat:        flatRecipe,
		model.MaterialLiquidGlass: glassRecipe,
	} {
		if ct, err := controls.ReadCompiledTheme(bytes.NewReader(data)); err == nil {
			compiled[mat] = ct
		}
	}
	return compiled
})

// MaterialSpec holds resolved visual styling helpers for the active Deziro material × Light/Dark mode.
type MaterialSpec struct {
	Material       model.ThemeMaterial
	Dark           bool
	FontStack      string
	Tokens         theme.Tokens
	kit            controls.Kit
	windowFill     style.Color // DesktopWindow tint, before the user opacity override
	RowBg          style.Color
	RowHoverBg     style.Color
	RowBorder      style.Color
	Hairline       style.Color
	RowRadius      float32
	LowPerformance bool
	UseGlass       bool
	solidWindow    bool
}

// ClearBackdrop separates the native compositor from the tint drawn by the
// UI. Setting the latter to alpha zero alone still frosts the desktop.
func ClearBackdrop(material model.ThemeMaterial, opacity float64, lowPerformance bool) bool {
	return material == model.MaterialLiquidGlass && (lowPerformance || opacity <= 0 || opacity >= 1)
}

// The desktop may request an opaque or high-contrast window independently
// of the saved material. Use the recipe fallback without changing that choice.
func (m MaterialSpec) forDisplay(c *ui.Context) MaterialSpec {
	display := c.Preferences()
	if !display.ReduceTransparency && !display.HighContrast {
		return m
	}
	m.solidWindow, m.UseGlass = true, false
	m.windowFill = recipeColor(m.kit.DesktopWindow(false).Fill)
	if display.HighContrast {
		palette := m.kit.Theme(c)
		m.windowFill = palette.Background
		m.RowBg, m.RowHoverBg = palette.Surface, palette.SurfaceHover
		m.RowBorder, m.Hairline = palette.Border, palette.Border
	}
	return m
}

// CanvasBgForOpacity draws the sole window fill. The slider replaces the
// recipe's default alpha, preserving the full user-selected range.
func (m MaterialSpec) CanvasBgForOpacity(opacity float64) style.Color {
	if m.Material == model.MaterialFlat || m.solidWindow {
		return m.windowFill
	}
	if opacity <= 0 {
		return style.Transparent
	}
	fill := m.windowFill
	fill.A = uint8(min(1.0, opacity)*255 + 0.5)
	return fill
}

func recipeColor(rgba [4]uint8) style.Color {
	c := style.RGB(rgba[0], rgba[1], rgba[2])
	c.A = rgba[3]
	return c
}

// BuildKit constructs a compiled deziro-ui Native controls.Kit plus tokens for tests and helpers.
func BuildKit(prefs AppearancePrefs, systemDark bool) (controls.Kit, theme.Tokens, bool) {
	_, kit, spec := BuildDeziroKit(prefs, systemDark)
	return kit, spec.Tokens, spec.Dark
}

// BuildMaterialKit resolves controls.Kit and MaterialSpec.
func BuildMaterialKit(prefs AppearancePrefs, systemDark bool) (controls.Kit, MaterialSpec) {
	_, kit, spec := BuildDeziroKit(prefs, systemDark)
	return kit, spec
}

// Each desktop pattern resolves many widget styles. Share it across all
// controls in this view, and only build patterns the active page uses.
type desktopKit struct {
	desktop.Styles
	form    func() *patterns.Form
	inputs  func() *patterns.Inputs
	toolbar func() *patterns.Toolbar
}

// BuildDeziroKit shares one native theme across controls and desktop patterns.
func BuildDeziroKit(prefs AppearancePrefs, systemDark bool) (desktopKit, controls.Kit, MaterialSpec) {
	return BuildDeziroKitWithOpacityReader(prefs, systemDark, nil)
}

// BuildDeziroKitWithOpacityReader keeps the glass slider live without remounting the page.
func BuildDeziroKitWithOpacityReader(prefs AppearancePrefs, systemDark bool, opacityReader func() int) (desktopKit, controls.Kit, MaterialSpec) {
	dark := ResolveDark(prefs.ThemeMode, systemDark)
	modeStr := "light"
	if dark {
		modeStr = "dark"
	}
	resolvedMat := ResolveMaterial(prefs.Material)
	base := theme.Select(modeStr)
	kit, err := loadCompiledThemes()[resolvedMat].Kit(modeStr)
	if err != nil {
		kit = controls.NewKit(base, dark)
	}
	tokens := kit.DesktopTokens(base)
	fontStack := ResolveFontStack(prefs.FontFamily)
	tokens.FontFamilies = strings.Split(fontStack, ", ")
	if prefs.FontSize > 0 {
		tokens.FontSize = max(11, min(22, prefs.FontSize))
	}
	if prefs.LowPerformance {
		tokens.TransitionMs = 0
	}
	if prefs.Density == DensityCompact {
		tokens.RowHeight = 42
		tokens.Padding = 10
		tokens.Gap = 6
	} else {
		tokens.Padding = 12
		tokens.Gap = 8
	}

	// Treat an explicit zero as clear glass.
	opacity := prefs.Opacity
	if !prefs.OpacitySet && opacity == 0 {
		opacity = model.DefaultGlassOpacity
	}
	if opacity < 0.0 {
		opacity = 0.0
	}
	if opacity > 1.0 {
		opacity = 1.0
	}
	opacityPct := int(opacity*100 + 0.5)

	host := desktop.Options{InterfaceFont: fontStack}
	kit = kit.WithInterfaceFont(fontStack)
	if resolvedMat == model.MaterialLiquidGlass {
		kit = kit.WithSurfaceOpacity(opacityPct)
		host.Opacity, host.SurfaceOpacity = &opacityPct, opacityReader
	}
	if prefs.LowPerformance {
		kit = kit.WithOpaqueOverlays()
	}
	if prefs.Density == DensityCompact {
		kit = kit.WithCompactControls()
	}
	styles := desktop.FromRecipe(kit, tokens, host, nil)
	uk := desktopKit{
		Styles:  styles,
		form:    sync.OnceValue(styles.Form),
		inputs:  sync.OnceValue(styles.Inputs),
		toolbar: sync.OnceValue(styles.Toolbar),
	}

	spec := MaterialSpec{
		Material:       resolvedMat,
		LowPerformance: prefs.LowPerformance,
		Dark:           dark,
		FontStack:      fontStack,
		Tokens:         tokens,
		kit:            kit,
		UseGlass:       resolvedMat == model.MaterialLiquidGlass && !prefs.LowPerformance,
	}
	// Only the recipe owns the colors of the window, cards and separators.
	// The opaque background token is reserved for non-composited windows.
	spec.windowFill = recipeColor(kit.DesktopWindow(true).Fill)
	baseStyle := theme.WidgetStyle{Opacity: 1}
	card := kit.DesktopPaint("card", baseStyle, controls.DesktopState{})
	hover := kit.DesktopPaint("card", baseStyle, controls.DesktopState{Hovered: true})
	spec.RowBg, spec.RowHoverBg = recipeColor(card.Fill), recipeColor(hover.Fill)
	spec.RowBorder, spec.RowRadius = recipeColor(card.Border), card.Radius
	spec.Hairline = spec.RowBorder
	return uk, kit, spec
}

// A second glass pass over the transparent window can turn pinned apps
// black. Match the themed fills and border of regular search rows.
func (m MaterialSpec) styleQuickPin(el ui.Element) {
	el.Style(style.Radius(m.RowRadius), style.Background(m.RowBg),
		style.BorderWidth(1), style.BorderColor(m.RowBorder),
		style.Hover(style.Background(m.RowHoverBg)))
}

// apply copies the scoped palette so that modal and window preferences
// cannot change the compiled recipe or a second open window.
func (m MaterialSpec) apply(c *ui.Context) {
	pal := *m.kit.Theme(c)
	ApplyMaterialPalette(&pal, m)
	c.SetTheme(&pal)
}

// ApplyMaterialPalette also styles host-drawn rows and search surfaces.
func ApplyMaterialPalette(pal *ui.Theme, mat MaterialSpec) {
	if pal == nil {
		return
	}
	pal.FontSize, pal.Spacing = float32(mat.Tokens.FontSize), float32(mat.Tokens.Gap)
	if mat.FontStack != "" {
		pal.Font = mat.FontStack
	}
	if mat.solidWindow {
		pal.Background = mat.windowFill
	} else if mat.Material == model.MaterialLiquidGlass {
		pal.Background = style.Transparent
		// Host-drawn icon and action buttons use the same recipe as DeziroUI.
		button := func(state controls.DesktopState) style.Color {
			paint := mat.kit.DesktopPaint("button", theme.WidgetStyle{Opacity: 1}, state)
			return recipeColor(paint.Fill)
		}
		pal.Surface = button(controls.DesktopState{})
		if border, ok := mat.kit.PaletteColor("border"); ok {
			pal.Border = recipeColor(border)
		}
		pal.SurfaceHover = button(controls.DesktopState{Hovered: true})
		pal.SurfacePressed = button(controls.DesktopState{Pressed: true})
	}
}

type SemanticColors struct {
	SurfaceAlt  style.Color
	AccentSoft  style.Color
	Warning     style.Color
	WarningSoft style.Color
	Danger      style.Color
	DangerSoft  style.Color
	Success     style.Color
	SuccessSoft style.Color
	BadgeBg     style.Color
	Divider     style.Color
}

// DeriveSemanticColors computes semantic banner/tag/status colors paired to the active kit theme.
func DeriveSemanticColors(dark bool, palette *ui.Theme) SemanticColors {
	if dark {
		return SemanticColors{
			SurfaceAlt:  style.RGBA(255, 255, 255, 0.05),
			AccentSoft:  palette.Accent.Alpha(0.22),
			Warning:     style.Hex("#f5b942"),
			WarningSoft: style.RGBA(245, 185, 66, 0.16),
			Danger:      style.Hex("#ff736e"),
			DangerSoft:  style.RGBA(255, 115, 110, 0.16),
			Success:     style.Hex("#58d69a"),
			SuccessSoft: style.RGBA(88, 214, 154, 0.16),
			BadgeBg:     style.RGBA(255, 255, 255, 0.08),
			Divider:     style.RGBA(255, 255, 255, 0.09),
		}
	}
	return SemanticColors{
		SurfaceAlt:  style.RGBA(20, 24, 42, 0.04),
		AccentSoft:  palette.Accent.Alpha(0.13),
		Warning:     style.Hex("#b26b00"),
		WarningSoft: style.RGBA(178, 107, 0, 0.11),
		Danger:      style.Hex("#c42b1c"),
		DangerSoft:  style.RGBA(196, 43, 28, 0.10),
		Success:     style.Hex("#0f7b40"),
		SuccessSoft: style.RGBA(15, 123, 64, 0.10),
		BadgeBg:     style.RGBA(20, 24, 42, 0.06),
		Divider:     style.RGBA(20, 24, 42, 0.08),
	}
}

// ParseThemeMode safely normalizes config theme strings into ThemeMode.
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

// ParseDensity safely normalizes config density strings into Density.
func ParseDensity(raw string) Density {
	if strings.EqualFold(strings.TrimSpace(raw), string(DensityCompact)) {
		return DensityCompact
	}
	return DensityComfortable
}
