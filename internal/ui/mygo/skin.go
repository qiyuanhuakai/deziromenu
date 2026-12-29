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
	cutRows                    *[2]cutRow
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
	p.rowBg, p.rowBorder, p.rowRadius = recipeColor(cards.Frame.Fill), recipeColor(cards.Frame.Border), cards.Frame.Radius
	if g := cards.Frame.Gradient; g != nil {
		p.rowBg = recipeColor(g.From)
	}
	p.rowHover = p.rowBg
	if cards.Hover != nil {
		p.rowHover = recipeColor(cards.Hover.Fill)
	}
	// A list of idle rows should show the same tint as the canvas. Keep
	// the recipe's edges, interactive states and small button faces.
	if cards.Frame.LiquidGlass {
		cards.Frame.Fill, cards.Frame.Shadows = [4]uint8{}, nil
	}
	if cards.Frame.Chamfer != nil {
		p.cutRows = &[2]cutRow{
			{normal: cards.Frame, hover: cards.Hover, pressed: cards.Pressed},
			{normal: cards.Selected},
		}
	}
	p.rows = skinRows(&cards, false)
	p.simpleRows = skinRows(&cards, true)
	form := a.Form()
	p.tab = style.Of(skinFrame(&form.Segment, true), style.Hover(skinFrame(&form.SegmentHover, true)))
	p.selectedTab = skinFrame(&form.SelectedSegment, true)
	p.tabText, p.selectedText = recipeColor(form.Segment.Text), recipeColor(form.SelectedSegment.Text)
	return p, nil
}

func compileMaterial(mat model.ThemeMaterial) (*compiledMaterial, error) {
	// Preserve the persisted DeziroMenu IDs when selecting upstream recipes.
	id := string(mat)
	switch mat {
	case model.MaterialFlat:
		id = "macos"
	case model.MaterialLiquidGlass:
		id = "liquid-glass"
	}
	data, err := themes.Read(id)
	if err != nil {
		return nil, err
	}
	recipe, err := controls.ReadCompiledTheme(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	raw, err := themes.ReadSkin(id)
	if err != nil {
		return nil, err
	}
	skin, err := desktop.CompileSkin(recipe, raw, nil)
	if err != nil {
		return nil, err
	}
	result := &compiledMaterial{CompiledTheme: recipe, skin: &skin}
	if result.light, err = readSkinPaint(skin, "light"); err != nil {
		return nil, err
	}
	if result.dark, err = readSkinPaint(skin, "dark"); err != nil {
		return nil, err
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

// WindowRadius is in DIPs. Follow the selected desktop skin.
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

// The launcher's virtual rows keep their own children and focus handling.
// MyGo's rectangular borders would fill the two cut corners of a Sci-Fi
// card. Use the skin's state-specific outline and colors in one pass.
type cutRow struct {
	normal         theme.WidgetStyle
	hover, pressed *theme.WidgetStyle
}

func (r *cutRow) PaintMaterial(p *ui.Painter, box ui.Rect, _ [4]float32) {
	face := &r.normal
	if r.pressed != nil && p.Pressed() {
		face = r.pressed
	} else if r.hover != nil && p.Hovered() {
		face = r.hover
	}
	if box.W < 2 || box.H < 2 {
		return
	}
	width := face.BorderWidth
	left, top := box.X+width/2, box.Y+width/2
	right, bottom := box.X+box.W-width/2, box.Y+box.H-width/2
	var cut float32
	if face.Chamfer != nil {
		cut = min(face.Chamfer.Size, box.H/3, box.W/5)
	}
	var outline ui.Path
	outline.MoveTo(left, top).LineTo(right-cut, top).LineTo(right, top+cut).
		LineTo(right, bottom).LineTo(left+cut, bottom).LineTo(left, bottom-cut).Close()
	p.FillPath(&outline, recipeColor(face.Fill))
	p.StrokePath(&outline, width, recipeColor(face.Border))
	if cut > 0 {
		mark := recipeColor(face.Chamfer.Color)
		p.Fill(ui.Rect{X: box.X, Y: box.Y, W: 2 * cut, H: 2}, mark, 0)
		p.Fill(ui.Rect{X: right - cut, Y: box.Y + box.H - 2, W: cut, H: 2}, mark, 0)
	}
}

func (m MaterialSpec) styleSkinRow(el ui.Element, selected func() bool) ui.Element {
	index := func() int {
		if selected != nil && selected() {
			return 1
		}
		return 0
	}
	rows := &m.skin.rows
	if m.LowPerformance || m.solidWindow {
		rows = &m.skin.simpleRows
	} else if cut := m.skin.cutRows; cut != nil {
		return el.Style(style.BorderWidth(cut[0].normal.BorderWidth), style.BorderColor(style.Transparent)).
			MaterialFunc(func() ui.Material { return &cut[index()] })
	}
	if selected == nil {
		return el.Style(rows[0])
	}
	return el.Style(style.Dynamic(func() style.Attr { return rows[index()] }))
}

func (m MaterialSpec) tabPaint(active bool) (style.Attr, style.Color) {
	if active {
		return m.skin.selectedTab, m.skin.selectedText
	}
	return m.skin.tab, m.skin.tabText
}
