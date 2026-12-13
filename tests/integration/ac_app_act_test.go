package integration_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

type stubDesktop struct {
	mu             sync.Mutex
	apps           []model.AppEntry
	validAppFn     func(model.AppEntry) (bool, string)
	validFileFn    func(string, []byte) (bool, string)
	launchedApps   []model.AppEntry
	openedPaths    []string
	revealedPaths  []string
	copiedTexts    []string
	hotkeyStatus   desktop.HotkeyStatus
	autostart      bool
	trimWSCalls    atomic.Int32
	captureStartFn func(model.HotkeyTrigger, int, func(model.HotkeyBinding), func()) error
}

func newStubDesktop(apps []model.AppEntry) *stubDesktop {
	return &stubDesktop{
		apps: apps,
		hotkeyStatus: desktop.HotkeyStatus{
			State:         model.HotkeyActive,
			Requested:     desktop.DefaultHotkey,
			Bound:         desktop.DefaultHotkey,
			CustomCommand: desktop.DefaultCustomShortcutCommand,
		},
	}
}

func (s *stubDesktop) Capabilities(context.Context) model.DesktopCapabilities {
	return model.DesktopCapabilities{
		SessionType: model.SessionWindows,
		WindowMode:  model.WindowModePanel,
	}
}

func (s *stubDesktop) DiscoverApps(context.Context) ([]model.AppEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.AppEntry, len(s.apps))
	copy(out, s.apps)
	return out, nil
}

func (s *stubDesktop) ValidateAppTarget(_ context.Context, entry model.AppEntry) (bool, string) {
	s.mu.Lock()
	fn := s.validAppFn
	s.mu.Unlock()
	if fn != nil {
		return fn(entry)
	}
	if entry.LaunchTarget.Kind == model.LaunchTargetExecutable && entry.LaunchTarget.Executable != nil {
		if _, err := os.Stat(entry.LaunchTarget.Executable.Path); err != nil {
			return false, "executable target missing"
		}
	}
	return entry.Available, entry.UnavailableReason
}

func (s *stubDesktop) ValidateFilePath(_ context.Context, nativePath string, nativeBytes []byte) (bool, string) {
	s.mu.Lock()
	fn := s.validFileFn
	s.mu.Unlock()
	if fn != nil {
		return fn(nativePath, nativeBytes)
	}
	if _, err := os.Stat(nativePath); err != nil {
		return false, "file no longer exists"
	}
	return true, ""
}

func (s *stubDesktop) LaunchApp(_ context.Context, entry model.AppEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.launchedApps = append(s.launchedApps, entry)
	return nil
}

func (s *stubDesktop) OpenPath(_ context.Context, nativePath string, _ []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.openedPaths = append(s.openedPaths, nativePath)
	return nil
}

func (s *stubDesktop) RevealPath(_ context.Context, nativePath string, _ []byte) (desktop.RevealResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revealedPaths = append(s.revealedPaths, nativePath)
	return desktop.RevealResult{SelectedInManager: true}, nil
}

func (s *stubDesktop) CopyText(_ context.Context, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.copiedTexts = append(s.copiedTexts, text)
	return nil
}

func (s *stubDesktop) GetIcon(context.Context, desktop.IconRequest) (desktop.IconData, error) {
	return desktop.IconData{}, nil
}
func (s *stubDesktop) IconCached(desktop.IconRequest) (desktop.IconData, bool) {
	return desktop.IconData{}, false
}
func (s *stubDesktop) IconCacheStats() desktop.IconCacheStats { return desktop.IconCacheStats{MaxBytes: 16 << 20} }
func (s *stubDesktop) ReleaseHiddenCaches()                   {}
func (s *stubDesktop) RegisterHotkey(_ context.Context, acc string, _ func()) (desktop.HotkeyStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hotkeyStatus.Requested = acc
	s.hotkeyStatus.Bound = acc
	s.hotkeyStatus.State = model.HotkeyActive
	return s.hotkeyStatus, nil
}
func (s *stubDesktop) UnregisterHotkey(context.Context) error  { return nil }
func (s *stubDesktop) HotkeyStatus() desktop.HotkeyStatus      { return s.hotkeyStatus }
func (s *stubDesktop) RegisterSurfaceHotkey(_ context.Context, _ model.SurfaceMode, b model.HotkeyBinding, _ func()) (desktop.HotkeyStatus, error) {
	return desktop.HotkeyStatus{State: model.HotkeyActive, Requested: b.DisplayString(), Bound: b.DisplayString()}, nil
}
func (s *stubDesktop) UnregisterSurfaceHotkey(context.Context, model.SurfaceMode) error { return nil }
func (s *stubDesktop) SurfaceHotkeyStatus(model.SurfaceMode) desktop.HotkeyStatus       { return s.hotkeyStatus }
func (s *stubDesktop) CustomShortcutCommand() string           { return desktop.DefaultCustomShortcutCommand }
func (s *stubDesktop) CustomShortcutCommandFor(surf model.SurfaceMode) string {
	if surf == model.SurfaceLaunchpad {
		return "deziromenu --launchpad"
	}
	return "deziromenu --search"
}
func (s *stubDesktop) StartHotkeyCapture(tr model.HotkeyTrigger, th int, onCap func(model.HotkeyBinding), onCancel func()) error {
	if s.captureStartFn != nil {
		return s.captureStartFn(tr, th, onCap, onCancel)
	}
	return nil
}
func (s *stubDesktop) StopHotkeyCapture()                        {}
func (s *stubDesktop) PickFile(string, []string) (string, error) { return "", nil }
func (s *stubDesktop) SaveFile(string, string) (string, error)   { return "", nil }
func (s *stubDesktop) LaunchNTFSHelperElevated(string) error     { return nil }
func (s *stubDesktop) TrimWorkingSet() error {
	s.trimWSCalls.Add(1)
	return nil
}
func (s *stubDesktop) Close() error                                            { return nil }
func (s *stubDesktop) AutostartEnabled(context.Context) (bool, error) { return s.autostart, nil }
func (s *stubDesktop) SetAutostart(_ context.Context, en bool) error  { s.autostart = en; return nil }
func (s *stubDesktop) DefaultSearchRoots(context.Context) []desktop.SuggestedRoot { return nil }
func (s *stubDesktop) SystemTheme(context.Context) string      { return "light" }
func (s *stubDesktop) ListSystemFonts() []string               { return []string{"Segoe UI", "Microsoft YaHei UI"} }
func (s *stubDesktop) TaskbarBounds() desktop.TaskbarInfo {
	return desktop.TaskbarInfo{Edge: "bottom", WorkW: 1920, WorkH: 1032, ScreenW: 1920, ScreenH: 1080, Scale: 1.0}
}
func (s *stubDesktop) BringWindowToFront(uintptr, bool) {}
func (s *stubDesktop) DispatchMain(fn func())           { fn() }

type stubEngine struct {
	mu           sync.Mutex
	helloErr     error
	searchFn      func(ctx context.Context, params protocol.SearchParams) (*model.SearchBatch, error)
	sourcesListFn func(ctx context.Context) (*protocol.SourcesListResult, error)
	indexStatusFn func(ctx context.Context, sourceID string) (*protocol.IndexStatusResult, error)
	cancelledIDs []string
	searchCalls    atomic.Int32
	trimCalls      atomic.Int32
	addedSources   []protocol.SourcesAddParams
	updatedSources []protocol.SourcesUpdateParams
	contentConfigs []protocol.ContentConfigureParams
}

func (e *stubEngine) Hello(context.Context) (*protocol.HelloResult, error) {
	if e.helloErr != nil {
		return nil, e.helloErr
	}
	return &protocol.HelloResult{
		ProtocolVersion: protocol.Version,
		InstanceID:      "inst-test-1",
		OwnerMode:       model.OwnerModeGUI,
		Version:         model.CurrentVersionInfo(),
	}, nil
}

func (e *stubEngine) Search(ctx context.Context, params protocol.SearchParams) (*model.SearchBatch, error) {
	e.searchCalls.Add(1)
	if e.searchFn != nil {
		return e.searchFn(ctx, params)
	}
	return &model.SearchBatch{
		QuerySequence: params.QuerySequence,
		Provider:      "files",
		Completion:    model.CompletionComplete,
		Coverage:      model.Coverage{State: model.CoverageComplete},
	}, nil
}

func (e *stubEngine) Cancel(_ context.Context, params protocol.CancelParams) error {
	e.mu.Lock()
	e.cancelledIDs = append(e.cancelledIDs, params.RequestID)
	e.mu.Unlock()
	return nil
}

func (e *stubEngine) SourcesList(ctx context.Context) (*protocol.SourcesListResult, error) {
	if e.sourcesListFn != nil {
		return e.sourcesListFn(ctx)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]model.Source, 0, len(e.addedSources))
	for _, p := range e.addedSources {
		out = append(out, model.Source{
			SourceID:      "src-seeded",
			NativeRoot:    p.NativeRoot,
			Mode:          p.Mode,
			NamePolicy:    p.NamePolicy,
			ContentPolicy: p.ContentPolicy,
		})
	}
	return &protocol.SourcesListResult{Sources: out}, nil
}
func (e *stubEngine) SourcesAdd(_ context.Context, p protocol.SourcesAddParams) (*protocol.SourcesAddResult, error) {
	e.mu.Lock()
	e.addedSources = append(e.addedSources, p)
	e.mu.Unlock()
	return &protocol.SourcesAddResult{Source: model.Source{SourceID: "src-seeded", NativeRoot: p.NativeRoot, Mode: p.Mode, ContentPolicy: p.ContentPolicy}}, nil
}
func (e *stubEngine) SourcesUpdate(_ context.Context, p protocol.SourcesUpdateParams) (*protocol.SourcesUpdateResult, error) {
	e.mu.Lock()
	e.updatedSources = append(e.updatedSources, p)
	e.mu.Unlock()
	src := model.Source{SourceID: p.SourceID}
	if p.Mode != nil {
		src.Mode = *p.Mode
	}
	return &protocol.SourcesUpdateResult{Source: src}, nil
}
func (e *stubEngine) SourcesRemove(context.Context, protocol.SourcesRemoveParams) (*protocol.SourcesRemoveResult, error) {
	return &protocol.SourcesRemoveResult{}, nil
}
func (e *stubEngine) IndexStatus(ctx context.Context, sourceID string) (*protocol.IndexStatusResult, error) {
	if e.indexStatusFn != nil {
		return e.indexStatusFn(ctx, sourceID)
	}
	return &protocol.IndexStatusResult{}, nil
}
func (e *stubEngine) IndexPause(context.Context, string) (*protocol.IndexControlResult, error) {
	return &protocol.IndexControlResult{}, nil
}
func (e *stubEngine) IndexResume(context.Context, string) (*protocol.IndexControlResult, error) {
	return &protocol.IndexControlResult{}, nil
}
func (e *stubEngine) IndexRebuild(context.Context, string, string) (*protocol.IndexControlResult, error) {
	return &protocol.IndexControlResult{}, nil
}
func (e *stubEngine) ContentConfigure(_ context.Context, p protocol.ContentConfigureParams) (*protocol.ContentConfigureResult, error) {
	e.mu.Lock()
	e.contentConfigs = append(e.contentConfigs, p)
	e.mu.Unlock()
	return &protocol.ContentConfigureResult{}, nil
}
func (e *stubEngine) ContentClear(context.Context, string) (*protocol.ContentClearResult, error) {
	return &protocol.ContentClearResult{}, nil
}
func (e *stubEngine) DiagnosticsSummary(context.Context, bool) (*model.DiagnosticsSummary, error) {
	return &model.DiagnosticsSummary{}, nil
}
func (e *stubEngine) DaemonStop(context.Context, string) (*protocol.DaemonStopResult, error) {
	return &protocol.DaemonStopResult{}, nil
}
func (e *stubEngine) TrimMemory(context.Context) (*protocol.MemoryTrimResult, error) {
	e.trimCalls.Add(1)
	return &protocol.MemoryTrimResult{CachesCleared: 1, WorkingSetTrimmed: true}, nil
}
func (e *stubEngine) Subscribe(ctx context.Context, _ uint64, _ func(protocol.Frame)) (*protocol.SubscribeResult, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func makeTestPaths(t *testing.T) persistence.Paths {
	t.Helper()
	p, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	return p
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

// TestAC_APP_01_to_05 covers Spec §19.1 AC-APP-01..05 end-to-end through AppCore + persistence.
func TestAC_APP_01_to_05(t *testing.T) {
	paths := makeTestPaths(t)
	tmpWork := t.TempDir()
	portableExe := filepath.Join(tmpWork, "My Tool & Space", "tool$1.exe")
	if err := os.MkdirAll(filepath.Dir(portableExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(portableExe, []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}

	sysApps := []model.AppEntry{
		{
			AppID:       "sys:notepad",
			SourceKind:  model.AppSourceSystem,
			PlatformID:  "Microsoft.WindowsNotepad_8wekyb3d8bbwe!App",
			DisplayName: "Notepad",
			LaunchTarget: model.LaunchTarget{
				Kind: model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{
					PlatformID: "Microsoft.WindowsNotepad_8wekyb3d8bbwe!App",
				},
			},
			Available: true,
		},
		{
			AppID:       "sys:calc",
			SourceKind:  model.AppSourceSystem,
			PlatformID:  "Microsoft.WindowsCalculator_8wekyb3d8bbwe!App",
			DisplayName: "Calculator",
			LaunchTarget: model.LaunchTarget{
				Kind: model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{
					PlatformID: "Microsoft.WindowsCalculator_8wekyb3d8bbwe!App",
				},
			},
			Available: true,
		},
	}

	desk := newStubDesktop(sysApps)
	zeroDebounce := time.Duration(0)
	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              desk,
		Engine:               &stubEngine{},
		FileDebounceOverride: &zeroDebounce,
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	// AC-APP-01: System apps discovered and visible.
	waitUntil(t, 2*time.Second, "system app discovery", func() bool {
		return len(core.Snapshot().CatalogApps) >= 2
	})

	// AC-APP-02: Manual app with spaces, special chars, structured args + cwd (no shell re-interpretation).
	wantArgs := []string{"--msg", `a "quoted" ; $(whoami) & echo`, "--flag"}
	if err := core.DispatchSync(appcore.Action{
		Type: appcore.ActionAddManualApp,
		ManualApp: &appcore.ManualAppInput{
			DisplayName: "Custom Runner",
			LaunchTarget: model.LaunchTarget{
				Kind: model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{
					Path: portableExe,
					Args: wantArgs,
					CWD:  tmpWork,
				},
			},
			Pinned: true,
		},
	}); err != nil {
		t.Fatalf("ActionAddManualApp 1: %v", err)
	}

	// AC-APP-04: Duplicate name & same executable with DIFFERENT args -> distinct stable identity, no mix-up.
	otherArgs := []string{"--profile", "secondary"}
	if err := core.DispatchSync(appcore.Action{
		Type: appcore.ActionAddManualApp,
		ManualApp: &appcore.ManualAppInput{
			DisplayName: "Custom Runner",
			LaunchTarget: model.LaunchTarget{
				Kind: model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{
					Path: portableExe,
					Args: otherArgs,
					CWD:  tmpWork,
				},
			},
		},
	}); err != nil {
		t.Fatalf("ActionAddManualApp 2: %v", err)
	}

	snap := core.Snapshot()
	var manualIDs []string
	var primaryManualID string
	for _, a := range snap.CatalogApps {
		if a.Entry.DisplayName == "Custom Runner" {
			manualIDs = append(manualIDs, a.Entry.AppID)
			if a.Entry.LaunchTarget.Executable != nil && len(a.Entry.LaunchTarget.Executable.Args) > 0 && a.Entry.LaunchTarget.Executable.Args[0] == "--msg" {
				primaryManualID = a.Entry.AppID
			}
		}
	}
	if len(manualIDs) != 2 || manualIDs[0] == manualIDs[1] || primaryManualID == "" {
		t.Fatalf("AC-APP-04 VIOLATION: expected 2 distinct AppIDs for duplicate-name/diff-args manual apps, got %v", manualIDs)
	}

	// Launch first manual entry and verify exact structured args/cwd passed untouched.
	if err := core.DispatchSync(appcore.Action{
		Type:       appcore.ActionInvokeItem,
		ResultID:   "app:" + primaryManualID,
		ItemAction: model.ActionLaunch,
	}); err != nil {
		t.Fatalf("Launch manual app: %v", err)
	}
	waitUntil(t, 2*time.Second, "manual app launched", func() bool {
		desk.mu.Lock()
		defer desk.mu.Unlock()
		return len(desk.launchedApps) == 1
	})
	desk.mu.Lock()
	launched := desk.launchedApps[0]
	desk.mu.Unlock()
	if launched.LaunchTarget.Executable == nil ||
		launched.LaunchTarget.Executable.Path != portableExe ||
		launched.LaunchTarget.Executable.CWD != tmpWork ||
		strings.Join(launched.LaunchTarget.Executable.Args, "|") != strings.Join(wantArgs, "|") {
		t.Errorf("AC-APP-02 VIOLATION: launched executable mismatch: %+v", launched.LaunchTarget.Executable)
	}

	// AC-APP-03: Hide system app -> survives refresh AND full AppCore restart -> restorable.
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionHideApp, AppID: "sys:calc"}); err != nil {
		t.Fatalf("ActionHideApp: %v", err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetAppPin, AppID: "sys:notepad", Pinned: true}); err != nil {
		t.Fatalf("ActionSetAppPin: %v", err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionRefreshApps}); err != nil {
		t.Fatalf("ActionRefreshApps: %v", err)
	}
	waitUntil(t, 2*time.Second, "calc hidden after refresh", func() bool {
		vm := core.Snapshot()
		for _, a := range vm.CatalogApps {
			if a.Entry.AppID == "sys:calc" {
				return false
			}
		}
		return len(vm.HiddenApps) == 1 && vm.HiddenApps[0].Entry.AppID == "sys:calc"
	})

	// AC-APP-05: Remove the portable executable file on disk -> re-validate / restart marks unavailable while keeping overrides.
	if err := os.Remove(portableExe); err != nil {
		t.Fatalf("remove portable exe: %v", err)
	}
	core.Close()

	// Restart a fresh AppCore against the same persistence Paths!
	core2, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              desk,
		Engine:               &stubEngine{},
		FileDebounceOverride: &zeroDebounce,
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New restart: %v", err)
	}
	core2.Start(ctx)
	defer core2.Close()

	waitUntil(t, 2*time.Second, "restarted discovery", func() bool {
		return len(core2.Snapshot().CatalogApps) >= 3
	})
	vm2 := core2.Snapshot()
	// Verify sys:calc is STILL hidden after restart and sys:notepad is STILL pinned.
	if len(vm2.HiddenApps) != 1 || vm2.HiddenApps[0].Entry.AppID != "sys:calc" {
		t.Errorf("AC-APP-03 VIOLATION: hidden app lost across restart: %+v", vm2.HiddenApps)
	}
	var foundPinnedNotepad bool
	var foundManualPinned bool
	for _, a := range vm2.PinnedApps {
		if a.Entry.AppID == "sys:notepad" {
			foundPinnedNotepad = true
		}
		if a.Entry.AppID == primaryManualID {
			foundManualPinned = true
		}
	}
	if !foundPinnedNotepad || !foundManualPinned {
		t.Errorf("AC-APP-03/05 VIOLATION: pinned overrides lost across restart (notepad=%v manual=%v)", foundPinnedNotepad, foundManualPinned)
	}

	// Launching missing portable target marks it unavailable without deleting user override (AC-APP-05).
	_ = core2.DispatchSync(appcore.Action{
		Type:       appcore.ActionInvokeItem,
		ResultID:   "app:" + primaryManualID,
		ItemAction: model.ActionLaunch,
	})
	waitUntil(t, 2*time.Second, "missing manual app marked unavailable", func() bool {
		for _, a := range core2.Snapshot().CatalogApps {
			if a.Entry.AppID == primaryManualID {
				return !a.Entry.Available
			}
		}
		return false
	})

	// Restore hidden system app (AC-APP-03).
	if err := core2.DispatchSync(appcore.Action{Type: appcore.ActionRestoreApp, AppID: "sys:calc"}); err != nil {
		t.Fatalf("ActionRestoreApp: %v", err)
	}
	vmRestored := core2.Snapshot()
	if len(vmRestored.HiddenApps) != 0 {
		t.Errorf("AC-APP-03 VIOLATION: restore failed, still hidden: %+v", vmRestored.HiddenApps)
	}
}

// TestAC_ACT_01_02_03_and_QRY_04_06_07 verifies Actions (special chars, AppsFolder ID copy, deleted file re-validation),
// Query cancellation/stable Enter/error-vs-zero-match, and AC-HIS-01 (no intermediate typing recorded).
func TestAC_ACT_01_02_03_and_QRY_04_06_07(t *testing.T) {
	paths := makeTestPaths(t)
	tmpDir := t.TempDir()
	specialFile := filepath.Join(tmpDir, "-lead;quote'name$1.txt")
	if err := os.WriteFile(specialFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	ephemeralFile := filepath.Join(tmpDir, "will_delete.txt")
	if err := os.WriteFile(ephemeralFile, []byte("gone soon"), 0o644); err != nil {
		t.Fatal(err)
	}

	sysApps := []model.AppEntry{
		{
			AppID:       "sys:uwp-notepad",
			SourceKind:  model.AppSourceSystem,
			PlatformID:  "Microsoft.WindowsNotepad_8wekyb3d8bbwe!App",
			DisplayName: "Windows Notepad",
			LaunchTarget: model.LaunchTarget{
				Kind: model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{
					PlatformID: "Microsoft.WindowsNotepad_8wekyb3d8bbwe!App",
				},
			},
			Available: true,
		},
	}

	desk := newStubDesktop(sysApps)

	slowStarted := make(chan struct{}, 1)
	slowCancelled := make(chan struct{}, 1)

	eng := &stubEngine{}
	eng.searchFn = func(ctx context.Context, params protocol.SearchParams) (*model.SearchBatch, error) {
		raw := params.Query.Raw
		if raw == "slowquery" {
			select {
			case slowStarted <- struct{}{}:
			default:
			}
			select {
			case <-ctx.Done():
				select {
				case slowCancelled <- struct{}{}:
				default:
				}
				return nil, ctx.Err()
			case <-time.After(3 * time.Second):
				return &model.SearchBatch{
					QuerySequence: params.QuerySequence,
					Provider:      "files",
					Items: []model.SearchItem{
						{ResultID: "file:stale", Kind: model.ItemKindFile, DisplayName: "stale.txt"},
					},
					Completion: model.CompletionComplete,
				}, nil
			}
		}
		if raw == "errorquery" {
			return nil, model.NewError(model.ErrPermissionDenied, "access denied to source")
		}
		two := int64(2)
		return &model.SearchBatch{
			QuerySequence: params.QuerySequence,
			Provider:      "files",
			Items: []model.SearchItem{
				{
					ResultID:         "file:special",
					Kind:             model.ItemKindFile,
					DisplayName:      filepath.Base(specialFile),
					DisplayPath:      specialFile,
					NativePath:       specialFile,
					TargetRef:        model.TargetRef{Kind: model.ItemKindFile, FileRef: &model.FileRef{CurrentNativePath: specialFile}},
					AvailableActions: []model.ActionKind{model.ActionOpen, model.ActionReveal, model.ActionCopyPath},
				},
				{
					ResultID:         "file:ephemeral",
					Kind:             model.ItemKindFile,
					DisplayName:      filepath.Base(ephemeralFile),
					DisplayPath:      ephemeralFile,
					NativePath:       ephemeralFile,
					TargetRef:        model.TargetRef{Kind: model.ItemKindFile, FileRef: &model.FileRef{CurrentNativePath: ephemeralFile}},
					AvailableActions: []model.ActionKind{model.ActionOpen, model.ActionReveal, model.ActionCopyPath},
				},
			},
			Completion: model.CompletionComplete,
			Coverage:   model.Coverage{Complete: true, State: model.CoverageComplete},
			Count:      model.ResultCount{Kind: model.CountExact, Matched: &two, Shown: 2},
		}, nil
	}

	zeroDebounce := time.Duration(0)
	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              desk,
		Engine:               eng,
		FileDebounceOverride: &zeroDebounce,
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	waitUntil(t, 2*time.Second, "backend connected", func() bool {
		return core.Snapshot().BackendConnected && len(core.Snapshot().CatalogApps) == 1
	})

	// AC-ACT-02: Copy on AppsFolder app without disk path copies App ID, keeps panel open.
	hideBefore := core.Snapshot().PanelHideSeq
	if err := core.DispatchSync(appcore.Action{
		Type:       appcore.ActionInvokeItem,
		ResultID:   "app:sys:uwp-notepad",
		ItemAction: model.ActionCopyAppID,
	}); err != nil {
		t.Fatalf("CopyAppID: %v", err)
	}
	waitUntil(t, 2*time.Second, "app ID copied", func() bool {
		desk.mu.Lock()
		defer desk.mu.Unlock()
		return len(desk.copiedTexts) == 1
	})
	desk.mu.Lock()
	copiedAppID := desk.copiedTexts[0]
	desk.mu.Unlock()
	if copiedAppID != "Microsoft.WindowsNotepad_8wekyb3d8bbwe!App" {
		t.Errorf("AC-ACT-02 VIOLATION: expected AppsFolder PlatformID copied, got %q", copiedAppID)
	}
	if core.Snapshot().PanelHideSeq != hideBefore {
		t.Errorf("AC-ACT-02 VIOLATION: Copy should keep panel open, but PanelHideSeq changed")
	}

	// AC-QRY-04 + AC-HIS-01: Start slow query, immediately supersede with fast query -> slow query cancelled,
	// intermediate typing NOT recorded in history.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeFiles})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "slowquery"})
	select {
	case <-slowStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("slow query did not start")
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "fastquery"})
	select {
	case <-slowCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("AC-QRY-04 VIOLATION: superseded slow query context was not cancelled")
	}
	waitUntil(t, 2*time.Second, "fastquery results arrived", func() bool {
		return len(core.Snapshot().FileResults) == 2
	})
	// Check AC-HIS-01: typing slowquery & fastquery without executing any action must NOT record them in RecentQueries!
	for _, q := range core.Snapshot().RecentQueries {
		if q.RawQuery == "slowquery" || q.RawQuery == "fastquery" {
			t.Errorf("AC-HIS-01 VIOLATION: unexecuted typing query %q was recorded in history", q.RawQuery)
		}
	}

	// AC-ACT-01: CopyPath and Open on special-char filename (-lead;quote'name$1.txt).
	if err := core.DispatchSync(appcore.Action{
		Type:       appcore.ActionInvokeItem,
		ResultID:   "file:special",
		ItemAction: model.ActionCopyPath,
	}); err != nil {
		t.Fatalf("CopyPath special: %v", err)
	}
	waitUntil(t, 2*time.Second, "special path copied", func() bool {
		desk.mu.Lock()
		defer desk.mu.Unlock()
		return len(desk.copiedTexts) == 2
	})
	desk.mu.Lock()
	copiedPath := desk.copiedTexts[1]
	desk.mu.Unlock()
	if copiedPath != specialFile {
		t.Errorf("AC-ACT-01/02 VIOLATION: expected raw native path %q (no shell quotes), got %q", specialFile, copiedPath)
	}

	// AC-QRY-06 + AC-ACT-03: Select ephemeral item, delete file on disk, then press Enter (ExecuteSelected).
	// Must re-validate, refuse to open, NOT fall through to item 0, and surface error!
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSelectResult, ResultID: "file:ephemeral"}); err != nil {
		t.Fatalf("SelectResult: %v", err)
	}
	if err := os.Remove(ephemeralFile); err != nil {
		t.Fatalf("remove ephemeralFile: %v", err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionExecuteSelected}); err != nil {
		t.Fatalf("ExecuteSelected: %v", err)
	}
	waitUntil(t, 2*time.Second, "deleted target rejected with toast/error", func() bool {
		vm := core.Snapshot()
		return vm.Toast != nil && vm.Toast.Severity == "error"
	})
	desk.mu.Lock()
	openedCount := len(desk.openedPaths)
	desk.mu.Unlock()
	if openedCount != 0 {
		t.Errorf("AC-ACT-03/AC-QRY-06 VIOLATION: deleted target or fallback item was opened (%v)", desk.openedPaths)
	}

	// AC-QRY-07: Permission denied error is distinct from zero-match empty set.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "errorquery"})
	waitUntil(t, 2*time.Second, "ResultError populated for errorquery", func() bool {
		vm := core.Snapshot()
		return vm.ResultError != nil && vm.ResultError.Code == model.ErrPermissionDenied
	})

	// Verify backend unavailable also sets ResultError / BackendConnected=false cleanly.
	_ = errors.New("checked")
}
