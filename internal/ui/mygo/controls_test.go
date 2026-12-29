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

func TestResizableDialogsUseDeziroUIRecipe(t *testing.T) {
	for _, mat := range model.ValidThemeMaterials() {
		for _, mode := range []string{"light", "dark"} {
			compiled, err := loadCompiledThemes()[mat]()
			if err != nil {
				t.Fatalf("invalid %s: %v", mat, err)
			}
			if _, err := compiled.Kit(mode); err != nil {
				t.Fatalf("missing dialog theme %s/%s: %v", mat, mode, err)
			}
			for _, low := range []bool{false, true} {
				prefs := AppearancePrefs{Material: mat, ThemeMode: model.ColorScheme(mode), FontSize: 16, OpacitySet: true, LowPerformance: low}
				_, _, m := BuildDeziroKit(prefs, false)
				if m.LowPerformance != low || low && m.UseGlass {
					t.Fatal("low performance dialog")
				}
				tt := ui.NewTester(func() {
					c := ui.Current()
					m.apply(c)
					ui.Row().Style(style.Width(400)).Children(func() {
						for _, rgb := range []string{"#ee2000", "#0020ee"} {
							ui.Box().Style(style.Background(style.Hex(rgb)), style.Width(200), style.Height(100)).Children(func() {
								m.dialogSurface(c).Style(style.Width(200), style.Height(100))
							})
						}
					})
				}, 400, 100)
				tt.Frame()
				im := tt.Image()
				a, b := im.RGBAAt(100, 50), im.RGBAAt(300, 50)
				tt.Close()
				if low && a != b {
					t.Fatalf("%s/%s reduced transparency leaked background: %v %v", mat, mode, a, b)
				}
				if !low && mat == model.MaterialLiquidGlass && (a.R <= b.R+15 || b.B <= a.B+15) {
					t.Fatalf("missing glass tint %s: %v %v", mode, a, b)
				}
				if m.Dark && a.G > 110 || !m.Dark && a.G < 130 {
					t.Fatalf("wrong dialog palette %s/%s: %v", mat, mode, a)
				}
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

// Confirmations must keep DeziroUI's overlay material, font and control height
// even for the startup prompt (before the settings view has ever been drawn).
func TestConfirmationsUseThemedControls(t *testing.T) {
	for _, tc := range []struct {
		modal          appcore.ModalKind
		cancel, accept string
	}{
		{appcore.ModalNTFSConsent, "ntfs.consent.no", "ntfs.consent.yes"},
		{appcore.ModalOpenFiles, "modal.cancel", "action.open"},
		{appcore.ModalRemoveApp, "modal.cancel", "manual.confirm"},
	} {
		for _, mode := range []model.ColorScheme{model.ColorSchemeLight, model.ColorSchemeDark} {
			for _, font := range []int{11, 22} {
				t.Run(fmt.Sprintf("%s/%s/%d", tc.modal, mode, font), func(t *testing.T) {
					prefs := AppearancePrefs{Material: model.MaterialLiquidGlass, ThemeMode: mode, FontSize: font, OpacitySet: true}
					uk, _, mat := BuildDeziroKit(prefs, false)
					l := &LauncherUI{overlayMaterial: mat}
					loc := i18n.New(model.LangZhCN, "")
					vm := appcore.ViewModel{Modal: tc.modal, EditingApp: &model.AppEntry{SourceKind: model.AppSourceManual, DisplayName: "Example"}}
					tt := ui.NewTester(func() {
						c := ui.Current()
						mat.apply(c)
						ui.Row().Style(style.Width(700), style.Height(460)).Children(func() {
							for _, rgb := range []string{"#df2020", "#2020df"} {
								ui.Box().Style(style.Width(350), style.Height(460), style.Background(style.Hex(rgb)))
							}
						})
						l.renderModals(c, uk, mat, DeriveSemanticColors(mat.Dark, c.Theme()), loc, vm)
					}, 700, 460)
					defer tt.Close()
					tt.Frame()
					for _, k := range []string{tc.cancel, tc.accept} {
						r, ok := tt.Find(loc.T(k))
						if !ok || r.H != float32(font+20) || r.Y < 0 || r.Y+r.H > 460 || r.X < 0 || r.X+r.W > 700 {
							t.Fatalf("incorrect confirmation button %s: %+v", k, r)
						}
					}
					img := tt.Image()
					// Clear space just inside the left and right panel edges.
					a, b := img.RGBAAt(106, 230), img.RGBAAt(594, 230)
					if a.R <= b.R+10 || b.B <= a.B+10 || (mat.Dark && a.G > 115) || (!mat.Dark && a.G < 120) {
						t.Fatalf("unexpected overlay: %v %v", a, b)
					}
				})
			}
		}
	}
}

// Paint both halves of a settings card over saturated colors. REG-065 checks
// the exact contribution of the desktop, including at the first slider steps.
func TestSettingsPanelsPreserveNativeOpacity(t *testing.T) {
	for _, mat := range model.ValidThemeMaterials() {
		for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
			t.Run(string(mat)+"/"+string(mode), func(t *testing.T) {
				pct := ui.NewSignal(0.0)
				available := ui.NewSignal(true)
				uk, _, m := BuildDeziroKitWithOpacityReader(AppearancePrefs{
					Material: mat, ThemeMode: mode, FontSize: 13, OpacitySet: true,
				}, false, func() int { return int(pct.Get()) })
				tt := ui.NewTester(func() {
					c := ui.Current()
					m.apply(c)
					ui.Row().Style(style.Width(400)).Children(func() {
						for _, rgb := range []string{"#ee0000", "#0000ee"} {
							ui.Column().Style(style.Width(200), style.Background(style.Hex(rgb))).Children(func() {
								surface := ui.Column().Style(style.Width(200))
								m.paintWindow(surface, pct, available)
								surface.Children(func() {
									uk.form().Section(c, "Test", nil, nil, func() { ui.Box().Style(style.Height(80)) })
								})
							})
						}
					})
				}, 400, 140)
				defer tt.Close()
				var flat color.RGBA
				for _, v := range []int{0, 1, 2, 50, 65, 99, 100, 2, 0} {
					pct.Set(float64(v))
					tt.Frame()
					im := tt.Image()
					a, b := im.RGBAAt(100, 72), im.RGBAAt(300, 72)
					if !mat.Translucent() || v == 100 {
						if a != b {
							t.Fatalf("%d%% must be opaque, colors %v %v", v, a, b)
						}
						if !mat.Translucent() {
							if flat.A != 0 && flat != a {
								t.Fatalf("%s changed with opacity: %v -> %v", mat, flat, a)
							}
							flat = a
						}
						continue
					}
					diff := int(a.R) - int(b.R)
					if mat == model.MaterialLiquidGlass {
						if v == 0 && (a != (color.RGBA{R: 238, A: 255}) || b != (color.RGBA{B: 238, A: 255})) {
							t.Fatalf("unexpected bottom layer at 0%%: %v vs %v", a, b)
						}
						want := (238*(100-v) + 50) / 100
						if delta := diff - want; delta < -1 || delta > 1 {
							t.Fatalf("%d%%: backdrop contributes %d, want %d with one tint (%v %v)", v, diff, want, a, b)
						}
						continue
					}
					if v != 0 && v != 65 {
						continue
					}
					if diff < 1 || diff >= 84 {
						t.Fatalf("%s panel at %d%%: %v vs %v", mat, v, a, b)
					}
				}
			})
		}
	}
}
