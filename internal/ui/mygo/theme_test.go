package mygoui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestThemeModesAndKit(t *testing.T) {
	if !ResolveDark(ThemeDark, false) {
		t.Fatalf("ThemeDark should resolve to dark")
	}
	if ResolveDark(ThemeLight, true) {
		t.Fatalf("ThemeLight should resolve to light")
	}
	if !ResolveDark(ThemeFollowSystem, true) || ResolveDark(ThemeFollowSystem, false) {
		t.Fatalf("ThemeFollowSystem should follow systemDark")
	}

	prefs := AppearancePrefs{
		ThemeMode:     ThemeDark,
		Density:       DensityCompact,
		FontScale:     1.25,
		ReducedMotion: true,
		BlurAvailable: false,
	}
	_, tokens, dark := BuildKit(prefs, false)
	if !dark {
		t.Fatalf("expected dark=true")
	}
	if tokens.TransitionMs != 0 {
		t.Fatalf("expected TransitionMs=0 when ReducedMotion=true, got %d", tokens.TransitionMs)
	}
	if tokens.RowHeight != 40 {
		t.Fatalf("expected compact RowHeight=40, got %d", tokens.RowHeight)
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

func TestFormatHelpers(t *testing.T) {
	// ScopeAll must explicitly say "应用与文件名" per Spec §3.1
	all := ScopeMetaFor(model.ScopeAll)
	if all.Subtitle != "应用与文件名" {
		t.Fatalf("ScopeAll subtitle = %q, want 应用与文件名", all.Subtitle)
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
	if got := FormatSnippetLocation(model.Snippet{PageNumber: &page, Section: "Slide 3"}); !strings.Contains(got, "第 3 页") {
		t.Fatalf("unexpected snippet page location: %q", got)
	}
	if pngBytes := TrayIconPNG(); len(pngBytes) == 0 {
		t.Fatalf("expected non-empty tray icon PNG")
	}
}
