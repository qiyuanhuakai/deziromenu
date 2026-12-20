package appcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
)

// mockDesktop implements desktop.DesktopPort for 100% headless AppCore tests.
type mockDesktop struct {
	mu               sync.Mutex
	apps             []model.AppEntry
	validFiles       map[string]bool
	launchedApps     []string
	openedPaths      []string
	revealedPaths    []string
	copiedTexts      []string
	autostart        bool
	hotkeys          *desktop.HotkeyManager
	iconCache        *desktop.IconCache
	captureOnDone    func(model.HotkeyBinding)
	captureOnCancel  func()
	captureTrigger   model.HotkeyTrigger
	ntfsElevatedHits atomic.Int32
	ntfsLaunch       func() error
	trimWSHits       atomic.Int32
	launchGate       chan struct{} // optional block to test async race / epoch fencing
	validateOverride func(model.AppEntry) (bool, string)
	iconRequests     []desktop.IconRequest
}

func newMockDesktop() *mockDesktop {
	return &mockDesktop{
		validFiles: make(map[string]bool),
		hotkeys:    desktop.NewHotkeyManager(desktop.DefaultCustomShortcutCommand),
		iconCache:  desktop.NewIconCache(desktop.DefaultIconCacheMaxBytes),
	}
}

func (m *mockDesktop) Capabilities(context.Context) model.DesktopCapabilities {
	return model.DesktopCapabilities{
		SessionType:         model.SessionWindows,
		WindowMode:          model.WindowModePanel,
		TrayAvailable:       true,
		FileRevealSupported: true,
		HotkeyState:         m.hotkeys.Status().State,
		HotkeyBinding:       m.hotkeys.Status().Bound,
	}
}

func (m *mockDesktop) DiscoverApps(context.Context) ([]model.AppEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.AppEntry(nil), m.apps...), nil
}

func (m *mockDesktop) ValidateAppTarget(_ context.Context, entry model.AppEntry) (bool, string) {
	m.mu.Lock()
	ov := m.validateOverride
	m.mu.Unlock()
	if ov != nil {
		return ov(entry)
	}
	if !entry.Available {
		return false, "app unavailable"
	}
	return true, ""
}

func (m *mockDesktop) ValidateFilePath(_ context.Context, nativePath string, nativeBytes []byte) (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := nativePath
	if len(nativeBytes) > 0 {
		p = string(nativeBytes)
	}
	if m.validFiles[p] {
		return true, ""
	}
	return false, "file not found"
}

func (m *mockDesktop) LaunchApp(_ context.Context, entry model.AppEntry) error {
	m.mu.Lock()
	gate := m.launchGate
	m.mu.Unlock()
	if gate != nil {
		<-gate
	}
	m.mu.Lock()
	m.launchedApps = append(m.launchedApps, entry.AppID)
	m.mu.Unlock()
	return nil
}

func (m *mockDesktop) OpenPath(_ context.Context, nativePath string, _ []byte) error {
	m.mu.Lock()
	m.openedPaths = append(m.openedPaths, nativePath)
	m.mu.Unlock()
	return nil
}

func (m *mockDesktop) RevealPath(_ context.Context, nativePath string, _ []byte) (desktop.RevealResult, error) {
	m.mu.Lock()
	m.revealedPaths = append(m.revealedPaths, nativePath)
	m.mu.Unlock()
	return desktop.RevealResult{SelectedInManager: true}, nil
}

func (m *mockDesktop) CopyText(_ context.Context, text string) error {
	m.mu.Lock()
	m.copiedTexts = append(m.copiedTexts, text)
	m.mu.Unlock()
	return nil
}

func (m *mockDesktop) GetIcon(_ context.Context, req desktop.IconRequest) (desktop.IconData, error) {
	m.mu.Lock()
	m.iconRequests = append(m.iconRequests, req)
	m.mu.Unlock()
	d := desktop.IconData{Bytes: []byte{1, 2, 3}, Format: "png", Width: 32, Height: 32}
	m.iconCache.Put(desktop.CacheKey(req), d)
	return d, nil
}

func (m *mockDesktop) IconCached(req desktop.IconRequest) (desktop.IconData, bool) {
	return m.iconCache.Get(desktop.CacheKey(req))
}

func (m *mockDesktop) IconCacheStats() desktop.IconCacheStats {
	return m.iconCache.Stats()
}

func (m *mockDesktop) ReleaseHiddenCaches() {}

func (m *mockDesktop) RegisterHotkey(_ context.Context, acc string, _ func()) (desktop.HotkeyStatus, error) {
	return m.hotkeys.SetActive(acc), nil
}

func (m *mockDesktop) UnregisterHotkey(context.Context) error {
	m.hotkeys.SetUnbound("unregistered")
	return nil
}

func (m *mockDesktop) HotkeyStatus() desktop.HotkeyStatus { return m.hotkeys.Status() }
func (m *mockDesktop) RegisterSurfaceHotkey(_ context.Context, _ model.SurfaceMode, b model.HotkeyBinding, _ func()) (desktop.HotkeyStatus, error) {
	st := m.hotkeys.SetActive(b.DisplayString())
	st.Trigger = b.Trigger
	st.GestureSupported = true
	return st, nil
}
func (m *mockDesktop) UnregisterSurfaceHotkey(context.Context, model.SurfaceMode) error {
	m.hotkeys.SetUnbound("unregistered")
	return nil
}
func (m *mockDesktop) SurfaceHotkeyStatus(surface model.SurfaceMode) desktop.HotkeyStatus {
	st := m.hotkeys.Status()
	st.CustomCommand = desktop.CustomShortcutCommandForSurface(surface)
	st.GestureSupported = true
	return st
}
func (m *mockDesktop) CustomShortcutCommand() string { return desktop.DefaultCustomShortcutCommand }
func (m *mockDesktop) CustomShortcutCommandFor(surface model.SurfaceMode) string {
	return desktop.CustomShortcutCommandForSurface(surface)
}
func (m *mockDesktop) StartHotkeyCapture(trigger model.HotkeyTrigger, _ int, onCaptured func(model.HotkeyBinding), onCancel func()) error {
	m.mu.Lock()
	m.captureTrigger = trigger
	m.captureOnDone = onCaptured
	m.captureOnCancel = onCancel
	m.mu.Unlock()
	return nil
}
func (m *mockDesktop) StopHotkeyCapture() {
	m.mu.Lock()
	m.captureOnDone = nil
	m.captureOnCancel = nil
	m.mu.Unlock()
}
func (m *mockDesktop) PickFile(string, []string) (string, error) { return "", nil }
func (m *mockDesktop) SaveFile(string, string) (string, error)   { return "", nil }
func (m *mockDesktop) LaunchNTFSHelperElevated(string) error {
	m.ntfsElevatedHits.Add(1)
	if m.ntfsLaunch != nil {
		return m.ntfsLaunch()
	}
	return nil
}
func (m *mockDesktop) TrimWorkingSet() error {
	m.trimWSHits.Add(1)
	return nil
}
func (m *mockDesktop) Close() error { return nil }
func (m *mockDesktop) AutostartEnabled(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.autostart, nil
}
func (m *mockDesktop) SetAutostart(_ context.Context, enabled bool) error {
	m.mu.Lock()
	m.autostart = enabled
	m.mu.Unlock()
	return nil
}
func (m *mockDesktop) DefaultSearchRoots(context.Context) []desktop.SuggestedRoot { return nil }
func (m *mockDesktop) SystemTheme(context.Context) string                         { return "dark" }
func (m *mockDesktop) ListSystemFonts() []string {
	return []string{"Microsoft YaHei UI", "Segoe UI", "Inter"}
}
func (m *mockDesktop) TaskbarBounds() desktop.TaskbarInfo {
	return desktop.TaskbarInfo{
		Edge:    "bottom",
		WorkX:   0,
		WorkY:   0,
		WorkW:   1920,
		WorkH:   1032,
		ScreenW: 1920,
		ScreenH: 1080,
		Scale:   1.0,
	}
}
func (m *mockDesktop) BringWindowToFront(uintptr, bool) {}
func (m *mockDesktop) DispatchMain(fn func())           { fn() }

// mockEngine implements EngineClient for headless AppCore tests.
type mockEngine struct {
	mu          sync.Mutex
	instanceID  string
	sources     []model.Source
	statuses    []model.IndexStatus
	ntfsHelper  *model.NTFSHelperInfo
	updateFn    func(ctx context.Context, params protocol.SourcesUpdateParams) (*protocol.SourcesUpdateResult, error)
	searchFn    func(ctx context.Context, params protocol.SearchParams) (*model.SearchBatch, error)
	searchCalls atomic.Int32
	cancelCalls atomic.Int32
	idleCalls   atomic.Int32
	idleTrim    atomic.Bool
	idleUnload  atomic.Bool
	trimCalls   atomic.Int32
	onEventFn   func(protocol.Frame)
}

func newMockEngine() *mockEngine {
	return &mockEngine{
		instanceID: "eng-inst-1",
		sources: []model.Source{
			{
				SourceID:      "src-1",
				NativeRoot:    `C:\Work`,
				NamePolicy:    model.NamePolicy{Enabled: true},
				ContentPolicy: model.DefaultContentPolicy(),
			},
		},
		statuses: []model.IndexStatus{
			{SourceID: "src-1", State: model.SourceStateReady},
		},
	}
}

func (e *mockEngine) Hello(context.Context) (*protocol.HelloResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	accelAvail := e.ntfsHelper != nil && e.ntfsHelper.Available
	return &protocol.HelloResult{
		ProtocolVersion: protocol.Version,
		Version:         model.CurrentVersionInfo(),
		InstanceID:      e.instanceID,
		OwnerMode:       model.OwnerModeGUI,
		Capabilities: model.EngineCapabilities{
			OwnerMode:                 model.OwnerModeGUI,
			Platform:                  "windows",
			NTFSAccelerationAvailable: accelAvail,
			NTFSHelper:                e.ntfsHelper,
			ResourceLimits:            model.DefaultResourceLimits(),
		},
		Sources:  append([]model.IndexStatus(nil), e.statuses...),
		EventSeq: 1,
	}, nil
}

func (e *mockEngine) Search(ctx context.Context, params protocol.SearchParams) (*model.SearchBatch, error) {
	e.searchCalls.Add(1)
	e.mu.Lock()
	fn := e.searchFn
	e.mu.Unlock()
	if fn != nil {
		return fn(ctx, params)
	}
	return &model.SearchBatch{
		QuerySequence: params.QuerySequence,
		Provider:      string(params.Scope),
		Completion:    model.CompletionComplete,
		Coverage:      model.Coverage{Complete: true, State: model.CoverageComplete},
	}, nil
}

func (e *mockEngine) Cancel(context.Context, protocol.CancelParams) error {
	e.cancelCalls.Add(1)
	return nil
}

func (e *mockEngine) SourcesList(context.Context) (*protocol.SourcesListResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &protocol.SourcesListResult{
		Sources:  append([]model.Source(nil), e.sources...),
		Statuses: append([]model.IndexStatus(nil), e.statuses...),
	}, nil
}

func (e *mockEngine) SourcesAdd(_ context.Context, p protocol.SourcesAddParams) (*protocol.SourcesAddResult, error) {
	s := model.Source{SourceID: "src-new", NativeRoot: p.NativeRoot, NamePolicy: p.NamePolicy, ContentPolicy: p.ContentPolicy}
	e.mu.Lock()
	e.sources = append(e.sources, s)
	e.mu.Unlock()
	return &protocol.SourcesAddResult{Source: s}, nil
}

func (e *mockEngine) SourcesUpdate(ctx context.Context, p protocol.SourcesUpdateParams) (*protocol.SourcesUpdateResult, error) {
	e.mu.Lock()
	fn := e.updateFn
	e.mu.Unlock()
	if fn != nil {
		return fn(ctx, p)
	}
	return &protocol.SourcesUpdateResult{}, nil
}
func (e *mockEngine) SourcesRemove(context.Context, protocol.SourcesRemoveParams) (*protocol.SourcesRemoveResult, error) {
	return &protocol.SourcesRemoveResult{Removed: true}, nil
}
func (e *mockEngine) IndexStatus(context.Context, string) (*protocol.IndexStatusResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &protocol.IndexStatusResult{Statuses: append([]model.IndexStatus(nil), e.statuses...)}, nil
}
func (e *mockEngine) IndexPause(context.Context, string) (*protocol.IndexControlResult, error) {
	return &protocol.IndexControlResult{}, nil
}
func (e *mockEngine) IndexResume(context.Context, string) (*protocol.IndexControlResult, error) {
	return &protocol.IndexControlResult{}, nil
}
func (e *mockEngine) IndexRebuild(context.Context, string, string) (*protocol.IndexControlResult, error) {
	return &protocol.IndexControlResult{}, nil
}
func (e *mockEngine) ContentConfigure(_ context.Context, p protocol.ContentConfigureParams) (*protocol.ContentConfigureResult, error) {
	if p.ContentPolicy != nil {
		e.mu.Lock()
		for i := range e.sources {
			if p.SourceID == "" || e.sources[i].SourceID == p.SourceID {
				e.sources[i].ContentPolicy = *p.ContentPolicy
			}
		}
		e.mu.Unlock()
	}
	return &protocol.ContentConfigureResult{}, nil
}
func (e *mockEngine) ContentClear(context.Context, string) (*protocol.ContentClearResult, error) {
	return &protocol.ContentClearResult{ContentEpoch: 2}, nil
}
func (e *mockEngine) DiagnosticsSummary(context.Context, bool) (*model.DiagnosticsSummary, error) {
	return &model.DiagnosticsSummary{Version: model.CurrentVersionInfo(), Sanitized: true}, nil
}
func (e *mockEngine) DaemonStop(context.Context, string) (*protocol.DaemonStopResult, error) {
	return &protocol.DaemonStopResult{Accepted: true, CheckpointCommitted: true}, nil
}
func (e *mockEngine) ReleaseIdle(_ context.Context, trim, unload bool) error {
	e.idleTrim.Store(trim)
	e.idleUnload.Store(unload)
	e.idleCalls.Add(1)
	return nil
}

type pausableMock struct {
	*mockEngine
	pauses atomic.Int32
}

func (e *pausableMock) PauseIdle(context.Context) error {
	e.pauses.Add(1)
	return nil
}

func TestPauseBeforeEvictionAndReopen(t *testing.T) {
	eng := &pausableMock{mockEngine: newMockEngine()}
	desk := newMockDesktop()
	c := &Core{loopCtx: t.Context(), panelHidden: true, engine: eng, desktop: desk}
	c.vm.BackendConnected = true
	c.vm.LowMemory = model.LowMemoryConfig{IdleSeconds: 1, TrimWorkingSetOnHide: true, TrimEngineMemoryOnHide: true}
	defer c.cancelIdleGCLocked()
	c.scheduleIdleGCLocked()
	waitUntil(t, time.Second, func() bool { return eng.pauses.Load() == 1 })
	if eng.idleCalls.Load() != 0 || desk.trimWSHits.Load() != 0 {
		t.Fatal("pause evicted caches or trimmed the last frame")
	}
	c.cancelIdleGCLocked()
	time.Sleep(time.Second)
	if eng.idleCalls.Load() != 0 || desk.trimWSHits.Load() != 0 {
		t.Fatal("reopened panel was trimmed")
	}
	c.scheduleIdleGCLocked()
	waitUntil(t, 2*time.Second, func() bool { return eng.idleCalls.Load() == 1 && desk.trimWSHits.Load() == 1 })
	if eng.pauses.Load() != 2 || !eng.idleTrim.Load() || eng.idleUnload.Load() {
		t.Fatal("expected pause followed by trim without unload")
	}
}

func TestHiddenReleaseDelayAndCancellation(t *testing.T) {
	eng := newMockEngine()
	c := newTestCore(t, newMockDesktop(), eng)
	waitUntil(t, 2*time.Second, func() bool { return c.Snapshot().BackendConnected })
	cfg := model.LowMemoryConfig{IdleSeconds: 1, Enabled: true}
	if err := c.DispatchSync(Action{Type: ActionSetLowMemoryConfig, LowMemory: &cfg}); err != nil {
		t.Fatal(err)
	}
	_ = c.DispatchSync(Action{Type: ActionPanelHidden})
	_ = c.DispatchSync(Action{Type: ActionPanelShown})
	time.Sleep(1150 * time.Millisecond)
	if eng.idleCalls.Load() != 0 {
		t.Fatal("release after reopen")
	}
	_ = c.DispatchSync(Action{Type: ActionPanelHidden})
	time.Sleep(200 * time.Millisecond)
	if eng.idleCalls.Load() != 0 {
		t.Fatal("released early")
	}
	waitUntil(t, 2*time.Second, func() bool { return eng.idleCalls.Load() == 1 })
	if eng.idleTrim.Load() || eng.trimCalls.Load() != 0 {
		t.Fatal("low memory overrode disabled engine cleanup")
	}
	_ = c.DispatchSync(Action{Type: ActionPanelShown})
	cfg.TrimEngineMemoryOnHide = true
	_ = c.DispatchSync(Action{Type: ActionSetLowMemoryConfig, LowMemory: &cfg})
	_ = c.DispatchSync(Action{Type: ActionPanelHidden})
	time.Sleep(200 * time.Millisecond)
	if eng.idleCalls.Load() != 1 || eng.trimCalls.Load() != 0 {
		t.Fatal("cleanup ignored delay")
	}
	waitUntil(t, 2*time.Second, func() bool { return eng.idleCalls.Load() == 2 && eng.idleTrim.Load() })
}
func (e *mockEngine) TrimMemory(context.Context) (*protocol.MemoryTrimResult, error) {
	e.trimCalls.Add(1)
	return &protocol.MemoryTrimResult{CachesCleared: 2, WorkingSetTrimmed: true}, nil
}

func (e *mockEngine) Subscribe(ctx context.Context, _ uint64, onEvent func(protocol.Frame)) (*protocol.SubscribeResult, error) {
	e.mu.Lock()
	e.onEventFn = onEvent
	e.mu.Unlock()
	<-ctx.Done()
	return &protocol.SubscribeResult{}, nil
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", timeout)
}

func newTestCore(t *testing.T, desk *mockDesktop, eng *mockEngine) *Core {
	t.Helper()
	tmp := t.TempDir()
	zero := time.Duration(0)
	paths := persistence.Paths{
		StateDir:         tmp,
		ConfigFile:       filepath.Join(tmp, "config.toml"),
		AppsStateFile:    filepath.Join(tmp, "apps_state.json"),
		HistoryStateFile: filepath.Join(tmp, "history_state.json"),
	}
	var engClient EngineClient
	if eng != nil {
		engClient = eng
	}
	core, err := New(CoreOptions{
		Paths:                   paths,
		Desktop:                 desk,
		Engine:                  engClient,
		FileDebounceOverride:    &zero,
		ContentDebounceOverride: &zero,
		DisableReconnectLoop:    true,
	})
	if err != nil {
		t.Fatalf("New core failed: %v", err)
	}
	core.Start(context.Background())
	t.Cleanup(core.Close)
	waitUntil(t, 2*time.Second, func() bool {
		vm := core.Snapshot()
		return len(vm.CatalogApps) == len(desk.apps) && (eng == nil || vm.BackendConnected)
	})
	return core
}

func TestIndependentFieldEditOrder(t *testing.T) {
	c := newTestCore(t, newMockDesktop(), nil)
	send := func(kind ActionType, sequence uint64, query string) {
		t.Helper()
		if err := c.DispatchSync(Action{Type: kind, EditSequence: sequence, Query: query}); err != nil {
			t.Fatal(err)
		}
	}
	send(ActionSetQuery, 6, "one two")
	send(ActionLaunchpadFilter, 2, "a b")
	send(ActionSetQuery, 5, "one")
	send(ActionLaunchpadFilter, 2, "old")
	check := func(search, filter string, searchSeq, filterSeq uint64) {
		t.Helper()
		v := c.Snapshot()
		if v.RawQuery != search || v.Launchpad.FilterQuery != filter || v.SearchEdit != searchSeq || v.LaunchpadEdit != filterSeq {
			t.Fatalf("unexpected fields %q, %q at %d and %d", v.RawQuery, v.Launchpad.FilterQuery, v.SearchEdit, v.LaunchpadEdit)
		}
	}
	check("one two", "a b", 6, 2)
	send(ActionSetQuery, 0, "from cli")
	send(ActionLaunchpadFilter, 3, "")
	send(ActionLaunchpadFilter, 1, "a")
	check("from cli", "", 6, 3)
	send(ActionSetQuery, 7, "")
	send(ActionSetQuery, 6, "one two")
	check("", "", 7, 3)
}

func TestCoreEmptyInputScopeSwitchAndStaleQueryIsolation(t *testing.T) {
	desk := newMockDesktop()
	desk.apps = []model.AppEntry{
		{
			AppID:       "app:notepad",
			SourceKind:  model.AppSourceSystem,
			DisplayName: "Notepad",
			LaunchTarget: model.LaunchTarget{
				Kind:      model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{PlatformID: "notepad"},
			},
			Available: true,
		},
	}

	eng := newMockEngine()
	slowRelease := make(chan struct{})
	eng.searchFn = func(ctx context.Context, params protocol.SearchParams) (*model.SearchBatch, error) {
		if params.RawQuery == "slowquery" {
			select {
			case <-slowRelease:
				return &model.SearchBatch{
					QuerySequence: params.QuerySequence,
					Provider:      "files",
					Items:         []model.SearchItem{{ResultID: "file:stale", DisplayName: "stale.txt", Kind: model.ItemKindFile}},
					Completion:    model.CompletionComplete,
				}, nil
			case <-ctx.Done():
				return nil, model.NewError(model.ErrCancelled, "cancelled")
			}
		}
		return &model.SearchBatch{
			QuerySequence: params.QuerySequence,
			Provider:      "files",
			Items:         []model.SearchItem{{ResultID: "file:fresh", DisplayName: "notepad_notes.txt", Kind: model.ItemKindFile}},
			Completion:    model.CompletionComplete,
		}, nil
	}

	core := newTestCore(t, desk, eng)

	// Empty input MUST NOT send empty query to file backend (Spec §3.1).
	if eng.searchCalls.Load() != 0 {
		t.Fatalf("expected 0 backend search calls on empty input, got %d", eng.searchCalls.Load())
	}

	// Scope switch preserves raw query and flags incompatible filters (Spec §3.1).
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "notepad ext:pdf"})
	_ = core.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeApps})
	vm := core.Snapshot()
	if vm.RawQuery != "notepad ext:pdf" {
		t.Fatalf("expected RawQuery preserved on scope switch, got %q", vm.RawQuery)
	}
	if len(vm.ScopeIncompatible) == 0 || vm.ScopeIncompatible[0] != "ext" {
		t.Fatalf("expected 'ext' flagged incompatible in ScopeApps, got %v", vm.ScopeIncompatible)
	}

	// Switch back to ScopeAll, fire slow query then immediately supersede with fast query (AC-QRY-04).
	_ = core.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeAll})
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "slowquery"})
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "notepad"})
	close(slowRelease)

	waitUntil(t, 2*time.Second, func() bool {
		v := core.Snapshot()
		return !v.LoadingFiles && len(v.FileResults) == 1 && v.FileResults[0].ResultID == "file:fresh"
	})
	vm = core.Snapshot()
	if len(vm.AppResults) != 1 || vm.AppResults[0].AppID != "app:notepad" {
		t.Fatalf("expected app result alongside fresh file result: %+v", vm.AppResults)
	}
	for _, it := range vm.FlatResults {
		if it.ResultID == "file:stale" {
			t.Fatalf("stale response leaked into FlatResults!")
		}
	}
}

func TestCoreStableSelectionEnterAndActionsHistoryFencing(t *testing.T) {
	desk := newMockDesktop()
	desk.apps = []model.AppEntry{
		{
			AppID:       "app:calc",
			SourceKind:  model.AppSourceSystem,
			PlatformID:  "Microsoft.Calculator",
			DisplayName: "Calculator",
			LaunchTarget: model.LaunchTarget{
				Kind:      model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{PlatformID: "Microsoft.Calculator"},
			},
			EntryPath: `shell:AppsFolder\Microsoft.Calculator`,
			Available: true,
		},
	}
	desk.validFiles[`C:\Work\report.pdf`] = true

	eng := newMockEngine()
	eng.searchFn = func(_ context.Context, params protocol.SearchParams) (*model.SearchBatch, error) {
		return &model.SearchBatch{
			QuerySequence: params.QuerySequence,
			Provider:      "files",
			Items: []model.SearchItem{
				{
					ResultID:    "file:report",
					Provider:    "files",
					Kind:        model.ItemKindFile,
					DisplayName: "report.pdf",
					NativePath:  `C:\Work\report.pdf`,
					TargetRef: model.TargetRef{
						Kind:    model.ItemKindFile,
						FileRef: &model.FileRef{CurrentNativePath: `C:\Work\report.pdf`},
					},
				},
			},
			Completion: model.CompletionComplete,
		}, nil
	}

	core := newTestCore(t, desk, eng)
	var hideCount atomic.Int32
	core.SetOnHidePanel(func() { hideCount.Add(1) })

	// 1. Typing and hiding without executing MUST NOT record history (AC-HIS-01).
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "report"})
	waitUntil(t, 2*time.Second, func() bool { return len(core.Snapshot().FileResults) == 1 })
	_ = core.DispatchSync(Action{Type: ActionPanelHidden})
	if len(core.Snapshot().RecentQueries) != 0 {
		t.Fatalf("expected zero history from typing + cancel, got %+v", core.Snapshot().RecentQueries)
	}

	// 2. Copy Path keeps panel open, copies raw path without quotes, records history (ACT-002, HIS-001).
	_ = core.DispatchSync(Action{Type: ActionInvokeItem, ResultID: "file:report", ItemAction: model.ActionCopyPath})
	waitUntil(t, 2*time.Second, func() bool {
		desk.mu.Lock()
		defer desk.mu.Unlock()
		return len(desk.copiedTexts) == 1
	})
	if desk.copiedTexts[0] != `C:\Work\report.pdf` {
		t.Fatalf("expected raw unquoted path copied, got %q", desk.copiedTexts[0])
	}
	if hideCount.Load() != 0 || core.Snapshot().PanelHideSeq != 0 {
		t.Fatalf("Copy MUST keep panel open!")
	}
	waitUntil(t, 2*time.Second, func() bool { return len(core.Snapshot().RecentQueries) == 1 })

	// 3. Re-validation before Open catches post-query deleted file (AC-ACT-03).
	desk.mu.Lock()
	delete(desk.validFiles, `C:\Work\report.pdf`)
	desk.mu.Unlock()
	_ = core.DispatchSync(Action{Type: ActionInvokeItem, ResultID: "file:report", ItemAction: model.ActionOpen})
	waitUntil(t, 2*time.Second, func() bool {
		vm := core.Snapshot()
		return vm.Toast != nil && vm.Toast.Severity == "error"
	})
	if hideCount.Load() != 0 {
		t.Fatalf("failed Open must keep panel open")
	}

	// 4. Launch app succeeds, hides panel, and respects history_epoch fencing when ClearHistory races (AC-HIS-02)!
	desk.mu.Lock()
	desk.launchGate = make(chan struct{})
	desk.mu.Unlock()

	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "calc"})
	_ = core.DispatchSync(Action{Type: ActionExecuteSelected})

	// Clear history while launch is still in-flight!
	_ = core.DispatchSync(Action{Type: ActionClearHistory, ResetUsageRanking: false})

	// Now unblock launch -> its captured epoch is stale so history MUST stay empty (AC-HIS-02)!
	close(desk.launchGate)
	waitUntil(t, 2*time.Second, func() bool { return core.Snapshot().PanelHideSeq == 1 })
	if len(core.Snapshot().RecentQueries) != 0 || len(core.Snapshot().RecentItems) != 0 {
		t.Fatalf("stale async action resurrected cleared history: queries=%+v recent=%+v",
			core.Snapshot().RecentQueries, core.Snapshot().RecentItems)
	}

	// 5. Incognito mode records nothing and does zero backfill after turning off (AC-HIS-03).
	desk.mu.Lock()
	desk.launchGate = nil
	desk.mu.Unlock()
	_ = core.DispatchSync(Action{Type: ActionSetIncognito, Enabled: true})
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "calc"})
	_ = core.DispatchSync(Action{Type: ActionExecuteSelected})
	waitUntil(t, 2*time.Second, func() bool { return core.Snapshot().PanelHideSeq == 2 })
	_ = core.DispatchSync(Action{Type: ActionSetIncognito, Enabled: false})
	if len(core.Snapshot().RecentQueries) != 0 || len(core.Snapshot().RecentItems) != 0 {
		t.Fatalf("incognito session leaked or backfilled history!")
	}

	// 6. Vanished selected item does NOT execute a replacement neighbor on Enter (AC-QRY-06).
	_ = core.DispatchSync(Action{Type: ActionSelectResult, ResultID: "non-existent-id"})
	if err := core.DispatchSync(Action{Type: ActionExecuteSelected}); err == nil {
		t.Fatalf("expected error executing vanished SelectedResultID")
	}
}

func TestCoreCursorExpiredResetsAndPartialStripsNextCursor(t *testing.T) {
	desk := newMockDesktop()
	eng := newMockEngine()

	var pageCalls atomic.Int32
	eng.searchFn = func(_ context.Context, params protocol.SearchParams) (*model.SearchBatch, error) {
		pageCalls.Add(1)
		if params.Cursor == "cur-1" {
			// Simulate snapshot generation switch -> CURSOR_EXPIRED (AC-QRY-05).
			return nil, model.NewError(model.ErrCursorExpired, "snapshot generation changed")
		}
		if params.RawQuery == "shortcjk" {
			// Spec QRY-005: partial must NOT expose next_cursor.
			return &model.SearchBatch{
				QuerySequence: params.QuerySequence,
				Provider:      "files",
				Items:         []model.SearchItem{{ResultID: "f:1", DisplayName: "一.txt", Kind: model.ItemKindFile}},
				NextCursor:    "should-be-stripped",
				Completion:    model.CompletionPartial,
				Coverage:      model.Coverage{Partial: true, BudgetExhausted: true, State: model.CoverageBudgetExhausted},
			}, nil
		}
		return &model.SearchBatch{
			QuerySequence: params.QuerySequence,
			Provider:      "files",
			Items:         []model.SearchItem{{ResultID: "f:p1", DisplayName: "doc.pdf", Kind: model.ItemKindFile}},
			NextCursor:    "cur-1",
			Completion:    model.CompletionComplete,
			Coverage:      model.Coverage{Complete: true, State: model.CoverageComplete},
		}, nil
	}

	core := newTestCore(t, desk, eng)
	_ = core.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "doc"})
	waitUntil(t, 2*time.Second, func() bool { return core.Snapshot().HasMore })

	// LoadMore hits CURSOR_EXPIRED -> AppCore resets cursor and re-requests page 1 cleanly!
	_ = core.DispatchSync(Action{Type: ActionLoadMore})
	waitUntil(t, 2*time.Second, func() bool { return pageCalls.Load() >= 3 && !core.Snapshot().LoadingFiles })
	if len(core.Snapshot().FileResults) != 1 || core.Snapshot().FileResults[0].ResultID != "f:p1" {
		t.Fatalf("expected clean page-1 reload after CURSOR_EXPIRED, got %+v", core.Snapshot().FileResults)
	}

	// Partial result must strip NextCursor -> HasMore == false.
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "shortcjk"})
	waitUntil(t, 2*time.Second, func() bool {
		return len(core.Snapshot().FileResults) == 1 && core.Snapshot().FileResults[0].ResultID == "f:1"
	})
	if core.Snapshot().HasMore {
		t.Fatalf("expected HasMore=false on partial result")
	}
}

func TestCoreAppsTop5ExpandHiddenHistoryExclusionAndDiagnostics(t *testing.T) {
	desk := newMockDesktop()
	for i := 0; i < 8; i++ {
		desk.apps = append(desk.apps, model.AppEntry{
			AppID:       "app:tool" + string(rune('a'+i)),
			SourceKind:  model.AppSourceSystem,
			DisplayName: "Tool " + string(rune('A'+i)),
			LaunchTarget: model.LaunchTarget{
				Kind:      model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{PlatformID: "tool" + string(rune('a'+i))},
			},
			Available: true,
		})
	}
	eng := newMockEngine()
	core := newTestCore(t, desk, eng)

	// Verify subscriber receives monotonically increasing revisions under concurrent dispatches.
	var lastRev atomic.Uint64
	unsub := core.Subscribe(func(vm ViewModel) {
		prev := lastRev.Swap(vm.Revision)
		if vm.Revision < prev {
			t.Errorf("subscriber received out-of-order revision: %d < %d", vm.Revision, prev)
		}
	})
	defer unsub()

	// v0.1.3: ScopeAll shows ALL matching apps directly without artificial 5-item cap (AppsExpanded=true by default).
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "tool"})
	vm := core.Snapshot()
	if !vm.AppsExpanded || vm.AppResultsTotal != 8 || len(vm.FlatResults) != 8 {
		t.Fatalf("expected all 8 apps shown by default (AppsExpanded=true), got expanded=%v total=%d flat=%d",
			vm.AppsExpanded, vm.AppResultsTotal, len(vm.FlatResults))
	}

	// Launch Tool A -> appears in RecentItems; then Hide Tool A -> MUST disappear from history recommendations (AC-HIS-03)!
	_ = core.DispatchSync(Action{Type: ActionInvokeItem, ResultID: "app:app:toola", ItemAction: model.ActionLaunch})
	waitUntil(t, 2*time.Second, func() bool { return len(core.Snapshot().RecentItems) == 1 })
	_ = core.DispatchSync(Action{Type: ActionHideApp, AppID: "app:toola"})
	if len(core.Snapshot().RecentItems) != 0 {
		t.Fatalf("hidden app leaked into RecentItems history recommendations: %+v", core.Snapshot().RecentItems)
	}

	// Copy sanitized diagnostics works headlessly.
	if err := core.DispatchSync(Action{Type: ActionCopyDiagnostics}); err != nil {
		t.Fatalf("ActionCopyDiagnostics failed: %v", err)
	}
	desk.mu.Lock()
	copied := append([]string(nil), desk.copiedTexts...)
	desk.mu.Unlock()
	if len(copied) == 0 {
		t.Fatalf("expected diagnostics copied to clipboard")
	}
}

func TestManualElevationDoesNotBlockOrRewriteUserModes(t *testing.T) {
	desk, eng := newMockDesktop(), newMockEngine()
	eng.sources[0].Mode = model.SourceModeAuto
	eng.ntfsHelper = &model.NTFSHelperInfo{Installed: true}
	var modeWrites atomic.Int32
	eng.updateFn = func(context.Context, protocol.SourcesUpdateParams) (*protocol.SourcesUpdateResult, error) {
		modeWrites.Add(1)
		return &protocol.SourcesUpdateResult{}, nil
	}
	consent := make(chan struct{})
	release := sync.OnceFunc(func() { close(consent) })
	defer release()
	desk.ntfsLaunch = func() error {
		<-consent
		eng.mu.Lock()
		eng.ntfsHelper = &model.NTFSHelperInfo{Installed: true, Running: true, Available: true, ModeSummary: "seekfs service"}
		eng.mu.Unlock()
		return nil
	}
	core := newTestCore(t, desk, eng)
	waitUntil(t, 2*time.Second, func() bool { return len(core.Snapshot().Sources) == 1 })
	responded := make(chan struct{})
	go func() {
		defer close(responded)
		_ = core.DispatchSync(Action{Type: ActionLaunchNTFSHelperElevated})
		_ = core.DispatchSync(Action{Type: ActionLaunchNTFSHelperElevated})
		_ = core.DispatchSync(Action{Type: ActionOpenSearch})
	}()
	select {
	case <-responded:
	case <-time.After(2 * time.Second):
		t.Fatal("UAC blocked the event loop")
	}
	waitUntil(t, 2*time.Second, func() bool { return desk.ntfsElevatedHits.Load() == 1 })
	release()
	waitUntil(t, 2*time.Second, func() bool {
		vm := core.Snapshot()
		return vm.NTFSHelper != nil && vm.NTFSHelper.Available
	})
	if desk.ntfsElevatedHits.Load() != 1 || modeWrites.Load() != 0 || core.Snapshot().Sources[0].Mode != model.SourceModeAuto {
		t.Fatal("duplicate elevation or changed Auto mode")
	}
}

func TestIgnoreStaleSourceAndProgressResponses(t *testing.T) {
	c := &Core{lastEventSeq: 7}
	c.sourceRefreshID.Store(3)
	if c.handleBackendSourcesLoadedLocked(internalEvent{sourceRequestID: 3, sourcesRes: &protocol.SourcesListResult{EventSeq: 6, Statuses: []model.IndexStatus{{SourceID: "stale"}}}}) || len(c.vm.IndexStatuses) != 0 {
		t.Fatal("older startup list replaced a newer event")
	}
	if c.handleBackendSourcesLoadedLocked(internalEvent{sourceRequestID: 2, sourcesRes: &protocol.SourcesListResult{Sources: []model.Source{{SourceID: "removed"}}}}) || len(c.vm.Sources) != 0 {
		t.Fatal("late list resurrected a removed source")
	}
	if c.handleBackendSourcesLoadedLocked(internalEvent{statusesRes: &protocol.IndexStatusResult{EventSeq: 6, Statuses: []model.IndexStatus{{SourceID: "stale"}}}}) || len(c.vm.IndexStatuses) != 0 {
		t.Fatal("late poll overrode a newer event")
	}
}

func TestCoreNTFSHelperStatusAndSourceModeToggle(t *testing.T) {
	desk := newMockDesktop()
	eng := newMockEngine()
	eng.ntfsHelper = &model.NTFSHelperInfo{
		Installed:      true,
		Running:        false,
		Available:      false,
		ActiveMode:     model.SourceModeDirectoryWalk,
		FallbackReason: "helper not running (standard user fallback)",
		ModeSummary:    "普通目录扫描模式",
	}
	eng.sources = []model.Source{
		{
			SourceID:   "src-ntfs",
			NativeRoot: `C:\Work`,
			Mode:       model.SourceModeDirectoryWalk,
			NamePolicy: model.NamePolicy{Enabled: true},
		},
	}
	eng.statuses = []model.IndexStatus{
		{
			SourceID:      "src-ntfs",
			State:         model.SourceStateReady,
			Mode:          model.SourceModeDirectoryWalk,
			RequestedMode: model.SourceModeDirectoryWalk,
		},
	}

	var modeUpdateCalled atomic.Int32
	eng.updateFn = func(_ context.Context, p protocol.SourcesUpdateParams) (*protocol.SourcesUpdateResult, error) {
		modeUpdateCalled.Add(1)
		eng.mu.Lock()
		defer eng.mu.Unlock()
		if p.Mode != nil && *p.Mode == model.SourceModeNTFSAccelerated {
			// Simulate graceful fallback when helper is unavailable (Spec IDX-005).
			eng.sources[0].Mode = model.SourceModeNTFSAccelerated
			eng.statuses[0].RequestedMode = model.SourceModeNTFSAccelerated
			eng.statuses[0].Mode = model.SourceModeDirectoryWalk
			eng.statuses[0].FallbackReason = "helper not running"
		} else if p.Mode != nil {
			eng.sources[0].Mode = *p.Mode
			eng.statuses[0].RequestedMode = *p.Mode
			eng.statuses[0].Mode = *p.Mode
			eng.statuses[0].FallbackReason = ""
		}
		return &protocol.SourcesUpdateResult{
			Source: eng.sources[0],
			Status: eng.statuses[0],
		}, nil
	}

	core := newTestCore(t, desk, eng)
	waitUntil(t, 2*time.Second, func() bool {
		vm := core.Snapshot()
		return vm.NTFSHelper != nil && len(vm.SourceModeViews) == 1
	})

	vm := core.Snapshot()
	if vm.NTFSHelper.Available || !vm.NTFSHelper.Installed || vm.NTFSHelper.FallbackReason == "" {
		t.Fatalf("unexpected initial NTFSHelperInfo: %+v", vm.NTFSHelper)
	}
	smv := vm.SourceModeFor("src-ntfs")
	if smv.EffectiveMode != model.SourceModeDirectoryWalk || smv.FallbackActive {
		t.Fatalf("unexpected initial SourceModeView: %+v", smv)
	}

	// Request NTFS acceleration -> engine falls back cleanly to directory_walk with explicit FallbackReason & warning toast!
	wantAccel := model.SourceModeNTFSAccelerated
	if err := core.DispatchSync(Action{
		Type:       ActionUpdateSource,
		SourceID:   "src-ntfs",
		SourceMode: &wantAccel,
	}); err != nil {
		t.Fatalf("ActionUpdateSource failed: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		v := core.Snapshot()
		s := v.SourceModeFor("src-ntfs")
		return modeUpdateCalled.Load() == 1 && s.FallbackActive && s.FallbackReason == "helper not running"
	})
	vm = core.Snapshot()
	smv = vm.SourceModeFor("src-ntfs")
	if smv.RequestedMode != model.SourceModeNTFSAccelerated || smv.EffectiveMode != model.SourceModeDirectoryWalk {
		t.Fatalf("expected requested=ntfs_accelerated effective=directory_walk, got %+v", smv)
	}
	if vm.Toast == nil || vm.Toast.Severity != "warning" {
		t.Fatalf("expected warning toast on NTFS fallback, got %+v", vm.Toast)
	}

	// Toggle default indexing mode and verify invalid mode rejected.
	badMode := model.SourceMode("invalid_mode")
	if err := core.DispatchSync(Action{Type: ActionSetDefaultIndexMode, SourceMode: &badMode}); err == nil {
		t.Fatalf("expected invalid SourceMode rejected")
	}
	autoMode := model.SourceModeAuto
	if err := core.DispatchSync(Action{Type: ActionSetDefaultIndexMode, SourceMode: &autoMode}); err != nil {
		t.Fatalf("expected SourceModeAuto accepted, got %v", err)
	}
	if core.Snapshot().Config.Indexing.DefaultMode != model.SourceModeAuto {
		t.Fatalf("expected persisted DefaultMode=auto, got %q", core.Snapshot().Config.Indexing.DefaultMode)
	}
}

func TestCoreSeparatedSearchAndLaunchpad(t *testing.T) {
	desk := newMockDesktop()
	names := []string{"Alpha", "Beta", "Gamma", "Delta", "Epsilon", "Zeta", "Eta", "Theta", "Iota", "微信"}
	for i, n := range names {
		desk.apps = append(desk.apps, model.AppEntry{
			AppID:       "app:" + string(rune('a'+i)),
			SourceKind:  model.AppSourceSystem,
			DisplayName: n,
			LaunchTarget: model.LaunchTarget{
				Kind:      model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{PlatformID: n},
			},
			Available: true,
		})
	}
	core := newTestCore(t, desk, nil)

	// Default surface is Search; switching to Launchpad separates Launchpad pagination/filter from Search query.
	if core.Snapshot().Surface != model.SurfaceSearch {
		t.Fatalf("expected default SurfaceSearch, got %q", core.Snapshot().Surface)
	}
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "alpha"})
	_ = core.DispatchSync(Action{Type: ActionOpenLaunchpad})
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetPageSize, PageSize: 6})

	vm := core.Snapshot()
	if vm.Surface != model.SurfaceLaunchpad || vm.Launchpad.TotalApps != 10 || vm.Launchpad.TotalPages != 2 {
		t.Fatalf("unexpected Launchpad pagination: surface=%q total=%d pages=%d", vm.Surface, vm.Launchpad.TotalApps, vm.Launchpad.TotalPages)
	}
	if len(vm.Launchpad.PageApps) != 6 {
		t.Fatalf("expected 6 apps on page 0, got %d", len(vm.Launchpad.PageApps))
	}

	// Next page -> 4 remaining apps.
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetPage, MoveDelta: 1})
	vm = core.Snapshot()
	if vm.Launchpad.Page != 1 || len(vm.Launchpad.PageApps) != 4 {
		t.Fatalf("expected page 1 with 4 apps, got page=%d count=%d", vm.Launchpad.Page, len(vm.Launchpad.PageApps))
	}

	// Inline Launchpad Pinyin filter ("wx" -> 微信) does NOT overwrite Search RawQuery ("alpha").
	_ = core.DispatchSync(Action{Type: ActionLaunchpadFilter, Query: "wx"})
	vm = core.Snapshot()
	if vm.Launchpad.TotalApps != 1 || vm.Launchpad.PageApps[0].Entry.DisplayName != "微信" {
		t.Fatalf("expected Launchpad Pinyin filter to find 微信, got %+v", vm.Launchpad.PageApps)
	}
	if vm.RawQuery != "alpha" {
		t.Fatalf("Launchpad filter must not clobber Search RawQuery, got %q", vm.RawQuery)
	}

	// Clear filter and reorder an app to slot 0.
	_ = core.DispatchSync(Action{Type: ActionLaunchpadFilter, Query: ""})
	_ = core.DispatchSync(Action{Type: ActionLaunchpadReorderApp, AppID: "app:j", Order: 0})
	vm = core.Snapshot()
	if vm.Launchpad.PageApps[0].Entry.AppID != "app:j" {
		t.Fatalf("expected reordered app:j at index 0, got %q", vm.Launchpad.PageApps[0].Entry.AppID)
	}

	// Toggle surface back to Search.
	_ = core.DispatchSync(Action{Type: ActionToggleSurface})
	if core.Snapshot().Surface != model.SurfaceSearch {
		t.Fatalf("expected SurfaceSearch after toggle")
	}
}

func TestCoreThemesMaterialsI18nGestureHotkeysAndUpdater(t *testing.T) {
	// Mock GitHub Releases + installer + SHA256SUMS server.
	installerPayload := []byte("mock-windows-installer-v0.2.0")
	sumBytes := sha256.Sum256(installerPayload)
	sumHex := hex.EncodeToString(sumBytes[:])

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			rel := updater.GitHubRelease{
				TagName: "v0.2.0",
				HTMLURL: "https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.2.0",
				Body:    "Release notes for 0.2.0",
				Assets: []updater.GitHubAsset{
					{Name: "deziromenu-0.2.0-windows-amd64-setup.exe", Size: int64(len(installerPayload)), BrowserDownloadURL: srvURL + "/setup.exe"},
					{Name: "SHA256SUMS.txt", BrowserDownloadURL: srvURL + "/SHA256SUMS.txt"},
				},
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumHex + "  deziromenu-0.2.0-windows-amd64-setup.exe\n"))
		case "/setup.exe":
			_, _ = w.Write(installerPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	desk := newMockDesktop()
	tmp := t.TempDir()
	zero := time.Duration(0)
	var checkpointCalled, stopCalled, launchCalled atomic.Bool

	updClient := updater.New(updater.Options{
		EndpointURL:    srvURL + "/latest",
		CurrentVersion: "0.1.0",
		OS:             "windows",
		Arch:           "amd64",
		HTTPClient:     srv.Client(),
	})

	core, err := New(CoreOptions{
		Paths: persistence.Paths{
			ConfigFile:       filepath.Join(tmp, "config.toml"),
			AppsStateFile:    filepath.Join(tmp, "apps_state.json"),
			HistoryStateFile: filepath.Join(tmp, "history_state.json"),
			TempDir:          filepath.Join(tmp, "tmp"),
		},
		Desktop: desk,
		Updater: updClient,
		UpgradeHooks: updater.UpgradeHooks{
			CommitCheckpoint: func(context.Context) error { checkpointCalled.Store(true); return nil },
			StopEngine:       func(context.Context) error { stopCalled.Store(true); return nil },
			LaunchInstaller:  func(context.Context, string) error { launchCalled.Store(true); return nil },
		},
		FileDebounceOverride:    &zero,
		ContentDebounceOverride: &zero,
		DisableReconnectLoop:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	core.Start(context.Background())
	defer core.Close()

	// 1. Cycle all 4 materials, light/dark, and all 3 languages (zh-CN, en, eo).
	for _, mat := range model.ValidThemeMaterials() {
		if err := core.DispatchSync(Action{Type: ActionSetMaterial, Material: mat}); err != nil {
			t.Fatalf("ActionSetMaterial(%s) failed: %v", mat, err)
		}
		if core.Snapshot().Material != mat {
			t.Fatalf("expected Material=%s, got %s", mat, core.Snapshot().Material)
		}
	}
	if err := core.DispatchSync(Action{Type: ActionSetTheme, ColorScheme: model.ColorSchemeLight}); err != nil {
		t.Fatal(err)
	}
	if core.Snapshot().ResolvedTheme != "light" {
		t.Fatalf("expected ResolvedTheme=light, got %q", core.Snapshot().ResolvedTheme)
	}
	if err := core.DispatchSync(Action{Type: ActionSetLanguage, Language: model.LangEo}); err != nil {
		t.Fatal(err)
	}
	if core.Snapshot().ActiveLocale != model.LangEo {
		t.Fatalf("expected ActiveLocale=eo, got %q", core.Snapshot().ActiveLocale)
	}

	// 2. Dual-surface gesture hotkeys (Double Ctrl & Hold Alt) + copy custom command.
	holdAlt := model.HotkeyBinding{Trigger: model.HotkeyTriggerLongPress, Key: "Alt", ThresholdMs: 450}
	if err := core.DispatchSync(Action{Type: ActionSetSurfaceHotkey, Surface: model.SurfaceLaunchpad, HotkeyBinding: &holdAlt}); err != nil {
		t.Fatalf("ActionSetSurfaceHotkey failed: %v", err)
	}
	if core.Snapshot().LaunchpadHotkey.DisplayString() != "Hold Alt" {
		t.Fatalf("expected LaunchpadHotkey 'Hold Alt', got %q", core.Snapshot().LaunchpadHotkey.DisplayString())
	}
	if err := core.DispatchSync(Action{Type: ActionCopySurfaceHotkeyCommand, Surface: model.SurfaceLaunchpad}); err != nil {
		t.Fatal(err)
	}
	desk.mu.Lock()
	copiedCmd := desk.copiedTexts[len(desk.copiedTexts)-1]
	desk.mu.Unlock()
	if copiedCmd != desktop.DefaultCustomLaunchpadShortcutCommand {
		t.Fatalf("expected copied command %q, got %q", desktop.DefaultCustomLaunchpadShortcutCommand, copiedCmd)
	}

	// 3. Auto-update check -> available -> download + SHA-256 verify + safe upgrade hooks!
	if err := core.DispatchSync(Action{Type: ActionCheckUpdates, ManualCheck: true}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		return core.Snapshot().UpdateStatus.State == model.UpdateStateAvailable
	})
	if core.Snapshot().UpdateStatus.Available.Version != "0.2.0" {
		t.Fatalf("expected update version 0.2.0, got %+v", core.Snapshot().UpdateStatus.Available)
	}
	if err := core.DispatchSync(Action{Type: ActionInstallUpdate}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		return core.Snapshot().UpdateStatus.State == model.UpdateStateReadyToInstall
	})
	if !checkpointCalled.Load() || !stopCalled.Load() || !launchCalled.Load() {
		t.Fatalf("expected all Spec §17.1 upgrade hooks invoked: checkpoint=%v stop=%v launch=%v",
			checkpointCalled.Load(), stopCalled.Load(), launchCalled.Load())
	}
}

func TestCoreFollowSystemDefaultsLocaleCallbackAndInstantLaunchpadPaging(t *testing.T) {
	desk := newMockDesktop()
	for i := 0; i < 240; i++ {
		desk.apps = append(desk.apps, model.AppEntry{
			AppID:       "app:item-" + string(rune('a'+(i%26))) + "-" + time.Duration(i).String(),
			SourceKind:  model.AppSourceSystem,
			DisplayName: "App " + time.Duration(i).String(),
			LaunchTarget: model.LaunchTarget{
				Kind:      model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{PlatformID: "p-" + time.Duration(i).String()},
			},
			Available: true,
		})
	}

	core := newTestCore(t, desk, nil)
	vm := core.Snapshot()

	// 1. ALL appearance defaults are Follow System (v0.1.1); NEVER Esperanto by default!
	if vm.Material != model.MaterialSystem {
		t.Fatalf("expected default Material=system, got %q", vm.Material)
	}
	if vm.ResolvedMaterial != model.MaterialMica {
		t.Fatalf("expected Windows MaterialSystem resolved to mica, got %q", vm.ResolvedMaterial)
	}
	if vm.ColorScheme != model.ColorSchemeSystem || vm.ResolvedTheme != "dark" {
		t.Fatalf("expected default ColorScheme=system resolved to mock dark, got scheme=%q resolved=%q", vm.ColorScheme, vm.ResolvedTheme)
	}
	if vm.Language != model.LangSystem {
		t.Fatalf("expected default Language=system, got %q", vm.Language)
	}
	if vm.ActiveLocale == model.LangEo {
		t.Fatalf("ActiveLocale must NEVER default to Esperanto (eo) on follow-system")
	}

	// 2. OnLocaleChanged callback triggers immediately when switching languages (for tray rebuild).
	localeCh := make(chan model.Language, 4)
	core.SetOnLocaleChanged(func(loc model.Language) {
		localeCh <- loc
	})
	targetLocale := model.LangEn
	if vm.ActiveLocale == model.LangEn {
		targetLocale = model.LangZhCN
	}
	_ = core.DispatchSync(Action{Type: ActionSetLanguage, Language: targetLocale})
	select {
	case got := <-localeCh:
		if got != targetLocale {
			t.Fatalf("expected OnLocaleChanged(%s), got %q", targetLocale, got)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for OnLocaleChanged(%s) callback", targetLocale)
	}

	// 3. Default Launchpad PageSize = 24 (6x4 fixed grid) and O(1) instant paging across 240 apps (10 pages).
	_ = core.DispatchSync(Action{Type: ActionOpenLaunchpad})
	vm = core.Snapshot()
	if vm.Launchpad.PageSize != 24 || vm.Launchpad.TotalPages != 10 || len(vm.Launchpad.PageApps) != 24 {
		t.Fatalf("expected 24/page × 10 pages, got pageSize=%d totalPages=%d pageApps=%d",
			vm.Launchpad.PageSize, vm.Launchpad.TotalPages, len(vm.Launchpad.PageApps))
	}

	start := time.Now()
	for i := 0; i < 100; i++ {
		if err := core.DispatchSync(Action{Type: ActionLaunchpadSetPage, Page: i % 10}); err != nil {
			t.Fatal(err)
		}
	}
	elapsed := time.Since(start)
	if elapsed > time.Second {
		t.Fatalf("expected O(1) instant Launchpad paging (<1s for 100 page switches under -race), took %v", elapsed)
	}
	if core.Snapshot().Launchpad.Page != 9 || len(core.Snapshot().Launchpad.PageApps) != 24 {
		t.Fatalf("unexpected final Launchpad page state: page=%d apps=%d",
			core.Snapshot().Launchpad.Page, len(core.Snapshot().Launchpad.PageApps))
	}
}

func TestCoreV012DefaultSourceOriginBatchHideAliasesCaptureLowMemoryAndExport(t *testing.T) {
	desk := newMockDesktop()
	desk.apps = []model.AppEntry{
		{
			AppID: "win:notepad", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows,
			DisplayName: "Notepad", IconRef: "notepad.exe", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "notepad"}},
		},
		{
			AppID: "wsl:firefox", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWSL,
			DisplayName: "Firefox (Ubuntu)", IconRef: "firefox.lnk", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "wsl-firefox"}},
		},
	}

	eng := newMockEngine()
	eng.sources = nil  // App-only startup must stay unconfigured.
	eng.statuses = nil // Routine empty state -> ZERO banner spam!

	core := newTestCore(t, desk, eng)

	// No implicit file indexing or setup wizard is required for app discovery.
	vm := core.Snapshot()
	if vm.Banner != nil || len(vm.Sources) != 0 || vm.ActiveView != ViewLauncher {
		t.Fatalf("unexpected first run: %v, %v, %v", vm.Banner, vm.Sources, vm.ActiveView)
	}
	// Background icon pre-warmer ran without blocking.
	waitUntil(t, 2*time.Second, func() bool { return core.Snapshot().IconsReadySeq > 0 })

	// 2. Origin filter (windows vs wsl).
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetOriginFilter, OriginFilter: model.AppOriginWSL})
	if lp := core.Snapshot().Launchpad; lp.TotalApps != 1 || lp.PageApps[0].Entry.AppID != "wsl:firefox" {
		t.Fatalf("expected only WSL app under WSL filter, got %+v", lp.PageApps)
	}
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetOriginFilter, OriginFilter: ""})

	// 3. Multi-select batch hide & restore.
	_ = core.DispatchSync(Action{Type: ActionBatchHideApps, AppIDs: []string{"win:notepad", "wsl:firefox"}})
	if len(core.Snapshot().HiddenApps) != 2 || core.Snapshot().Launchpad.TotalApps != 0 {
		t.Fatalf("expected both apps hidden via batch hide")
	}
	_ = core.DispatchSync(Action{Type: ActionBatchRestoreApps}) // empty = restore all
	if len(core.Snapshot().HiddenApps) != 0 || core.Snapshot().Launchpad.TotalApps != 2 {
		t.Fatalf("expected all apps restored via batch restore")
	}

	// 4. Multi-alias searchability in BOTH Search and Launchpad filter.
	_ = core.DispatchSync(Action{Type: ActionSetAppAliases, AppID: "win:notepad", Aliases: []string{"np", "记事本"}})
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "np"})
	if res := core.Snapshot().AppResults; len(res) != 1 || res[0].AppID != "win:notepad" {
		t.Fatalf("expected alias 'np' to match Notepad in Search, got %+v", res)
	}
	_ = core.DispatchSync(Action{Type: ActionLaunchpadFilter, Query: "jsb"}) // Pinyin initials of alias "记事本"
	if lp := core.Snapshot().Launchpad; lp.TotalApps != 1 || lp.PageApps[0].Entry.AppID != "win:notepad" {
		t.Fatalf("expected alias Pinyin 'jsb' to match Notepad in Launchpad, got %+v", lp.PageApps)
	}

	// 5. Real live hotkey capture.
	_ = core.DispatchSync(Action{Type: ActionStartHotkeyCapture, Surface: model.SurfaceSearch, HotkeyTrigger: model.HotkeyTriggerDoubleTap})
	if core.Snapshot().RecordingHotkeySurface != model.SurfaceSearch {
		t.Fatalf("expected RecordingHotkeySurface=search")
	}
	desk.mu.Lock()
	cb := desk.captureOnDone
	desk.mu.Unlock()
	if cb == nil {
		t.Fatalf("expected DesktopPort.StartHotkeyCapture invoked")
	}
	cb(model.HotkeyBinding{Trigger: model.HotkeyTriggerDoubleTap, Key: "Shift", ThresholdMs: 350})
	waitUntil(t, 2*time.Second, func() bool {
		v := core.Snapshot()
		return v.RecordingHotkeySurface == "" && v.SearchHotkey.Key == "Shift"
	})

	// 6. Opacity, LaunchpadIconSize, WindowPinned, LowMemory on hide, NTFS admin launch, Export Diagnostics JSON.
	_ = core.DispatchSync(Action{Type: ActionSetOpacity, Opacity: 0.75})
	_ = core.DispatchSync(Action{Type: ActionSetLaunchpadIconSize, IconSize: 48})
	_ = core.DispatchSync(Action{Type: ActionToggleWindowPin})
	vm = core.Snapshot()
	if vm.Opacity != 0.75 || vm.LaunchpadIconSize != 48 || !vm.WindowPinned {
		t.Fatalf("unexpected v0.1.2 appearance/pin state: opacity=%v iconSize=%d pinned=%v", vm.Opacity, vm.LaunchpadIconSize, vm.WindowPinned)
	}

	lm := model.LowMemoryConfig{IdleSeconds: 1, Enabled: true, TrimWorkingSetOnHide: true, TrimEngineMemoryOnHide: true}
	_ = core.DispatchSync(Action{Type: ActionSetLowMemoryConfig, LowMemory: &lm})
	_ = core.DispatchSync(Action{Type: ActionPanelHidden})
	waitUntil(t, 2*time.Second, func() bool {
		return eng.idleCalls.Load() == 1 && eng.idleTrim.Load() && desk.trimWSHits.Load() == 1
	})

	_ = core.DispatchSync(Action{Type: ActionLaunchNTFSHelperElevated})
	waitUntil(t, 2*time.Second, func() bool { return desk.ntfsElevatedHits.Load() == 1 })

	diagPath := filepath.Join(t.TempDir(), "diag.json")
	if err := core.DispatchSync(Action{Type: ActionExportDiagnosticsJSON, ExportPath: diagPath}); err != nil {
		t.Fatalf("ActionExportDiagnosticsJSON failed: %v", err)
	}
	rawDiag, err := os.ReadFile(diagPath)
	if err != nil || len(rawDiag) == 0 {
		t.Fatalf("expected exported diagnostics JSON file at %s, err=%v", diagPath, err)
	}
}

func TestCoreV013AutoToastFoldersFiltersNTFSAutoSwitchContentAndZeroOpacity(t *testing.T) {
	desk := newMockDesktop()
	desk.apps = []model.AppEntry{
		{AppID: "win:a", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "App A", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "a"}}},
		{AppID: "win:b", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "App B", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "b"}}},
		{AppID: "wsl:c", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWSL, DisplayName: "App C (Ubuntu)", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "c"}}},
	}

	eng := newMockEngine()
	var updatedSourceModes atomic.Int32
	eng.updateFn = func(_ context.Context, p protocol.SourcesUpdateParams) (*protocol.SourcesUpdateResult, error) {
		if p.Mode != nil {
			updatedSourceModes.Add(1)
			eng.mu.Lock()
			eng.sources[0].Mode = *p.Mode
			eng.statuses[0].Mode = *p.Mode
			eng.mu.Unlock()
		}
		return &protocol.SourcesUpdateResult{Source: eng.sources[0], Status: eng.statuses[0]}, nil
	}

	tmp := t.TempDir()
	zero := time.Duration(0)
	toastDur := 60 * time.Millisecond
	paths := persistence.Paths{
		ConfigFile:       filepath.Join(tmp, "config.toml"),
		AppsStateFile:    filepath.Join(tmp, "apps_state.json"),
		HistoryStateFile: filepath.Join(tmp, "history_state.json"),
	}
	core, err := New(CoreOptions{
		Paths:                   paths,
		Desktop:                 desk,
		Engine:                  eng,
		FileDebounceOverride:    &zero,
		ContentDebounceOverride: &zero,
		ToastDurationOverride:   &toastDur,
		DisableReconnectLoop:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	core.Start(context.Background())
	defer core.Close()

	waitUntil(t, 2*time.Second, func() bool {
		vm := core.Snapshot()
		return len(vm.CatalogApps) == 3 && vm.BackendConnected && len(vm.Sources) == 1
	})

	// 1. Auto-dismiss toast (60ms) + ToastSeq fencing against stale dismiss.
	_ = core.DispatchSync(Action{Type: ActionSetAppAliases, AppID: "win:a", Aliases: []string{"aa"}})
	seq1 := core.Snapshot().ToastSeq
	_ = core.DispatchSync(Action{Type: ActionSetAppAliases, AppID: "win:b", Aliases: []string{"bb"}})
	seq2 := core.Snapshot().ToastSeq
	if core.Snapshot().Toast == nil || seq2 <= seq1 {
		t.Fatalf("expected active newer toast seq2 > seq1, got seq1=%d seq2=%d", seq1, seq2)
	}
	// Stale dismiss for seq1 must NOT dismiss current toast seq2!
	_ = core.DispatchSync(Action{Type: ActionDismissToast, ToastSeq: seq1})
	if core.Snapshot().Toast == nil || core.Snapshot().ToastSeq != seq2 {
		t.Fatalf("stale ToastSeq %d dismissed newer toast %d", seq1, seq2)
	}
	// Wait for auto-dismiss timer.
	waitUntil(t, 2*time.Second, func() bool { return core.Snapshot().Toast == nil })

	// 2. Launchpad Folders: create from 2 apps, add 3rd, rename, resize 1x1 -> 2x2, verify no duplicate grid items, persist, remove -> auto-dissolve!
	_ = core.DispatchSync(Action{Type: ActionCreateLaunchpadFolder, TargetAppID: "win:a", DraggedAppID: "win:b", Name: "Work"})
	vm := core.Snapshot()
	if len(vm.Launchpad.Folders) != 1 || len(vm.Launchpad.GridItems) != 2 {
		t.Fatalf("expected 1 folder + 1 ungrouped app (2 GridItems), got folders=%d grid=%d", len(vm.Launchpad.Folders), len(vm.Launchpad.GridItems))
	}
	folderID := vm.Launchpad.Folders[0].Folder.ID
	_ = core.DispatchSync(Action{Type: ActionAddAppToFolder, FolderID: folderID, AppID: "wsl:c"})
	_ = core.DispatchSync(Action{Type: ActionRenameLaunchpadFolder, FolderID: folderID, Name: "Tools"})
	_ = core.DispatchSync(Action{Type: ActionResizeLaunchpadFolder, FolderID: folderID, FolderSize: model.FolderSize2x2})
	vm = core.Snapshot()
	if vm.Launchpad.Folders[0].Folder.Name != "Tools" || vm.Launchpad.Folders[0].Folder.Size != model.FolderSize2x2 || len(vm.Launchpad.Folders[0].Apps) != 3 {
		t.Fatalf("unexpected folder state: %+v", vm.Launchpad.Folders[0])
	}
	// Verify persistence on disk.
	savedApps, err := persistence.LoadAppsState(paths.AppsStateFile)
	if err != nil || len(savedApps.Folders) != 1 || savedApps.Folders[0].Size != model.FolderSize2x2 {
		t.Fatalf("expected folder persisted to AppsState, got %+v err=%v", savedApps.Folders, err)
	}
	// Removing 2 apps leaves <= 1 -> auto-dissolves folder cleanly!
	_ = core.DispatchSync(Action{Type: ActionRemoveAppFromFolder, FolderID: folderID, AppID: "wsl:c"})
	_ = core.DispatchSync(Action{Type: ActionRemoveAppFromFolder, FolderID: folderID, AppID: "win:b"})
	if len(core.Snapshot().Launchpad.Folders) != 0 || len(core.Snapshot().Launchpad.GridItems) != 3 {
		t.Fatalf("expected folder auto-dissolved when <=1 app remained")
	}

	// 3. Conflict-free filters across scopes & kinds & time presets.
	_ = core.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	_ = core.DispatchSync(Action{Type: ActionSetFilterChips, FilterChips: model.QueryFilters{
		Types: []model.TypeGroup{model.TypeGroupDocument},
		Kinds: []model.EntryKindFilter{model.EntryKindFolder},
	}})
	if chips := core.Snapshot().FilterChips; len(chips.Types) != 0 || len(chips.Kinds) != 1 || chips.Kinds[0] != model.EntryKindFolder {
		t.Fatalf("selecting kind:folder must clear conflicting Types, got %+v", chips)
	}
	_ = core.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeContent})
	if chips := core.Snapshot().FilterChips; len(chips.Kinds) != 0 {
		t.Fatalf("switching to ScopeContent must strip kind:folder, got %+v", chips)
	}
	_ = core.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeApps})
	if !core.Snapshot().FilterChips.IsEmpty() {
		t.Fatalf("switching to ScopeApps must clear file-only chips")
	}

	// 4. Full 0%..100% Opacity (no 0.20 floor!).
	_ = core.DispatchSync(Action{Type: ActionSetOpacity, Opacity: 0.0})
	if core.Snapshot().Opacity != 0.0 {
		t.Fatalf("expected Opacity=0.0 allowed, got %v", core.Snapshot().Opacity)
	}

	// 5. NTFS default mode auto-switches existing sources!
	ntfsMode := model.SourceModeNTFSAccelerated
	_ = core.DispatchSync(Action{Type: ActionSetDefaultIndexMode, SourceMode: &ntfsMode})
	waitUntil(t, 2*time.Second, func() bool { return updatedSourceModes.Load() >= 1 })

	// 6. Content configure without SourceID applies to configured sources immediately and persists across SourcesList refresh.
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	_ = core.DispatchSync(Action{Type: ActionConfigureContent, ContentPolicy: &cp})
	waitUntil(t, 2*time.Second, func() bool { return core.Snapshot().ContentConfigured })
}

func TestCoreV014UnifiedFilterAliasFolderAlphaSortScanProgressFontAndTaskbar(t *testing.T) {
	desk := newMockDesktop()
	desk.apps = []model.AppEntry{
		{AppID: "win:gamma", DisplayName: "Gamma", Origin: model.AppOriginWindows, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "gamma"}}},
		{AppID: "win:alpha", DisplayName: "Alpha", Origin: model.AppOriginWindows, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "alpha"}}},
		{AppID: "win:delta", DisplayName: "Delta", Origin: model.AppOriginWindows, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "delta"}}},
		{AppID: "win:eps", DisplayName: "Epsilon", Origin: model.AppOriginWindows, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "eps"}}},
		{AppID: "wsl:wechat", DisplayName: "微信", Origin: model.AppOriginWSL, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "wechat"}}},
		{AppID: "win:doc1", DisplayName: "DocOne", Origin: model.AppOriginWindows, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "doc1"}}},
		{AppID: "win:doc2", DisplayName: "DocTwo", Origin: model.AppOriginWindows, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "doc2"}}},
	}
	eng := newMockEngine()
	core := newTestCore(t, desk, eng)

	waitUntil(t, 2*time.Second, func() bool {
		vm := core.Snapshot()
		return len(vm.CatalogApps) == 7 && vm.BackendConnected
	})

	// 1. Alphabetical sorting of LaunchpadGridItems: folders AND apps sorted together by initial/Pinyin!
	_ = core.DispatchSync(Action{Type: ActionOpenLaunchpad})
	_ = core.DispatchSync(Action{Type: ActionCreateLaunchpadFolder, TargetAppID: "win:delta", DraggedAppID: "win:eps", Name: "Beta"})
	_ = core.DispatchSync(Action{Type: ActionCreateLaunchpadFolder, TargetAppID: "win:doc1", DraggedAppID: "win:doc2", Name: "办公"})
	vm := core.Snapshot()
	if len(vm.Launchpad.GridItems) != 5 {
		t.Fatalf("expected 5 top-level grid items (3 apps + 2 folders), got %d", len(vm.Launchpad.GridItems))
	}
	gotOrder := make([]string, 0, len(vm.Launchpad.GridItems))
	for _, gi := range vm.Launchpad.GridItems {
		if gi.Kind == "folder" {
			gotOrder = append(gotOrder, "F:"+gi.Folder.Folder.Name)
		} else {
			gotOrder = append(gotOrder, "A:"+gi.App.LaunchpadLabel)
		}
	}
	wantOrder := []string{"A:Alpha", "F:办公", "F:Beta", "A:Gamma", "A:微信"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("expected alphabetical app+folder grid order %v, got %v", wantOrder, gotOrder)
		}
	}

	// 2. Alias as primary LaunchpadLabel while keeping Entry.DisplayName searchable!
	_ = core.DispatchSync(Action{Type: ActionSetAppAlias, AppID: "wsl:wechat", Alias: "AAA Chat"})
	vm = core.Snapshot()
	if vm.Launchpad.GridItems[0].Kind != "app" || vm.Launchpad.GridItems[0].App.Entry.AppID != "wsl:wechat" ||
		vm.Launchpad.GridItems[0].App.LaunchpadLabel != "AAA Chat" || vm.Launchpad.GridItems[0].App.Entry.DisplayName != "微信" {
		t.Fatalf("expected alias 'AAA Chat' to sort first as LaunchpadLabel while preserving DisplayName '微信', got %+v", vm.Launchpad.GridItems[0])
	}
	_ = core.DispatchSync(Action{Type: ActionLaunchpadFilter, Query: "weixin"})
	if lp := core.Snapshot().Launchpad; lp.TotalApps != 1 || lp.PageApps[0].Entry.AppID != "wsl:wechat" || lp.PageApps[0].LaunchpadLabel != "AAA Chat" {
		t.Fatalf("expected original DisplayName Pinyin 'weixin' to remain searchable, got %+v", lp.PageApps)
	}
	_ = core.DispatchSync(Action{Type: ActionLaunchpadFilter, Query: ""})

	// 3. Atomic Launchpad Unified Filter ("all" -> "origin:wsl" -> "pinned" -> "cat:<id>" -> "all").
	_ = core.DispatchSync(Action{Type: ActionSetAppPin, AppID: "win:gamma", Pinned: true})
	_ = core.DispatchSync(Action{Type: ActionAddCategory, Name: "Dev"})
	catID := core.Snapshot().Categories[0].ID
	_ = core.DispatchSync(Action{Type: ActionSetAppCategory, AppID: "win:alpha", CategoryID: catID})

	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "origin:wsl"})
	if lp := core.Snapshot().Launchpad; lp.UnifiedFilter != "origin:wsl" || lp.OriginFilter != model.AppOriginWSL || lp.ActiveCategoryID != "" || lp.TotalApps != 1 {
		t.Fatalf("unexpected origin:wsl unified filter state: %+v", lp)
	}
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "pinned"})
	if lp := core.Snapshot().Launchpad; lp.UnifiedFilter != "pinned" || lp.OriginFilter != "" || lp.ActiveCategoryID != "" || lp.TotalApps != 1 || lp.PageApps[0].Entry.AppID != "win:gamma" {
		t.Fatalf("unexpected pinned unified filter state: %+v", lp)
	}
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "cat:" + catID})
	if lp := core.Snapshot().Launchpad; lp.UnifiedFilter != "cat:"+catID || lp.ActiveCategoryID != catID || lp.OriginFilter != "" || lp.TotalApps != 1 || lp.PageApps[0].Entry.AppID != "win:alpha" {
		t.Fatalf("unexpected cat unified filter state: %+v", lp)
	}
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "all"})
	if lp := core.Snapshot().Launchpad; lp.UnifiedFilter != "all" || lp.ActiveCategoryID != "" || lp.OriginFilter != "" || lp.TotalApps != 7 {
		t.Fatalf("unexpected reset-to-all unified filter state: %+v", lp)
	}

	// 4. Live EventIndexStatus scan progress ticks -> IndexingActive, IndexingScannedCount, IndexingMode, IndexingSummaryText.
	waitUntil(t, 2*time.Second, func() bool {
		eng.mu.Lock()
		defer eng.mu.Unlock()
		return eng.onEventFn != nil
	})
	emitStatus := func(seq uint64, st model.IndexStatus) {
		raw, _ := json.Marshal(st)
		eng.mu.Lock()
		cb := eng.onEventFn
		eng.mu.Unlock()
		cb(protocol.Frame{Event: protocol.EventIndexStatus, Seq: seq, Payload: raw})
	}
	emitStatus(1, model.IndexStatus{
		SourceID: "src-1",
		State:    model.SourceStateScanning,
		Mode:     model.SourceModeNTFSAccelerated,
		Counts:   model.IndexCounts{Scanned: 12345},
	})
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return s.IndexingActive && s.IndexingScannedCount == 12345 && s.IndexingMode == model.SourceModeNTFSAccelerated && strings.Contains(s.IndexingSummaryText, "12345")
	})
	emitStatus(2, model.IndexStatus{
		SourceID: "src-1",
		State:    model.SourceStateReady,
		Mode:     model.SourceModeNTFSAccelerated,
		Counts:   model.IndexCounts{Scanned: 15000, Indexed: 15000},
	})
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return !s.IndexingActive && s.IndexingScannedCount == 15000 && strings.Contains(s.IndexingSummaryText, "15000")
	})

	// 5. FontFamily, AvailableFonts, LaunchpadLabelMaxChars (clamped [6, 28]), and TaskbarResident persisted to config.toml.
	if len(core.Snapshot().AvailableFonts) == 0 {
		t.Fatalf("expected AvailableFonts populated from DesktopPort")
	}
	_ = core.DispatchSync(Action{Type: ActionSetFontFamily, FontFamily: "Microsoft YaHei UI"})
	_ = core.DispatchSync(Action{Type: ActionSetLaunchpadLabelMaxChars, LabelMaxChars: 2})
	if core.Snapshot().LaunchpadLabelMaxChars != 6 {
		t.Fatalf("expected LaunchpadLabelMaxChars clamped to 6, got %d", core.Snapshot().LaunchpadLabelMaxChars)
	}
	_ = core.DispatchSync(Action{Type: ActionSetLaunchpadLabelMaxChars, LabelMaxChars: 99})
	if core.Snapshot().LaunchpadLabelMaxChars != 28 {
		t.Fatalf("expected LaunchpadLabelMaxChars clamped to 28, got %d", core.Snapshot().LaunchpadLabelMaxChars)
	}
	_ = core.DispatchSync(Action{Type: ActionSetLaunchpadLabelMaxChars, LabelMaxChars: 16})
	_ = core.DispatchSync(Action{Type: ActionSetTaskbarResident, TaskbarResident: true})

	vm = core.Snapshot()
	if vm.FontFamily != "Microsoft YaHei UI" || vm.LaunchpadLabelMaxChars != 16 || !vm.TaskbarResident {
		t.Fatalf("unexpected v0.1.4 settings state: font=%q maxChars=%d resident=%v", vm.FontFamily, vm.LaunchpadLabelMaxChars, vm.TaskbarResident)
	}
	savedCfg, err := persistence.LoadConfig(core.opts.Paths.ConfigFile)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if savedCfg.Appearance.FontFamily != "Microsoft YaHei UI" || savedCfg.Appearance.LaunchpadLabelMaxChars != 16 || !savedCfg.Startup.TaskbarResident {
		t.Fatalf("expected v0.1.4 settings persisted to config.toml, got %+v", savedCfg)
	}
}

func TestCoreV015ManualOriginAliasSyncScanPollerShortcutsTaskbarTrimAndUpgradeQuit(t *testing.T) {
	desk := newMockDesktop()
	desk.apps = []model.AppEntry{
		{AppID: "win:notepad", DisplayName: "Notepad", Origin: model.AppOriginWindows, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "notepad"}}},
		{AppID: "wsl:wechat", DisplayName: "微信", Origin: model.AppOriginWSL, SourceKind: model.AppSourceSystem, Available: true, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "wechat"}}},
	}
	eng := newMockEngine()
	core := newTestCore(t, desk, eng)

	// 1. Manual apps classified into Windows or WSL (zero separate "origin:manual" tab).
	if err := core.DispatchSync(Action{
		Type: ActionAddManualApp,
		ManualApp: &ManualAppInput{
			DisplayName: "PortableWin",
			LaunchTarget: model.LaunchTarget{
				Kind:       model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{Path: `C:\Portable\winapp.exe`},
			},
		},
	}); err != nil {
		t.Fatalf("AddManualApp windows failed: %v", err)
	}
	if err := core.DispatchSync(Action{
		Type: ActionAddManualApp,
		ManualApp: &ManualAppInput{
			DisplayName: "ManualWSLG",
			LaunchTarget: model.LaunchTarget{
				Kind:       model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{Path: `C:\Windows\System32\wslg.exe`, Args: []string{"-d", "Ubuntu", "nautilus"}},
			},
		},
	}); err != nil {
		t.Fatalf("AddManualApp wsl failed: %v", err)
	}

	_ = core.DispatchSync(Action{Type: ActionOpenLaunchpad})
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "origin:windows"})
	if lp := core.Snapshot().Launchpad; lp.TotalApps != 2 {
		t.Fatalf("expected 2 Windows apps (system Notepad + manual PortableWin), got %d: %+v", lp.TotalApps, lp.PageApps)
	}
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "origin:wsl"})
	if lp := core.Snapshot().Launchpad; lp.TotalApps != 2 {
		t.Fatalf("expected 2 WSL apps (system WeChat + manual ManualWSLG), got %d: %+v", lp.TotalApps, lp.PageApps)
	}
	// Legacy "origin:manual" normalizes cleanly to "all" (no separate Manual tab!).
	_ = core.DispatchSync(Action{Type: ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "origin:manual"})
	if lp := core.Snapshot().Launchpad; lp.UnifiedFilter != "all" || lp.TotalApps != 4 {
		t.Fatalf("expected origin:manual to normalize to all (4 apps), got filter=%q total=%d", lp.UnifiedFilter, lp.TotalApps)
	}

	// 2. Alias synchronized across BOTH Search AND Launchpad immediately upon edit!
	_ = core.DispatchSync(Action{Type: ActionOpenSearch})
	_ = core.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeAll})
	_ = core.DispatchSync(Action{Type: ActionSetQuery, Query: "weixin"})
	if vm := core.Snapshot(); len(vm.AppResults) != 1 || vm.AppResults[0].DisplayName != "微信" {
		t.Fatalf("expected initial Search DisplayName '微信', got %+v", vm.AppResults)
	}
	_ = core.DispatchSync(Action{Type: ActionSetAppAliases, AppID: "wsl:wechat", Aliases: []string{"QuickWeChat"}})
	vm := core.Snapshot()
	if len(vm.AppResults) != 1 || vm.AppResults[0].DisplayName != "QuickWeChat" || !strings.Contains(vm.AppResults[0].DisplayPath, "微信") {
		t.Fatalf("expected Search DisplayName synced to alias 'QuickWeChat' with original '微信' in DisplayPath, got %+v", vm.AppResults)
	}
	foundLP := false
	for _, a := range vm.Launchpad.AllFilteredApps {
		if a.Entry.AppID == "wsl:wechat" && a.LaunchpadLabel == "QuickWeChat" {
			foundLP = true
		}
	}
	if !foundLP {
		t.Fatalf("expected Launchpad LaunchpadLabel synced to 'QuickWeChat'")
	}

	// 3. Guaranteed 500ms IndexStatus poller while scanning (even without additional event frames!).
	waitUntil(t, 2*time.Second, func() bool {
		eng.mu.Lock()
		defer eng.mu.Unlock()
		return eng.onEventFn != nil
	})
	rawScan, _ := json.Marshal(model.IndexStatus{
		SourceID: "src-1",
		State:    model.SourceStateScanning,
		Mode:     model.SourceModeNTFSAccelerated,
		Counts:   model.IndexCounts{Scanned: 100},
	})
	eng.mu.Lock()
	eng.statuses = []model.IndexStatus{{
		SourceID: "src-1",
		State:    model.SourceStateScanning,
		Mode:     model.SourceModeNTFSAccelerated,
		Counts:   model.IndexCounts{Scanned: 8400},
	}}
	cb := eng.onEventFn
	eng.mu.Unlock()
	cb(protocol.Frame{Event: protocol.EventIndexStatus, Seq: 10, Payload: rawScan})

	// Poller must pick up 8400 from engine.IndexStatus without any second EventIndexStatus frame!
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return s.IndexingActive && s.IndexingScannedCount == 8400
	})
	// While hidden, no 500ms poll. Reopening restarts it if still scanning.
	_ = core.DispatchSync(Action{Type: ActionPanelHidden})
	eng.mu.Lock()
	eng.statuses[0].Counts.Scanned = 9600
	eng.mu.Unlock()
	time.Sleep(650 * time.Millisecond)
	if core.Snapshot().IndexingScannedCount != 8400 {
		t.Fatal("poller still running while hidden")
	}
	_ = core.DispatchSync(Action{Type: ActionPanelShown})
	waitUntil(t, 2*time.Second, func() bool { return core.Snapshot().IndexingScannedCount == 9600 })
	// Transition engine status to Ready -> poller sees Ready & stops!
	eng.mu.Lock()
	eng.statuses = []model.IndexStatus{{
		SourceID: "src-1",
		State:    model.SourceStateReady,
		Mode:     model.SourceModeNTFSAccelerated,
		Counts:   model.IndexCounts{Scanned: 12000, Indexed: 12000},
	}}
	eng.mu.Unlock()
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return !s.IndexingActive && s.IndexingScannedCount == 12000
	})

	// 4. Configurable in-app ActionShortcuts + live capture + reset + persistence.
	if len(core.Snapshot().ActionShortcuts) != len(model.ActionShortcutOrder()) {
		t.Fatalf("expected %d default ActionShortcuts, got %d", len(model.ActionShortcutOrder()), len(core.Snapshot().ActionShortcuts))
	}
	customCopy := model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+Alt+C"}
	if err := core.DispatchSync(Action{Type: ActionSetActionShortcut, ShortcutID: model.ShortcutCopyPath, HotkeyBinding: &customCopy}); err != nil {
		t.Fatalf("ActionSetActionShortcut failed: %v", err)
	}
	if got := core.Snapshot().ActionShortcuts[model.ShortcutCopyPath].Combo; got != "Ctrl+Alt+C" {
		t.Fatalf("expected custom copy_path shortcut Ctrl+Alt+C, got %q", got)
	}
	// Live recording for in-app shortcut.
	if err := core.DispatchSync(Action{Type: ActionStartHotkeyCapture, ShortcutID: model.ShortcutFocusSearch}); err != nil {
		t.Fatalf("ActionStartHotkeyCapture for shortcut failed: %v", err)
	}
	if core.Snapshot().RecordingShortcutID != model.ShortcutFocusSearch {
		t.Fatalf("expected RecordingShortcutID=%q, got %q", model.ShortcutFocusSearch, core.Snapshot().RecordingShortcutID)
	}
	desk.mu.Lock()
	capDone := desk.captureOnDone
	desk.mu.Unlock()
	capDone(model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+K"})
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return s.RecordingShortcutID == "" && s.ActionShortcuts[model.ShortcutFocusSearch].Combo == "Ctrl+K"
	})
	savedCfg, err := persistence.LoadConfig(core.opts.Paths.ConfigFile)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if savedCfg.Startup.ActionShortcuts[model.ShortcutCopyPath].Combo != "Ctrl+Alt+C" ||
		savedCfg.Startup.ActionShortcuts[model.ShortcutFocusSearch].Combo != "Ctrl+K" {
		t.Fatalf("expected ActionShortcuts persisted to config.toml, got %+v", savedCfg.Startup.ActionShortcuts)
	}
	if err := core.DispatchSync(Action{Type: ActionResetActionShortcuts}); err != nil {
		t.Fatalf("ActionResetActionShortcuts failed: %v", err)
	}
	if got := core.Snapshot().ActionShortcuts[model.ShortcutCopyPath].Combo; got != "Ctrl+Shift+C" {
		t.Fatalf("expected copy_path reset to Ctrl+Shift+C, got %q", got)
	}

	// 5. TaskbarPosition + ActionTrimEngineMemoryNow + Hide trim honoring individual toggle even if master Enabled=false.
	if err := core.DispatchSync(Action{Type: ActionSetTaskbarPosition, TaskbarPosition: "left"}); err != nil {
		t.Fatalf("ActionSetTaskbarPosition failed: %v", err)
	}
	if core.Snapshot().TaskbarPosition != "left" {
		t.Fatalf("expected TaskbarPosition='left', got %q", core.Snapshot().TaskbarPosition)
	}
	prevTrim := eng.trimCalls.Load()
	prevWS := desk.trimWSHits.Load()
	if err := core.DispatchSync(Action{Type: ActionTrimEngineMemoryNow}); err != nil {
		t.Fatalf("ActionTrimEngineMemoryNow failed: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return eng.trimCalls.Load() > prevTrim && desk.trimWSHits.Load() > prevWS && core.Snapshot().Toast != nil
	})

	lmOnlyEngine := model.LowMemoryConfig{IdleSeconds: 1, Enabled: false, TrimEngineMemoryOnHide: true}
	_ = core.DispatchSync(Action{Type: ActionSetLowMemoryConfig, LowMemory: &lmOnlyEngine})
	beforeHideTrim := eng.idleCalls.Load()
	_ = core.DispatchSync(Action{Type: ActionPanelHidden})
	waitUntil(t, 2*time.Second, func() bool {
		return eng.idleCalls.Load() > beforeHideTrim && eng.idleTrim.Load()
	})

	// 6. Clean Upgrade Shutdown Hook ordering: StopAllHelpers -> LaunchInstaller -> OnQuitForUpgrade!
	installerPayload := []byte("deziromenu-v015-installer-payload")
	sum := sha256.Sum256(installerPayload)
	sumHex := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_ = json.NewEncoder(w).Encode(updater.GitHubRelease{
				TagName: "v9.9.9",
				Assets: []updater.GitHubAsset{
					{Name: "deziromenu-9.9.9-windows-amd64-setup.exe", BrowserDownloadURL: "http://" + r.Host + "/installer.exe"},
					{Name: "SHA256SUMS.txt", BrowserDownloadURL: "http://" + r.Host + "/SHA256SUMS.txt"},
				},
			})
		case "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumHex + "  deziromenu-9.9.9-windows-amd64-setup.exe\n"))
		case "/installer.exe":
			_, _ = w.Write(installerPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var hookOrder []string
	var hookMu sync.Mutex
	recordHook := func(name string) {
		hookMu.Lock()
		hookOrder = append(hookOrder, name)
		hookMu.Unlock()
	}
	upd := updater.New(updater.Options{
		EndpointURL:    srv.URL + "/releases/latest",
		CurrentVersion: "0.1.5",
		OS:             "windows",
		Arch:           "amd64",
		HTTPClient:     srv.Client(),
	})
	tmpUpd := t.TempDir()
	coreUpd, err := New(CoreOptions{
		Paths: persistence.Paths{
			ConfigFile:       filepath.Join(tmpUpd, "config.toml"),
			AppsStateFile:    filepath.Join(tmpUpd, "apps_state.json"),
			HistoryStateFile: filepath.Join(tmpUpd, "history_state.json"),
			TempDir:          tmpUpd,
		},
		Desktop: desk,
		Engine:  eng,
		Updater: upd,
		UpgradeHooks: updater.UpgradeHooks{
			LaunchInstaller: func(context.Context, string) error {
				recordHook("launch")
				return nil
			},
		},
		StopAllHelpers: func(context.Context) error {
			recordHook("stop_helpers")
			return nil
		},
		OnQuitForUpgrade: func() {
			recordHook("quit_self")
		},
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("New upgrade core failed: %v", err)
	}
	coreUpd.Start(context.Background())
	defer coreUpd.Close()

	_ = coreUpd.DispatchSync(Action{Type: ActionCheckUpdates, ManualCheck: true})
	waitUntil(t, 3*time.Second, func() bool {
		return coreUpd.Snapshot().UpdateStatus.State == model.UpdateStateAvailable
	})
	if err := coreUpd.DispatchSync(Action{Type: ActionInstallUpdate}); err != nil {
		t.Fatalf("ActionInstallUpdate failed: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		hookMu.Lock()
		defer hookMu.Unlock()
		return len(hookOrder) == 3
	})
	hookMu.Lock()
	gotOrder := strings.Join(hookOrder, "->")
	hookMu.Unlock()
	if gotOrder != "stop_helpers->launch->quit_self" {
		t.Fatalf("expected upgrade hook order stop_helpers->launch->quit_self, got %q", gotOrder)
	}
}

func TestCoreV016StructuralRevisionTelemetryCommittingContentProgressAndPrewarmCap(t *testing.T) {
	if desktop.DefaultIconCacheMaxBytes != 6<<20 {
		t.Fatalf("expected 6 MiB DefaultIconCacheMaxBytes, got %d", desktop.DefaultIconCacheMaxBytes)
	}

	desk := newMockDesktop()
	for i := 0; i < 80; i++ {
		id := "win:app-" + string(rune('a'+(i%26))) + "-" + string(rune('0'+(i/26)))
		desk.apps = append(desk.apps, model.AppEntry{
			AppID:       id,
			DisplayName: "App " + id,
			IconRef:     `C:\Apps\` + id + `.exe`,
			Origin:      model.AppOriginWindows,
			SourceKind:  model.AppSourceSystem,
			Available:   true,
			LaunchTarget: model.LaunchTarget{
				Kind:      model.LaunchTargetSystemApp,
				SystemApp: &model.SystemAppRef{PlatformID: id},
			},
		})
	}
	eng := newMockEngine()
	core := newTestCore(t, desk, eng)

	// 1. Eager icon prewarm is capped at <= 48 apps and <= 48px even when LaunchpadIconSize = 64.
	waitUntil(t, 2*time.Second, func() bool {
		return core.Snapshot().IconsReadySeq > 0
	})
	_ = core.DispatchSync(Action{Type: ActionSetLaunchpadIconSize, IconSize: 64})
	time.Sleep(80 * time.Millisecond)
	desk.mu.Lock()
	reqs := append([]desktop.IconRequest(nil), desk.iconRequests...)
	desk.mu.Unlock()
	if len(reqs) == 0 || len(reqs) > 96 {
		t.Fatalf("expected bounded eager prewarm (<=48 per pass), got %d total requests", len(reqs))
	}
	for _, r := range reqs {
		if r.Size > 48 {
			t.Fatalf("expected prewarm icon size capped at 48px, got %d", r.Size)
		}
	}

	// 2. Rapid scan, committing, and content extraction telemetry ticks MUST NOT increment StructuralRevision!
	waitUntil(t, 2*time.Second, func() bool {
		eng.mu.Lock()
		defer eng.mu.Unlock()
		return eng.onEventFn != nil
	})
	emitStatus := func(seq uint64, st model.IndexStatus) {
		raw, _ := json.Marshal(st)
		eng.mu.Lock()
		cb := eng.onEventFn
		eng.mu.Unlock()
		cb(protocol.Frame{Event: protocol.EventIndexStatus, Seq: seq, Payload: raw})
	}

	baseVM := core.Snapshot()
	baseStructRev := baseVM.StructuralRevision
	baseRev := baseVM.Revision

	// Emit 10 rapid scanning ticks.
	for i := 1; i <= 10; i++ {
		emitStatus(uint64(i), model.IndexStatus{
			SourceID: "src-1",
			State:    model.SourceStateScanning,
			Stage:    model.IndexStageScanning,
			Mode:     model.SourceModeNTFSAccelerated,
			Counts:   model.IndexCounts{Scanned: int64(i * 1000)},
		})
	}
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return s.IndexingActive && s.IndexingStage == model.IndexStageScanning && s.IndexingScannedCount == 10000
	})
	if s := core.Snapshot(); s.StructuralRevision != baseStructRev || s.Revision <= baseRev {
		t.Fatalf("scanning telemetry must NOT bump StructuralRevision (base=%d got=%d, rev %d->%d)",
			baseStructRev, s.StructuralRevision, baseRev, s.Revision)
	}

	// Transition to committing stage -> IndexingStage=="committing" and summary reflects committing without structural bump.
	emitStatus(11, model.IndexStatus{
		SourceID: "src-1",
		State:    model.SourceStateScanning,
		Stage:    model.IndexStageCommitting,
		Mode:     model.SourceModeNTFSAccelerated,
		Counts:   model.IndexCounts{Scanned: 10000},
	})
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return s.IndexingActive && s.IndexingStage == model.IndexStageCommitting && strings.Contains(s.IndexingSummaryText, "10000")
	})
	if s := core.Snapshot(); s.StructuralRevision != baseStructRev {
		t.Fatalf("committing stage must NOT bump StructuralRevision (base=%d got=%d)", baseStructRev, s.StructuralRevision)
	}

	// Emit Ready + live content extraction progress ticks -> ContentIndexingActive transitions cleanly without structural bump!
	emitStatus(12, model.IndexStatus{
		SourceID: "src-1",
		State:    model.SourceStateReady,
		Stage:    model.IndexStageExtracting,
		Mode:     model.SourceModeNTFSAccelerated,
		Counts:   model.IndexCounts{Scanned: 10000, Indexed: 10000, Extracted: 12, PendingExtract: 38},
	})
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return !s.IndexingActive && s.IndexingStage == model.IndexStageReady &&
			s.ContentIndexingActive && s.ContentIndexingStage == model.IndexStageExtracting && s.ContentExtractedCount == 12 && s.ContentPendingCount == 38 &&
			strings.Contains(s.ContentProgressText, "12") && strings.Contains(s.ContentProgressText, "38")
	})
	if s := core.Snapshot(); s.StructuralRevision != baseStructRev {
		t.Fatalf("content extraction telemetry must NOT bump StructuralRevision (base=%d got=%d)", baseStructRev, s.StructuralRevision)
	}

	// The last extraction has completed but the new snapshot is still being written.
	emitStatus(13, model.IndexStatus{
		SourceID: "src-1", State: model.SourceStateReady, Stage: model.IndexStageCommitting,
		Counts: model.IndexCounts{Scanned: 10000, Indexed: 10000, Extracted: 50},
	})
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return s.ContentIndexingActive && s.ContentIndexingStage == model.IndexStageCommitting && !s.IndexingActive && s.ContentPendingCount == 0 &&
			s.ContentExtractedCount == 50 && strings.Contains(s.ContentProgressText, "50")
	})

	// Finish content extraction -> ContentIndexingActive=false, ContentProgressText shows ready count.
	emitStatus(14, model.IndexStatus{
		SourceID: "src-1",
		State:    model.SourceStateReady,
		Stage:    model.IndexStageReady,
		Mode:     model.SourceModeNTFSAccelerated,
		Counts:   model.IndexCounts{Scanned: 10000, Indexed: 10000, Extracted: 50, PendingExtract: 0},
	})
	waitUntil(t, 2*time.Second, func() bool {
		s := core.Snapshot()
		return !s.ContentIndexingActive && s.ContentIndexingStage == model.IndexStageReady && s.ContentExtractedCount == 50 && s.ContentPendingCount == 0 &&
			strings.Contains(s.ContentProgressText, "50")
	})
	if s := core.Snapshot(); s.StructuralRevision != baseStructRev {
		t.Fatalf("content ready transition must NOT bump StructuralRevision (base=%d got=%d)", baseStructRev, s.StructuralRevision)
	}

	// Real structural action MUST increment StructuralRevision!
	_ = core.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeApps})
	if s := core.Snapshot(); s.StructuralRevision <= baseStructRev {
		t.Fatalf("expected ActionSetScope to increment StructuralRevision (base=%d got=%d)", baseStructRev, s.StructuralRevision)
	}
}

func TestRefreshProvisionalContentOnceWhileVisible(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		eng := newMockEngine()
		eng.sources[0].ContentPolicy.Enabled = true
		eng.statuses[0].Stage = model.IndexStageCommitting
		var requests atomic.Int32
		eng.searchFn = func(_ context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
			b := &model.SearchBatch{QuerySequence: p.QuerySequence, Completion: model.CompletionComplete}
			if p.Scope == model.ScopeContent {
				if requests.Add(1) == 1 {
					b.Coverage = model.Coverage{State: model.CoverageBuilding, Building: true}
				} else {
					b.Coverage = model.Coverage{Complete: true, State: model.CoverageComplete}
					b.Items = []model.SearchItem{{ResultID: "published", DisplayName: "published.txt"}}
				}
			}
			return b, nil
		}
		c := newTestCore(t, newMockDesktop(), eng)
		waitUntil(t, 2*time.Second, func() bool {
			eng.mu.Lock()
			defer eng.mu.Unlock()
			return eng.onEventFn != nil && c.Snapshot().ContentConfigured && c.Snapshot().ContentIndexingActive
		})
		for _, a := range []Action{{Type: ActionOpenSearch}, {Type: ActionSetScope, Scope: model.ScopeContent}, {Type: ActionSetQuery, Query: "publicationmarker"}} {
			if err := c.DispatchSync(a); err != nil {
				t.Fatal(err)
			}
		}
		waitUntil(t, 2*time.Second, func() bool { return c.Snapshot().Coverage.Building })
		if hidden {
			if err := c.DispatchSync(Action{Type: ActionPanelHidden}); err != nil {
				t.Fatal(err)
			}
		}
		before := c.Snapshot().QuerySequence
		eng.mu.Lock()
		eng.statuses[0].Stage = model.IndexStageReady
		msg, _ := json.Marshal(eng.statuses[0])
		cb := eng.onEventFn
		eng.mu.Unlock()
		cb(protocol.Frame{Seq: 2, Event: protocol.EventIndexStatus, Payload: msg})
		cb(protocol.Frame{Seq: 3, Event: protocol.EventIndexStatus, Payload: msg})
		waitUntil(t, 2*time.Second, func() bool {
			s := c.Snapshot()
			return !s.ContentIndexingActive && (hidden || len(s.ContentResults) == 1)
		})
		want := int32(2)
		if hidden {
			want = 1
		}
		if requests.Load() != want || c.Snapshot().QuerySequence != before+uint64(want-1) {
			t.Fatalf("hidden=%t: queries=%d sequence=%d, initial=%d", hidden, requests.Load(), c.Snapshot().QuerySequence, before)
		}
	}
}

func TestIndexingNTFSSnapshotRecovery(t *testing.T) {
	for _, locale := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		c := &Core{}
		c.vm.ActiveLocale = locale
		c.vm.IndexStatuses = []model.IndexStatus{{SourceID: "F:", State: model.SourceStateCatchingUp, Mode: model.SourceModeNTFSAccelerated, Counts: model.IndexCounts{Indexed: 89123}}}
		c.refreshIndexingProgressLocked()
		before := c.vm.IndexingSummaryText
		if !c.vm.IndexingActive || !strings.Contains(before, "F:") || strings.Contains(before, "scan.progress.") {
			t.Fatalf("catch-up %s: %s", locale, before)
		}
		st := &c.vm.IndexStatuses[0]
		st.State, st.Counts.Scanned = model.SourceStateRebuilding, 456
		st.Stage = model.IndexStageExtracting
		c.refreshIndexingProgressLocked()
		restoring := c.vm.IndexingSummaryText
		if !c.vm.IndexingActive || !c.vm.ContentIndexingActive || c.vm.IndexingScannedCount != 456 || !strings.Contains(restoring, "456") || strings.Contains(restoring, "89123") || restoring == before {
			t.Fatalf("repair %s: %s", locale, restoring)
		}
		st.State, st.Stage, st.Counts.Indexed = model.SourceStateReady, model.IndexStageReady, 89234
		c.refreshIndexingProgressLocked()
		if c.vm.IndexingActive || c.vm.ContentIndexingActive || c.vm.IndexingStage != model.IndexStageReady || !strings.Contains(c.vm.IndexingSummaryText, "89234") {
			t.Fatalf("ready %s: %s", locale, c.vm.IndexingSummaryText)
		}
	}
}

func TestLoadingContentDoesNotReportReadyZero(t *testing.T) {
	c := &Core{}
	c.vm.ContentConfigured = true
	c.vm.ActiveLocale = model.LangZhCN
	c.vm.IndexStatuses = []model.IndexStatus{{SourceID: "one", State: model.SourceStateReady, Stage: model.IndexStageLoadingContent, Counts: model.IndexCounts{Indexed: 123}}}
	c.refreshIndexingProgressLocked()
	if !c.vm.ContentIndexingActive || c.vm.IndexingScannedCount != 123 || strings.Contains(c.vm.ContentProgressText, "0") {
		t.Fatalf("loading: %+v", c.vm.ContentProgressText)
	}
	c.vm.IndexStatuses[0].Stage = model.IndexStageReady
	c.refreshIndexingProgressLocked()
	if c.vm.ContentIndexingActive || !strings.Contains(c.vm.ContentProgressText, "0") {
		t.Fatalf("empty content: %+v", c.vm.ContentProgressText)
	}
}

func TestContentFirstPageAndPartialPreview(t *testing.T) {
	for _, partial := range []bool{false, true} {
		eng := newMockEngine()
		eng.sources[0].ContentPolicy.Enabled = true
		resume := make(chan struct{})
		var calls atomic.Int32
		eng.searchFn = func(ctx context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
			b := &model.SearchBatch{Completion: model.CompletionComplete, QuerySequence: p.QuerySequence}
			if p.Scope != model.ScopeContent {
				return b, nil
			}
			n := calls.Add(1)
			if n == 1 {
				if p.Limit != contentFirstPage {
					t.Errorf("first limit=%d", p.Limit)
				}
				if partial {
					b.Completion = model.CompletionPartial
				} else {
					b.NextCursor = "more"
				}
			} else {
				if n != 2 || p.Limit != defaultPageSize || p.DeadlineMS <= 0 || (partial && p.Cursor != "") || (!partial && p.Cursor != "more") {
					t.Errorf("unexpected continuation %d: %+v", n, p)
				}
				select {
				case <-resume:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			for i := 0; i < p.Limit; i++ {
				id := i
				if p.Cursor != "" {
					id += contentFirstPage
				}
				b.Items = append(b.Items, model.SearchItem{ResultID: string(rune('A' + id))})
			}
			return b, nil
		}
		c := newTestCore(t, newMockDesktop(), eng)
		waitUntil(t, 2*time.Second, func() bool { return c.Snapshot().ContentConfigured })
		for _, a := range []Action{{Type: ActionOpenSearch}, {Type: ActionSetScope, Scope: model.ScopeContent}, {Type: ActionSetQuery, Query: "preview"}} {
			if err := c.DispatchSync(a); err != nil {
				t.Fatal(err)
			}
		}
		waitUntil(t, 2*time.Second, func() bool { return len(c.Snapshot().ContentResults) == contentFirstPage })
		s := c.Snapshot()
		if s.HasMore == partial || s.LoadingContent != partial {
			t.Errorf("partial=%t more=%t loading=%t", partial, s.HasMore, s.LoadingContent)
		}
		want := defaultPageSize
		if !partial {
			want += contentFirstPage
			if err := c.DispatchSync(Action{Type: ActionLoadMore}); err != nil {
				t.Fatal(err)
			}
		}
		close(resume)
		waitUntil(t, 2*time.Second, func() bool { s := c.Snapshot(); return !s.LoadingContent && len(s.ContentResults) == want })
		if calls.Load() != 2 {
			t.Fatal(calls.Load())
		}
	}
}

func TestNTFSConsentOnFirstVisiblePanel(t *testing.T) {
	for _, mode := range []string{"decline", "accept", "available", "hide"} {
		t.Run(mode, func(t *testing.T) {
			desk := newMockDesktop()
			var probes atomic.Int32
			tmp := t.TempDir()
			paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: tmp})
			if err != nil {
				t.Fatal(err)
			}
			c, err := New(CoreOptions{Desktop: desk, Paths: paths, StartHidden: true, NeedsNTFSConsent: func(context.Context) bool { probes.Add(1); return mode != "available" }})
			if err != nil {
				t.Fatal(err)
			}
			c.Start(t.Context())
			defer c.Close()
			send := func(a ActionType) {
				t.Helper()
				if err := c.DispatchSync(Action{Type: a}); err != nil {
					t.Fatal(err)
				}
			}
			send(ActionConfirmNTFS)
			if probes.Load() != 0 || desk.ntfsElevatedHits.Load() != 0 {
				t.Fatal("prompt before a visible panel")
			}
			send(ActionPanelShown)
			send(ActionPanelShown)
			waitUntil(t, 2*time.Second, func() bool {
				return probes.Load() == 1 && (mode == "available" || c.Snapshot().Modal == ModalNTFSConsent)
			})
			if (c.Snapshot().Modal == ModalNTFSConsent) != (mode != "available") || desk.ntfsElevatedHits.Load() != 0 {
				t.Fatal("bad initial prompt")
			}
			want := int32(0)
			switch mode {
			case "accept":
				send(ActionConfirmNTFS)
				want = 1
			case "decline":
				send(ActionCloseModal)
			case "hide":
				send(ActionPanelHidden)
			}
			send(ActionConfirmNTFS)
			send(ActionPanelHidden)
			send(ActionPanelShown)
			waitUntil(t, 2*time.Second, func() bool { return desk.ntfsElevatedHits.Load() == want })
			if probes.Load() != 1 || c.Snapshot().Modal != ModalNone || desk.ntfsElevatedHits.Load() != want {
				t.Fatal("repeat prompt or unexpected elevation")
			}
		})
	}
}

func TestLowPresetReleasesWorkersAndKeepsLauncher(t *testing.T) {
	eng := newMockEngine()
	desk := newMockDesktop()
	c := newTestCore(t, desk, eng)
	if err := c.DispatchSync(Action{Type: ActionSetPerformanceMode, PerformanceMode: model.PerformanceLow}); err != nil {
		t.Fatal(err)
	}
	snap := c.Snapshot()
	if snap.LowMemory.DestroyWindowOnHide || !snap.Config.ReduceEffects() || snap.LowMemory.IdleSeconds != 3 {
		t.Fatalf("unexpected low preset %+v", snap.LowMemory)
	}
	_ = c.DispatchSync(Action{Type: ActionPanelHidden})
	waitUntil(t, 5*time.Second, func() bool { return eng.idleCalls.Load() > 0 })
	if !eng.idleTrim.Load() || !eng.idleUnload.Load() {
		t.Fatal("missing unload request")
	}
	_ = c.DispatchSync(Action{Type: ActionOpenSearch})
	next := c.Snapshot()
	if !next.PanelVisible || next.Surface != model.SurfaceSearch || len(next.CatalogApps) != len(snap.CatalogApps) || next.SearchHotkey.DisplayString() != snap.SearchHotkey.DisplayString() {
		t.Fatal("launcher or shortcut lost on reopen")
	}
}

func TestFileConstraintsInCombinedSearch(t *testing.T) {
	c := newTestCore(t, newMockDesktop(), nil)
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionOpenSearch})
	do(Action{Type: ActionSetQuery, Query: "notepad ext:pdf"})
	if len(c.Snapshot().AppResults) != 0 {
		t.Fatal("apps violated file extension filter")
	}
	do(Action{Type: ActionSetScope, Scope: model.ScopeApps})
	do(Action{Type: ActionClearIncompatibleFilter})
	if vm := c.Snapshot(); vm.RawQuery != "notepad" || len(vm.ScopeIncompatible) != 0 {
		t.Fatalf("did not clear filter %q", vm.RawQuery)
	}
}
