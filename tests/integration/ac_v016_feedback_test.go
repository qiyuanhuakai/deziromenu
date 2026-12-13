package integration_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// TestV017_ContractsStagesI18nAndPackaging017 verifies all v0.1.7 model, i18n, and packaging contracts:
// - AppVersion == "0.1.7"
// - IndexStatus.Stage constants ("scanning", "committing", "extracting", "ready")
// - All 6 v0.1.7 i18n keys exist across zh-CN, en, and eo
// - All 9 packaging scripts/manifests are bumped cleanly to "0.1.7".
func TestV017_ContractsStagesI18nAndPackaging017(t *testing.T) {
	if model.AppVersion != "0.1.7" {
		t.Fatalf("VERSION MISMATCH: model.AppVersion=%q, want %q", model.AppVersion, "0.1.7")
	}

	if model.IndexStageScanning != "scanning" ||
		model.IndexStageCommitting != "committing" ||
		model.IndexStageExtracting != "extracting" ||
		model.IndexStageReady != "ready" {
		t.Errorf("STAGE CONST VIOLATION: got %q/%q/%q/%q",
			model.IndexStageScanning, model.IndexStageCommitting, model.IndexStageExtracting, model.IndexStageReady)
	}

	releaseKeys := []string{
		"scan.progress.committing",
		"scan.progress.content_extracting",
		"scan.progress.content_ready",
		"scan.progress.content_committing",
		"folder.move_to_submenu",
		"folder.new_from_app",
	}
	for _, loc := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		for _, k := range releaseKeys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("I18N VIOLATION: locale %q missing v0.1.7 key %q", loc, k)
			}
		}
	}

	// Verify 0.1.7 across all 9 packaging files.
	winPkg := readRepoSource(t, "packaging", "windows", "build-installer.ps1")
	if !strings.Contains(winPkg, `"0.1.7"`) || !strings.Contains(winPkg, "-H=windowsgui") {
		t.Errorf("PACKAGING VIOLATION: build-installer.ps1 must default to 0.1.7 with -H=windowsgui")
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
		if !strings.Contains(readRepoSource(t, rel...), "0.1.7") {
			t.Errorf("PACKAGING VIOLATION: %s missing version 0.1.7", filepath.Join(rel...))
		}
	}
}
