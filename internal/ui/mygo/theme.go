package mygoui

import (
	"bytes"
	"strings"
	"sync"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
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

// AppearancePrefs mirrors user appearance settings applied onto compiled deziro-ui recipes.
type AppearancePrefs struct {
	Material      model.ThemeMaterial
	ThemeMode     ThemeMode
	Density       Density
	FontScale     float32
	ReducedMotion bool
	BlurAvailable bool
}

// DefaultAppearancePrefs returns the v0.1.0 Deziro default (Liquid Glass + Follow System).
func DefaultAppearancePrefs() AppearancePrefs {
	return AppearancePrefs{
		Material:      model.MaterialLiquidGlass,
		ThemeMode:     ThemeFollowSystem,
		Density:       DensityComfortable,
		FontScale:     1.0,
		ReducedMotion: false,
		BlurAvailable: true,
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

// deziroFontStack provides crisp CJK + Latin + Esperanto diacritic rendering on Windows and Linux.
const deziroFontStack = "Segoe UI Variable, Segoe UI, Microsoft YaHei UI, Noto Sans CJK SC, Inter, sans-serif"

var (
	compiledOnce   sync.Once
	compiledThemes map[model.ThemeMaterial]controls.CompiledTheme
)

func loadCompiledThemes() map[model.ThemeMaterial]controls.CompiledTheme {
	compiledOnce.Do(func() {
		compiledThemes = make(map[model.ThemeMaterial]controls.CompiledTheme, 4)
		mapping := map[model.ThemeMaterial]string{
			model.MaterialFlat:        "macos",        // FlatWhite (平白)
			model.MaterialLiquidGlass: "liquid-glass", // Liquid Glass (液态玻璃)
			model.MaterialMica:        "mica",         // Mica (云母)
			model.MaterialAcrylic:     "acrylic",      // Acrylic (亚克力)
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
		}
	})
	return compiledThemes
}

// MaterialSpec holds resolved visual styling helpers for the active Deziro material × Light/Dark mode.
type MaterialSpec struct {
	Material     model.ThemeMaterial
	Dark         bool
	Tokens       theme.Tokens
	CanvasFrom   style.Color
	CanvasTo     style.Color
	CardBg       style.Color
	CardHoverBg  style.Color
	CardBorder   style.Color
	CardRadius   float32
	GlassTint    style.Color
	UseGlass     bool
	UseFrostBlur bool
	CardShadow   style.BoxShadow
}

// BuildKit constructs a compiled deziro-ui Native controls.Kit plus MaterialSpec for the active theme.
func BuildKit(prefs AppearancePrefs, systemDark bool) (controls.Kit, theme.Tokens, bool) {
	kit, spec := BuildMaterialKit(prefs, systemDark)
	return kit, spec.Tokens, spec.Dark
}

// BuildMaterialKit resolves the authentic compiled deziro-ui controls.Kit and surface material spec.
func BuildMaterialKit(prefs AppearancePrefs, systemDark bool) (controls.Kit, MaterialSpec) {
	dark := ResolveDark(prefs.ThemeMode, systemDark)
	modeStr := "light"
	if dark {
		modeStr = "dark"
	}
	mat := prefs.Material
	if !mat.IsValid() {
		mat = model.MaterialLiquidGlass
	}

	tokens := theme.Select(modeStr)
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
		tokens.RowHeight = 42
		tokens.Padding = 10
		tokens.Gap = 6
	} else {
		tokens.Padding = 14
		tokens.Gap = 10
	}

	// Load compiled deziro-ui preset recipe (FlatWhite / Liquid Glass / Mica / Acrylic)
	var kit controls.Kit
	loaded := false
	if ct, ok := loadCompiledThemes()[mat]; ok {
		if k, err := ct.Kit(modeStr); err == nil {
			kit = k
			loaded = true
		}
	}
	if !loaded {
		kit = controls.NewKit(tokens, dark)
	}
	kit = kit.WithInterfaceFont(deziroFontStack)
	if prefs.Density == DensityCompact {
		kit = kit.WithCompactControls()
	}
	if mat == model.MaterialFlat || !prefs.BlurAvailable {
		kit = kit.WithOpaqueOverlays()
	}

	spec := buildMaterialSpec(mat, dark, tokens)
	return kit, spec
}

func buildMaterialSpec(mat model.ThemeMaterial, dark bool, tokens theme.Tokens) MaterialSpec {
	spec := MaterialSpec{
		Material:   mat,
		Dark:       dark,
		Tokens:     tokens,
		CardRadius: 12,
	}
	switch mat {
	case model.MaterialLiquidGlass:
		spec.CardRadius = 14
		spec.UseGlass = true
		if dark {
			// Deep Deziro indigo-violet ambient backdrop so Liquid Glass refraction & luminous rims pop
			spec.CanvasFrom = style.Hex("#161830")
			spec.CanvasTo = style.Hex("#0f1324")
			spec.CardBg = style.RGBA(38, 42, 74, 0.56)
			spec.CardHoverBg = style.RGBA(56, 63, 108, 0.70)
			spec.CardBorder = style.RGBA(189, 185, 255, 0.24)
			spec.GlassTint = style.RGBA(36, 40, 72, 0.34)
			spec.CardShadow = style.BoxShadow{X: 0, Y: 6, Blur: 18, Color: style.RGBA(6, 8, 22, 0.45)}
		} else {
			spec.CanvasFrom = style.Hex("#eef2ff")
			spec.CanvasTo = style.Hex("#e6f4f1")
			spec.CardBg = style.RGBA(255, 255, 255, 0.72)
			spec.CardHoverBg = style.RGBA(255, 255, 255, 0.88)
			spec.CardBorder = style.RGBA(255, 255, 255, 0.85)
			spec.GlassTint = style.RGBA(255, 255, 255, 0.38)
			spec.CardShadow = style.BoxShadow{X: 0, Y: 4, Blur: 14, Color: style.RGBA(38, 41, 102, 0.10)}
		}

	case model.MaterialMica:
		spec.CardRadius = 10
		if dark {
			spec.CanvasFrom = style.Hex("#1d1e24")
			spec.CanvasTo = style.Hex("#23242c")
			spec.CardBg = style.RGBA(44, 46, 56, 0.86)
			spec.CardHoverBg = style.RGBA(56, 59, 72, 0.94)
			spec.CardBorder = style.RGBA(255, 255, 255, 0.09)
			spec.CardShadow = style.BoxShadow{X: 0, Y: 2, Blur: 8, Color: style.RGBA(0, 0, 0, 0.28)}
		} else {
			spec.CanvasFrom = style.Hex("#f3f5fa")
			spec.CanvasTo = style.Hex("#edf1f7")
			spec.CardBg = style.RGBA(255, 255, 255, 0.84)
			spec.CardHoverBg = style.RGBA(255, 255, 255, 0.96)
			spec.CardBorder = style.Hex("#d9dfe9")
			spec.CardShadow = style.BoxShadow{X: 0, Y: 2, Blur: 6, Color: style.RGBA(18, 24, 40, 0.06)}
		}

	case model.MaterialAcrylic:
		spec.CardRadius = 12
		spec.UseFrostBlur = true
		if dark {
			spec.CanvasFrom = style.Hex("#1a1c28")
			spec.CanvasTo = style.Hex("#151923")
			spec.CardBg = style.RGBA(36, 40, 54, 0.72)
			spec.CardHoverBg = style.RGBA(48, 54, 72, 0.84)
			spec.CardBorder = style.RGBA(165, 175, 210, 0.20)
			spec.CardShadow = style.BoxShadow{X: 0, Y: 6, Blur: 16, Color: style.RGBA(0, 0, 0, 0.36)}
		} else {
			spec.CanvasFrom = style.Hex("#edf2fc")
			spec.CanvasTo = style.Hex("#f5f7fc")
			spec.CardBg = style.RGBA(255, 255, 255, 0.74)
			spec.CardHoverBg = style.RGBA(255, 255, 255, 0.90)
			spec.CardBorder = style.Hex("#cdd8ea")
			spec.CardShadow = style.BoxShadow{X: 0, Y: 4, Blur: 12, Color: style.RGBA(30, 50, 90, 0.08)}
		}

	default: // MaterialFlat (平白 FlatWhite)
		spec.CardRadius = 10
		if dark {
			spec.CanvasFrom = style.Hex("#1c1d21")
			spec.CanvasTo = style.Hex("#1c1d21")
			spec.CardBg = style.Hex("#26272c")
			spec.CardHoverBg = style.Hex("#2f3138")
			spec.CardBorder = style.Hex("#3a3c44")
			spec.CardShadow = style.BoxShadow{X: 0, Y: 1, Blur: 3, Color: style.RGBA(0, 0, 0, 0.22)}
		} else {
			spec.CanvasFrom = style.Hex("#f5f6f8")
			spec.CanvasTo = style.Hex("#f5f6f8")
			spec.CardBg = style.Hex("#ffffff")
			spec.CardHoverBg = style.Hex("#f9fafc")
			spec.CardBorder = style.Hex("#dde1e8")
			spec.CardShadow = style.BoxShadow{X: 0, Y: 1, Blur: 3, Color: style.RGBA(15, 23, 42, 0.05)}
		}
	}
	return spec
}

// ApplyCardSurface applies the active material's card decoration (Liquid Glass refraction, Acrylic frost, Mica elevation, or Flat hairline).
func (m MaterialSpec) ApplyCardSurface(el ui.Element, selected bool, accent style.Color, accentSoft style.Color, interactive bool) ui.Element {
	border := m.CardBorder
	bg := m.CardBg
	if selected {
		border = accent
		bg = accentSoft
	}
	el.Style(
		style.Radius(m.CardRadius),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.Shadow(m.CardShadow),
	)
	if m.UseGlass && !selected {
		el.Material(glass.Glass{
			Style:       glass.Regular,
			Tint:        m.GlassTint,
			Interactive: interactive,
			Clarity:     0.45,
		})
	} else if m.UseFrostBlur && !selected {
		el.Style(style.Background(bg))
		el.Material(glass.Blur{Radius: 12})
	} else {
		el.Style(style.Background(bg))
	}
	return el
}

// ApplyCanvasStyle applies the root window backdrop (gradient for Liquid Glass/Mica/Acrylic, crisp solid for Flat).
func (m MaterialSpec) ApplyCanvasStyle() style.Attr {
	if m.CanvasFrom == m.CanvasTo {
		return style.Background(m.CanvasFrom)
	}
	return ui.GradientFill(ui.LinearGradient{
		From:  m.CanvasFrom,
		To:    m.CanvasTo,
		Angle: 135,
	})
}

// SemanticColors derives semantic status colors from the active theme palette.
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
	MintAccent  style.Color
}

// DeriveSemanticColors builds theme-appropriate semantic accents from the active palette.
func DeriveSemanticColors(p *ui.Theme) SemanticColors {
	if p != nil && p.Dark {
		return SemanticColors{
			SurfaceAlt:  style.RGBA(48, 52, 72, 0.72),
			BadgeBg:     style.RGBA(62, 68, 94, 0.85),
			BadgeText:   p.TextMuted,
			WarnBg:      style.Hex("#3b311d"),
			WarnBorder:  style.Hex("#9a6f1d"),
			WarnText:    style.Hex("#f5d07a"),
			ErrorBg:     style.Hex("#3e2226"),
			ErrorBorder: style.Hex("#b84752"),
			ErrorText:   style.Hex("#ffb3b8"),
			OkBg:        style.Hex("#1c382c"),
			OkText:      style.Hex("#8be2d3"),
			AccentSoft:  style.RGBA(90, 128, 224, 0.28),
			MintAccent:  style.Hex("#8be2d3"),
		}
	}
	var textMuted, selection style.Color
	if p != nil {
		textMuted = p.TextMuted
		selection = p.Selection
	} else {
		textMuted = style.Hex("#636366")
		selection = style.Hex("#dfedff")
	}
	return SemanticColors{
		SurfaceAlt:  style.RGBA(243, 245, 252, 0.88),
		BadgeBg:     style.Hex("#ebeff7"),
		BadgeText:   textMuted,
		WarnBg:      style.Hex("#fff7e0"),
		WarnBorder:  style.Hex("#d99a1e"),
		WarnText:    style.Hex("#7c5200"),
		ErrorBg:     style.Hex("#fdecec"),
		ErrorBorder: style.Hex("#d64545"),
		ErrorText:   style.Hex("#991b1b"),
		OkBg:        style.Hex("#e5f8f2"),
		OkText:      style.Hex("#166534"),
		AccentSoft:  selection,
		MintAccent:  style.Hex("#2e9e90"),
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

// ParseThemeMode normalizes persisted theme/color-scheme strings.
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

// ParseMaterial normalizes persisted material strings.
func ParseMaterial(raw string) model.ThemeMaterial {
	m := model.ThemeMaterial(strings.ToLower(strings.TrimSpace(raw)))
	if m.IsValid() {
		return m
	}
	return model.MaterialLiquidGlass
}

// ParseDensity normalizes persisted density strings.
func ParseDensity(raw string) Density {
	if strings.EqualFold(strings.TrimSpace(raw), "compact") {
		return DensityCompact
	}
	return DensityComfortable
}
