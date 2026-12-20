package integration_test

import (
	"github.com/qiyuanhuakai/deziromenu/internal/release"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Keep the original stage and localization checks across future releases.
func TestV0110_ContractsStagesI18nAndPackaging0110(t *testing.T) {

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
		"settings.appearance.font_size",
		"settings.performance.low",
		"settings.performance.idle",
		"settings.performance.idle.desc",
		"scan.progress.content_dormant",
		"settings.performance.low.desc",
		"settings.startup.tab_switch",
	}
	for _, loc := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		for _, k := range releaseKeys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("I18N VIOLATION: locale %q missing v0.1.10 key %q", loc, k)
			}
		}
	}

	verifyDistributionVersion(t)
}

func verifyDistributionVersion(t *testing.T) {
	t.Helper()
	v, err := release.Parse(model.AppVersion)
	if err != nil {
		t.Fatal(err)
	}
	for file, wants := range map[string][]string{
		"windows/build-installer.ps1": {"scripts\\version.go", "-H=windowsgui", "NUMERIC_VERSION"},
		"windows/deziromenu.nsi":      {"VIProductVersion", "NUMERIC_VERSION", "ProductVersion", "MITNC-1.0"},
		"windows/deziromenu.iss":      {"MyAppVersion", "MyNumericVersion", "MITNC-1.0"},
		"linux/build-deb.sh":          {"scripts/version.go", "PKG_VERSION"},
		"linux/build-rpm.sh":          {"scripts/version.go", "PKG_VERSION"},
		"linux/deziromenu.spec":       {"%{_version}", "LicenseRef-MITNC-1.0"},
		"linux/aur/PKGBUILD":          {"_appver=" + v.Canonical, "pkgver=" + v.Arch(), "LicenseRef-MITNC-1.0"},
		"linux/aur/.SRCINFO":          {"tags/v" + v.Canonical + ".tar.gz", "pkgver = " + v.Arch(), "LicenseRef-MITNC-1.0"},
		"README.md":                   {"GitHub"},
	} {
		src := readRepoSource(t, "packaging", file)
		for _, want := range wants {
			if !strings.Contains(src, want) {
				t.Errorf("%s missing %q", file, want)
			}
		}
	}
}
