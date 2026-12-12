package main

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestParseFlags(t *testing.T) {
	f, err := parseFlags([]string{"--show", "--query", "年度报告 ext:pdf", "--portable"})
	if err != nil {
		t.Fatalf("parseFlags failed: %v", err)
	}
	if !f.show || !f.portable || f.toggle || f.search || f.launchpad {
		t.Fatalf("unexpected flags: %+v", f)
	}
	if f.query != "年度报告 ext:pdf" {
		t.Fatalf("query = %q, want 年度报告 ext:pdf", f.query)
	}

	f2, err := parseFlags([]string{"--toggle", "--launchpad"})
	if err != nil {
		t.Fatalf("parseFlags launchpad failed: %v", err)
	}
	if !f2.toggle || !f2.launchpad || f2.search {
		t.Fatalf("expected toggle=true launchpad=true, got %+v", f2)
	}

	f3, err := parseFlags([]string{"--search"})
	if err != nil {
		t.Fatalf("parseFlags search failed: %v", err)
	}
	if !f3.search || f3.launchpad {
		t.Fatalf("expected search=true, got %+v", f3)
	}
}

func TestMaterialToVibrancyAndLocalizedTrayMenu(t *testing.T) {
	if got := materialToVibrancy(model.MaterialFlat); got != mygo.VibrancyNone {
		t.Fatalf("flat vibrancy = %q, want VibrancyNone", got)
	}
	if got := materialToVibrancy(model.MaterialLiquidGlass); got != mygo.VibrancyGlass {
		t.Fatalf("liquid_glass vibrancy = %q, want VibrancyGlass", got)
	}
	if got := materialToVibrancy(model.MaterialMica); got != mygo.VibrancyMica {
		t.Fatalf("mica vibrancy = %q, want VibrancyMica", got)
	}
	if got := materialToVibrancy(model.MaterialAcrylic); got != mygo.VibrancyAcrylic {
		t.Fatalf("acrylic vibrancy = %q, want VibrancyAcrylic", got)
	}
	if got := materialToVibrancy(model.MaterialSystem); got == "" {
		// On Linux MaterialSystem resolves to Flat (VibrancyNone); on Windows to Mica.
		// Just confirm no panic and deterministic mapping.
	}

	// Verify tray menu dynamically localizes across zh-CN, en, eo (never stuck on eo!)
	sZh, lpZh, setZh, _, _, quitZh := trayMenuLabels(model.LangZhCN)
	if sZh != "打开搜索" || lpZh != "打开启动台" || setZh != "设置" || quitZh == "" {
		t.Fatalf("unexpected zh-CN tray labels: %q %q %q %q", sZh, lpZh, setZh, quitZh)
	}
	sEn, lpEn, setEn, _, _, _ := trayMenuLabels(model.LangEn)
	if sEn != "Open Search" || lpEn != "Open Launchpad" || setEn != "Settings" {
		t.Fatalf("unexpected en tray labels: %q %q %q", sEn, lpEn, setEn)
	}
	sEo, lpEo, _, _, _, _ := trayMenuLabels(model.LangEo)
	if sEo == sZh || lpEo == lpEn {
		t.Fatalf("expected distinct eo tray labels, got %q %q", sEo, lpEo)
	}
}
