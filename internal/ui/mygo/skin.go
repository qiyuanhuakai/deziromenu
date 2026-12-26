package mygoui

import (
	"bytes"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/desktop"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/themes"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Decode only the selected recipe. The embedded desktop skins supply the
// host's window, tabs and list paint as well as the standard control patterns.
type compiledMaterial struct {
	controls.CompiledTheme
	skin        *desktop.Skin
	light, dark *skinPaint
}

type skinPaint struct {
	rows                       [2]style.Attr
	simpleRows                 [2]style.Attr
	window                     theme.WidgetStyle
	backdrop, solid            desktop.Backdrop
	rowBg, rowHover, rowBorder style.Color
	rowRadius                  float32
	tab, selectedTab           style.Attr
	tabText, selectedText      style.Color
}

func readSkinPaint(skin desktop.Skin, mode string) (*skinPaint, error) {
	p := &skinPaint{}
	var err error
	if p.window, err = skin.Window(mode, true); err != nil {
		return nil, err
	}
	if p.backdrop, err = skin.Backdrop(mode, true); err != nil {
		return nil, err
	}
	if p.solid, err = skin.Backdrop(mode, false); err != nil {
		return nil, err
	}
	a, err := skin.Appearance(mode)
	if err != nil {
		return nil, err
	}
	// Retain the paint used by the launcher, not the entire card/form
	// catalogs. The virtual list can share these immutable attributes.
	cards := a.Cards()
	p.rows = skinRows(&cards, false)
	p.simpleRows = skinRows(&cards, true)
	p.rowBg, p.rowBorder, p.rowRadius = recipeColor(cards.Frame.Fill), recipeColor(cards.Frame.Border), cards.Frame.Radius
	if g := cards.Frame.Gradient; g != nil {
		p.rowBg = recipeColor(g.From)
	}
	p.rowHover = p.rowBg
	if cards.Hover != nil {
		p.rowHover = recipeColor(cards.Hover.Fill)
	}
	form := a.Form()
	p.tab = style.Of(skinFrame(&form.Segment, true), style.Hover(skinFrame(&form.SegmentHover, true)))
	p.selectedTab = skinFrame(&form.SelectedSegment, true)
	p.tabText, p.selectedText = recipeColor(form.Segment.Text), recipeColor(form.SelectedSegment.Text)
	return p, nil
}

func compileMaterial(mat model.ThemeMaterial) (*compiledMaterial, error) {
	var data []byte
	var err error
	switch mat {
	case model.MaterialFlat:
		data = flatRecipe
	case model.MaterialLiquidGlass:
		data = glassRecipe
	default:
		data, err = themes.Read(string(mat))
		if err != nil {
			return nil, err
		}
	}
	recipe, err := controls.ReadCompiledTheme(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	result := &compiledMaterial{CompiledTheme: recipe}
	if mat == model.MaterialCove || mat == model.MaterialFolio {
		raw, err := themes.ReadSkin(string(mat))
		if err != nil {
			return nil, err
		}
		skin, err := desktop.CompileSkin(recipe, raw, nil)
		if err != nil {
			return nil, err
		}
		result.skin = &skin
		if result.light, err = readSkinPaint(skin, "light"); err != nil {
			return nil, err
		}
		if result.dark, err = readSkinPaint(skin, "dark"); err != nil {
			return nil, err
		}
	}
	return result, nil
}

var loadCompiledThemes = sync.OnceValue(func() map[model.ThemeMaterial]func() (*compiledMaterial, error) {
	compiled := make(map[model.ThemeMaterial]func() (*compiledMaterial, error))
	for _, mat := range model.ValidThemeMaterials() {
		compiled[mat] = sync.OnceValues(func() (*compiledMaterial, error) { return compileMaterial(mat) })
	}
	return compiled
})

// WindowRadius is in DIPs. Keep the legacy host radius for the two MIT recipes.
func WindowRadius(mat model.ThemeMaterial) float32 {
	if load := loadCompiledThemes()[ResolveMaterial(mat)]; load != nil {
		if compiled, err := load(); err == nil && compiled.light != nil {
			return compiled.light.window.Radius
		}
	}
	return 14
}

// Custom search rows retain their own virtual-list dimensions and pointer
// handlers. Project only the Native paint, leaving layout and focus alone.
func skinFrame(w *theme.WidgetStyle, simple bool) style.Attr {
	border := style.BorderWidth(w.BorderWidth)
	if sides := w.BorderWidths; sides != nil {
		border = style.BorderWidth(sides[0], sides[1:]...)
	}
	attrs := []style.Attr{style.Radius(w.Radius), border, style.BorderColor(recipeColor(w.Border)), style.Background(recipeColor(w.Fill))}
	if gradient := w.Gradient; gradient != nil {
		if simple {
			attrs = append(attrs, style.Background(recipeColor(gradient.From)))
		} else {
			attrs = append(attrs, ui.GradientFill(ui.LinearGradient{From: recipeColor(gradient.From), To: recipeColor(gradient.To), Angle: gradient.Angle}))
		}
	} else {
		attrs = append(attrs, ui.GradientFill(nil))
	}
	if !simple && len(w.Shadows) > 0 {
		shadows := make([]style.BoxShadow, 0, len(w.Shadows))
		for _, s := range w.Shadows {
			v := s.Values
			shadows = append(shadows, style.BoxShadow{X: v[0], Y: v[1], Blur: v[2], Spread: v[3], Color: recipeColor(s.Color), Inset: s.Inset})
		}
		attrs = append(attrs, style.Shadow(shadows))
	}
	return style.Of(attrs...)
}

func skinRows(cards *theme.CardAppearance, simple bool) [2]style.Attr {
	normal := []style.Attr{skinFrame(&cards.Frame, simple)}
	if cards.Hover != nil {
		normal = append(normal, style.Hover(skinFrame(cards.Hover, simple)))
	}
	if cards.Pressed != nil {
		normal = append(normal, style.Pressed(skinFrame(cards.Pressed, simple)))
	}
	return [2]style.Attr{style.Of(normal...), skinFrame(&cards.Selected, simple)}
}

func (m MaterialSpec) hasSkinPaint() bool { return m.skin != nil && !m.highContrast }

func (m MaterialSpec) rowPaint(selected bool) style.Attr {
	rows := m.skin.rows
	if m.LowPerformance || m.solidWindow {
		rows = m.skin.simpleRows
	}
	if selected {
		return rows[1]
	}
	return rows[0]
}

func (m MaterialSpec) tabPaint(active bool) (style.Attr, style.Color) {
	if active {
		return m.skin.selectedTab, m.skin.selectedText
	}
	return m.skin.tab, m.skin.tabText
}
