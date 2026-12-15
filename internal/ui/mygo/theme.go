package mygoui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	presets "github.com/qiyuanhuakai/deziro-ui/packages/ui-presets"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-presets/recipes"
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

// AppearancePrefs mirrors user appearance settings applied onto compiled deziro-ui presets.
type AppearancePrefs struct {
	Material          model.ThemeMaterial
	ThemeMode         ThemeMode
	Density           Density
	FontSize          int
	FontFamily        string  // "" = Follow System (deziroFontStack); non-empty prepended to font stack!
	Opacity           float64 // 0.00..1.00 (default 0.92) for translucent materials (0% = pure glass/vibrancy!)
	OpacitySet        bool    // distinguishes explicit 0.00 (0%) from unset zero value
	LaunchpadIconSize int     // 28..64 (default 40)
	LowPerformance    bool
	BlurAvailable     bool
}

// ResolveFontStack returns the interface font stack with any user-selected FontFamily prioritized first.
func ResolveFontStack(customFamily string) string {
	customFamily = strings.TrimSpace(customFamily)
	if customFamily == "" {
		return deziroFontStack
	}
	return customFamily + ", " + deziroFontStack
}

// DefaultAppearancePrefs returns the v0.1.3 Deziro default: Follow System for everything.
func DefaultAppearancePrefs() AppearancePrefs {
	return AppearancePrefs{
		Material:          model.MaterialSystem,
		ThemeMode:         ThemeFollowSystem,
		Density:           DensityComfortable,
		FontSize:          13,
		Opacity:           0.92,
		OpacitySet:        true,
		LaunchpadIconSize: 40,
		LowPerformance:    false,
		BlurAvailable:     true,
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

// ResolveMaterial resolves MaterialSystem to the platform-native material (Mica on Windows, Flat on Linux).
func ResolveMaterial(mat model.ThemeMaterial) model.ThemeMaterial {
	if !mat.IsValid() || mat == model.MaterialSystem {
		if runtime.GOOS == "windows" {
			return model.MaterialMica
		}
		return model.MaterialFlat
	}
	return mat
}

func materialPresetName(mat model.ThemeMaterial) string {
	switch ResolveMaterial(mat) {
	case model.MaterialFlat:
		return "macos"
	case model.MaterialLiquidGlass:
		return "liquid-glass"
	case model.MaterialMica:
		return "mica"
	case model.MaterialAcrylic:
		return "acrylic"
	default:
		return "mica"
	}
}

// deziroFontStack provides crisp CJK + Latin + Esperanto diacritic rendering on Windows and Linux.
const deziroFontStack = "Segoe UI Variable, Segoe UI, Microsoft YaHei UI, Noto Sans CJK SC, Inter, sans-serif"

var (
	compiledOnce   sync.Once
	compiledThemes map[model.ThemeMaterial]controls.CompiledTheme
	dialogThemes   map[model.ThemeMaterial]controls.CompiledTheme
)

func loadCompiledThemes() map[model.ThemeMaterial]controls.CompiledTheme {
	compiledOnce.Do(func() {
		compiledThemes = make(map[model.ThemeMaterial]controls.CompiledTheme, 4)
		dialogThemes = make(map[model.ThemeMaterial]controls.CompiledTheme, 4)
		mapping := map[model.ThemeMaterial]string{
			model.MaterialFlat:        "macos",
			model.MaterialLiquidGlass: "liquid-glass",
			model.MaterialMica:        "mica",
			model.MaterialAcrylic:     "acrylic",
		}
		for mat, recipeID := range mapping {
			raw, err := recipes.Read(recipeID)
			if err != nil {
				continue
			}
			ct, err := controls.ReadCompiledTheme(bytes.NewReader(raw))
			if err != nil {
				continue
			}
			compiledThemes[mat] = ct
			if panel, err := compileDialogSurface(raw); err == nil {
				dialogThemes[mat] = panel
			}
		}
	})
	return compiledThemes
}

// DialogWithClose fixes its width at 448 px. Editors, grids and the
// extension browser need the same DeziroUI dialog recipe on a resizable
// surface. Alias that recipe in a private copy of the built-in catalog.
// DeziroUI still paints the fill, border, rounding, blur and shadow.
func compileDialogSurface(raw []byte) (controls.CompiledTheme, error) {
	var catalog map[string]any
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return controls.CompiledTheme{}, err
	}
	modes, _ := catalog["modes"].(map[string]any)
	for _, name := range []string{"light", "dark"} {
		mode, _ := modes[name].(map[string]any)
		book, _ := mode["recipes"].(map[string]any)
		dialog, _ := book["dialog"].(map[string]any)
		normal, _ := dialog["default"].(map[string]any)
		if normal == nil {
			return controls.CompiledTheme{}, fmt.Errorf("missing %s dialog", name)
		}
		// Unlike the built-in dialog, this surface has a custom heading.
		paint := maps.Clone(normal)
		delete(paint, "typography")
		book["window"] = map[string]any{"default": paint}
	}
	data, err := json.Marshal(catalog)
	if err != nil {
		return controls.CompiledTheme{}, err
	}
	return controls.ReadCompiledTheme(bytes.NewReader(data))
}

// MaterialSpec holds resolved visual styling helpers for the active Deziro material × Light/Dark mode.
type MaterialSpec struct {
	Material        model.ThemeMaterial // resolved concrete material (flat/liquid_glass/mica/acrylic)
	RequestedMat    model.ThemeMaterial // user preference (may be "system")
	Dark            bool
	Opacity         float64
	FontStack       string
	Tokens          theme.Tokens
	Preset          presets.Preset
	CanvasBase      style.Color // un-modulated base backdrop color (alpha scaled linearly 0.00..1.00!)
	CanvasBg        style.Color
	RowBg           style.Color
	RowHoverBg      style.Color
	RowBorder       style.Color
	SpecularRim     style.Color // bright top-edge refraction highlight for Liquid Glass (distinct from Acrylic!)
	Hairline        style.Color
	RowRadius       float32
	GlassTint       style.Color
	LowPerformance  bool
	UseGlass        bool
	UseFrostBlur    bool
	SurfaceElevated style.BoxShadow
}

// ClearBackdrop separates the native compositor from the tint drawn by the
// UI. Setting the latter to alpha zero alone still frosts the desktop.
func ClearBackdrop(material model.ThemeMaterial, opacity float64, lowPerformance bool) bool {
	return material != model.MaterialFlat && (lowPerformance || material == model.MaterialLiquidGlass && opacity <= 0)
}

// CanvasBgForOpacity maps the surface slider to an alpha in [0, 1].
// At opacity == 0.00 on translucent materials, alpha is literally 0 (pure transparent vibrancy, ZERO veil!).
// Liquid Glass uses noticeably clearer optical transmittance (0.58x veil) vs matte frosted Acrylic (0.92x veil)!
func (m MaterialSpec) CanvasBgForOpacity(opacity float64) style.Color {
	if m.Material == model.MaterialFlat {
		return m.CanvasBase
	}
	if opacity <= 0 {
		return style.Transparent
	}
	if opacity > 1.0 {
		opacity = 1.0
	}
	effective := opacity
	if m.Material == model.MaterialLiquidGlass {
		// Retain the previous tint up to 92% and interpolate to opaque.
		// Previously the last tick jumped by over 40% of the alpha range.
		effective = opacity*0.58 + max(0, opacity-0.92)*(0.42/0.08)
	}
	if effective >= 1.0 {
		return m.CanvasBase
	}
	return m.CanvasBase.Alpha(float32(effective))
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

// BuildDeziroKit builds BOTH authentic deziro-ui uikit.Kit AND controls.Kit from official ui-presets!
func BuildDeziroKit(prefs AppearancePrefs, systemDark bool) (uikit.Kit, controls.Kit, MaterialSpec) {
	return BuildDeziroKitWithOpacityReader(prefs, systemDark, nil)
}

// BuildDeziroKitWithOpacityReader builds BOTH uikit.Kit and controls.Kit, optionally binding a live
// opacity reader (0..100) so dragging the Opacity slider repaints materials at 60fps with ZERO remounts!
func BuildDeziroKitWithOpacityReader(prefs AppearancePrefs, systemDark bool, opacityReader func() int) (uikit.Kit, controls.Kit, MaterialSpec) {
	dark := ResolveDark(prefs.ThemeMode, systemDark)
	modeStr := "light"
	if dark {
		modeStr = "dark"
	}
	resolvedMat := ResolveMaterial(prefs.Material)
	presetID := materialPresetName(resolvedMat)

	preset := presets.Select(presetID, modeStr)
	tokens := preset.Tokens()
	fontStack := ResolveFontStack(prefs.FontFamily)
	fontFamilies := []string{
		"Segoe UI Variable",
		"Segoe UI",
		"Microsoft YaHei UI",
		"Noto Sans CJK SC",
		"Inter",
		"sans-serif",
	}
	if custom := strings.TrimSpace(prefs.FontFamily); custom != "" {
		fontFamilies = append([]string{custom}, fontFamilies...)
	}
	tokens.FontFamilies = fontFamilies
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

	// Resolve surface opacity (0.00..1.00, default 0.92 ONLY when unset; explicit 0.00 = pure 0% transparency!)
	opacity := prefs.Opacity
	if !prefs.OpacitySet && opacity == 0 {
		opacity = 0.92
	}
	if opacity < 0.0 {
		opacity = 0.0
	}
	if opacity > 1.0 {
		opacity = 1.0
	}
	opacityPct := int(opacity*100 + 0.5)

	// Build authentic uikit.Kit directly from ui-presets catalog
	uk := preset.Kit().WithInterfaceFont(fontStack)
	if opacityReader != nil && resolvedMat != model.MaterialFlat {
		uk = uk.WithSurfaceOpacityReader(opacityReader)
	} else {
		uk = uk.WithSurfaceOpacity(opacityPct)
	}
	if runtime.GOOS == "windows" {
		uk = uk.WithHotkeyPlatform("windows")
	} else {
		uk = uk.WithHotkeyPlatform("linux")
	}

	// Build compiled controls.Kit from ui-presets/recipes
	var kit controls.Kit
	loaded := false
	if ct, ok := loadCompiledThemes()[resolvedMat]; ok {
		if k, err := ct.Kit(modeStr); err == nil {
			kit = k
			loaded = true
		}
	}
	if !loaded {
		kit = controls.NewKit(tokens, dark)
	}
	kit = kit.WithInterfaceFont(fontStack).WithSurfaceOpacity(opacityPct)
	if prefs.LowPerformance {
		kit = kit.WithOpaqueOverlays()
	}
	if prefs.Density == DensityCompact {
		kit = kit.WithCompactControls()
	}

	spec := MaterialSpec{
		Material:       resolvedMat,
		LowPerformance: prefs.LowPerformance,
		RequestedMat:   prefs.Material,
		Dark:           dark,
		Opacity:        opacity,
		FontStack:      fontStack,
		Tokens:         tokens,
		Preset:         preset,
		RowRadius:      10,
	}

	// Row surface opacity keeps cards legible even near 0% window backdrop opacity
	rowAlphaScale := 0.28 + 0.72*opacity

	if dark {
		spec.Hairline = style.RGBA(255, 255, 255, 0.08)
		switch resolvedMat {
		case model.MaterialFlat:
			spec.CanvasBase = style.Hex("#16181e")
			spec.CanvasBg = spec.CanvasBase
			spec.RowBg = style.Hex("#1e212a")
			spec.RowHoverBg = style.Hex("#262a36")
			spec.RowBorder = style.RGBA(255, 255, 255, 0.09)
			spec.RowRadius = 8
		case model.MaterialLiquidGlass:
			// True Liquid Glass (Dark): crystal-clear cool glass refraction + luminous specular top rim + floating shadow!
			spec.CanvasBase = style.Hex("#0d1528")
			spec.CanvasBg = spec.CanvasBgForOpacity(opacity)
			spec.RowBg = style.RGBA(180, 212, 255, float32(0.11*rowAlphaScale))
			spec.RowHoverBg = style.RGBA(195, 224, 255, float32(0.19*rowAlphaScale))
			spec.RowBorder = style.RGBA(200, 228, 255, 0.28)
			spec.SpecularRim = style.RGBA(235, 246, 255, 0.42)
			spec.GlassTint = style.RGBA(120, 175, 255, float32(0.12*rowAlphaScale))
			spec.UseGlass = true
			spec.RowRadius = 14
			spec.SurfaceElevated = style.BoxShadow{X: 0, Y: 6, Blur: 20, Color: style.RGBA(0, 8, 28, 0.36)}
		case model.MaterialMica:
			spec.CanvasBase = style.Hex("#1c1d23")
			spec.CanvasBg = spec.CanvasBgForOpacity(opacity)
			spec.RowBg = style.RGBA(40, 42, 52, float32(0.80*rowAlphaScale))
			spec.RowHoverBg = style.RGBA(54, 57, 70, float32(0.90*rowAlphaScale))
			spec.RowBorder = style.RGBA(255, 255, 255, 0.08)
			spec.RowRadius = 8
		case model.MaterialAcrylic:
			// Classic Matte Frosted Acrylic (Dark): warm neutral milky frosted blur, softer matte cards, NO glass specular sheen!
			spec.CanvasBase = style.Hex("#1e1f24")
			spec.CanvasBg = spec.CanvasBgForOpacity(opacity)
			spec.RowBg = style.RGBA(44, 46, 54, float32(0.76*rowAlphaScale))
			spec.RowHoverBg = style.RGBA(58, 60, 70, float32(0.88*rowAlphaScale))
			spec.RowBorder = style.RGBA(255, 255, 255, 0.10)
			spec.UseFrostBlur = true
			spec.RowRadius = 9
		}
	} else {
		spec.Hairline = style.RGBA(20, 24, 38, 0.08)
		switch resolvedMat {
		case model.MaterialFlat:
			spec.CanvasBase = style.Hex("#f5f6f9")
			spec.CanvasBg = spec.CanvasBase
			spec.RowBg = style.Hex("#ffffff")
			spec.RowHoverBg = style.Hex("#eef1f7")
			spec.RowBorder = style.RGBA(20, 24, 38, 0.09)
			spec.RowRadius = 8
		case model.MaterialLiquidGlass:
			// True Liquid Glass (Light): crystal-clear cool optical glass + bright white specular refraction rim + floating shadow!
			spec.CanvasBase = style.Hex("#e2edff")
			spec.CanvasBg = spec.CanvasBgForOpacity(opacity)
			spec.RowBg = style.RGBA(255, 255, 255, float32(0.56*rowAlphaScale))
			spec.RowHoverBg = style.RGBA(255, 255, 255, float32(0.78*rowAlphaScale))
			spec.RowBorder = style.RGBA(255, 255, 255, 0.82)
			spec.SpecularRim = style.RGBA(255, 255, 255, 0.92)
			spec.GlassTint = style.RGBA(185, 215, 255, float32(0.14*rowAlphaScale))
			spec.UseGlass = true
			spec.RowRadius = 14
			spec.SurfaceElevated = style.BoxShadow{X: 0, Y: 5, Blur: 16, Color: style.RGBA(32, 64, 128, 0.12)}
		case model.MaterialMica:
			spec.CanvasBase = style.Hex("#f3f4f8")
			spec.CanvasBg = spec.CanvasBgForOpacity(opacity)
			spec.RowBg = style.RGBA(255, 255, 255, float32(0.88*rowAlphaScale))
			spec.RowHoverBg = style.RGBA(255, 255, 255, float32(0.98*rowAlphaScale))
			spec.RowBorder = style.RGBA(20, 24, 38, 0.07)
			spec.RowRadius = 8
		case model.MaterialAcrylic:
			// Classic Matte Frosted Acrylic (Light): soft warm-neutral frosted matte blur, NO glossy refraction rim!
			spec.CanvasBase = style.Hex("#eceef2")
			spec.CanvasBg = spec.CanvasBgForOpacity(opacity)
			spec.RowBg = style.RGBA(250, 250, 252, float32(0.84*rowAlphaScale))
			spec.RowHoverBg = style.RGBA(255, 255, 255, float32(0.94*rowAlphaScale))
			spec.RowBorder = style.RGBA(20, 24, 38, 0.09)
			spec.UseFrostBlur = true
			spec.RowRadius = 9
		}
	}

	if prefs.LowPerformance {
		spec.UseGlass, spec.UseFrostBlur = false, false
		spec.SurfaceElevated = style.BoxShadow{}
	}
	return uk, kit, spec
}

// ApplySingleLevelSurface applies crisp single-level Deziro styling to a result row or Launchpad tile
// (ZERO nested cards — never call inside another card!).
func (m MaterialSpec) ApplySingleLevelSurface(el ui.Element, selected bool, accent style.Color, accentSoft style.Color, interactive bool) {
	bg := m.RowBg
	borderCol := m.RowBorder
	if selected {
		bg = accentSoft
		borderCol = accent
	}
	attrs := []style.Attr{
		style.Radius(m.RowRadius),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(borderCol),
	}
	if m.SurfaceElevated.Blur > 0 {
		attrs = append(attrs, style.Shadow(m.SurfaceElevated))
	}
	if interactive {
		hoverBg := m.RowHoverBg
		if selected {
			hoverBg = accentSoft
		}
		attrs = append(attrs, style.Hover(style.Background(hoverBg)))
	}
	el.Style(attrs...)

	if m.UseGlass {
		tint := m.GlassTint
		if selected {
			tint = accent.Alpha(0.18)
		}
		el.Material(glass.Glass{
			Style:       glass.Clear,
			Tint:        tint,
			Interactive: interactive,
			Clarity:     0.72,
		})
	} else if m.UseFrostBlur {
		el.Material(glass.Blur{Radius: 18})
	}
}

// ApplyMaterialPalette overrides MyGo's opaque default Surface palette tokens after uk.Apply(c)
// so EVERY deziro-ui uikit.Button and control inherits authentic translucent Liquid Glass / Acrylic / Mica
// surfaces instead of flat opaque #ffffff boxes (v0.1.5 REG-026).
func ApplyMaterialPalette(pal *ui.Theme, mat MaterialSpec) {
	if pal == nil {
		return
	}
	pal.FontSize, pal.Spacing = float32(mat.Tokens.FontSize), float32(mat.Tokens.Gap)
	if mat.FontStack != "" {
		pal.Font = mat.FontStack
	}
	if mat.Material != model.MaterialFlat {
		pal.Background = style.Transparent
	}
	switch mat.Material {
	case model.MaterialLiquidGlass:
		if mat.Dark {
			pal.Surface = style.RGBA(42, 56, 82, 0.52)
			pal.SurfaceHover = style.RGBA(62, 82, 118, 0.68)
			pal.SurfacePressed = style.RGBA(78, 102, 144, 0.78)
			pal.Border = style.RGBA(200, 228, 255, 0.22)
		} else {
			pal.Surface = style.RGBA(255, 255, 255, 0.48)
			pal.SurfaceHover = style.RGBA(255, 255, 255, 0.72)
			pal.SurfacePressed = style.RGBA(223, 238, 255, 0.82)
			pal.Border = style.RGBA(58, 58, 66, 0.14)
		}
	case model.MaterialAcrylic:
		if mat.Dark {
			pal.Surface = style.RGBA(46, 48, 58, 0.66)
			pal.SurfaceHover = style.RGBA(62, 65, 78, 0.80)
			pal.SurfacePressed = style.RGBA(74, 78, 92, 0.88)
		} else {
			pal.Surface = style.RGBA(248, 249, 252, 0.70)
			pal.SurfaceHover = style.RGBA(255, 255, 255, 0.86)
			pal.SurfacePressed = style.RGBA(230, 236, 246, 0.90)
		}
	case model.MaterialMica:
		if mat.Dark {
			pal.Surface = style.RGBA(42, 44, 54, 0.72)
			pal.SurfaceHover = style.RGBA(56, 59, 72, 0.84)
			pal.SurfacePressed = style.RGBA(68, 72, 88, 0.90)
		} else {
			pal.Surface = style.RGBA(252, 253, 255, 0.74)
			pal.SurfaceHover = style.RGBA(255, 255, 255, 0.88)
			pal.SurfacePressed = style.RGBA(232, 238, 248, 0.92)
		}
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
