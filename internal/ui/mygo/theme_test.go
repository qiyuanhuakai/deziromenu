package mygoui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestAllFourCompiledMaterialsLightAndDark(t *testing.T) {
	if !ResolveDark(ThemeDark, false) {
		t.Fatalf("ThemeDark should resolve to dark")
	}
	if ResolveDark(ThemeLight, true) {
		t.Fatalf("ThemeLight should resolve to light")
	}
	if !ResolveDark(ThemeFollowSystem, true) || ResolveDark(ThemeFollowSystem, false) {
		t.Fatalf("ThemeFollowSystem should follow systemDark")
	}

	materials := []model.ThemeMaterial{
		model.MaterialFlat,
		model.MaterialLiquidGlass,
		model.MaterialMica,
		model.MaterialAcrylic,
	}
	for _, mat := range materials {
		for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
			prefs := AppearancePrefs{
				Material:       mat,
				ThemeMode:      mode,
				Density:        DensityCompact,
				FontSize:       15,
				LowPerformance: true,
				BlurAvailable:  true,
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
	if got := len(loadCompiledThemes()); got != 4 {
		t.Fatalf("expected all 4 compiled deziro-ui themes loaded, got %d", got)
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
	if !ClearBackdrop(model.MaterialLiquidGlass, 0, false) || ClearBackdrop(model.MaterialLiquidGlass, 0.92, false) || ClearBackdrop(model.MaterialAcrylic, 0, false) || !ClearBackdrop(model.MaterialMica, 0.92, true) || ClearBackdrop(model.MaterialFlat, 0, true) {
		t.Fatal("unexpected native backdrop policy")
	}
}
