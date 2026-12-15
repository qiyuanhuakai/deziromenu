package mygoui

import (
	"fmt"
	"image/color"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// REG-026. Render the same control over two known backdrops. A palette
// assertion alone misses a later solid fill applied by a button renderer.
func TestLiquidGlassControlsRetainTintAndGeometry(t *testing.T) {
	for _, scheme := range []model.ColorScheme{model.ColorSchemeLight, model.ColorSchemeDark} {
		for _, font := range []int{11, 16, 22} {
			t.Run(fmt.Sprintf("%s/%d", scheme, font), func(t *testing.T) {
				_, m := BuildMaterialKit(AppearancePrefs{Material: model.MaterialLiquidGlass, ThemeMode: scheme, FontSize: font, OpacitySet: true}, false)
				var clicks int
				tt := ui.NewTester(func() {
					c := ui.Current()
					p := *c.Theme()
					ApplyMaterialPalette(&p, m)
					c.SetTheme(&p)
					ui.Column().Style(style.Width(280), style.Gap(3)).Children(func() {
						for _, b := range []struct {
							label string
							rgb   style.Color
						}{{"red", style.Hex("#e02233")}, {"blue", style.Hex("#1022ff")}} {
							ui.Row().Style(style.Background(b.rgb), style.Padding(4)).Children(func() {
								secondary(c, b.label, false).Style(style.Width(180)).OnClick(func() { clicks++ })
							})
						}
						primary(c, "save", false)
						destructive(c, "remove", false)
						secondary(c, "locked", true).OnClick(func() { clicks++ })
					})
				}, 300, 330)
				defer tt.Close()
				tt.Frame()
				im := tt.Image()
				sample := func(label string) color.RGBA {
					r, ok := tt.Find(label)
					if !ok || r.H != float32(font+20) {
						t.Fatalf("%s geometry %v", label, r)
					}
					return im.RGBAAt(int(r.X+7), int(r.Y+r.H/2))
				}
				red, blue := sample("red"), sample("blue")
				if red.R <= blue.R+20 || blue.B <= red.B+20 || int(red.R)-int(blue.R) >= 185 {
					t.Fatalf("missing tinted transparency %v %v", red, blue)
				}
				for _, s := range []string{"remove", "save", "locked"} {
					sample(s)
				}
				_ = tt.Click("locked")
				if clicks != 0 {
					t.Fatal("disabled action fired")
				}
				if err := tt.Click("red"); err != nil || clicks != 1 {
					t.Fatalf("enabled button, clicks %d: %v", clicks, err)
				}
			})
		}
	}
}

func TestOverlayFollowsMaterialOpacityAndPerformance(t *testing.T) {
	for _, mat := range []model.ThemeMaterial{model.MaterialLiquidGlass, model.MaterialAcrylic, model.MaterialMica, model.MaterialFlat} {
		for _, scheme := range []model.ColorScheme{model.ColorSchemeLight, model.ColorSchemeDark} {
			prefs := AppearancePrefs{Material: mat, ThemeMode: scheme, FontSize: 16, OpacitySet: true}
			_, m := BuildMaterialKit(prefs, false)
			tint := m.OverlayCardBg()
			if mat == model.MaterialFlat {
				if tint.A != 255 {
					t.Fatal("flat overlay must remain opaque")
				}
				continue
			}
			if tint.A < 170 || tint.A >= 255 {
				t.Fatalf("unreadable or opaque %s overlay: %v", mat, tint)
			}
			if m.UseGlass || m.UseFrostBlur {
				m.Opacity = 1
				if m.OverlayCardBg().A <= tint.A {
					t.Fatal("panel tint did not track opacity")
				}
			}
			prefs.LowPerformance = true
			_, low := BuildMaterialKit(prefs, false)
			if low.UseGlass || low.UseFrostBlur || low.OverlayCardBg().A < tint.A {
				t.Fatal("low performance overlay")
			}
		}
	}
}

func TestHistoryActionColumnTracksLocalizedLabels(t *testing.T) {
	for _, cfg := range []struct {
		lang        model.Language
		width, font int
	}{
		{model.LangZhCN, 920, 15}, {model.LangEn, 760, 22}, {model.LangEo, 760, 18},
	} {
		t.Run(string(cfg.lang), func(t *testing.T) {
			core := newTestCore(t)
			app := core.Snapshot().Config.Appearance
			app.FontSize = cfg.font
			for _, a := range []appcore.Action{
				{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}},
				{Type: appcore.ActionUpdateAppearance, Appearance: &app},
				{Type: appcore.ActionSetLanguage, Language: cfg.lang},
				{Type: appcore.ActionSetView, View: appcore.ViewSettings},
			} {
				if err := core.DispatchSync(a); err != nil {
					t.Fatal(err)
				}
			}
			l := NewLauncherUI(core, HostHooks{})
			t.Cleanup(l.Close)
			tt := ui.NewTester(l.Render, float32(cfg.width), 850)
			t.Cleanup(tt.Close)
			l.SetSettingsTab("history")
			loc := i18n.New(cfg.lang, "")
			waitForText(t, tt, loc.T("settings.history.clear"))
			for range 4 {
				tt.Frame()
			}
			var first, last ui.Rect
			for _, key := range []string{"settings.history.clear", "settings.mcp.manage", "settings.hidden.manage", "settings.diag.show", "settings.history.exportJSON", "settings.history.export", "settings.history.import"} {
				r, ok := tt.Find(loc.T(key))
				if !ok || r.H < 30 || r.X < 210 || r.X+r.W > float32(cfg.width) {
					t.Fatalf("%s not visible within panel: %v", key, r)
				}
				if first.H == 0 {
					first = r
				}
				if r.W != first.W || r.H != first.H {
					t.Fatalf("non-uniform %s %v vs %v", key, r, first)
				}
				if r.Y < last.Y+last.H && r.X < last.X+last.W {
					t.Fatalf("overlapping actions %v %v", r, last)
				}
				last = r
			}
			before := l.setIncogSig.Peek()
			if err := tt.Click(loc.T("settings.history.incognito")); err != nil {
				t.Fatal(err)
			}
			waitForCond(t, tt, "toggle incognito", func() bool { return core.Snapshot().Incognito != before })
		})
	}
}
