package model_test

import (
	"encoding/json"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestSourceStatesCompleteness(t *testing.T) {
	states := model.ValidSourceStates()
	if len(states) != 11 {
		t.Fatalf("expected 11 IDX-002 source states, got %d", len(states))
	}
	seen := make(map[model.SourceState]bool)
	for _, s := range states {
		if !s.IsValid() {
			t.Errorf("state %q reported invalid", s)
		}
		if seen[s] {
			t.Errorf("duplicate state %q", s)
		}
		seen[s] = true
	}
	if model.SourceState("Bogus").IsValid() {
		t.Errorf("expected unknown state to be invalid")
	}
}

func TestLaunchTargetValidationAndClone(t *testing.T) {
	validCases := []model.LaunchTarget{
		{
			Kind:      model.LaunchTargetSystemApp,
			SystemApp: &model.SystemAppRef{PlatformID: "Microsoft.WindowsNotepad_8wekyb3d8bbwe!App"},
		},
		{
			Kind:       model.LaunchTargetExecutable,
			Executable: &model.ExecutableRef{Path: `/usr/bin/htop`, Args: []string{"-u", "alice"}, CWD: "/home/alice", RequiresTerminal: true},
		},
		{
			Kind:     model.LaunchTargetShortcut,
			Shortcut: &model.ShortcutRef{Path: `C:\Users\Alice\Desktop\Tool.lnk`},
		},
	}
	for _, tc := range validCases {
		if err := tc.Validate(); err != nil {
			t.Errorf("expected valid target %+v, got error: %v", tc, err)
		}
		cloned := tc.Clone()
		b1, _ := json.Marshal(tc)
		b2, _ := json.Marshal(cloned)
		if string(b1) != string(b2) {
			t.Errorf("clone mismatch: %s vs %s", b1, b2)
		}
	}

	// Mutating cloned args must not affect original.
	orig := validCases[1]
	cp := orig.Clone()
	cp.Executable.Args[0] = "mutated"
	if orig.Executable.Args[0] != "-u" {
		t.Fatalf("clone did not deep copy Args")
	}

	invalidCases := []model.LaunchTarget{
		{Kind: model.LaunchTargetSystemApp},
		{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "ok"}, Executable: &model.ExecutableRef{Path: "/bin/ls"}},
		{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{Path: "   "}},
		{Kind: model.LaunchTargetShortcut, Shortcut: &model.ShortcutRef{}},
		{Kind: "unknown"},
	}
	for _, tc := range invalidCases {
		if err := tc.Validate(); err == nil {
			t.Errorf("expected invalid target %+v to fail validation", tc)
		}
	}
}

func TestSearchItemNilSizeVsZero(t *testing.T) {
	folder := model.SearchItem{
		ResultID:    "dir-1",
		Kind:        model.ItemKindFolder,
		DisplayName: "Docs",
		Type:        model.TypeGroupFolder,
		SizeBytes:   nil, // absent/unknown for folder
	}
	raw, err := json.Marshal(folder)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var decoded model.SearchItem
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if decoded.SizeBytes != nil {
		t.Fatalf("expected nil SizeBytes for folder, got %d", *decoded.SizeBytes)
	}

	zero := int64(0)
	emptyFile := model.SearchItem{
		ResultID:    "file-0",
		Kind:        model.ItemKindFile,
		DisplayName: "empty.txt",
		Type:        model.TypeGroupDocument,
		SizeBytes:   &zero,
	}
	raw, _ = json.Marshal(emptyFile)
	var decodedFile model.SearchItem
	_ = json.Unmarshal(raw, &decodedFile)
	if decodedFile.SizeBytes == nil || *decodedFile.SizeBytes != 0 {
		t.Fatalf("expected explicit 0 SizeBytes for empty file")
	}
}

func TestDefaultsAndAppError(t *testing.T) {
	cp := model.DefaultContentPolicy()
	if cp.Enabled || cp.IncludeGitWorktrees {
		t.Fatalf("content policy must default to disabled and no auto Git worktrees")
	}
	limits := model.DefaultResourceLimits()
	if limits.MaxUIResults != 500 || limits.DefaultPageSize != 50 || limits.MaxExtractWorkers != 1 {
		t.Fatalf("unexpected default resource limits: %+v", limits)
	}
	err := model.NewOffsetError(model.ErrInvalidQuery, 7, "bad token")
	if err.Error() == "" || err.Offset == nil || *err.Offset != 7 {
		t.Fatalf("unexpected offset error: %+v", err)
	}

	ver := model.CurrentVersionInfo()
	if ver.AppVersion != model.AppVersion || ver.AppVersion == "" || ver.IndexFormatVersion != 2 {
		t.Fatalf("expected current AppVersion & IndexFormatVersion 2, got %+v", ver)
	}
	if got := model.DefaultSearchHotkey().DisplayLabel(model.LangZhCN); got != "双击 Ctrl" {
		t.Fatalf("unexpected zh-CN keycap label: %q", got)
	}
	if got := (model.HotkeyBinding{Trigger: model.HotkeyTriggerLongPress, Key: "Alt", ThresholdMs: 450}).DisplayLabel(model.LangEn); got != "Hold Alt" {
		t.Fatalf("unexpected en long-press keycap label: %q", got)
	}
	if got := (model.HotkeyBinding{Trigger: model.HotkeyTriggerLongPress, Key: "Alt", ThresholdMs: 450}).DisplayLabel(model.LangEo); got != "Tenu Alt" {
		t.Fatalf("unexpected eo long-press keycap label: %q", got)
	}

	// Verify v0.1.1 appearance (including MaterialSystem), surface, hotkey, and updater contracts.
	if len(model.ValidThemeMaterials()) != 5 {
		t.Fatalf("expected 5 theme materials (system + 4), got %d", len(model.ValidThemeMaterials()))
	}
	for _, m := range model.ValidThemeMaterials() {
		if !m.IsValid() {
			t.Errorf("material %q invalid", m)
		}
	}
	if !model.SurfaceSearch.IsValid() || !model.SurfaceLaunchpad.IsValid() || model.SurfaceMode("bogus").IsValid() {
		t.Fatalf("unexpected SurfaceMode validation")
	}
	shk := model.DefaultSearchHotkey()
	if err := shk.Validate(); err != nil || shk.Trigger != model.HotkeyTriggerDoubleTap || shk.Key != "Ctrl" || shk.ThresholdMs != 350 {
		t.Fatalf("unexpected DefaultSearchHotkey: %+v err=%v", shk, err)
	}
	lhk := model.DefaultLaunchpadHotkey()
	if err := lhk.Validate(); err != nil || lhk.Trigger != model.HotkeyTriggerDoubleTap || lhk.Key != "Alt" || lhk.ThresholdMs != 350 {
		t.Fatalf("unexpected DefaultLaunchpadHotkey: %+v err=%v", lhk, err)
	}
	if err := (model.HotkeyBinding{Trigger: model.HotkeyTriggerLongPress, Key: "Ctrl", ThresholdMs: 450}).Validate(); err != nil {
		t.Fatalf("long_press should validate: %v", err)
	}
	if err := (model.HotkeyBinding{Trigger: model.HotkeyTriggerDoubleTap, Key: "Ctrl", ThresholdMs: 50}).Validate(); err == nil {
		t.Fatalf("out-of-bounds threshold should fail")
	}

	caps := model.EngineCapabilities{
		NTFSAccelerationAvailable: false,
		NTFSHelper: &model.NTFSHelperInfo{
			Installed:      false,
			Running:        false,
			Available:      false,
			ActiveMode:     model.SourceModeDirectoryWalk,
			FallbackReason: "ntfs helper not installed",
		},
	}
	raw, mErr := json.Marshal(caps)
	if mErr != nil {
		t.Fatalf("marshal EngineCapabilities with NTFSHelperInfo: %v", mErr)
	}
	var decoded model.EngineCapabilities
	if uErr := json.Unmarshal(raw, &decoded); uErr != nil {
		t.Fatalf("unmarshal EngineCapabilities: %v", uErr)
	}
	if decoded.NTFSHelper == nil || decoded.NTFSHelper.ActiveMode != model.SourceModeDirectoryWalk || decoded.NTFSHelper.FallbackReason != "ntfs helper not installed" {
		t.Fatalf("unexpected decoded NTFSHelper: %+v", decoded.NTFSHelper)
	}

	st := model.IndexStatus{
		SourceID:       "src-1",
		State:          model.SourceStateReady,
		Stage:          model.IndexStageCommitting,
		Mode:           model.SourceModeDirectoryWalk,
		RequestedMode:  model.SourceModeAuto,
		FallbackReason: "helper unavailable",
	}
	stRaw, _ := json.Marshal(st)
	var stDec model.IndexStatus
	_ = json.Unmarshal(stRaw, &stDec)
	if stDec.RequestedMode != model.SourceModeAuto || stDec.FallbackReason != "helper unavailable" || stDec.Stage != model.IndexStageCommitting {
		t.Fatalf("unexpected IndexStatus round-trip: %+v", stDec)
	}

	// Verify v0.1.3 LaunchpadFolder & FolderSize contracts.
	if !model.FolderSize1x1.IsValid() || !model.FolderSize2x1.IsValid() || !model.FolderSize2x2.IsValid() || model.FolderSize("3x3").IsValid() {
		t.Fatalf("unexpected FolderSize validation")
	}
	if model.NormalizeFolderSize("") != model.FolderSize1x1 || model.NormalizeFolderSize("bad") != model.FolderSize1x1 || model.NormalizeFolderSize(model.FolderSize2x2) != model.FolderSize2x2 {
		t.Fatalf("unexpected NormalizeFolderSize behavior")
	}
	folder := model.LaunchpadFolder{
		ID:     "folder-1",
		Name:   "Utilities",
		AppIDs: []string{"app-a", "app-b"},
		Size:   model.FolderSize2x1,
		Order:  3,
	}
	fRaw, fErr := json.Marshal(folder)
	if fErr != nil {
		t.Fatalf("marshal LaunchpadFolder: %v", fErr)
	}
	var fDec model.LaunchpadFolder
	if uErr := json.Unmarshal(fRaw, &fDec); uErr != nil {
		t.Fatalf("unmarshal LaunchpadFolder: %v", uErr)
	}
	if fDec.ID != "folder-1" || fDec.Name != "Utilities" || len(fDec.AppIDs) != 2 || fDec.Size != model.FolderSize2x1 || fDec.Order != 3 {
		t.Fatalf("unexpected LaunchpadFolder round-trip: %+v", fDec)
	}

	// Verify v0.1.5 DefaultActionShortcuts & NormalizeActionShortcuts.
	order := model.ActionShortcutOrder()
	defs := model.DefaultActionShortcuts()
	if len(order) != 11 || len(defs) != 11 || defs[model.ShortcutActions].Combo != "Ctrl+K" {
		t.Fatalf("expected 11 default action shortcuts, got order=%d defs=%d", len(order), len(defs))
	}
	for _, id := range order {
		b, ok := defs[id]
		if !ok || b.Validate() != nil {
			t.Fatalf("default action shortcut %q invalid: %+v", id, b)
		}
	}
	norm := model.NormalizeActionShortcuts(map[string]model.HotkeyBinding{
		model.ShortcutFocusSearch: {Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+K"},
		"unknown_id":              {Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+Z"},
		model.ShortcutCopyPath:    {Trigger: model.HotkeyTriggerCombo, Combo: ""}, // invalid -> fallback
	})
	if norm[model.ShortcutActions].Combo == "Ctrl+K" || norm[model.ShortcutFocusSearch].Combo != "Ctrl+K" || norm[model.ShortcutCopyPath].Combo != "Ctrl+Shift+C" {
		t.Fatalf("unexpected normalized shortcuts: %+v", norm)
	}
	if _, ok := norm["unknown_id"]; ok {
		t.Fatalf("unknown shortcut id should be stripped")
	}
}

func TestVersionIdentifiesActualEngine(t *testing.T) {
	v := model.CurrentVersionInfo()
	if v.Platform == "windows" {
		if v.Backend != "seekfs" || v.BackendLabel() != "seekfs v1.12.1" {
			t.Fatal(v.BackendLabel())
		}
	} else if v.Platform == "linux" && v.BackendLabel() != "DZN2" {
		t.Fatal(v.BackendLabel())
	}
}
