package mygoui

import (
	"encoding/json"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/themes"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestMaterialsLightAndDark(t *testing.T) {
	if !ResolveDark(ThemeDark, false) {
		t.Fatalf("ThemeDark should resolve to dark")
	}
	if ResolveDark(ThemeLight, true) {
		t.Fatalf("ThemeLight should resolve to light")
	}
	if !ResolveDark(ThemeFollowSystem, true) || ResolveDark(ThemeFollowSystem, false) {
		t.Fatalf("ThemeFollowSystem should follow systemDark")
	}

	materials := model.ValidThemeMaterials()
	for _, mat := range materials {
		for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
			prefs := AppearancePrefs{
				Material:       mat,
				ThemeMode:      mode,
				Density:        DensityCompact,
				FontSize:       15,
				LowPerformance: true,
			}
			_, spec := BuildMaterialKit(prefs, false)
			if spec.Dark != (mode == ThemeDark) {
				t.Fatalf("material %s mode %s: unexpected dark=%v", mat, mode, spec.Dark)
			}
			if spec.Material != mat {
				t.Fatalf("expected spec.Material=%s, got %s", mat, spec.Material)
			}
			if spec.Tokens.Accent == "" || spec.Tokens.Background == "" {
				t.Fatalf("material %s mode %s: empty tokens (%+v)", mat, mode, spec.Tokens)
			}
			if spec.Tokens.TransitionMs != 0 {
				t.Fatalf("expected TransitionMs=0 when LowPerformance=true, got %d", spec.Tokens.TransitionMs)
			}
			if spec.Tokens.RowHeight != 42 {
				t.Fatalf("expected compact RowHeight=42, got %d", spec.Tokens.RowHeight)
			}
		}
	}
	if got := len(loadCompiledThemes()); got != len(materials) {
		t.Fatalf("expected all compiled DeziroUI themes loaded, got %d", got)
	}
}

func TestTextureCacheBudgetAndRelease(t *testing.T) {
	cache := NewTextureCache(1024)
	bmp, err := ui.DecodeBitmapScaled(TrayIconPNG(), 8)
	if err != nil {
		t.Fatalf("DecodeBitmapScaled failed: %v", err)
	}
	for i := 0; i < 10; i++ {
		cache.Put("k"+string(rune('a'+i)), bmp, 256)
	}
	if cache.Bytes() > 1024 {
		t.Fatalf("cache exceeded budget: %d > 1024", cache.Bytes())
	}
	cache.ReleaseAll()
	if cache.Bytes() != 0 {
		t.Fatalf("ReleaseAll should zero texture bytes, got %d", cache.Bytes())
	}
}

func TestFormatHelpersAndIcons(t *testing.T) {
	locZh := i18n.New(model.LangZhCN, "")
	locEn := i18n.New(model.LangEn, "")
	locEo := i18n.New(model.LangEo, "")

	// ScopeAll must explicitly say "应用与文件名" (zh-CN) / "Apps & Filenames" (en) / Esperanto
	allZh := ScopeMetaForLoc(locZh, model.ScopeAll)
	if allZh.Subtitle != "应用与文件名" {
		t.Fatalf("ScopeAll zh-CN subtitle = %q, want 应用与文件名", allZh.Subtitle)
	}
	allEn := ScopeMetaForLoc(locEn, model.ScopeAll)
	if !strings.Contains(allEn.Subtitle, "Apps") {
		t.Fatalf("ScopeAll en subtitle = %q, expected Apps", allEn.Subtitle)
	}
	allEo := ScopeMetaForLoc(locEo, model.ScopeAll)
	if allEo.Subtitle == "" {
		t.Fatalf("ScopeAll eo subtitle should be non-empty")
	}

	if NextScope(model.ScopeAll, false) != model.ScopeApps {
		t.Fatalf("NextScope forward mismatch")
	}
	if NextScope(model.ScopeAll, true) != model.ScopeContent {
		t.Fatalf("NextScope reverse mismatch")
	}
	// Unknown size vs zero size (Spec §12.3)
	if FormatBytes(nil) != "" {
		t.Fatalf("nil size should format empty, not 0 B")
	}
	zero := int64(0)
	if FormatBytes(&zero) != "0 B" {
		t.Fatalf("0 size should format 0 B, got %q", FormatBytes(&zero))
	}
	// Snippet location must never fake line numbers
	page := 3
	if got := FormatSnippetLocationLoc(locZh, model.Snippet{PageNumber: &page, Section: "Slide 3"}); !strings.Contains(got, "第 3 页") {
		t.Fatalf("unexpected snippet page location: %q", got)
	}
	// DeziroMenu icon PNG & ICO outputs
	if pngBytes := TrayIconPNG(); len(pngBytes) < 100 {
		t.Fatalf("expected non-empty tray icon PNG")
	}
	if appPNG := AppIconPNG(); len(appPNG) < 500 {
		t.Fatalf("expected non-empty app icon PNG")
	}
	icoBytes := EncodeWindowsICO([]int{16, 32, 64})
	if len(icoBytes) < 100 {
		t.Fatalf("EncodeWindowsICO returned empty/tiny bytes: len=%d", len(icoBytes))
	}
}

func TestOnlyCoveRequestsSystemBlur(t *testing.T) {
	for _, material := range model.ValidThemeMaterials() {
		for _, low := range []bool{false, true} {
			for _, alpha := range []float64{0, .01, .02, .65, .92, .99, 1} {
				want := material == model.MaterialCove && !low && alpha > 0 && alpha < 1
				if WantsSystemBlur(material, alpha, low) != want {
					t.Errorf("material %s low=%t opacity=%.2f, want system blur=%t", material, low, alpha, want)
				}
			}
		}
	}
}

func TestWindowFollowsAccessibilityWithoutChangingGlass(t *testing.T) {
	for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
		_, m := BuildMaterialKit(AppearancePrefs{Material: model.MaterialLiquidGlass, ThemeMode: mode, OpacitySet: true}, false)
		var current MaterialSpec
		tt := ui.NewTester(func() {
			c := ui.Current()
			ui.Dynamic(func() {
				current = m.forDisplay(c)
				current.apply(c)
				ui.Box().Style(style.Width(80), style.Height(80), style.Background(current.CanvasBgForOpacity(0)))
			})
		}, 80, 80)
		contrast := style.Hex("#ffffff")
		if mode == ThemeDark {
			contrast = style.Hex("#000000")
		}
		for _, tc := range []struct {
			prefs ui.Preferences
			want  style.Color
		}{
			{ui.Preferences{}, style.Transparent},
			{ui.Preferences{ReduceTransparency: true}, recipeColor(m.kit.DesktopWindow(false).Fill)},
			{ui.Preferences{HighContrast: true}, contrast},
			{ui.Preferences{}, style.Transparent},
		} {
			tt.SetPreferences(tc.prefs)
			tt.Frame()
			if got := current.CanvasBgForOpacity(0); got != tc.want || current.UseGlass != (tc.want.A == 0) {
				t.Errorf("%s: display %+v got %+v, want %+v", mode, tc.prefs, got, tc.want)
			}
		}
		tt.Close()
	}
}

func TestNativeRecipesAndSkins(t *testing.T) {
	expected := map[model.ThemeMaterial]string{
		model.MaterialFlat: "macos", model.MaterialLiquidGlass: "liquid-glass",
		model.MaterialSciFi: "scifi", model.MaterialCove: "cove", model.MaterialFolio: "folio",
	}
	for _, mat := range model.ValidThemeMaterials() {
		id := expected[mat]
		data, err := themes.Read(id)
		if err != nil {
			t.Fatal(err)
		}
		var info struct{ ID, License string }
		if err := json.Unmarshal(data, &info); err != nil || info.ID != id || !strings.Contains(info.License, "LicenseRef-MITNC-1.0") {
			t.Fatalf("expected MITNC-1.0 option for %q, got %+v (%v)", id, info, err)
		}
		for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
			kit, spec := BuildMaterialKit(AppearancePrefs{Material: mat, ThemeMode: mode}, false)
			if got, scheme := kit.DesktopPreset(); got != id || scheme != string(mode) || spec.skin == nil {
				t.Errorf("%s/%s lost native desktop skin, got %q/%q", id, mode, got, scheme)
			}
		}
	}
}

func TestGlassIndexStatusBadge(t *testing.T) {
	core := newTestCore(t)
	for _, a := range []appcore.Action{
		{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass},
		{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeLight},
		{Type: appcore.ActionSetOpacity, Opacity: 0},
		{Type: appcore.ActionSetView, View: appcore.ViewSettings},
	} {
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 760, 1450)
	t.Cleanup(tt.Close)
	l.SetSettingsTab("sources")
	waitForText(t, tt, i18n.T(core.Snapshot().ActiveLocale, "settings.indexing.content_toggle"))
	// Isolate the status stream from real startup progress.
	l.unsub()
	tt.Frame()
	for _, state := range []contentStatusState{
		{ProgressText: "Indexing content · extracted 10 / pending 5", Active: true},
		{ProgressText: "Content index ready · 15 docs"},
	} {
		l.contentStatusSig.Set(state)
		tt.Frame()
		n := 0
		for _, text := range tt.Texts() {
			if text == state.ProgressText {
				n++
			}
		}
		badge, ok := tt.AccessByRole(ui.RoleStatus, state.ProgressText)
		if !ok || n != 1 || badge.Bounds.H < 20 {
			t.Fatalf("expected a single visible status, got %d copies, bounds %+v", n, badge.Bounds)
		}
		// In the badge padding a clear host must not bleed through as black.
		p := tt.Image().RGBAAt(int(badge.Bounds.X)+8, int(badge.Bounds.Center().Y))
		if p.A != 255 || max(p.R, p.G, p.B) < 160 {
			t.Fatalf("unexpected light glass badge fill %v", p)
		}
	}
}

func TestNativeThemeLicenseDistributed(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
	}
	notice := read(filepath.Join("..", "..", "..", "THIRD_PARTY_NOTICES.md"))
	nativeLicense := strings.Replace(read(filepath.Join("..", "..", "..", "LICENSE")), "2026 DeziroMenu Contributors", "2026 qiyuanhuakai", 1)
	if !strings.Contains(notice, nativeLicense) {
		t.Fatal("distribute the full MITNC-1.0 notice for the native library")
	}
}

// REG-065. Exercise the composed frame, not just the recipe: opaque shader
// output and a second tint on list rows are both invisible in palette tests.
func TestLiquidGlassSingleWindowTint(t *testing.T) {
	for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
		for _, low := range []bool{false, true} {
			pct := ui.NewSignal(2.0)
			uk, _, m := BuildDeziroKitWithOpacityReader(AppearancePrefs{
				Material: model.MaterialLiquidGlass, ThemeMode: mode, OpacitySet: true,
				Opacity: .02, LowPerformance: low,
			}, false, func() int { return int(pct.Get()) })
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.Root().Style(style.Background(style.Transparent))
				m.apply(c)
				root := ui.Column().Style(style.Width(320), style.Height(280))
				m.paintWindow(root, pct, ui.NewSignal(false))
				root.Children(func() {
					uk.form().Section(c, "Settings", nil, nil, func() { ui.Box().Style(style.Height(50)) })
					row := resultRow("entry", "Result", c.Theme(), m, DeriveSemanticColors(m.Dark, c.Theme()), func() bool { return false })
					row.Style(style.Height(56))
				})
			}, 320, 280)
			t.Cleanup(tt.Close)
			for _, v := range []int{2, 0, 1, 50, 65, 99, 100, 2} {
				pct.Set(float64(v))
				tt.Frame()
				row, ok := tt.AccessByRole(ui.RoleListItem, "Result")
				if !ok || row.Bounds.H < 32 {
					t.Fatalf("missing result row: %v", row.Bounds)
				}
				want := uint8((255*v + 50) / 100)
				im := tt.Image()
				for _, y := range []int{85, int(row.Bounds.Center().Y), 260} {
					if got := im.RGBAAt(160, y).A; got != want {
						t.Errorf("%s low=%t %d%% at y=%d: alpha %d, want %d", mode, low, v, y, got, want)
					}
				}
			}
		}
	}
}

// REG-066. A transparent palette background used to erase the foreground
// of hover previews even though the underlying label was still readable.
func TestHoverPreviewText(t *testing.T) {
	for _, mat := range model.ValidThemeMaterials() {
		for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
			t.Run(string(mat)+"/"+string(mode), func(t *testing.T) {
				_, m := BuildMaterialKit(AppearancePrefs{Material: mat, ThemeMode: mode, FontSize: 16, OpacitySet: true}, false)
				const title = "DeziroMenu 88888"
				tt := ui.NewTester(func() {
					c := ui.Current()
					c.Root().Style(style.Background(style.Transparent))
					m.apply(c)
					ui.Box().Style(style.Height(80))
					ui.Box().Style(style.Width(320), style.Height(50)).Tooltip(title)
				}, 320, 180)
				defer tt.Close()
				tt.Frame()
				tt.MoveTo(ui.Point{X: 30, Y: 100})
				tt.Frame()
				tt.Advance(time.Second)
				tt.Frame()
				r, ok := tt.Find(title)
				if !ok || r.W < 60 || r.H < 8 {
					t.Fatalf("tooltip did not open: %+v", r)
				}
				// Compare actual glyphs to the background in the tip's padding.
				im := tt.Image()
				base := im.RGBAAt(int(r.X)-3, int(r.Center().Y))
				visible := 0
				for y := int(r.Y); y < int(r.Y+r.H); y++ {
					for x := int(r.X); x < int(r.X+r.W); x++ {
						p := im.RGBAAt(x, y)
						if delta := int(p.G) - int(base.G); delta > 100 || delta < -100 {
							visible++
						}
					}
				}
				if base.A < 240 || visible < 30 {
					t.Fatalf("unreadable tooltip, background %v, %d contrasting glyph pixels", base, visible)
				}
			})
		}
	}
}

// The desktop runner supplies captures from a clean portable profile.
// Check the exported frame as well as the recipes. A second root fill,
// backdrop or bottom strip would slip through a palette-only assertion.
func TestRenderedWindowOpacity(t *testing.T) {
	dir := os.Getenv("DEZIROMENU_SMOKE_DIR")
	if dir == "" {
		t.Skip("requires native --smoke-capture frames")
	}
	for _, tc := range []struct {
		file     string
		material model.ThemeMaterial
		mode     ThemeMode
		opacity  float64
	}{
		{"06-settings-v016-authentic-themed-selects", model.MaterialLiquidGlass, ThemeLight, model.DefaultGlassOpacity},
		{"06-settings-glass-02", model.MaterialLiquidGlass, ThemeLight, .02},
		{"06-settings-glass-dark-02", model.MaterialLiquidGlass, ThemeDark, .02},
		{"06-settings-glass-half", model.MaterialLiquidGlass, ThemeLight, .5},
		{"06-settings-glass-clear", model.MaterialLiquidGlass, ThemeLight, 0},
		{"06-settings-glass-dark", model.MaterialLiquidGlass, ThemeDark, 0},
		{"06-settings-glass-dark-half", model.MaterialLiquidGlass, ThemeDark, .5},
		{"06-settings-glass-dark-solid", model.MaterialLiquidGlass, ThemeDark, 1},
		{"09-settings-flatwhite", model.MaterialFlat, ThemeLight, 1},
		{"09-settings-flatwhite-dark", model.MaterialFlat, ThemeDark, 1},
		{"09-settings-scifi", model.MaterialSciFi, ThemeLight, 1},
		{"09-settings-scifi-dark", model.MaterialSciFi, ThemeDark, 1},
		{"09-settings-cove-clear", model.MaterialCove, ThemeLight, 0},
		{"09-settings-cove-solid", model.MaterialCove, ThemeLight, 1},
		{"09-settings-folio", model.MaterialFolio, ThemeLight, 1},
		{"09-settings-folio-dark", model.MaterialFolio, ThemeDark, 1},
	} {
		t.Run(tc.file, func(t *testing.T) {
			f, err := os.Open(filepath.Join(dir, tc.file+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			im, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			kit, _ := BuildMaterialKit(AppearancePrefs{Material: tc.material, ThemeMode: tc.mode}, false)
			rgb := kit.DesktopWindow(tc.material == model.MaterialLiquidGlass).Fill
			alpha := uint8(tc.opacity*255 + .5)
			// At 2%, a single premultiplied channel step spans 51 straight
			// levels. Compare the actual contribution to the desktop instead.
			closeByte := func(a, b uint8) bool {
				if alpha > 0 && alpha < 128 {
					return (int(max(a, b))-int(min(a, b)))*int(alpha) <= 255
				}
				return max(a, b)-min(a, b) <= 1
			}
			w, h := im.Bounds().Dx(), im.Bounds().Dy()
			if tc.material == model.MaterialLiquidGlass {
				// Sample the body of the real settings pane as well as the
				// outer edge. Ignore row separators, labels and controls.
				plain, total := 0, 0
				for y := h / 4; y < h*3/4; y++ {
					for x := w / 2; x < w*3/5; x++ {
						_, _, _, a := im.At(x, y).RGBA()
						if uint8(a>>8) == alpha {
							plain++
						}
						total++
					}
				}
				if total == 0 || plain*2 < total {
					t.Errorf("settings pane: only %d/%d pixels at window alpha %d", plain, total, alpha)
				}
			}
			if tc.material == model.MaterialFolio {
				// The window was created at a 14 DIP radius. That clip must
				// not survive the live switch to Folio's 6 DIP corners.
				if _, _, _, a := im.At(0, 0).RGBA(); a != 0 {
					t.Error("square paper corner")
				}
				if _, _, _, a := im.At(w*7/920, 0).RGBA(); a < 0xe000 {
					t.Error("paper clipped by previous theme")
				}
			}
			// Stay outside the antialiased border arc at every display
			// scale. Also check the bottom edge away from the corner.
			x := w - max(5, w*5/920)
			bottom := h - max(10, w*(int(WindowRadius(tc.material))+2)/920)
			for _, point := range [][2]int{{x, h / 8}, {x, h / 2}, {x, bottom}, {w / 2, h - max(5, w*5/920)}} {
				x, y := point[0], point[1]
				got := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
				if got.A != alpha || alpha != 0 && (!closeByte(got.R, rgb[0]) || !closeByte(got.G, rgb[1]) || !closeByte(got.B, rgb[2])) {
					t.Errorf("window at %d,%d: got %v, expected recipe RGB %v alpha %d", x, y, got, rgb[:3], alpha)
				}
			}
		})
	}
}
