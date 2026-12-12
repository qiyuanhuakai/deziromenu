package i18n_test

import (
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestAllLocalesComplete(t *testing.T) {
	locales := i18n.SupportedLocales()
	if len(locales) != 3 {
		t.Fatalf("expected 3 supported locales (zh-CN, en, eo), got %v", locales)
	}
	keys := i18n.AllKeys()
	if len(keys) < 100 {
		t.Fatalf("expected comprehensive i18n catalog (>100 keys), got %d", len(keys))
	}

	for _, loc := range locales {
		for _, k := range keys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("locale %q missing or empty translation for key %q", loc, k)
			}
		}
	}
}

func TestResolveLocaleAndFormatting(t *testing.T) {
	if got := i18n.ResolveLocale(model.LangEo, "en_US.UTF-8"); got != model.LangEo {
		t.Fatalf("explicit eo should win over env, got %q", got)
	}
	if got := i18n.ResolveLocale(model.LangSystem, "zh_CN.UTF-8"); got != model.LangZhCN {
		t.Fatalf("zh_CN env -> zh-CN, got %q", got)
	}
	if got := i18n.ResolveLocale(model.LangSystem, "eo.UTF-8"); got != model.LangEo {
		t.Fatalf("eo env -> eo, got %q", got)
	}
	if got := i18n.ResolveLocale(model.LangSystem, "en_GB.UTF-8"); got != model.LangEn {
		t.Fatalf("en_GB env -> en, got %q", got)
	}

	if got := i18n.Tf(model.LangEo, "launchpad.page_indicator", 2, 5); got != "Paĝo 2 / 5" {
		t.Fatalf("unexpected Esperanto format: %q", got)
	}
	if got := i18n.T(model.LangZhCN, "settings.material.liquid_glass"); got != "液态玻璃" {
		t.Fatalf("unexpected zh-CN material label: %q", got)
	}
	if got := i18n.T(model.LangEn, "settings.hotkey.trigger.double"); got != "Double-Tap" {
		t.Fatalf("unexpected en hotkey label: %q", got)
	}
	// Unknown locale falls back safely to English, never Esperanto by accident.
	if got := i18n.ResolveLocale(model.LangSystem, "fr_FR.UTF-8"); got != model.LangEn {
		t.Fatalf("unknown locale should fall back to en, got %q", got)
	}
	// Real OS locale detection must return a non-empty locale string.
	detected := i18n.DetectSystemLocale()
	if detected == "" {
		t.Fatalf("DetectSystemLocale returned empty string")
	}
	t.Logf("DetectSystemLocale() = %q -> resolved %q", detected, i18n.ResolveLocale(model.LangSystem, ""))
}
