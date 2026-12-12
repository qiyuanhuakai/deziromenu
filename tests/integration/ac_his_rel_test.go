package integration_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// TestAC_HIS_01_02_03 verifies Spec §19.5 AC-HIS-01..03 (bounds, deduplication, history_epoch clear fence,
// incognito zero backfill, hidden app exclusion, and preservation of pinned/manual apps).
func TestAC_HIS_01_02_03(t *testing.T) {
	dir := t.TempDir()
	histPath := filepath.Join(dir, "history.json")
	appsPath := filepath.Join(dir, "apps.json")

	// Save a manual app and a pinned + hidden app override to verify history clear never touches them.
	appsState := persistence.NewAppsState()
	appsState.Overrides["sys-hidden-app"] = model.AppOverride{AppID: "sys-hidden-app", Hidden: true}
	appsState.Overrides["sys-pinned-app"] = model.AppOverride{AppID: "sys-pinned-app", Pinned: true, Order: 1}
	appsState.ManualApps = []model.AppEntry{
		{
			AppID:       "manual-1",
			SourceKind:  model.AppSourceManual,
			DisplayName: "My Tool",
			LaunchTarget: model.LaunchTarget{
				Kind:       model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{Path: `C:\Tools\mytool.exe`, Args: []string{"--flag"}},
			},
			Available: true,
		},
	}
	if err := persistence.SaveAppsState(appsPath, appsState); err != nil {
		t.Fatalf("SaveAppsState: %v", err)
	}

	hs, err := persistence.OpenHistoryStore(persistence.HistoryOptions{
		Path:      histPath,
		Recording: true,
	})
	if err != nil {
		t.Fatalf("OpenHistoryStore: %v", err)
	}

	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

	// AC-HIS-01: bounds (max 200 queries, 30-day retention, max 100 recent items, deduplication).
	epoch := hs.Epoch()
	for i := 0; i < 230; i++ {
		ts := now.Add(-time.Duration(i) * time.Minute)
		_, err := hs.RecordQuery(epoch, model.QueryHistoryEntry{
			RawQuery:           fmt.Sprintf("query-%03d", i),
			Scope:              model.ScopeFiles,
			CanonicalFilterKey: "ext=pdf",
		}, ts)
		if err != nil {
			t.Fatalf("RecordQuery %d: %v", i, err)
		}
	}
	// Duplicate query updates count rather than adding a new entry.
	_, err = hs.RecordQuery(epoch, model.QueryHistoryEntry{
		RawQuery:           "query-000",
		Scope:              model.ScopeFiles,
		CanonicalFilterKey: "ext=pdf",
	}, now.Add(time.Second))
	if err != nil {
		t.Fatalf("RecordQuery dup: %v", err)
	}
	// Old query (>30 days) gets pruned.
	_, err = hs.RecordQuery(epoch, model.QueryHistoryEntry{
		RawQuery: "ancient-query",
		Scope:    model.ScopeAll,
	}, now.AddDate(0, 0, -45))
	if err != nil {
		t.Fatalf("RecordQuery old: %v", err)
	}

	for i := 0; i < 120; i++ {
		_, err := hs.RecordRecent(epoch, model.RecentItem{
			ResultID:    fmt.Sprintf("item-%03d", i),
			Kind:        model.ItemKindFile,
			DisplayName: fmt.Sprintf("file-%03d.txt", i),
			Available:   true,
		}, now.Add(-time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatalf("RecordRecent %d: %v", i, err)
		}
	}
	// Also record the hidden app in recent items to verify Snapshot excludes it (AC-HIS-03).
	_, err = hs.RecordRecent(epoch, model.RecentItem{
		ResultID:    "app:sys-hidden-app",
		Kind:        model.ItemKindApp,
		TargetRef:   model.TargetRef{AppID: "sys-hidden-app"},
		DisplayName: "Hidden System App",
		Available:   true,
	}, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("RecordRecent hidden app: %v", err)
	}

	snap := hs.Snapshot(map[string]bool{"sys-hidden-app": true})
	if len(snap.Queries) > 200 {
		t.Errorf("AC-HIS-01 VIOLATION: queries count %d exceeds 200 cap", len(snap.Queries))
	}
	if len(snap.RecentItems) > 100 {
		t.Errorf("AC-HIS-01 VIOLATION: recent items count %d exceeds 100 cap", len(snap.RecentItems))
	}
	for _, q := range snap.Queries {
		if q.RawQuery == "ancient-query" {
			t.Errorf("AC-HIS-01 VIOLATION: >30-day query was not pruned")
		}
		if q.RawQuery == "query-000" && q.UseCount != 2 {
			t.Errorf("AC-HIS-01 VIOLATION: duplicate query use_count=%d, want 2", q.UseCount)
		}
	}
	for _, r := range snap.RecentItems {
		if r.TargetRef.AppID == "sys-hidden-app" {
			t.Errorf("AC-HIS-03 VIOLATION: hidden app surfaced in history snapshot")
		}
	}

	// AC-HIS-02: ClearHistory increments history_epoch so delayed async writes with stale epoch cannot resurrect data.
	staleEpoch := hs.Epoch()
	newEpoch, err := hs.ClearHistory(false)
	if err != nil {
		t.Fatalf("ClearHistory: %v", err)
	}
	if newEpoch <= staleEpoch {
		t.Fatalf("AC-HIS-02 VIOLATION: expected history_epoch to increment (%d -> %d)", staleEpoch, newEpoch)
	}
	recorded, err := hs.RecordQuery(staleEpoch, model.QueryHistoryEntry{
		RawQuery: "stale-zombie-query",
		Scope:    model.ScopeAll,
	}, now.Add(10*time.Second))
	if err != nil {
		t.Fatalf("RecordQuery stale: %v", err)
	}
	if recorded {
		t.Errorf("AC-HIS-02 VIOLATION: stale-epoch async write was accepted after ClearHistory")
	}
	recordedRecent, _ := hs.RecordRecent(staleEpoch, model.RecentItem{
		ResultID:    "zombie-item",
		Kind:        model.ItemKindFile,
		DisplayName: "zombie.txt",
	}, now.Add(10*time.Second))
	if recordedRecent {
		t.Errorf("AC-HIS-02 VIOLATION: stale-epoch recent item resurrected after ClearHistory")
	}
	afterClear := hs.Snapshot(nil)
	if len(afterClear.Queries) != 0 || len(afterClear.RecentItems) != 0 {
		t.Errorf("AC-HIS-02 VIOLATION: history not empty after clear: queries=%d recent=%d", len(afterClear.Queries), len(afterClear.RecentItems))
	}

	// Verify pinned/manual apps untouched by ClearHistory.
	loadedApps, err := persistence.LoadAppsState(appsPath)
	if err != nil {
		t.Fatalf("LoadAppsState after clear: %v", err)
	}
	if !loadedApps.Overrides["sys-pinned-app"].Pinned || len(loadedApps.ManualApps) != 1 {
		t.Errorf("AC-HIS-02 VIOLATION: ClearHistory affected pinned/manual apps")
	}

	// AC-HIS-03: Incognito mode drops all writes and does NOT backfill when turned off.
	incogEpoch := hs.SetIncognito(true)
	okQ, _ := hs.RecordQuery(incogEpoch, model.QueryHistoryEntry{RawQuery: "secret-incognito", Scope: model.ScopeAll}, now.Add(20*time.Second))
	okR, _ := hs.RecordRecent(incogEpoch, model.RecentItem{ResultID: "secret-file", Kind: model.ItemKindFile, DisplayName: "secret.pdf"}, now.Add(20*time.Second))
	if okQ || okR {
		t.Errorf("AC-HIS-03 VIOLATION: incognito mode recorded query=%v recent=%v", okQ, okR)
	}
	hs.SetIncognito(false)
	afterIncog := hs.Snapshot(nil)
	if len(afterIncog.Queries) != 0 || len(afterIncog.RecentItems) != 0 {
		t.Errorf("AC-HIS-03 VIOLATION: incognito session backfilled queries=%d recent=%d", len(afterIncog.Queries), len(afterIncog.RecentItems))
	}
}

// TestAC_REL_01_ConfigMigrationAndCrossOSExport verifies Spec §19.5 AC-REL-01 & §14.3.
func TestAC_REL_01_ConfigMigrationAndCrossOSExport(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")

	// 1. Legacy schema_version=0 migration preserves backup before atomic replace.
	legacyTOML := `
schema_version = 0
setup_complete = true
[startup]
hotkey = "Ctrl+Space"
[appearance]
theme = "dark"
`
	if err := os.WriteFile(cfgPath, []byte(legacyTOML), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	cfg, err := persistence.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig migration failed: %v", err)
	}
	if cfg.SchemaVersion != model.ConfigSchemaVersion {
		t.Errorf("expected migrated schema_version=%d, got %d", model.ConfigSchemaVersion, cfg.SchemaVersion)
	}
	if cfg.Startup.Hotkey != "Ctrl+Space" || cfg.Appearance.Theme != "dark" {
		t.Errorf("migration lost user values: hotkey=%q theme=%q", cfg.Startup.Hotkey, cfg.Appearance.Theme)
	}
	backupPath := cfgPath + ".bak-v0"
	if _, err := os.Stat(backupPath); err != nil {
		t.Errorf("AC-REL-01 VIOLATION: pre-migration backup %s was not preserved: %v", backupPath, err)
	}

	// 2. Downgrade / future schema_version rejection without destroying file.
	futurePath := filepath.Join(dir, "future.toml")
	futureContent := "schema_version = 99\n[startup]\nhotkey = \"Alt+Space\"\n"
	if err := os.WriteFile(futurePath, []byte(futureContent), 0o600); err != nil {
		t.Fatalf("write future config: %v", err)
	}
	if _, err := persistence.LoadConfig(futurePath); err == nil {
		t.Errorf("AC-REL-01 VIOLATION: future schema_version=99 should be rejected on downgrade")
	}
	rawAfter, err := os.ReadFile(futurePath)
	if err != nil || string(rawAfter) != futureContent {
		t.Errorf("AC-REL-01 VIOLATION: future config file was modified or corrupted during rejected downgrade")
	}

	// 3. Cross-OS Export/Import marks Windows targets as pending-repair on Linux and excludes history/content.
	apps := persistence.NewAppsState()
	apps.ManualApps = []model.AppEntry{
		{
			AppID:       "win-app-1",
			SourceKind:  model.AppSourceManual,
			DisplayName: "Notepad++",
			LaunchTarget: model.LaunchTarget{
				Kind:       model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{Path: `C:\Program Files\Notepad++\notepad++.exe`},
			},
			Available: true,
		},
	}
	sources := []model.Source{
		{SourceID: "src-1", NativeRoot: `C:\Users\Alice\Documents`},
	}
	bundleBytes, err := persistence.BuildExportBundle("windows", cfg, apps, sources)
	if err != nil {
		t.Fatalf("BuildExportBundle: %v", err)
	}
	if strings.Contains(string(bundleBytes), `"queries"`) || strings.Contains(string(bundleBytes), `"recent_items"`) {
		t.Errorf("Spec §14.3 VIOLATION: ExportBundle must not include history")
	}
	imp, err := persistence.ImportExportBundle(bundleBytes, "linux")
	if err != nil {
		t.Fatalf("ImportExportBundle: %v", err)
	}
	if !imp.CrossOSImport || imp.PendingRepairApps != 1 || imp.PendingRepairSource != 1 {
		t.Errorf("Spec §14.3 VIOLATION: cross-OS import expected pending repair app=1 source=1, got %+v", imp)
	}
	if len(imp.AppsState.ManualApps) != 1 || !imp.AppsState.ManualApps[0].PendingRepair || imp.AppsState.ManualApps[0].Available {
		t.Errorf("Spec §14.3 VIOLATION: imported Windows app on Linux must be PendingRepair=true, Available=false")
	}
}

// TestAC_QRY_01_ASTAndFiltersContract verifies Spec §5 QRY-001..003 query parsing, AND/OR filters,
// Windows drive disambiguation, compound extensions, and folder size exclusion.
func TestAC_QRY_01_ASTAndFiltersContract(t *testing.T) {
	refTime := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)

	ast, err := query.ParseWithOptions(`"annual report" ext:pdf,docx in:"C:/Work" modified:7d size:>1KiB`, query.ParseOptions{
		Now:      refTime,
		Location: time.UTC,
	})
	if err != nil {
		t.Fatalf("ParseWithOptions failed: %v", err)
	}
	if len(ast.Phrases) != 1 || ast.Phrases[0] != "annual report" {
		t.Errorf("expected phrase 'annual report', got %v", ast.Phrases)
	}
	if len(ast.Filters.Extensions) != 2 {
		t.Errorf("expected 2 extensions (pdf, docx), got %v", ast.Filters.Extensions)
	}
	if len(ast.Filters.InPaths) != 1 || ast.Filters.InPaths[0] != "C:/Work" {
		t.Errorf("expected location C:/Work, got %v", ast.Filters.InPaths)
	}

	// Compound extension classification (.tar.gz -> archive, ext:gz and ext:tar.gz both match).
	if grp := query.ClassifyFile("backup.tar.gz", false); grp.TypeGroup != model.TypeGroupArchive {
		t.Errorf("expected backup.tar.gz -> archive, got %+v", grp)
	}
	if !query.MatchExtension("backup.tar.gz", false, "tar.gz") || !query.MatchExtension("backup.tar.gz", false, "gz") {
		t.Errorf("expected backup.tar.gz to match both tar.gz and gz")
	}

	// Folder must NOT match size filter (even size:0 or size:<1MiB).
	sizeAST, err := query.Parse("size:<1MiB")
	if err != nil {
		t.Fatalf("Parse size:<1MiB: %v", err)
	}
	zero := int64(0)
	folderMatch := query.MatchesFilters(query.FilterCandidate{
		Name:       "empty-folder",
		NativePath: `C:\Work\empty-folder`,
		IsDir:      true,
		SizeBytes:  &zero,
		ModTime:    &refTime,
	}, sizeAST.Filters)
	if folderMatch {
		t.Errorf("QRY-002 VIOLATION: folder matched file size filter as 0-byte file")
	}

	// Plain Windows drive path token must NOT error as unknown filter field.
	driveAST, err := query.Parse(`C:/Work/reports`)
	if err != nil {
		t.Fatalf("QRY-003 VIOLATION: Windows drive path treated as unknown filter: %v", err)
	}
	if len(driveAST.Terms) != 1 || driveAST.Terms[0] != `C:/Work/reports` {
		t.Errorf("unexpected drive path AST: %+v", driveAST)
	}
}
