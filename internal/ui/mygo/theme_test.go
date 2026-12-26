package mygoui

import (
	"crypto/sha256"
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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

func TestClearBackdropEndpoints(t *testing.T) {
	for _, material := range model.ValidThemeMaterials() {
		for _, low := range []bool{false, true} {
			for _, alpha := range []float64{0, .01, .65, .92, .99, 1} {
				want := (material == model.MaterialLiquidGlass || material == model.MaterialCove) && (low || alpha == 0 || alpha == 1)
				if ClearBackdrop(material, alpha, low) != want {
					t.Errorf("material %s low=%t opacity=%.2f, want clear=%t", material, low, alpha, want)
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

// v0.8.0 is the last MIT distribution of these original files. The current library
// recognizes the same visual rules independently of licensing metadata.
func TestBundledRecipesMatchNativeMIT(t *testing.T) {
	for _, tc := range []struct {
		mat     model.ThemeMaterial
		id, sum string
		raw     []byte
	}{
		{model.MaterialFlat, "macos", "aef72e319287c14111bdf9c088d0ec4fec83e0ee08d465b4d1f60f5d10c7730c", flatRecipe},
		{model.MaterialLiquidGlass, "liquid-glass", "a68143fa70dd0324abcb656ea6aa4c07ec0e6cd2e3d9352b9482fb6917b9055e", glassRecipe},
	} {
		if got := fmt.Sprintf("%x", sha256.Sum256(tc.raw)); got != tc.sum {
			t.Errorf("%s differs from the original MIT recipe: %s", tc.id, got)
		}
		for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
			kit, _ := BuildMaterialKit(AppearancePrefs{Material: tc.mat, ThemeMode: mode}, false)
			if id, actualMode := kit.DesktopPreset(); id != tc.id || actualMode != string(mode) {
				t.Errorf("%s/%s lost native desktop controls, got %q/%q", tc.id, mode, id, actualMode)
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
	license := read(filepath.Join("themes", "LICENSE"))
	if !strings.HasPrefix(license, "MIT License") || !strings.Contains(notice, license) {
		t.Fatal("include the original DeziroUI MIT license in the distributed third-party notices")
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
		{"06-settings-glass-half", model.MaterialLiquidGlass, ThemeLight, .5},
		{"06-settings-glass-clear", model.MaterialLiquidGlass, ThemeLight, 0},
		{"06-settings-glass-dark", model.MaterialLiquidGlass, ThemeDark, 0},
		{"06-settings-glass-dark-half", model.MaterialLiquidGlass, ThemeDark, .5},
		{"06-settings-glass-dark-solid", model.MaterialLiquidGlass, ThemeDark, 1},
		{"09-settings-flatwhite", model.MaterialFlat, ThemeLight, 1},
		{"09-settings-flatwhite-dark", model.MaterialFlat, ThemeDark, 1},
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
			rgb := kit.DesktopWindow(tc.material != model.MaterialCove).Fill
			alpha := uint8(tc.opacity*255 + .5)
			// Converting premultiplied half-opacity pixels back to straight
			// alpha may lose one level in an RGB channel.
			closeByte := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 1 }
			w, h := im.Bounds().Dx(), im.Bounds().Dy()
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
			bottom := h - 10
			if tc.material == model.MaterialCove {
				// Keep the sample inside the 16 DIP arc on scaled displays.
				bottom = h - max(18, w*18/920)
			}
			for _, y := range []int{h / 8, h / 2, bottom} {
				got := color.NRGBAModel.Convert(im.At(w-5, y)).(color.NRGBA)
				if got.A != alpha || alpha != 0 && (!closeByte(got.R, rgb[0]) || !closeByte(got.G, rgb[1]) || !closeByte(got.B, rgb[2])) {
					t.Errorf("window at %d,%d: got %v, expected recipe RGB %v alpha %d", w-5, y, got, rgb[:3], alpha)
				}
			}
		})
	}
}
