package integration_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// TestV016_ContractsStagesI18nAndPackaging016 verifies all v0.1.6 model, i18n, and packaging contracts:
// - AppVersion == "0.1.6"
// - IndexStatus.Stage constants ("scanning", "committing", "extracting", "ready")
// - All 5 new v0.1.6 i18n keys exist across zh-CN, en, and eo
// - All 9 packaging scripts/manifests are bumped cleanly to "0.1.6".
func TestV016_ContractsStagesI18nAndPackaging016(t *testing.T) {
	if model.AppVersion != "0.1.6" {
		t.Fatalf("VERSION MISMATCH: model.AppVersion=%q, want %q", model.AppVersion, "0.1.6")
	}

	if model.IndexStageScanning != "scanning" ||
		model.IndexStageCommitting != "committing" ||
		model.IndexStageExtracting != "extracting" ||
		model.IndexStageReady != "ready" {
		t.Errorf("STAGE CONST VIOLATION: got %q/%q/%q/%q",
			model.IndexStageScanning, model.IndexStageCommitting, model.IndexStageExtracting, model.IndexStageReady)
	}

	v016Keys := []string{
		"scan.progress.committing",
		"scan.progress.content_extracting",
		"scan.progress.content_ready",
		"folder.move_to_submenu",
		"folder.new_from_app",
	}
	for _, loc := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		for _, k := range v016Keys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("I18N VIOLATION: locale %q missing v0.1.6 key %q", loc, k)
			}
		}
	}

	// Verify 0.1.6 across all 9 packaging files.
	winPkg := readRepoSource(t, "packaging", "windows", "build-installer.ps1")
	if !strings.Contains(winPkg, `"0.1.6"`) || !strings.Contains(winPkg, "-H=windowsgui") {
		t.Errorf("PACKAGING VIOLATION: build-installer.ps1 must default to 0.1.6 with -H=windowsgui")
	}
	for _, rel := range [][]string{
		{"packaging", "windows", "deziromenu.nsi"},
		{"packaging", "windows", "deziromenu.iss"},
		{"packaging", "linux", "build-deb.sh"},
		{"packaging", "linux", "build-rpm.sh"},
		{"packaging", "linux", "deziromenu.spec"},
		{"packaging", "linux", "aur", "PKGBUILD"},
		{"packaging", "linux", "aur", ".SRCINFO"},
		{"packaging", "README.md"},
	} {
		if !strings.Contains(readRepoSource(t, rel...), "0.1.6") {
			t.Errorf("PACKAGING VIOLATION: %s missing version 0.1.6", filepath.Join(rel...))
		}
	}
}
