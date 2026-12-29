package mygoui

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestNativeSkinComposition(t *testing.T) {
	for _, mat := range []model.ThemeMaterial{model.MaterialCove, model.MaterialFolio} {
		for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
			t.Run(string(mat)+"/"+string(mode), func(t *testing.T) {
				prefs := AppearancePrefs{Material: mat, ThemeMode: mode, FontSize: 14, Opacity: .65, OpacitySet: true}
				kit, m := BuildMaterialKit(prefs, false)
				if id, scheme := kit.DesktopPreset(); id != string(mat) || scheme != string(mode) || m.skin == nil {
					t.Fatalf("missing skin, got %s/%s", id, scheme)
				}
				opacity, available := ui.NewSignal(65.0), ui.NewSignal(true)
				tt := ui.NewTester(func() {
					c := ui.Current()
					c.Root().Style(style.Background(style.Transparent))
					ui.Dynamic(func() {
						active := m.forDisplay(c)
						active.apply(c)
						el := ui.Box().Style(style.Width(100), style.Height(100))
						active.paintWindow(el, opacity, available)
					})
				}, 100, 100)
				defer tt.Close()
				solid := kit.DesktopWindow(false).Fill
				if solid[3] != 255 {
					t.Fatalf("fallback must be opaque: %v", solid)
				}
				for _, v := range []struct {
					pct        float64
					compositor bool
					prefs      ui.Preferences
				}{
					{65, true, ui.Preferences{}}, {50, true, ui.Preferences{}}, {0, false, ui.Preferences{}},
					{1, true, ui.Preferences{}}, {35, false, ui.Preferences{}}, {100, true, ui.Preferences{}},
					{0, true, ui.Preferences{ReduceTransparency: true}}, {65, true, ui.Preferences{HighContrast: true}},
					{65, true, ui.Preferences{}},
				} {
					tt.SetPreferences(v.prefs)
					opacity.Set(v.pct)
					available.Set(v.compositor)
					tt.Frame()
					im := tt.Image()
					got := im.RGBAAt(50, 50)
					if im.RGBAAt(0, 0).A != 0 {
						t.Fatalf("square corner with %+v", v)
					}
					switch {
					case v.prefs.HighContrast:
						want := color.RGBA{A: 255}
						if mode == ThemeLight {
							want = color.RGBA{255, 255, 255, 255}
						}
						if got != want {
							t.Errorf("high contrast: %v, want %v", got, want)
						}
					case mat == model.MaterialFolio || v.prefs.ReduceTransparency || v.pct >= 100 || !v.compositor && v.pct > 0:
						if got != (color.RGBA{solid[0], solid[1], solid[2], 255}) {
							t.Errorf("%+v: got %v, want %v", v, got, solid)
						}
					default:
						alpha := int(float64(kit.DesktopWindow(true).Fill[3])*v.pct/100 + .5)
						if diff := int(got.A) - alpha; diff > 1 || diff < -1 || v.pct == 0 && got.A != 0 {
							t.Errorf("%+v: got alpha %d, want %d", v, got.A, alpha)
						}
					}
				}
				prefs.LowPerformance = true
				_, low := BuildMaterialKit(prefs, false)
				if low.UseGlass || low.CanvasBgForOpacity(0).A != 255 || low.Tokens.TransitionMs != 0 {
					t.Fatal("low performance must use the solid window")
				}
			})
		}
	}
}

func TestNativeSkinSelectedRowsAndTabs(t *testing.T) {
	for _, mat := range []model.ThemeMaterial{model.MaterialCove, model.MaterialFolio, model.MaterialSciFi} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dark=%t", mat, dark), func(t *testing.T) {
				kit, m := BuildMaterialKit(AppearancePrefs{Material: mat}, dark)
				if m.skin == nil || m.Dark != dark {
					t.Fatal("system mode lost")
				}
				accent, _ := m.kit.PaletteColor("accent")
				paint, fg := m.tabPaint(true)
				checked := ui.NewSignal(false)
				tt := ui.NewTester(func() {
					c := ui.Current()
					c.Root().Style(style.Background(style.Transparent))
					m.apply(c)
					ui.Column().Style(style.Width(220), style.Height(112)).Children(func() {
						ui.Row().Style(style.Width(220), style.Height(30), paint)
						ui.Box().Style(style.Height(12))
						resultRow("result", "Result", c.Theme(), m, DeriveSemanticColors(m.Dark, c.Theme()), checked.Get).Style(style.Height(60))
					})
				}, 220, 112)
				defer tt.Close()
				tt.Frame()
				frame := tt.Image()
				colorAt := func(x, y int) style.Color { p := frame.RGBAAt(x, y); return style.RGB(p.R, p.G, p.B) }
				if mat == model.MaterialCove {
					onAccent, _ := m.kit.PaletteColor("onAccent")
					if WindowRadius(mat) != 16 || m.RowRadius != 16 || fg != recipeColor(onAccent) || colorAt(90, 12) != recipeColor(accent) {
						t.Fatal("Cove selected tab or radii do not match the recipe")
					}
					if colorAt(24, 58) == colorAt(180, 92) || frame.RGBAAt(100, 76).A == 0 {
						t.Fatal("Cove card lost its gradient")
					}
				} else if mat == model.MaterialSciFi {
					if WindowRadius(mat) != 7 || frame.RGBAAt(218, 43).A != 0 || frame.RGBAAt(1, 100).A != 0 || frame.RGBAAt(110, 72).A != 255 {
						t.Fatal("Sci-Fi row lost its two cut corners or opaque face")
					}
				} else if WindowRadius(mat) != 6 || m.RowRadius != 0 || fg != recipeColor(accent) || colorAt(90, 29) != recipeColor(accent) || frame.RGBAAt(90, 12).A != 0 {
					t.Fatal("Folio tab needs an underline and a clear face")
				}
				tt.MoveTo(ui.Point{X: 125, Y: 60})
				tt.Frame()
				frame = tt.Image()
				hoverRole := "hover"
				if mat == model.MaterialSciFi {
					hoverRole = "hoverFill"
				}
				hover, _ := kit.PaletteColor(hoverRole)
				if want := recipeColor(hover); colorAt(125, 60) != want {
					t.Errorf("row hover: %v, want %v", colorAt(125, 60), want)
				}
				checked.Set(true)
				tt.Frame()
				frame = tt.Image()
				selected, _ := kit.PaletteColor("selected")
				if want := recipeColor(selected); colorAt(125, 60) != want {
					t.Errorf("selection hidden on hover: %v, want %v", colorAt(125, 60), want)
				}
				if mat == model.MaterialFolio && (colorAt(2, 60) != recipeColor(accent) || colorAt(3, 60) == recipeColor(accent)) {
					t.Error("Folio selection needs a 3 DIP left mark")
				}
			})
		}
	}
}

func TestNativeSkinSelectionInSettings(t *testing.T) {
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	for _, a := range []appcore.Action{
		{Type: appcore.ActionSetLanguage, Language: model.LangZhCN},
		{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}},
		{Type: appcore.ActionSetOpacity, Opacity: .37},
		{Type: appcore.ActionSetView, View: appcore.ViewSettings},
	} {
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	l.SetSettingsTab("appearance")
	waitForText(t, tt, "材质主题")
	for _, tc := range []struct {
		mat   model.ThemeMaterial
		label string
	}{
		{model.MaterialSciFi, "科幻"}, {model.MaterialCove, "澄湾"}, {model.MaterialFolio, "折页"}, {model.MaterialLiquidGlass, "液态玻璃"}, {model.MaterialFlat, "平白"},
	} {
		field, ok := tt.AccessByRole(ui.RoleComboBox, "材质主题")
		if !ok || field.Bounds.W <= 0 {
			t.Fatal("theme selector missing")
		}
		r := field.Bounds
		tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("select %s: %v", tc.label, err)
		}
		waitForCond(t, tt, tc.label, func() bool { return l.lastAppliedMaterial == tc.mat })
		tt.Frame()
		vm := core.Snapshot()
		if vm.Config.Appearance.Material != tc.mat || vm.Opacity != .37 {
			t.Fatalf("%s: got %s, %v", tc.label, vm.Material, vm.Opacity)
		}
		if _, shown := tt.AccessByRole(ui.RoleSlider, "窗口不透明度"); shown != tc.mat.Translucent() {
			t.Fatalf("wrong opacity visibility on %s", tc.label)
		}
	}
}

func TestCoveBackdropTracksSliderBeforeSave(t *testing.T) {
	core := newTestCore(t)
	changes := 0
	blur := true
	l := NewLauncherUI(core, HostHooks{OnMaterialChanged: func(m model.ThemeMaterial, enabled bool) {
		if m == model.MaterialCove {
			changes++
			blur = enabled
		}
	}})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	for _, a := range []appcore.Action{
		{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}},
		{Type: appcore.ActionSetMaterial, Material: model.MaterialCove},
		{Type: appcore.ActionSetOpacity, Opacity: 0},
		{Type: appcore.ActionSetView, View: appcore.ViewSettings},
	} {
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	waitForCond(t, tt, "clear Cove", func() bool { return !blur && l.vm.Peek().ActiveView == appcore.ViewSettings })
	key := l.shellKey.Peek()
	before := changes
	for _, pct := range []float64{5, 65, 85, 100, 50, 0} {
		l.setOpacityPctSig.Set(pct)
		tt.Frame()
		if blur != (pct > 0 && pct < 100) || l.shellKey.Peek() != key {
			t.Fatalf("wrong live backdrop or remounted slider at %g%%", pct)
		}
	}
	if changes-before != 4 {
		t.Fatalf("expected four compositor transitions, got %d", changes-before)
	}
}
