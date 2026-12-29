package mygoui

import (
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
	if mat = mat.Migrate(); mat.IsValid() {
		return mat
	}
	return model.MaterialFlat
}

// deziroFontStack provides crisp CJK + Latin + Esperanto diacritic rendering on Windows and Linux.
const deziroFontStack = "Segoe UI Variable, Segoe UI, Microsoft YaHei UI, Noto Sans CJK SC, Inter, sans-serif"

// MaterialSpec holds resolved visual styling helpers for the active Deziro material × Light/Dark mode.
type MaterialSpec struct {
	Material       model.ThemeMaterial
	Dark           bool
	FontStack      string
	Tokens         theme.Tokens
	kit            controls.Kit
	skin           *skinPaint
	windowFill     style.Color // DesktopWindow tint, before the user opacity override
	RowBg          style.Color
	RowHoverBg     style.Color
	RowBorder      style.Color
	Hairline       style.Color
	RowRadius      float32
	LowPerformance bool
	UseGlass       bool
	solidWindow    bool
	highContrast   bool
}

// WantsSystemBlur is independent of the window's alpha surface. Liquid
// Glass always shows the desktop through a single tint, with no OS blur.
func WantsSystemBlur(material model.ThemeMaterial, opacity float64, lowPerformance bool) bool {
	return material == model.MaterialCove && !lowPerformance && opacity > 0 && opacity < 1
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
		m.highContrast = true
		palette := m.kit.Theme(c)
		m.windowFill = palette.Background
		m.RowBg, m.RowHoverBg = palette.Surface, palette.SurfaceHover
		m.RowBorder, m.Hairline = palette.Border, palette.Border
	}
	return m
}

// CanvasBgForOpacity resolves the base tint before any skin lighting.
func (m MaterialSpec) CanvasBgForOpacity(opacity float64) style.Color {
	if !m.Material.Translucent() || m.solidWindow {
		return m.windowFill
	}
	if opacity <= 0 {
		return style.Transparent
	}
	if m.Material == model.MaterialCove {
		if opacity >= 1 {
			return recipeColor(m.kit.DesktopWindow(false).Fill)
		}
		return m.windowFill.Alpha(float32(opacity))
	}
	fill := m.windowFill
	fill.A = uint8(min(1.0, opacity)*255 + 0.5)
	return fill
}

// paintWindow binds only the paint to the live slider and compositor status.
// A zero tint deliberately bypasses both blur and the usual opaque fallback.
// System accessibility preferences and the low-cost Cove path take priority.
func (m MaterialSpec) paintWindow(el ui.Element, opacity *ui.Signal[float64], available *ui.Signal[bool]) {
	if m.skin == nil || m.Material == model.MaterialLiquidGlass {
		el.Style(style.Background(func() style.Color { return m.CanvasBgForOpacity(opacity.Get() / 100) }))
		return
	}
	w := m.skin.window
	el.Style(style.Radius(w.Radius), style.BorderWidth(w.BorderWidth), style.BorderColor(recipeColor(w.Border)))
	if m.solidWindow {
		el.Style(style.Background(m.windowFill))
		return
	}
	if !m.Material.Translucent() {
		el.Material(m.skin.solid)
		return
	}
	el.MaterialFunc(func() ui.Material {
		return m.coveBackdrop(int(opacity.Get()+.5), available.Get())
	})
}

func (m MaterialSpec) coveBackdrop(pct int, available bool) desktop.Backdrop {
	if pct >= 100 || (!available && pct > 0) || m.solidWindow {
		return m.skin.solid
	}
	b := m.skin.backdrop
	b.Opacity = max(0, pct)
	return b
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
	compiled, err := loadCompiledThemes()[resolvedMat]()
	if err != nil {
		resolvedMat = model.MaterialFlat
		compiled, _ = loadCompiledThemes()[resolvedMat]()
	}
	var kit controls.Kit
	if compiled != nil {
		kit, err = compiled.Kit(modeStr)
	}
	if compiled == nil || err != nil {
		kit = controls.NewKit(base, dark)
		compiled = &compiledMaterial{}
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
	if resolvedMat.Translucent() {
		kit = kit.WithSurfaceOpacity(opacityPct)
		if opacityReader == nil {
			opacityReader = func() int { return opacityPct }
		}
		host.SurfaceOpacity = opacityReader
		if resolvedMat == model.MaterialLiquidGlass {
			// Sampling the desktop as an in-window image makes the glass
			// shader write an opaque pixel even on a clear canvas.
			host.TransparentCanvas = func() bool { return true }
		}
	}
	if prefs.LowPerformance || resolvedMat == model.MaterialFolio {
		kit = kit.WithOpaqueOverlays()
	}
	if prefs.Density == DensityCompact {
		kit = kit.WithCompactControls()
	}
	var styles desktop.Styles
	var skin *skinPaint
	if compiled.skin != nil {
		styles, err = desktop.FromSkin(*compiled.skin, modeStr, tokens, host, nil)
		if err == nil {
			skin = compiled.light
			if dark {
				skin = compiled.dark
			}
		}
	}
	if styles == nil {
		styles = desktop.FromRecipe(kit, tokens, host, nil)
	}
	form := styles.Form
	if resolvedMat == model.MaterialLiquidGlass && skin != nil {
		// Sections span most of the window. Retain the native form layout,
		// controls and separators without a second sheet of tinted glass.
		form = func() *patterns.Form {
			appearance, err := compiled.skin.Appearance(modeStr)
			if err != nil {
				return styles.Form()
			}
			look := appearance.Form()
			for _, frame := range []*theme.WidgetStyle{&look.Frame, &look.ExpandedFrame} {
				frame.Fill, frame.FillRange = [4]uint8{}, nil
				frame.LiquidGlass, frame.Shadows = false, nil
			}
			return patterns.NewForm(look, fontStack, opacityReader).WithRecipe(&kit)
		}
	}
	uk := desktopKit{
		Styles:  styles,
		form:    sync.OnceValue(form),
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
		UseGlass:       resolvedMat.Translucent() && !prefs.LowPerformance,
		skin:           skin,
	}
	// Only the recipe owns the colors of the window, cards and separators.
	// The opaque background token is reserved for non-composited windows.
	spec.solidWindow = resolvedMat == model.MaterialCove && prefs.LowPerformance
	spec.windowFill = recipeColor(kit.DesktopWindow(resolvedMat.Translucent() && !spec.solidWindow).Fill)
	if skin != nil {
		spec.RowBg, spec.RowHoverBg = skin.rowBg, skin.rowHover
		spec.RowBorder, spec.RowRadius = skin.rowBorder, skin.rowRadius
	} else {
		baseStyle := theme.WidgetStyle{Opacity: 1}
		card := kit.DesktopPaint("card", baseStyle, controls.DesktopState{})
		hover := kit.DesktopPaint("card", baseStyle, controls.DesktopState{Hovered: true})
		spec.RowBg, spec.RowHoverBg = recipeColor(card.Fill), recipeColor(hover.Fill)
		spec.RowBorder, spec.RowRadius = recipeColor(card.Border), card.Radius
	}
	spec.Hairline = spec.RowBorder
	return uk, kit, spec
}

// A second glass pass over the transparent window can turn pinned apps
// black. Pins are small buttons and keep their own contrast fill.
func (m MaterialSpec) styleQuickPin(el ui.Element) {
	if m.hasSkinPaint() && m.Material != model.MaterialLiquidGlass {
		m.styleSkinRow(el, nil)
		return
	}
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
	// MyGo defaults InverseText to Background. Cove's background is
	// translucent, but its text over a dark tooltip must be fully legible.
	if !pal.InverseText.IsSet() {
		pal.InverseText = pal.Resolve(style.Palette.Background)
		pal.InverseText.A = 255
	}
	if mat.highContrast {
		return
	}
	button := func(state controls.DesktopState) style.Color {
		paint := mat.kit.DesktopPaint("button", theme.WidgetStyle{Opacity: 1}, state)
		return recipeColor(paint.Fill)
	}
	pal.Surface = button(controls.DesktopState{})
	pal.SurfaceHover = button(controls.DesktopState{Hovered: true})
	pal.SurfacePressed = button(controls.DesktopState{Pressed: true})
	if border, ok := mat.kit.PaletteColor("border"); ok {
		pal.Border = recipeColor(border)
	}
	if hover, ok := mat.kit.PaletteColor("actionHover"); ok {
		pal.AccentHover = recipeColor(hover)
	}
	if down, ok := mat.kit.PaletteColor("actionDown"); ok {
		pal.AccentPressed = recipeColor(down)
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
