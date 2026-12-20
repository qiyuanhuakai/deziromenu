package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Dialogs and settings share the same hit target, inset and type scale.
// Use color for emphasis so switching state never shifts adjacent controls.
func controlHeight(p *ui.Theme) float32 {
	return max(30, p.FontSize+12+p.Spacing)
}

// Single-line preset fields reserve vertical padding for their default
// size. Let the native text editor center larger glyphs in the same frame.
func fieldType(c *ui.Context) style.Attr {
	return style.Of(style.FontSize(func() float32 { return c.Theme().FontSize }), style.PaddingTop(0), style.PaddingBottom(0))
}

func secondary(c *ui.Context, label string, disabled bool) ui.Element {
	return textButton(c, label, disabled, false, false)
}
func primary(c *ui.Context, label string, disabled bool) ui.Element {
	return textButton(c, label, disabled, true, false)
}
func destructive(c *ui.Context, label string, disabled bool) ui.Element {
	return textButton(c, label, disabled, false, true)
}
func textButton(c *ui.Context, label string, disabled, accent, danger bool) ui.Element {
	b := ui.ButtonBase().Label(label).FocusRing(true).Disabled(disabled)
	styleTextButton(c, b, label, accent, danger)
	return b
}

// DialogActions supplies its own button, including the key, dismissal,
// disabled state and initial focus. Use the same presentation in both cases.
func styleTextButton(c *ui.Context, b ui.Element, label string, accent, danger bool) {
	p := ui.Untrack(c.Theme)
	bg, fg, outline := p.Surface, p.Text, p.Border
	hover, pressed := p.SurfaceHover, p.SurfacePressed
	if accent {
		bg, fg, outline = p.Accent, p.AccentText, p.Accent
		hover, pressed = p.AccentHover, p.AccentPressed
	} else if danger {
		fg, hover, pressed = p.Danger, p.Danger.Alpha(.10), p.Danger.Alpha(.18)
	}
	b.Style(
		style.Height(controlHeight(p)), style.Padding(0, p.Spacing+5), style.Shrink(0),
		style.Align(style.Center), style.Justify(style.Center), style.Radius(8),
		style.BorderWidth(1), style.BorderColor(outline), style.Background(bg),
		style.Cursor(style.CursorPointer), style.Hover(style.Background(hover)),
		style.Pressed(style.Background(pressed)), style.Disabled(style.Opacity(.48), style.Cursor(style.CursorDefault)))
	b.Children(func() {
		ui.Text(label).PassThrough(true).Style(style.FontSize(p.FontSize), style.FontWeight(style.Weight(550)), style.TextColor(fg), style.MaxLines(1))
	})
}
func helperText(p *ui.Theme, text string) {
	if text != "" {
		ui.Text(text).Style(style.Width(style.Percent(100)), style.FontSize(max(12, p.FontSize-1)), style.TextColor(p.TextMuted))
	}
}

// Keep the same 38 × 22 track used by the settings kit. A stock MyGo
// switch scales its track with spacing, doubling it at comfortable density.
func settingsSwitch(c *ui.Context, on *ui.Signal[bool], label string) {
	p := ui.Untrack(c.Theme)
	ui.SwitchBase(on).Label(label).FocusRing(true).Style(
		style.Width(38), style.Height(22), style.Shrink(0), style.Radius(11), style.Cursor(style.CursorPointer),
		style.Background(func() style.Color {
			if on.Get() {
				return p.Accent
			}
			return p.Text.Alpha(.18)
		}),
	).Children(func() {
		ui.Box().PassThrough(true).Style(style.Position(style.Absolute), style.Top(2), style.Left(func() float32 {
			if on.Get() {
				return 18
			}
			return 2
		}), style.Width(18), style.Height(18), style.Background(p.AccentText), style.Radius(9))
	})
}
