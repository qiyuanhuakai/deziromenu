package appcore

import (
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestAppCatalogOverridesReuseAndCategories(t *testing.T) {
	cat := NewAppCatalog(persistence.NewAppsState())
	cat.MergeDiscovered([]model.AppEntry{
		{
			AppID:       "win:Microsoft.VSCode",
			SourceKind:  model.AppSourceSystem,
			PlatformID:  "Microsoft.VSCode",
			DisplayName: "Visual Studio Code",
			LaunchTarget: model.LaunchTarget{
				Kind:      model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{PlatformID: "Microsoft.VSCode"},
			},
			EntryPath:      `C:\Users\dev\AppData\Local\Programs\VSCode\Code.exe`,
			ExecutablePath: `C:\Users\dev\AppData\Local\Programs\VSCode\Code.exe`,
			Available:      true,
		},
	})

	// Hide system app -> survives refresh, cannot be deleted as manual app (APP-003, AC-APP-03).
	if err := cat.HideApp("win:Microsoft.VSCode"); err != nil {
		t.Fatalf("HideApp failed: %v", err)
	}
	if err := cat.DeleteManualApp("win:Microsoft.VSCode"); err == nil {
		t.Fatalf("expected DeleteManualApp to reject system app")
	}
	cat.MergeDiscovered([]model.AppEntry{
		{
			AppID:       "win:Microsoft.VSCode",
			SourceKind:  model.AppSourceSystem,
			PlatformID:  "Microsoft.VSCode",
			DisplayName: "Visual Studio Code",
			LaunchTarget: model.LaunchTarget{
				Kind:      model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{PlatformID: "Microsoft.VSCode"},
			},
			EntryPath:      `C:\Users\dev\AppData\Local\Programs\VSCode\Code.exe`,
			ExecutablePath: `C:\Users\dev\AppData\Local\Programs\VSCode\Code.exe`,
			Available:      true,
		},
	})
	if !cat.HiddenAppIDs()["win:Microsoft.VSCode"] {
		t.Fatalf("expected hidden override to survive catalog refresh")
	}

	// Adding already-discovered app with default config reuses system app_id (pins + unhides, no duplicate UUID, APP-002).
	reusedID, reused, err := cat.AddManualApp(ManualAppInput{
		DisplayName: "Visual Studio Code",
		LaunchTarget: model.LaunchTarget{
			Kind:       model.LaunchTargetExecutable,
			Executable: &model.ExecutableRef{Path: `C:\Users\dev\AppData\Local\Programs\VSCode\Code.exe`},
		},
	})
	if err != nil {
		t.Fatalf("AddManualApp failed: %v", err)
	}
	if !reused || reusedID != "win:Microsoft.VSCode" {
		t.Fatalf("expected system app_id reuse, got id=%q reused=%v", reusedID, reused)
	}
	if cat.HiddenAppIDs()["win:Microsoft.VSCode"] {
		t.Fatalf("expected reused system app to be unhidden")
	}
	_, ov, _ := cat.Get("win:Microsoft.VSCode")
	if !ov.Pinned {
		t.Fatalf("expected reused system app to be pinned")
	}

	// Adding same binary with custom structured args creates distinct manual entry (APP-002, AC-APP-04).
	custom1, reused1, err := cat.AddManualApp(ManualAppInput{
		DisplayName:    "VSCode (Profile Work)",
		OriginSystemID: "win:Microsoft.VSCode",
		LaunchTarget: model.LaunchTarget{
			Kind: model.LaunchTargetExecutable,
			Executable: &model.ExecutableRef{
				Path: `C:\Users\dev\AppData\Local\Programs\VSCode\Code.exe`,
				Args: []string{"--profile", "Work"},
			},
		},
	})
	if err != nil || reused1 || custom1 == "win:Microsoft.VSCode" {
		t.Fatalf("expected distinct manual UUID for custom args, got id=%q reused=%v err=%v", custom1, reused1, err)
	}
	custom2, _, err := cat.AddManualApp(ManualAppInput{
		DisplayName:    "VSCode (Profile Work)", // Same display name, different args (AC-APP-04)
		OriginSystemID: "win:Microsoft.VSCode",
		LaunchTarget: model.LaunchTarget{
			Kind: model.LaunchTargetExecutable,
			Executable: &model.ExecutableRef{
				Path: `C:\Users\dev\AppData\Local\Programs\VSCode\Code.exe`,
				Args: []string{"--profile", "Personal"},
			},
		},
	})
	if err != nil || custom2 == custom1 {
		t.Fatalf("expected distinct identity for same name with different args")
	}

	// Flat categories: create, assign, rename, move, delete -> app returns to uncategorized (APP-003/004).
	cDev, err := cat.AddCategory("Dev")
	if err != nil {
		t.Fatal(err)
	}
	cMedia, err := cat.AddCategory("Media")
	if err != nil {
		t.Fatal(err)
	}
	if err := cat.SetAppCategory(custom1, cDev.ID); err != nil {
		t.Fatal(err)
	}
	if err := cat.RenameCategory(cDev.ID, "Development"); err != nil {
		t.Fatal(err)
	}
	if err := cat.MoveCategory(cMedia.ID, 0); err != nil {
		t.Fatal(err)
	}
	if cats := cat.Categories(); cats[0].ID != cMedia.ID || cats[1].Name != "Development" {
		t.Fatalf("unexpected categories after move/rename: %+v", cats)
	}
	if err := cat.DeleteCategory(cDev.ID); err != nil {
		t.Fatal(err)
	}
	_, ovAfter, _ := cat.Get(custom1)
	if ovAfter.Category != "" {
		t.Fatalf("expected app category cleared on category delete, got %q", ovAfter.Category)
	}

	// Missing system app during scan stays marked Unavailable without losing overrides (AC-APP-05).
	cat.MergeDiscovered(nil)
	entMissing, ovMissing, ok := cat.Get("win:Microsoft.VSCode")
	if !ok || entMissing.Available || !ovMissing.Pinned {
		t.Fatalf("expected missing system app marked Unavailable with Pinned override preserved: ent=%+v ov=%+v", entMissing, ovMissing)
	}
}

func TestAppMatchingRankingPinyinAndFolding(t *testing.T) {
	cat := NewAppCatalog(persistence.NewAppsState())
	cat.MergeDiscovered([]model.AppEntry{
		{
			AppID:          "app:code",
			SourceKind:     model.AppSourceSystem,
			DisplayName:    "Code",
			LaunchTarget:   model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "code"}},
			EntryPath:      `C:\Apps\Code.lnk`,
			ExecutablePath: `C:\Apps\Code.exe`,
			Available:      true,
		},
		{
			AppID:        "app:code-insiders",
			SourceKind:   model.AppSourceSystem,
			DisplayName:  "Code Insiders",
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "code-insiders"}},
			Available:    true,
		},
		{
			AppID:        "app:mycode",
			SourceKind:   model.AppSourceSystem,
			DisplayName:  "MyCodeEditor",
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "mycode"}},
			Available:    true,
		},
		{
			AppID:        "app:wechat",
			SourceKind:   model.AppSourceSystem,
			DisplayName:  "微信",
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "wechat"}},
			Available:    true,
		},
	})
	_ = cat.SetAlias("app:mycode", "code", nil) // Alias exact match for "code"
	_ = cat.SetPinned("app:code-insiders", true)

	// Extreme usage history on prefix match must NOT overpower exact name match "Code" (APP-004, QRY-004).
	stats := map[string]model.RankingStat{
		"app:app:code-insiders": {TargetKey: "app:app:code-insiders", UseCount: 9999, DecayedScore: 5000, LastUsedAt: time.Now()},
	}
	ast, _ := query.Parse("code")
	res := cat.SearchApps(ast, stats, model.SortRelevance)
	if len(res) < 3 {
		t.Fatalf("expected at least 3 matches for 'code', got %d", len(res))
	}
	if res[0].AppID != "app:code" {
		t.Fatalf("expected exact name match 'Code' #1 despite heavy history on prefix match, got %q (score=%.1f vs %.1f)",
			res[0].AppID, res[0].MatchInfo.Score, res[1].MatchInfo.Score)
	}
	if res[1].AppID != "app:code-insiders" {
		t.Fatalf("expected prefix match 'Code Insiders' #2, got %q", res[1].AppID)
	}
	if res[2].AppID != "app:mycode" {
		t.Fatalf("expected alias match 'MyCodeEditor' #3, got %q", res[2].AppID)
	}

	// Precomputed Pinyin full ("weixin") and initials ("wx") match "微信" (APP-004).
	for _, pyQ := range []string{"weixin", "wx"} {
		pyAST, _ := query.Parse(pyQ)
		pyRes := cat.SearchApps(pyAST, nil, model.SortRelevance)
		if len(pyRes) != 1 || pyRes[0].AppID != "app:wechat" {
			t.Fatalf("expected Pinyin query %q to match 微信, got %+v", pyQ, pyRes)
		}
	}

	// Duplicate app/shortcut folding in ScopeAll (QRY-004).
	fileItems := []model.SearchItem{
		{
			ResultID:    "file:1",
			Provider:    "files",
			Kind:        model.ItemKindFile,
			DisplayName: "Code.lnk",
			NativePath:  `C:\Apps\Code.lnk`,
			TargetRef: model.TargetRef{
				Kind:    model.ItemKindFile,
				FileRef: &model.FileRef{CurrentNativePath: `C:\Apps\Code.lnk`},
			},
		},
		{
			ResultID:    "file:2",
			Provider:    "files",
			Kind:        model.ItemKindFile,
			DisplayName: "notes.txt",
			NativePath:  `C:\Docs\notes.txt`,
		},
	}
	foldedApps, foldedFiles := FoldDuplicateAppShortcuts(res[:1], fileItems, cat)
	if len(foldedFiles) != 1 || foldedFiles[0].ResultID != "file:2" {
		t.Fatalf("expected Code.lnk folded out of ScopeAll files, got %+v", foldedFiles)
	}
	if foldedApps[0].FoldedFileRef == nil || foldedApps[0].FoldedFileRef.CurrentNativePath != `C:\Apps\Code.lnk` {
		t.Fatalf("expected FoldedFileRef preserved on folded app row: %+v", foldedApps[0])
	}
}
