package mygoui

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// HostHooks connects the MyGo native view to outer frameless window/dialog/backdrop/tray hooks
// provided by cmd/deziromenu (or headless ui.Tester in unit tests).
type HostHooks struct {
	OnCompactChanged         func(bool)
	OnHidePanel              func()
	OnShowPanel              func()
	OnMinimize               func()
	OnQuit                   func()
	OnMaterialChanged        func(material model.ThemeMaterial, clearBackdrop bool)
	OnOpacityChanged         func(float64)
	OnSurfaceChanged         func(model.SurfaceMode)
	OnLanguageChanged        func(model.Language)
	OnPinChanged             func(bool)
	OnTaskbarResidentChanged func(bool)
	OnTaskbarPositionChanged func(string)
	PickDirectory            func(title string) (string, bool)
	PickFile                 func(title string) (string, bool)
	SaveFile                 func(title, defaultName string) (string, bool)
	OnDialogActive           func(active bool)
}

// Leaf telemetry signal structs (v0.1.6 REG-037): live scan/content/search/toast numeric ticks update ONLY
// these tiny leaf signals without ever calling l.vm.Set() or tearing down open dropdowns/context menus!
type scanStatusState struct {
	Active       bool
	Stage        string
	SourceLabel  string
	ScannedCount int64
	Mode         model.SourceMode
	SummaryText  string
}

type contentStatusState struct {
	Stage        string
	Active       bool
	Extracted    int64
	Pending      int64
	ProgressText string
}

type searchStatusState struct {
	Searching    bool
	IsEmptyInput bool
	ElapsedMs    int64
	TotalShown   int64
}

type toastState struct {
	Seq      uint64
	Severity string
	Message  string
}

// LauncherUI owns all MyGo reactive UI state and renders DeziroMenu using DeziroUI native controls and patterns.
// It ONLY talks to appcore.Core (ViewModel snapshots + Action dispatch) and desktop.DesktopPort.
type LauncherUI struct {
	extensionDraft *extensionDraft
	libraryDraft   *libraryDraft
	libraryList    *libraryDraft
	fileDrag       atomic.Bool
	core           *appcore.Core
	hooks          HostHooks
	textures       *TextureCache

	// Cached DeziroMenu squircle logo bitmap
	logoBitmap *ui.Bitmap

	// MyGo reactive signals (written ONLY on the UI thread)
	vm                          *ui.Signal[*appcore.ViewModel]
	previewSig                  *ui.Signal[*appcore.PreviewPanel]
	pendingView                 atomic.Pointer[appcore.ViewModel]
	shellKey                    *ui.Signal[string] // structural key: ONLY changes on view/theme/locale/material changes (prevents Settings ScrollView reset!)
	queryText                   *ui.Signal[string]
	lpFilterText                *ui.Signal[string]
	focusSearch                 *ui.Signal[bool]
	focusLP                     *ui.Signal[bool]
	syntaxOpen, syntaxDismissed *ui.Signal[bool]
	systemDark                  *ui.Signal[bool]
	iconRev                     *ui.Signal[uint64]
	settingsTab                 *ui.Signal[string]
	winWidth                    *ui.Signal[int]
	winHeight                   *ui.Signal[int]

	// Leaf telemetry signals (v0.1.6 REG-037: NEVER trigger structural ViewModel / shell rebuilds!)
	scanStatusSig    *ui.Signal[scanStatusState]
	contentStatusSig *ui.Signal[contentStatusState]
	searchStatusSig  *ui.Signal[searchStatusState]
	sourceStatusSig  *ui.Signal[*map[string]model.IndexStatus]
	toastSig         *ui.Signal[toastState]
	vmStructuralSets atomic.Uint64

	// Launchpad multi-select batch hide, drag-drop folders & unified filter state
	lpMultiSelect     *ui.Signal[bool]
	lpCursor          *ui.Signal[string]
	searchBrowsing    bool
	lpSelectedIDs     *ui.Signal[*map[string]bool]
	lpFilterModeSig   *ui.Signal[string]
	lpHoverDropKey    *ui.Signal[string]
	folderRenameInput *ui.Signal[string]
	folderRenaming    *ui.Signal[bool]
	folderRenameID    string
	syncingLPFilter   bool

	// Search hover action bar & keyboard scroll tracking (v0.1.5 REG-034)
	hoveredResultID       *ui.Signal[string]
	filtersExpanded       *ui.Signal[bool]
	shortcutsKey          *ui.Signal[string]
	searchBookmark        *searchBookmark
	resultKeys            []any
	firstResult           *model.SearchItem
	lastQueryScope        model.SearchScope
	lastSelectedResultID  string
	keyboardScrollPending atomic.Bool

	// Debounced slider persistence timers (prevents UI freeze & disk SaveConfig spam during continuous drag!)
	sliderClosing    bool
	sliderCommits    sync.WaitGroup
	sliderTimersMu   sync.Mutex
	sliderTimers     map[string]*sliderDelay
	sliderGuardUntil map[string]time.Time
	contentGuardEnd  time.Time

	// Hidden Apps Manager modal state
	hiddenFilterText  *ui.Signal[string]
	hiddenOriginFilt  *ui.Signal[string]
	hiddenSelectedIDs *ui.Signal[*map[string]bool]

	// Set-Alias modal state
	aliasModalOpen  *ui.Signal[bool]
	aliasModalAppID *ui.Signal[string]
	aliasModalName  *ui.Signal[string]
	aliasModalInput *ui.Signal[string]

	// Persistent Settings control signals (NEVER recreated on ViewModel updates -> ZERO ScrollView jump!)
	settingText           settingBindings[string]
	settingFlags          settingBindings[bool]
	settingNumbers        settingBindings[float64]
	setMatSig             *ui.Signal[string]
	setSchemeSig          *ui.Signal[string]
	setLangSig            *ui.Signal[string]
	setFontFamilySig      *ui.Signal[string]
	backdropAvailable     *ui.Signal[bool]
	squareCorners         *ui.Signal[bool]
	setOpacityPctSig      *ui.Signal[float64] // 0..100 integer percent for smooth 0%-100% slider
	setIconSizeSig        *ui.Signal[float64] // 28..64 continuous px slider (220ms trailing debounce -> ZERO freeze!)
	setLabelMaxCharsSig   *ui.Signal[float64] // 6..28 continuous Launchpad label length slider
	setFontSizeSig        *ui.Signal[float64]
	setTabSwitchSig       *ui.Signal[bool]
	setPasteSig           *ui.Signal[bool]
	setCompactSig         *ui.Signal[bool]
	actionTarget          string
	actionIndex           *ui.Signal[int]
	setLowPerformanceSig  *ui.Signal[bool]
	setAutostartSig       *ui.Signal[bool]
	setTaskbarResidentSig *ui.Signal[bool]
	setTaskbarPosSig      *ui.Signal[string]
	setSearchTrigSig      *ui.Signal[string]
	setSearchMsSig        *ui.Signal[float64]
	setFloatEnabledSig    *ui.Signal[bool]
	setFloatTrigSig       *ui.Signal[string]
	setFloatMsSig         *ui.Signal[float64]
	setLPTrigSig          *ui.Signal[string]
	setLPMsSig            *ui.Signal[float64]
	setStopServiceSig     *ui.Signal[bool]
	setIndexModeSig       *ui.Signal[string]
	setContentEnabledSig  *ui.Signal[bool]
	setContentFmtSigs     map[string]*ui.Signal[bool]
	setHistEnabledSig     *ui.Signal[bool]
	setIncogSig           *ui.Signal[bool]
	setPreviewChannelSig  *ui.Signal[bool]
	setAutoUpdateSig      *ui.Signal[bool]
	setIdleSeconds        *ui.Signal[string]
	setPerformanceMode    *ui.Signal[string]
	setLMUnloadSig        *ui.Signal[bool]
	setLMDestroySig       *ui.Signal[bool]
	setLMTrimWSSig        *ui.Signal[bool]
	setLMTrimEngSig       *ui.Signal[bool]
	setLMSoftRenderSig    *ui.Signal[bool]

	// Shared context menu open signals for Search rows & Launchpad tiles (deziro-ui AttachContextMenu)
	menuSignalsMu sync.Mutex
	menuSignals   map[string]*ui.Signal[bool]

	// Local UI interaction state (Spec §11.3)
	searchInput     *ui.TextInputElement
	lpInput         *ui.TextInputElement
	listState       *patterns.VirtualListState
	composing       atomic.Bool
	visible         atomic.Bool
	destroyedWindow atomic.Bool
	dialogDepth     atomic.Int32

	// Modal & Settings form signals
	appFormName     *ui.Signal[string]
	appFormAlias    *ui.Signal[string]
	appFormKind     *ui.Signal[string]
	appFormPath     *ui.Signal[string]
	appFormArgs     *ui.Signal[string]
	appFormCWD      *ui.Signal[string]
	appFormTerminal *ui.Signal[bool]
	appFormConsole  *ui.Signal[string]
	appFormCategory *ui.Signal[string]
	appFormPinned   *ui.Signal[bool]
	appFormEditID   *ui.Signal[string]
	appFormAdvOpen  *ui.Signal[bool]

	catNewName                 *ui.Signal[string]
	resetRankingChk            *ui.Signal[bool]
	onboardingRoots            *ui.Signal[*[]string]
	onboardingCRoots           *ui.Signal[*[]string]
	onboardingFmts             *ui.Signal[*[]string]
	lastAppliedMaterial        model.ThemeMaterial
	lastAppliedOpacity         float64
	lastClearBackdrop          bool
	lastAppliedSurface         model.SurfaceMode
	lastAppliedLocale          model.Language
	lastAppliedPinned          bool
	lastAppliedTaskbarResident bool
	lastAppliedTaskbarPosition string
	lastIconsReadySeq          uint64
	overlayMaterial            MaterialSpec
	lastThemeKey               string

	// Subscription & icon loading state
	mu                        sync.Mutex
	uiCtx                     *ui.Context
	lastRev                   uint64
	lastStructuralRev         uint64
	vmInitialized             bool
	lastHideSeq               uint64
	unsub                     func()
	iconCtx                   context.Context
	iconCancel                context.CancelFunc
	iconSlots                 chan struct{}
	prefetchSlot              chan struct{}
	visibleRequests           map[string]bool
	iconRefreshPending        atomic.Bool
	failedIcons               map[string]time.Time
	loadingIcons              map[string]context.Context
	searchEdit, launchpadEdit uint64
	syncingQuery              bool
	syncingLP                 bool
}

func textureBudget(vm appcore.ViewModel) int64 {
	if vm.Config.PerformanceMode == model.PerformanceLow {
		return 3 << 20
	}
	return DefaultTextureCacheMaxBytes
}

// NewLauncherUI creates a LauncherUI bound to an existing AppCore instance.
func NewLauncherUI(core *appcore.Core, hooks HostHooks) *LauncherUI {
	initial := core.Snapshot()
	defaultRoots := []string{}
	emptyCRoots := make([]string, 0)
	defaultFmts := []string{"text", "html", "pdf", "ooxml"}

	var logoBmp *ui.Bitmap
	if bmp, err := ui.DecodeBitmapScaled(AppIconPNG(), 64); err == nil {
		logoBmp = bmp
	}

	budget := textureBudget(initial)
	emptySourceStatuses := indexStatusMap(initial.IndexStatuses)

	emptySel1 := make(map[string]bool)
	emptySel2 := make(map[string]bool)

	fmtSigs := make(map[string]*ui.Signal[bool], len(defaultFmts))
	activeFmts := defaultContentFormatsForSources(initial.Sources)
	for _, f := range defaultFmts {
		fmtSigs[f] = ui.NewSignal(slices.Contains(activeFmts, f))
	}

	opacity := initial.Opacity
	if opacity < 0 {
		opacity = 0
	}
	if opacity > 1.0 {
		opacity = 1.0
	}
	opacityPct := math.Round(opacity * 100)
	iconSz := initial.LaunchpadIconSize
	if iconSz <= 0 {
		iconSz = 40
	}
	labelMaxChars := initial.LaunchpadLabelMaxChars
	if labelMaxChars < 6 || labelMaxChars > 28 {
		labelMaxChars = 12
	}
	searchTrig := initial.SearchHotkey.Trigger
	if searchTrig == "" {
		searchTrig = model.HotkeyTriggerDoubleTap
	}
	searchMs := initial.SearchHotkey.ThresholdMs
	if searchMs <= 0 {
		searchMs = 350
	}
	lpTrig := initial.LaunchpadHotkey.Trigger
	if lpTrig == "" {
		lpTrig = model.HotkeyTriggerDoubleTap
	}
	lpMs := initial.LaunchpadHotkey.ThresholdMs
	if lpMs <= 0 {
		lpMs = 350
	}
	floating := initial.Config.Startup.FloatingHotkey
	if floating.Trigger == "" {
		floating = model.DefaultFloatingHotkey()
	}
	if floating.ThresholdMs <= 0 {
		floating.ThresholdMs = 350
	}
	idxMode := initial.Config.Indexing.DefaultMode
	if idxMode == "" {
		idxMode = model.SourceModeAuto
	}

	l := &LauncherUI{
		core:         core,
		hooks:        hooks,
		textures:     NewTextureCache(budget),
		logoBitmap:   logoBmp,
		vm:           ui.NewSignal(&initial),
		previewSig:   ui.NewSignal(initial.Preview),
		shellKey:     ui.NewSignal(""),
		queryText:    ui.NewSignal(initial.RawQuery),
		lpFilterText: ui.NewSignal(initial.Launchpad.FilterQuery),
		focusSearch:  ui.NewSignal(true),
		focusLP:      ui.NewSignal(false),
		syntaxOpen:   ui.NewSignal(false), syntaxDismissed: ui.NewSignal(false),
		systemDark:          ui.NewSignal(false),
		iconRev:             ui.NewSignal(uint64(0)),
		settingsTab:         ui.NewSignal("appearance"),
		winWidth:            ui.NewSignal(920),
		winHeight:           ui.NewSignal(640),
		scanStatusSig:       ui.NewSignal(scanStatusFromVM(initial)),
		contentStatusSig:    ui.NewSignal(contentStatusFromVM(initial)),
		searchStatusSig:     ui.NewSignal(searchStatusFromVM(initial)),
		sourceStatusSig:     ui.NewSignal(&emptySourceStatuses),
		toastSig:            ui.NewSignal(toastFromVM(initial)),
		lpCursor:            ui.NewSignal(""),
		lpMultiSelect:       ui.NewSignal(false),
		lpSelectedIDs:       ui.NewSignal(&emptySel1),
		lpFilterModeSig:     ui.NewSignal("all"),
		lpHoverDropKey:      ui.NewSignal(""),
		folderRenameInput:   ui.NewSignal(""),
		folderRenaming:      ui.NewSignal(false),
		hoveredResultID:     ui.NewSignal(""),
		filtersExpanded:     ui.NewSignal(false),
		shortcutsKey:        ui.NewSignal(actionShortcutsKey(initial.ActionShortcuts)),
		sliderTimers:        make(map[string]*sliderDelay),
		sliderGuardUntil:    make(map[string]time.Time),
		hiddenFilterText:    ui.NewSignal(""),
		hiddenOriginFilt:    ui.NewSignal(""),
		hiddenSelectedIDs:   ui.NewSignal(&emptySel2),
		aliasModalOpen:      ui.NewSignal(false),
		aliasModalAppID:     ui.NewSignal(""),
		aliasModalName:      ui.NewSignal(""),
		aliasModalInput:     ui.NewSignal(""),
		setMatSig:           ui.NewSignal(string(ResolveMaterial(initial.Material))),
		setSchemeSig:        ui.NewSignal(string(initial.ColorScheme)),
		setLangSig:          ui.NewSignal(string(initial.Language)),
		setFontFamilySig:    ui.NewSignal(initial.FontFamily),
		setOpacityPctSig:    ui.NewSignal(opacityPct),
		backdropAvailable:   ui.NewSignal(false),
		squareCorners:       ui.NewSignal(false),
		setIconSizeSig:      ui.NewSignal(float64(iconSz)),
		setLabelMaxCharsSig: ui.NewSignal(float64(labelMaxChars)),
		setFontSizeSig:      ui.NewSignal(float64(initial.Config.Appearance.FontSize)),
		setPasteSig:         ui.NewSignal(initial.Config.Startup.AllowPaste),
		setCompactSig:       ui.NewSignal(initial.Config.Appearance.CompactSearch), actionIndex: ui.NewSignal(0),
		setTabSwitchSig:       ui.NewSignal(!initial.Config.Appearance.TabFocusNavigation),
		setLowPerformanceSig:  ui.NewSignal(initial.Config.Appearance.LowPerformance),
		setAutostartSig:       ui.NewSignal(initial.AutostartEnabled),
		setTaskbarResidentSig: ui.NewSignal(initial.TaskbarResident),
		setTaskbarPosSig:      ui.NewSignal(model.NormalizeTaskbarPosition(initial.TaskbarPosition)),
		setSearchTrigSig:      ui.NewSignal(string(searchTrig)),
		setSearchMsSig:        ui.NewSignal(float64(searchMs)),
		setFloatEnabledSig:    ui.NewSignal(!initial.Config.Startup.DisableFloatingHotkey),
		setFloatTrigSig:       ui.NewSignal(string(floating.Trigger)),
		setFloatMsSig:         ui.NewSignal(float64(floating.ThresholdMs)),
		setLPTrigSig:          ui.NewSignal(string(lpTrig)),
		setLPMsSig:            ui.NewSignal(float64(lpMs)),
		setStopServiceSig:     ui.NewSignal(initial.Config.Indexing.StopPrivilegedServiceOnExit),
		setIndexModeSig:       ui.NewSignal(string(idxMode)),
		setContentEnabledSig:  ui.NewSignal(initial.ContentConfigured),
		setContentFmtSigs:     fmtSigs,
		setHistEnabledSig:     ui.NewSignal(initial.Config.History.Enabled),
		setIncogSig:           ui.NewSignal(initial.Incognito),
		setPreviewChannelSig:  ui.NewSignal(initial.AutoUpdate.Channel == "preview"),
		setAutoUpdateSig:      ui.NewSignal(initial.AutoUpdate.Enabled),
		setIdleSeconds:        ui.NewSignal(fmt.Sprint(initial.Config.LowMemory.IdleDelaySeconds())),
		setPerformanceMode:    ui.NewSignal(string(initial.Config.PerformanceMode)),
		setLMUnloadSig:        ui.NewSignal(initial.Config.LowMemory.UnloadWorkersOnHide),
		setLMDestroySig:       ui.NewSignal(initial.Config.LowMemory.DestroyWindowOnHide),
		setLMTrimWSSig:        ui.NewSignal(initial.Config.LowMemory.TrimWorkingSetOnHide),
		setLMTrimEngSig:       ui.NewSignal(initial.Config.LowMemory.TrimEngineMemoryOnHide),
		setLMSoftRenderSig:    ui.NewSignal(initial.Config.LowMemory.SoftwareRendering),
		menuSignals:           make(map[string]*ui.Signal[bool]),
		listState:             &patterns.VirtualListState{},
		appFormName:           ui.NewSignal(""),
		appFormAlias:          ui.NewSignal(""),
		appFormKind:           ui.NewSignal(string(model.LaunchTargetExecutable)),
		appFormPath:           ui.NewSignal(""),
		appFormArgs:           ui.NewSignal(""),
		appFormCWD:            ui.NewSignal(""),
		appFormTerminal:       ui.NewSignal(false),
		appFormConsole:        ui.NewSignal("auto"),
		appFormCategory:       ui.NewSignal(""),
		appFormPinned:         ui.NewSignal(false),
		appFormEditID:         ui.NewSignal(""),
		appFormAdvOpen:        ui.NewSignal(false),
		catNewName:            ui.NewSignal(""),
		resetRankingChk:       ui.NewSignal(false),
		onboardingRoots:       ui.NewSignal(&defaultRoots),
		onboardingCRoots:      ui.NewSignal(&emptyCRoots),
		onboardingFmts:        ui.NewSignal(&defaultFmts),
		loadingIcons:          make(map[string]context.Context),
		failedIcons:           make(map[string]time.Time),
		iconSlots:             make(chan struct{}, 3),
		prefetchSlot:          make(chan struct{}, 1), visibleRequests: make(map[string]bool),
	}
	l.iconCtx, l.iconCancel = context.WithCancel(context.Background())
	l.visible.Store(true)
	return l
}

// ResetWindowBinding safely detaches from the dying MyGo window in Low-Memory DestroyWindowOnHide mode (#168):
// unsubscribes AppCore snapshots and blocks off-thread signal writes until Render() mounts the new window!
func (l *LauncherUI) ResetWindowBinding() {
	l.destroyedWindow.Store(true)
	l.pendingView.Store(nil)
	l.mu.Lock()
	unsub := l.unsub
	l.unsub = nil
	l.uiCtx = nil
	l.lastThemeKey = ""
	l.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	*l.listState = patterns.VirtualListState{}
	l.searchBookmark, l.firstResult, l.resultKeys = nil, nil, nil
	l.searchInput = nil
	l.lpInput = nil
	l.menuSignalsMu.Lock()
	l.menuSignals = make(map[string]*ui.Signal[bool])
	l.menuSignalsMu.Unlock()
}

// contextMenuSignal returns a stable *ui.Signal[bool] keyed by item/tile ID for AttachContextMenu.
func (l *LauncherUI) contextMenuSignal(key string) *ui.Signal[bool] {
	l.menuSignalsMu.Lock()
	defer l.menuSignalsMu.Unlock()
	if sig, ok := l.menuSignals[key]; ok {
		return sig
	}
	sig := ui.NewSignal(false)
	l.menuSignals[key] = sig
	return sig
}

// A virtual row can disappear on scrolling, even if the query is
// unchanged. Keep the lookup used by keyboard shortcuts only as long
// as the row is mounted. The last mount owns an overlapping key.
func (l *LauncherUI) rowMenuSignal(key string) *ui.Signal[bool] {
	sig := ui.NewSignal(false)
	l.menuSignalsMu.Lock()
	l.menuSignals[key] = sig
	l.menuSignalsMu.Unlock()
	ui.OnCleanup(func() {
		l.menuSignalsMu.Lock()
		if l.menuSignals[key] == sig {
			delete(l.menuSignals, key)
		}
		l.menuSignalsMu.Unlock()
	})
	return sig
}

// OpenContextMenuFor programmatically opens the dropdown menu for a given key (used in QA/smoke capture).
func (l *LauncherUI) OpenContextMenuFor(key string) {
	l.postUI(func() {
		sig := l.contextMenuSignal(key)
		sig.Set(true)
	})
}

// CloseAllContextMenus closes any open context/dropdown menu.
func (l *LauncherUI) CloseAllContextMenus() {
	l.postUI(func() {
		l.menuSignalsMu.Lock()
		for _, sig := range l.menuSignals {
			if sig.Peek() {
				sig.Set(false)
			}
		}
		l.menuSignalsMu.Unlock()
	})
}

// HasOpenContextMenu reports whether any in-app context menu popup is currently open.
func (l *LauncherUI) HasOpenContextMenu() bool {
	l.menuSignalsMu.Lock()
	defer l.menuSignalsMu.Unlock()
	for _, sig := range l.menuSignals {
		if sig.Peek() {
			return true
		}
	}
	return false
}

// syncBackdrop changes the native effect only when crossing an opacity
// endpoint or switching material or performance mode. During a gesture the
// live value leads persistence. An older snapshot must not undo the effect.
func (l *LauncherUI) syncBackdrop(snap *appcore.ViewModel) {
	effectiveMat := snap.ResolvedMaterial
	if !effectiveMat.IsValid() {
		effectiveMat = ResolveMaterial(snap.Material)
	}
	clearBackdrop := ClearBackdrop(effectiveMat, l.setOpacityPctSig.Peek()/100, snap.Config.ReduceEffects())
	if effectiveMat != l.lastAppliedMaterial || clearBackdrop != l.lastClearBackdrop {
		l.lastClearBackdrop = clearBackdrop
		l.lastAppliedMaterial = effectiveMat
		if l.hooks.OnMaterialChanged != nil {
			l.hooks.OnMaterialChanged(effectiveMat, clearBackdrop)
		}
	}
}

// SetSquareCorners keeps the frame flush at full screen and when maximized.
func (l *LauncherUI) SetSquareCorners(square bool) { l.squareCorners.Set(square) }

// SetBackdropAvailable reports the native window's actual compositor support.
func (l *LauncherUI) SetBackdropAvailable(available bool) {
	l.backdropAvailable.Set(available)
}

// SetSystemDark updates the detected OS dark-mode preference on the UI thread.
func (l *LauncherUI) SetSystemDark(dark bool) {
	l.postUI(func() {
		l.systemDark.Set(dark)
		if snap := l.vm.Peek(); snap != nil {
			l.updateShellKey(*snap, dark)
		}
	})
}

// SetSettingsTab selects a specific section inside the Settings rail.
func (l *LauncherUI) SetSettingsTab(tab string) {
	if tab == "" {
		return
	}
	l.postUI(func() {
		l.settingsTab.Set(tab)
	})
}

// SetHoveredResultID sets the hovered Search row ResultID (used for QA & live hover screenshot verification).
func (l *LauncherUI) SetHoveredResultID(resultID string) {
	l.postUI(func() {
		l.hoveredResultID.Set(resultID)
	})
}

// ToggleLaunchpadMultiSelect toggles Launchpad multi-select batch hide mode (exposed for QA/smoke capture).
func (l *LauncherUI) ToggleLaunchpadMultiSelect(on bool) {
	l.postUI(func() {
		l.lpMultiSelect.Set(on)
		if !on {
			empty := make(map[string]bool)
			l.lpSelectedIDs.Set(&empty)
		}
	})
}

// NotifyShown updates local visibility and focuses the active tab's input.
// Note: Window.Show() and Window.Focus() MUST already have been called synchronously
// inside the native activation callback (AC-UX-06) before calling this.
func (l *LauncherUI) NotifyShown() {
	l.mu.Lock()
	if l.iconCtx.Err() != nil {
		l.iconCtx, l.iconCancel = context.WithCancel(context.Background())
	}
	wasVisible := l.visible.Swap(true)
	l.mu.Unlock()
	l.core.Dispatch(appcore.Action{Type: appcore.ActionPanelShown})
	l.postUI(func() {
		if !wasVisible {
			l.applySnapshotOnUI(l.core.Snapshot())
			l.iconRev.Set(l.iconRev.Peek() + 1)
		}
		snap := l.vm.Peek()
		if snap.Surface == model.SurfaceLaunchpad {
			l.focusSearch.Set(false)
			l.focusLP.Set(true)
			if l.lpInput != nil {
				l.lpInput.Focus()
			}
		} else {
			l.focusLP.Set(false)
			l.focusSearchAndSelect()
		}
	})
}

// ReleaseHiddenResources frees GPU icon bitmaps and transient UI caches immediately when the panel hides
// (v0.1.6 REG-042 — always runs on hide, even outside explicit Low-Memory Mode!).
func (l *LauncherUI) ReleaseHiddenResources() {
	l.CloseAllContextMenus()
	l.textures.ReleaseAll()
	// NotifyHidden runs on the window thread, before a possible destroy.
	// The hidden subscriber intentionally skips subsequent snapshots, so
	// it cannot release an old preview, form or command argument for us.
	l.pendingView.Store(nil)
	l.searchBookmark, l.firstResult, l.resultKeys = nil, nil, nil
	l.lpCursor.Set("")
	l.searchBrowsing = false
	l.previewSig.Set(nil)
	l.extensionDraft = nil
	l.libraryDraft, l.libraryList = nil, nil
	old := l.vm.Peek()
	releaseRows := old != nil && (old.Scope == model.ScopeContent || len(old.FlatResults) > 50 || old.Config.PerformanceMode == model.PerformanceLow)
	if old == nil || !releaseRows && old.Preview == nil && old.ExtensionSheet == nil && old.LibrarySheet == nil && old.FolderSheet == nil && !old.CommandMode && !old.FileSelectMode {
		return
	}
	cp := *old
	if releaseRows {
		cp.FlatResults, cp.AppResults, cp.FileResults, cp.ContentResults, cp.CommandResults = nil, nil, nil, nil, nil
	}
	cp.Preview, cp.ExtensionSheet, cp.LibrarySheet, cp.FolderSheet = nil, nil, nil, nil
	cp.SelectedFiles, cp.FileSelectMode = nil, false
	switch cp.Modal {
	case appcore.ModalLibrary, appcore.ModalExtensions, appcore.ModalFolderTools, appcore.ModalOpenFiles:
		cp.Modal = appcore.ModalNone
	}
	if cp.CommandMode {
		cp.CommandMode, cp.CommandPage, cp.CommandBusy, cp.IsEmptyInput = false, false, false, true
		cp.RawQuery, cp.SelectedResultID = "", ""
		cp.ParsedQuery = model.QueryAST{}
		cp.CommandResults, cp.FlatResults = nil, nil
		l.syncingQuery = true
		l.queryText.Set("")
		l.syncingQuery = false
	}
	l.vmInitialized = false
	l.vm.Set(&cp)
}

// NotifyHidden updates local visibility, stops transient work, and releases GPU icon textures (Spec §9.3, REG-042).
func (l *LauncherUI) NotifyHidden() {
	if !l.visible.Swap(false) {
		return
	}
	l.cancelIconLoads()
	l.ReleaseHiddenResources()
	l.core.Dispatch(appcore.Action{Type: appcore.ActionPanelHidden})
}

// SetWindowSize updates the tracked viewport dimensions on window resize so Launchpad dynamically grows
// BOTH columns AND rows and recalculates PageSize (v0.1.6 REG-039).
func (l *LauncherUI) SetWindowSize(w, h int) {
	if w < 400 {
		w = 920
	}
	if h < 320 {
		h = 640
	}
	l.postUI(func() {
		changed := false
		if l.winWidth.Peek() != w {
			l.winWidth.Set(w)
			changed = true
		}
		if l.winHeight.Peek() != h {
			l.winHeight.Set(h)
			changed = true
		}
		if changed {
			if snap := l.vm.Peek(); snap != nil && snap.Surface == model.SurfaceLaunchpad {
				cols, rows, _, _ := configuredGridDims(w, h, *snap)
				wantPageSize := cols * rows
				if snap.Launchpad.Columns != cols || snap.Launchpad.Rows != rows || snap.Launchpad.PageSize != wantPageSize {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPageSize, PageSize: wantPageSize, GridColumns: cols, GridRows: rows})
				}
			}
		}
	})
}

// StructuralRebuildCount returns how many times LauncherUI performed a structural ViewModel update
// (used by REG-037 tests to assert numeric telemetry ticks trigger ZERO structural rebuilds).
func (l *LauncherUI) StructuralRebuildCount() uint64 {
	return l.vmStructuralSets.Load()
}

// HasActiveOverlay reports whether a modal, native file picker, context menu, hotkey recorder, window pin, or IME is active
// so click-outside-hide will NOT prematurely dismiss the launcher panel (Spec §2.2).
func (l *LauncherUI) HasActiveOverlay() bool {
	if l.FileDragActive() {
		return true
	}
	if l.dialogDepth.Load() > 0 || l.composing.Load() || l.HasOpenContextMenu() || l.aliasModalOpen.Peek() {
		return true
	}
	snap := l.core.Snapshot()
	if snap.WindowPinned || snap.RecordingHotkeySurface != "" || snap.RecordingShortcutID != "" {
		return true
	}
	if snap.Modal != appcore.ModalNone || snap.Launchpad.OpenFolderID != "" || snap.Preview != nil {
		return true
	}
	if snap.ActiveView != appcore.ViewLauncher {
		return true
	}
	return false
}

// GPUTextureBytes returns the current estimated GPU texture memory used by cached icons.
func (l *LauncherUI) GPUTextureBytes() int64 {
	return l.textures.Bytes()
}

// Close retires timers and hands their last valid values to the reducer before shutdown.
func (l *LauncherUI) Close() {
	l.visible.Store(false)
	l.pendingView.Store(nil)
	l.cancelIconLoads()
	l.sliderTimersMu.Lock()
	l.sliderClosing = true
	pending := l.sliderTimers
	l.sliderTimers = nil
	for _, job := range pending {
		job.timer.Stop()
	}
	l.sliderTimersMu.Unlock()
	l.sliderCommits.Wait()
	for _, job := range pending {
		job.commit()
	}
	if l.core != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = l.core.FlushActions(ctx)
		cancel()
	}
	l.mu.Lock()
	unsub := l.unsub
	l.unsub = nil
	l.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	l.textures.ReleaseAll()
}

type sliderDelay struct {
	timer  *time.Timer
	due    time.Time
	commit func()
}

// A single timer tracks each gesture. While the pointer moves, update the
// deadline and the final value without allocating a new timer per event.
func (l *LauncherUI) debounceSlider(key string, delay time.Duration, fn func()) {
	l.sliderTimersMu.Lock()
	defer l.sliderTimersMu.Unlock()
	if l.sliderClosing {
		return
	}
	due := time.Now().Add(delay)
	l.sliderGuardUntil[key] = due.Add(350 * time.Millisecond)
	if job := l.sliderTimers[key]; job != nil {
		job.due, job.commit = due, fn
		return
	}
	job := &sliderDelay{due: due, commit: fn}
	l.sliderTimers[key] = job
	job.timer = time.AfterFunc(delay, func() {
		l.sliderTimersMu.Lock()
		if l.sliderTimers[key] != job {
			l.sliderTimersMu.Unlock()
			return
		}
		if left := time.Until(job.due); left > 0 {
			job.timer.Reset(left)
			l.sliderTimersMu.Unlock()
			return
		}
		delete(l.sliderTimers, key)
		commit := job.commit
		l.sliderCommits.Add(1)
		defer l.sliderCommits.Done()
		l.sliderTimersMu.Unlock()
		commit()
	})
}

func (l *LauncherUI) cancelSlider(key string) {
	l.sliderTimersMu.Lock()
	defer l.sliderTimersMu.Unlock()
	if job := l.sliderTimers[key]; job != nil {
		job.timer.Stop()
		delete(l.sliderTimers, key)
	}
	delete(l.sliderGuardUntil, key)
}

func (l *LauncherUI) sliderGuarded(key string) bool {
	l.sliderTimersMu.Lock()
	until := l.sliderGuardUntil[key]
	l.sliderTimersMu.Unlock()
	return !until.IsZero() && time.Now().Before(until)
}

// Content returns the MyGo ui.Content for mygo.WindowOptions.Content.
func (l *LauncherUI) Content() *ui.Content {
	return ui.View(l.Render)
}

func (l *LauncherUI) computeShellKey(vm appcore.ViewModel, sysDark bool) string {
	mat := vm.ResolvedMaterial
	if !mat.IsValid() {
		mat = ResolveMaterial(vm.Material)
	}
	dark := ResolveDark(vm.ColorScheme, sysDark)
	fontSize := vm.Config.Appearance.FontSize
	// NOTE: Opacity is intentionally EXCLUDED from shellKey! Opacity repaints live at 60fps via
	// desktop.Options.SurfaceOpacity and CanvasBgForOpacity with ZERO widget remounts!
	// Surface IS included so Search's VirtualList mounts ONCE and NEVER resets scroll on ActionSelectResult!
	return fmt.Sprintf("%s|%s|%s|%v|%s|%s|%s|%d|%v|%v",
		vm.ActiveView, vm.Surface, mat, dark, vm.ActiveLocale,
		vm.Config.Appearance.Density, vm.FontFamily, fontSize, vm.Config.ReduceEffects(), vm.CommandPage)
}

func (l *LauncherUI) updateShellKey(vm appcore.ViewModel, sysDark bool) {
	next := l.computeShellKey(vm, sysDark)
	if l.shellKey.Peek() != next {
		l.shellKey.Set(next)
	}
}

// Render mounts the root DeziroMenu native UI view (called once per window or ui.Tester).
func (l *LauncherUI) Render() {
	c := ui.Current()
	// On GTK the launcher paints the live corner shape, including the
	// two legacy themes. Keep the native clear path for opaque Windows.
	if runtime.GOOS == "linux" {
		c.Root().Style(style.Background(style.Transparent))
	}
	l.destroyedWindow.Store(false)
	l.mu.Lock()
	l.uiCtx = c
	if l.unsub == nil {
		l.unsub = l.core.SubscribePanel(l.queueView)
	}
	l.mu.Unlock()

	l.postUI(func() {
		l.applySnapshotOnUI(l.core.Snapshot())
	})

	// Bind persistent Settings watches ONCE per mount so toggling switches/checkboxes NEVER rebuilds the ScrollView!
	l.bindSettingsWatches()

	// Register window-level shortcuts (dynamically driven from vm.ActionShortcuts, v0.1.5 REG-033!)
	l.registerShortcuts()
	ui.Dynamic(func() {
		_ = l.shortcutsKey.Get()
		l.registerActionShortcuts()
	})

	// Do not consume a form's page keys or change the search behind
	// a dialog. When unbound, MyGo routes paging to the text editor.
	ui.Dynamic(func() {
		vm := l.vm.Get()
		if vm != nil && (vm.ActiveView == appcore.ViewLauncher || vm.ActiveView == appcore.ViewLibrary) && vm.Modal == appcore.ModalNone && vm.Preview == nil && (vm.Launchpad.OpenFolderID == "" || !l.folderRenaming.Get()) && !l.aliasModalOpen.Get() && !l.contextMenuSignal("actions").Get() {
			l.registerPagingShortcuts()
		}
	})

	// Register only while this shortcut owns Tab. With no handler MyGo
	// retains its normal focus traversal, including dialogs and settings.
	ui.Dynamic(func() {
		vm := l.vm.Get()
		if vm == nil || vm.ActiveView != appcore.ViewLauncher || vm.CommandMode || vm.CommandPage || vm.Config.Appearance.TabFocusNavigation || vm.Preview != nil || vm.Modal != appcore.ModalNone || vm.Launchpad.OpenFolderID != "" || l.aliasModalOpen.Get() || l.contextMenuSignal("actions").Get() {
			return
		}
		ui.Shortcut(0, ui.KeyTab, func() {
			if l.composing.Load() || l.HasOpenContextMenu() || l.dialogDepth.Load() > 0 {
				return
			}
			action := appcore.ActionOpenLaunchpad
			if vm.Surface == model.SurfaceLaunchpad {
				action = appcore.ActionOpenSearch
			}
			l.core.Dispatch(appcore.Action{Type: action})
		})
	})

	// Outer shell ONLY re-renders when ActiveView / Surface / Theme / Material / Locale / Density / FontSize changes!
	// Inside Search, VirtualList stays STABLE across ActionSelectResult & hover -> ZERO scroll jump!
	// Inside Settings, toggling switches or dragging Opacity (0%-100%) NEVER rebuilds ScrollView -> ZERO freeze/jump!
	ui.Dynamic(func() {
		_ = l.shellKey.Get()
		snapPtr := l.vm.Peek()
		if snapPtr == nil {
			return
		}
		vm := *snapPtr
		sysDark := l.systemDark.Peek()
		prefs := l.appearancePrefs(vm)
		uk, kit, mat := BuildDeziroKitWithOpacityReader(prefs, sysDark, func() int {
			return int(math.Round(l.setOpacityPctSig.Get()))
		})
		if prefs.LowPerformance {
			c.SetMotion(ui.MotionReduced)
		} else {
			c.SetMotion(ui.MotionSystem)
		}
		loc := i18n.New(vm.ActiveLocale, "")

		mat = mat.forDisplay(c)
		display := c.Preferences()
		themeKey := fmt.Sprintf("%s:%v:%d:%d:%s:%v:%v:%v", mat.Material, mat.Dark, mat.Tokens.FontSize,
			mat.Tokens.Gap, prefs.FontFamily, prefs.LowPerformance, display.HighContrast, display.ReduceTransparency)
		if l.lastThemeKey != themeKey {
			l.lastThemeKey = themeKey
			mat.apply(c)
		}
		palette := c.Theme()
		sem := DeriveSemanticColors(mat.Dark, palette)

		// Keep the native window clear. The recipe provides the only window tint.
		rootAttrs := []style.Attr{
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.TextColor(palette.Text),
			mat.underlay(c, func() bool {
				v := l.vm.Get()
				return v != nil && (v.Preview != nil || v.Modal != appcore.ModalNone || l.aliasModalOpen.Get() ||
					v.ActiveView == appcore.ViewLauncher && v.Surface == model.SurfaceLaunchpad && v.Launchpad.OpenFolderID != "")
			}),
			style.Font(mat.FontStack),
			style.FontSize(float32(mat.Tokens.FontSize)),
			style.Overflow(style.Clip),
		}
		root := ui.Column().Key("deziromenu-root").
			Role(ui.RoleRegion).
			Label(loc.T("app.name")).
			Style(rootAttrs...).
			OnKey(func(ev ui.KeyEvent) bool {
				if l.tryCaptureRecordedCombo(ev.Mods, ev.Key) {
					return true
				}
				return false
			})

		mat.paintWindow(root, l.setOpacityPctSig, l.backdropAvailable)
		// MyGo's fixed GTK clip cannot change with a running window.
		if mat.skin != nil || runtime.GOOS == "linux" {
			radius := WindowRadius(mat.Material)
			root.Style(style.Radius(func() float32 {
				if l.squareCorners.Get() {
					return 0
				}
				return radius
			}))
		}
		root.Children(func() {
			// 1. Custom dezirclip-style frameless top bar (dynamically tracks Surface / WindowPinned)
			ui.Dynamic(func() {
				cur := l.vm.Get()
				if cur == nil {
					return
				}
				if !cur.CompactCollapsed() {
					l.renderDezirclipTopBar(c, uk, mat, sem, loc, *cur)
				}
			})

			// 2. Active view content directly inside the single window backdrop (no wrapper card!)
			ui.Column().Key("deziromenu-body").
				Style(
					style.Grow(1),
					style.Width(style.Percent(100)),
					style.MinHeight(0),
					style.Overflow(style.Clip),
				).Children(func() {
				switch vm.ActiveView {
				case appcore.ViewLibrary:
					l.renderLibraryPage(c, uk, mat, sem, loc)
				case appcore.ViewSettings:
					// Settings keeps its ScrollView & Rail STABLE across vm updates -> ZERO scroll jump!
					l.renderSettingsView(c, uk, kit, mat, sem, loc)
				case appcore.ViewOnboarding:
					ui.Dynamic(func() {
						cur := l.vm.Get()
						if cur == nil {
							return
						}
						l.renderOnboardingView(c, uk, kit, mat, sem, loc, *cur)
					})
				case appcore.ViewDiagnostics:
					ui.Dynamic(func() {
						cur := l.vm.Get()
						if cur == nil {
							return
						}
						l.renderDiagnosticsView(c, uk, kit, mat, sem, loc, *cur)
					})
				default:
					if vm.Surface == model.SurfaceLaunchpad {
						l.renderLaunchpadView(c, uk, mat, sem, loc)
					} else {
						// Search mounts patterns.VirtualList ONCE (NEVER torn down on ActionSelectResult or hover!)
						l.renderSearchView(c, uk, kit, mat, sem, loc)
					}
				}
			})

			// Keep active editors mounted across worker replies and unrelated
			// telemetry. Only validation, progress and results follow changes.
			editorID := ui.NewMemo(func() string {
				cur := l.vm.Get()
				if cur != nil && cur.Modal == appcore.ModalExtensions && cur.ExtensionSheet != nil && stableExtensionPage(cur.ExtensionSheet) {
					return cur.ExtensionSheet.ID
				}
				return ""
			})
			ui.Dynamic(func() {
				if editorID.Get() == "" {
					return
				}
				cur := l.vm.Peek()
				l.overlayMaterial = mat
				l.renderModals(c, uk, mat, sem, loc, *cur)
			})
			ui.Dynamic(func() {
				cur := l.vm.Get()
				if cur == nil || editorID.Get() != "" {
					return
				}
				l.overlayMaterial = mat
				l.renderModals(c, uk, mat, sem, loc, *cur)
				l.renderAliasModal(c, uk, loc)
				l.renderActions(c, uk, loc, *cur)
				if cur.Modal == appcore.ModalNone && cur.Surface == model.SurfaceLaunchpad && cur.ActiveView == appcore.ViewLauncher {
					l.renderFolderOverlay(c, uk, mat, sem, loc, *cur)
				}
			})

			l.previewViewer(c, mat, sem, loc)

			// 4. Leaf Toast overlay (reads ONLY l.toastSig so toast pop/dismiss NEVER tears down modals/menus!)
			ui.Dynamic(func() {
				ts := l.toastSig.Get()
				l.renderToast(c, uk, mat, sem, ts)
			})
		})
	})
}

func (l *LauncherUI) appearancePrefs(vm appcore.ViewModel) AppearancePrefs {
	mat := vm.ResolvedMaterial
	if !mat.IsValid() {
		mat = ResolveMaterial(vm.Material)
	}
	scheme := vm.ColorScheme
	if scheme == "" {
		scheme = ParseThemeMode(vm.Config.Appearance.Theme)
	}
	opacity := vm.Opacity
	if opacity < 0 {
		opacity = 0
	}
	if opacity > 1.0 {
		opacity = 1.0
	}
	iconSz := vm.LaunchpadIconSize
	if iconSz <= 0 {
		iconSz = vm.Config.Appearance.LaunchpadIconSize
	}
	if iconSz <= 0 {
		iconSz = 40
	}
	return AppearancePrefs{
		Material:          mat,
		ThemeMode:         scheme,
		Density:           ParseDensity(vm.Config.Appearance.Density),
		FontSize:          vm.Config.Appearance.FontSize,
		FontFamily:        vm.FontFamily,
		Opacity:           opacity,
		OpacitySet:        true,
		LaunchpadIconSize: iconSz,
		LowPerformance:    vm.Config.ReduceEffects(),
	}
}

func (l *LauncherUI) postUI(fn func()) {
	if l.destroyedWindow.Load() {
		return
	}
	l.mu.Lock()
	c := l.uiCtx
	l.mu.Unlock()
	if c != nil {
		c.Post(fn)
		return
	}
	fn()
}

// Only one view update needs to wait for the window thread. Keep the
// latest one, so an input burst cannot queue closures holding old pixels.
func (l *LauncherUI) queueView(snap appcore.ViewModel) {
	if !l.visible.Load() || l.destroyedWindow.Load() {
		return
	}
	if l.pendingView.Swap(&snap) != nil {
		return
	}
	if !l.visible.Load() || l.destroyedWindow.Load() {
		l.pendingView.Store(nil)
		return
	}
	l.postUI(func() {
		if latest := l.pendingView.Swap(nil); latest != nil {
			l.applySnapshotOnUI(*latest)
		}
	})
}

func (l *LauncherUI) applySnapshotOnUI(snap appcore.ViewModel) {
	if !l.visible.Load() || snap.Revision < l.lastRev {
		return
	}
	l.textures.setBudget(textureBudget(snap))
	prevRev := l.lastRev
	l.lastRev = snap.Revision

	// 1. ALWAYS update lightweight leaf telemetry signals first (v0.1.6 REG-037).
	// These update ONLY 1-line leaf text/badge nodes without EVER tearing down open dropdowns or context menus!
	if nextScan := scanStatusFromVM(snap); nextScan != l.scanStatusSig.Peek() {
		l.scanStatusSig.Set(nextScan)
	}
	if nextContent := contentStatusFromVM(snap); nextContent != l.contentStatusSig.Peek() {
		l.contentStatusSig.Set(nextContent)
	}
	if nextSearch := searchStatusFromVM(snap); nextSearch != l.searchStatusSig.Peek() {
		l.searchStatusSig.Set(nextSearch)
	}
	if nextToast := toastFromVM(snap); nextToast != l.toastSig.Peek() {
		l.toastSig.Set(nextToast)
	}
	nextSrcStatuses := indexStatusMap(snap.IndexStatuses)
	if !indexStatusMapsEqual(*l.sourceStatusSig.Peek(), nextSrcStatuses) {
		l.sourceStatusSig.Set(&nextSrcStatuses)
	}

	// Single coalesced texture refresh when AppCore's background icon pre-warmer completes a batch!
	if snap.IconsReadySeq > l.lastIconsReadySeq {
		l.lastIconsReadySeq = snap.IconsReadySeq
		l.iconRev.Set(l.iconRev.Peek() + 1)
	}

	// Honor panel hide signals from AppCore even on non-structural snapshots
	if snap.PanelHideSeq > l.lastHideSeq {
		l.lastHideSeq = snap.PanelHideSeq
		if l.hooks.OnHidePanel != nil {
			l.hooks.OnHidePanel()
			if !l.visible.Load() {
				return
			}
		}
	}

	// CRITICAL FIX (v0.1.6 REG-037): If ONLY telemetry changed (StructuralRevision unchanged after initial mount),
	// STOP HERE — DO NOT call l.vm.Set() or rebuild structural Dynamic trees, keeping all menus & dropdowns rock-solid!
	structuralChanged := !l.vmInitialized ||
		snap.StructuralRevision != l.lastStructuralRev ||
		(snap.StructuralRevision == 0 && prevRev != snap.Revision)
	if !structuralChanged {
		return
	}
	l.vmInitialized = true
	l.lastStructuralRev = snap.StructuralRevision
	previous := l.vm.Peek()
	if l.hooks.OnCompactChanged != nil && (previous == nil || previous.CompactCollapsed() != snap.CompactCollapsed() || previous.FloatingSearch != snap.FloatingSearch) {
		l.hooks.OnCompactChanged(snap.CompactCollapsed())
	}
	if !snap.PanelVisible || snap.Surface != model.SurfaceSearch || snap.ActiveView != appcore.ViewLauncher || snap.Modal != appcore.ModalNone {
		l.contextMenuSignal("actions").Set(false)
	}

	if snap.ActiveView != appcore.ViewLauncher || snap.Surface != model.SurfaceSearch || !snap.PanelVisible || snap.CommandMode || snap.Scope == model.ScopeApps {
		l.syntaxOpen.Set(false)
		l.syntaxDismissed.Set(false)
	}

	// Sync Search text input when AppCore updated query externally
	text := snap.RawQuery
	if snap.CommandPage {
		text = strings.TrimPrefix(text, "> ")
	}
	if snap.SearchEdit >= l.searchEdit && text != l.queryText.Peek() && !l.composing.Load() {
		l.syncingQuery = true
		l.queryText.Set(text)
		l.syncingQuery = false
	}

	// Sync Launchpad filter input
	if snap.LaunchpadEdit >= l.launchpadEdit && snap.Launchpad.FilterQuery != l.lpFilterText.Peek() && !l.composing.Load() {
		l.syncingLP = true
		l.lpFilterText.Set(snap.Launchpad.FilterQuery)
		l.syncingLP = false
	}

	// Sync persistent Settings signals in-place (ZERO widget recreation, ZERO scroll jump!)
	l.syncSettingsSignalsFromVM(snap)

	l.syncBackdrop(&snap)

	// Notify host window when Opacity changes (including explicit 0.00!)
	if snap.Opacity >= 0 && math.Abs(snap.Opacity-l.lastAppliedOpacity) >= 0.005 {
		l.lastAppliedOpacity = snap.Opacity
		if l.hooks.OnOpacityChanged != nil {
			l.hooks.OnOpacityChanged(snap.Opacity)
		}
	}

	l.prepareResultList(previous, &snap)
	if iconSurfaceChanged(previous, &snap) {
		l.retireIconWork()
	}

	if snap.Modal == appcore.ModalHiddenApps && l.vm.Peek().Modal != appcore.ModalHiddenApps {
		l.hiddenFilterText.Set("")
		l.hiddenOriginFilt.Set("")
		l.hiddenSelectedIDs.Set(&map[string]bool{})
	}
	if folderID := snap.Launchpad.OpenFolderID; folderID != l.folderRenameID {
		l.folderRenameID = folderID
		l.folderRenaming.Set(false)
		for _, folder := range snap.Launchpad.Folders {
			if folder.Folder.ID == folderID {
				l.folderRenameInput.Set(folder.Folder.Name)
				break
			}
		}
	}

	// Sync unified Launchpad filter dropdown signal from ViewModel
	l.syncLPFilterSignalFromVM(snap)

	// Notify host when WindowPinned changes -> sets win.SetAlwaysOnTop(pinned)
	if snap.WindowPinned != l.lastAppliedPinned {
		l.lastAppliedPinned = snap.WindowPinned
		if l.hooks.OnPinChanged != nil {
			l.hooks.OnPinChanged(snap.WindowPinned)
		}
	}

	// Notify host when TaskbarResident or TaskbarPosition changes -> updates the resident icon and panel anchor.
	if snap.TaskbarResident != l.lastAppliedTaskbarResident {
		l.lastAppliedTaskbarResident = snap.TaskbarResident
		if l.hooks.OnTaskbarResidentChanged != nil {
			l.hooks.OnTaskbarResidentChanged(snap.TaskbarResident)
		}
	}
	tbPos := model.NormalizeTaskbarPosition(snap.TaskbarPosition)
	if tbPos != l.lastAppliedTaskbarPosition {
		l.lastAppliedTaskbarPosition = tbPos
		if l.hooks.OnTaskbarPositionChanged != nil {
			l.hooks.OnTaskbarPositionChanged(tbPos)
		}
	}

	// Update dynamic in-app shortcut registrations whenever ActionShortcuts changes (v0.1.5 REG-033)
	if sk := actionShortcutsKey(snap.ActionShortcuts); sk != l.shortcutsKey.Peek() {
		l.shortcutsKey.Set(sk)
	}

	// Notify host when active surface tab changes AND auto-focus active surface's search input (#169)!
	surfaceChangedTo := model.SurfaceMode("")
	if snap.Surface != "" && snap.Surface != l.lastAppliedSurface {
		l.lastAppliedSurface = snap.Surface
		surfaceChangedTo = snap.Surface
		if l.hooks.OnSurfaceChanged != nil {
			l.hooks.OnSurfaceChanged(snap.Surface)
		}
	}

	// Notify host when ActiveLocale changes so system tray menu immediately rebuilds in the new locale!
	if snap.ActiveLocale != "" && snap.ActiveLocale != l.lastAppliedLocale {
		l.lastAppliedLocale = snap.ActiveLocale
		if l.hooks.OnLanguageChanged != nil {
			l.hooks.OnLanguageChanged(snap.ActiveLocale)
		}
	}

	// Sync Launchpad non-scrolling PageSize whenever window size, IconSize, OR LabelMaxChars changes (v0.1.6 REG-039)
	if snap.Surface == model.SurfaceLaunchpad {
		cols, rows, _, _ := configuredGridDims(l.winWidth.Peek(), l.winHeight.Peek(), snap)
		wantPageSize := cols * rows
		if snap.Launchpad.Columns != cols || snap.Launchpad.Rows != rows || snap.Launchpad.PageSize != wantPageSize {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPageSize, PageSize: wantPageSize, GridColumns: cols, GridRows: rows})
		}
	}

	// Catalog refreshes and search replies also advance the revision. Do
	// not overwrite unsaved edits when the same form is still showing.
	switch snap.Modal {
	case appcore.ModalEditApp:
		if snap.EditingApp != nil && (previous == nil || previous.Modal != snap.Modal || l.appFormEditID.Peek() != snap.EditingApp.AppID) {
			l.loadAppFormFromEntry(*snap.EditingApp, snap.EditingAppOverride)
		}
	case appcore.ModalAddApp:
		if previous == nil || previous.Modal != snap.Modal {
			l.resetAppForm()
		}
	}

	cp := snap
	if cp.Modal != appcore.ModalExtensions {
		l.extensionDraft = nil
	}
	if cp.ActiveView != appcore.ViewLibrary {
		l.libraryList = nil
	}
	if cp.Modal != appcore.ModalLibrary {
		l.libraryDraft = l.libraryList
	}
	l.syncNavigation(previous, &cp)
	l.previewSig.Set(cp.Preview)
	l.vm.Set(&cp)
	l.vmStructuralSets.Add(1)
	l.updateShellKey(cp, l.systemDark.Peek())
	l.restoreResultList(&cp)

	// Auto-scroll Search VirtualList into view ONLY when keyboard navigation moved SelectedResultID
	// (preserves manual scroll offset on mouse click per REG-014, while scrolling on Up/Down/PageUp/PageDown per REG-034)!
	if cp.SelectedResultID != l.lastSelectedResultID {
		l.lastSelectedResultID = cp.SelectedResultID
		if l.keyboardScrollPending.Swap(false) {
			l.ensureSelectedResultVisible(cp)
		}
	}

	// Focus the newly mounted surface's search input on the next UI frame (#169)!
	if snap.ActiveView != appcore.ViewLauncher || snap.Modal != appcore.ModalNone {
		return
	}
	// Typing expands a collapsed panel in place. Keep the caret after the
	// first character instead of selecting it on the next frame.
	if previous != nil && (previous.ActiveView != snap.ActiveView || previous.CommandPage != snap.CommandPage ||
		(snap.RawQuery == "" && previous.CompactCollapsed() != snap.CompactCollapsed())) {
		surfaceChangedTo = snap.Surface
	}
	if surfaceChangedTo == model.SurfaceLaunchpad {
		l.postUI(func() {
			l.focusSearch.Set(false)
			l.focusLP.Set(true)
			if l.lpInput != nil {
				l.lpInput.Focus()
			}
		})
	} else if surfaceChangedTo == model.SurfaceSearch {
		l.postUI(func() {
			l.focusLP.Set(false)
			l.focusSearchAndSelect()
		})
	}
}

func (l *LauncherUI) syncSettingsSignalsFromVM(vm appcore.ViewModel) {
	setStr := func(sig *ui.Signal[string], val string) {
		if val != "" {
			l.settingText.sync(sig, val)
		}
	}
	setBool, setF64 := l.settingFlags.sync, l.settingNumbers.sync

	mat := ResolveMaterial(vm.Material)
	scheme := vm.ColorScheme
	if scheme == "" {
		scheme = model.ColorSchemeSystem
	}
	lang := vm.Language
	if lang == "" {
		lang = model.LangSystem
	}
	setStr(l.setMatSig, string(mat))
	setStr(l.setSchemeSig, string(scheme))
	setStr(l.setLangSig, string(lang))
	l.settingText.sync(l.setFontFamilySig, vm.FontFamily)

	if !l.sliderGuarded("opacity") && vm.Opacity >= 0.0 && vm.Opacity <= 1.0 {
		setF64(l.setOpacityPctSig, math.Round(vm.Opacity*100))
	}
	if !l.sliderGuarded("icon_size") && vm.LaunchpadIconSize >= 28 && vm.LaunchpadIconSize <= 64 {
		setF64(l.setIconSizeSig, float64(vm.LaunchpadIconSize))
	}
	if !l.sliderGuarded("label_chars") && vm.LaunchpadLabelMaxChars >= 6 && vm.LaunchpadLabelMaxChars <= 28 {
		setF64(l.setLabelMaxCharsSig, float64(vm.LaunchpadLabelMaxChars))
	}
	if !l.sliderGuarded("font_size") {
		setF64(l.setFontSizeSig, float64(vm.Config.Appearance.FontSize))
	}
	setBool(l.setPasteSig, vm.Config.Startup.AllowPaste)
	setBool(l.setCompactSig, vm.Config.Appearance.CompactSearch)
	setBool(l.setTabSwitchSig, !vm.Config.Appearance.TabFocusNavigation)
	setBool(l.setLowPerformanceSig, vm.Config.Appearance.LowPerformance)
	setBool(l.setAutostartSig, vm.AutostartEnabled)
	setBool(l.setStopServiceSig, vm.Config.Indexing.StopPrivilegedServiceOnExit)
	setBool(l.setTaskbarResidentSig, vm.TaskbarResident)
	setStr(l.setTaskbarPosSig, model.NormalizeTaskbarPosition(vm.TaskbarPosition))

	if vm.SearchHotkey.Trigger != "" {
		setStr(l.setSearchTrigSig, string(vm.SearchHotkey.Trigger))
	}
	if !l.sliderGuarded("search_ms") && vm.SearchHotkey.ThresholdMs > 0 {
		setF64(l.setSearchMsSig, float64(vm.SearchHotkey.ThresholdMs))
	}
	setBool(l.setFloatEnabledSig, !vm.Config.Startup.DisableFloatingHotkey)
	floating := vm.Config.Startup.FloatingHotkey
	if floating.Trigger != "" {
		setStr(l.setFloatTrigSig, string(floating.Trigger))
	}
	if !l.sliderGuarded("floating_ms") && floating.ThresholdMs > 0 {
		setF64(l.setFloatMsSig, float64(floating.ThresholdMs))
	}
	if vm.LaunchpadHotkey.Trigger != "" {
		setStr(l.setLPTrigSig, string(vm.LaunchpadHotkey.Trigger))
	}
	if !l.sliderGuarded("lp_ms") && vm.LaunchpadHotkey.ThresholdMs > 0 {
		setF64(l.setLPMsSig, float64(vm.LaunchpadHotkey.ThresholdMs))
	}
	if vm.Config.Indexing.DefaultMode != "" {
		setStr(l.setIndexModeSig, string(vm.Config.Indexing.DefaultMode))
	}
	if time.Now().After(l.contentGuardEnd) {
		setBool(l.setContentEnabledSig, vm.ContentConfigured)
		activeFmts := defaultContentFormatsForSources(vm.Sources)
		for fmtName, sig := range l.setContentFmtSigs {
			setBool(sig, slices.Contains(activeFmts, fmtName))
		}
	}

	setBool(l.setHistEnabledSig, vm.Config.History.Enabled)
	setBool(l.setIncogSig, vm.Incognito)
	setBool(l.setPreviewChannelSig, vm.AutoUpdate.Channel == "preview")
	setBool(l.setAutoUpdateSig, vm.AutoUpdate.Enabled)

	if string(vm.Config.PerformanceMode) != l.setPerformanceMode.Peek() {
		setStr(l.setPerformanceMode, string(vm.Config.PerformanceMode))
		setStr(l.setIdleSeconds, fmt.Sprint(vm.Config.LowMemory.IdleDelaySeconds()))
	}
	setBool(l.setLMUnloadSig, vm.Config.LowMemory.UnloadWorkersOnHide)
	setBool(l.setLMDestroySig, vm.Config.LowMemory.DestroyWindowOnHide)
	setBool(l.setLMTrimWSSig, vm.Config.LowMemory.TrimWorkingSetOnHide)
	setBool(l.setLMTrimEngSig, vm.Config.LowMemory.TrimEngineMemoryOnHide)
	setBool(l.setLMSoftRenderSig, vm.Config.LowMemory.SoftwareRendering)
}

func (l *LauncherUI) focusSearchAndSelect() {
	l.searchBrowsing = false
	l.focusSearch.Set(true)
	if l.searchInput != nil {
		l.searchInput.Focus()
		txt := l.queryText.Peek()
		if len(txt) > 0 {
			l.searchInput.SetTextSelection(0, len([]rune(txt)))
		}
	}
}

func (l *LauncherUI) registerShortcuts() {
	// In-window combo recording fallback (Linux/Wayland & headless tests)
	for _, pair := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{
		{ui.Alt, ui.KeySpace},
		{ui.Ctrl, ui.KeySpace},
		{ui.Alt, ui.KeyL},
		{ui.Ctrl | ui.Shift, ui.KeySpace},
		{ui.Ctrl | ui.Alt, ui.KeySpace},
		{ui.Ctrl | ui.Alt, ui.KeyL},
		{ui.Alt, ui.KeyK},
		{ui.Ctrl | ui.Shift, ui.KeyK},
	} {
		pair := pair
		ui.Shortcut(pair.mods, pair.key, func() {
			l.tryCaptureRecordedCombo(pair.mods, pair.key)
		})
	}

	// Reverse scope cycle (Ctrl+Shift+Tab)
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyTab, func() {
		if l.tryCaptureRecordedCombo(ui.Ctrl|ui.Shift, ui.KeyTab) {
			return
		}
		vm := l.vm.Peek()
		if vm == nil || vm.Modal != appcore.ModalNone || vm.ActiveView != appcore.ViewLauncher || vm.Surface != model.SurfaceSearch || l.composing.Load() || l.HasOpenContextMenu() || l.aliasModalOpen.Peek() || l.dialogDepth.Load() > 0 {
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: -1})
	})

	// Escape: cancel live hotkey/shortcut capture / alias modal / context menu / IME first / modal / secondary view / hide panel
	ui.Shortcut(0, ui.KeyEscape, func() {
		if l.composing.Load() {
			return
		}
		if snap := l.vm.Peek(); snap != nil && (snap.RecordingHotkeySurface != "" || snap.RecordingShortcutID != "") {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCancelHotkeyCapture})
			return
		}
		if l.aliasModalOpen.Peek() {
			l.aliasModalOpen.Set(false)
			return
		}
		if l.HasOpenContextMenu() {
			l.CloseAllContextMenus()
			return
		}
		l.handleEscape()
	})
}

// registerActionShortcuts binds ALL configurable in-app shortcuts dynamically from vm.ActionShortcuts
// inside a lightweight reactive ui.Dynamic scope (v0.1.5 REG-033).
func (l *LauncherUI) registerActionShortcuts() {
	snap := l.vm.Peek()
	var shortcuts map[string]model.HotkeyBinding
	if snap != nil {
		shortcuts = snap.ActionShortcuts
	}
	normalized := model.NormalizeActionShortcuts(shortcuts)
	for _, id := range model.ActionShortcutOrder() {
		shortcutID := id
		b := normalized[shortcutID]
		mods, key, ok := parseComboToUI(b.Combo)
		if !ok {
			continue
		}
		ui.Shortcut(mods, key, func() {
			if l.tryCaptureRecordedCombo(mods, key) {
				return
			}
			l.dispatchConfiguredShortcut(shortcutID)
		})
	}
}

func (l *LauncherUI) dispatchConfiguredShortcut(shortcutID string) {
	if l.composing.Load() {
		return
	}
	vm := l.vm.Peek()
	if vm == nil || vm.Modal != appcore.ModalNone {
		return
	}
	if (vm.ActiveView != appcore.ViewLauncher || vm.CommandMode) && shortcutID != model.ShortcutOpenSettings && shortcutID != model.ShortcutTogglePin && shortcutID != model.ShortcutFocusSearch && shortcutID != model.ShortcutActions && shortcutID != model.ShortcutPreview {
		return
	}
	switch shortcutID {
	case model.ShortcutPreview:
		l.toggleViewer(vm)
	case model.ShortcutActions:
		if vm.ActiveView != appcore.ViewLauncher || vm.Surface != model.SurfaceSearch || vm.Modal != appcore.ModalNone || l.aliasModalOpen.Peek() {
			return
		}
		if vm.CompactCollapsed() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionExpandSearch, Enabled: true})
			return
		}
		if vm.SelectedResultID != "" {
			l.actionTarget = vm.SelectedResultID
			l.actionIndex.Set(0)
			sig := l.contextMenuSignal("actions")
			sig.Set(!sig.Peek())
		}
	case model.ShortcutFocusSearch:
		if vm.ActiveView == appcore.ViewLibrary {
			if f := l.libraryList; f != nil && f.filterInput != nil {
				f.navigating = false
				f.filterInput.Focus()
				f.filterInput.SetTextSelection(0, len([]rune(f.filter.Peek())))
			}
			return
		}
		if vm.ActiveView != appcore.ViewLauncher {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
		}
		if vm.Surface == model.SurfaceLaunchpad {
			l.lpCursor.Set("")
			l.focusLP.Set(true)
			if l.lpInput != nil {
				l.lpInput.Focus()
			}
			return
		}
		l.focusSearchAndSelect()
	case model.ShortcutScopeAll:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
	case model.ShortcutScopeApps:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	case model.ShortcutScopeFiles:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeFiles})
	case model.ShortcutScopeContent:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeContent})
	case model.ShortcutRevealItem:
		l.executeSelected(model.ActionReveal)
	case model.ShortcutCopyPath:
		l.executeSelectedCopy()
	case model.ShortcutOpenSettings:
		if vm.ActiveView == appcore.ViewSettings {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionViewBack})
		} else {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
		}
	case model.ShortcutTogglePin:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionToggleWindowPin})
	case model.ShortcutNextScope:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: 1})
	}
}

func (l *LauncherUI) tryDispatchActionShortcut(mods ui.Modifiers, key ui.Key) bool {
	snap := l.vm.Peek()
	if snap == nil {
		return false
	}
	normalized := model.NormalizeActionShortcuts(snap.ActionShortcuts)
	for _, id := range model.ActionShortcutOrder() {
		m, k, ok := parseComboToUI(normalized[id].Combo)
		if ok && m == mods && k == key {
			l.dispatchConfiguredShortcut(id)
			return true
		}
	}
	return false
}

// ensureSelectedResultVisible scrolls patterns.VirtualList automatically whenever keyboard navigation
// moves SelectedResultID outside the currently visible row window (v0.1.5 REG-034).
func (l *LauncherUI) ensureSelectedResultVisible(vm appcore.ViewModel) {
	if vm.ActiveView != appcore.ViewLauncher || vm.Surface == model.SurfaceLaunchpad || len(vm.FlatResults) == 0 {
		return
	}
	if vm.SelectedResultID == "" || l.listState == nil || l.listState.List == nil {
		return
	}
	idx := -1
	for i, it := range vm.FlatResults {
		if it.ResultID == vm.SelectedResultID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	first, last := l.listState.List.Visible()
	if idx <= first {
		l.listState.List.ScrollTo(idx, style.Start)
	} else if idx >= last {
		l.listState.List.ScrollTo(idx, style.End)
	}
}

func (l *LauncherUI) tryCaptureRecordedCombo(mods ui.Modifiers, k ui.Key) bool {
	snap := l.vm.Peek()
	if snap == nil || (snap.RecordingHotkeySurface == "" && snap.RecordingShortcutID == "") {
		return false
	}
	keyName := uiKeyToAcceleratorName(k)
	if keyName == "" {
		return false
	}
	var parts []string
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, "Super")
	}
	if len(parts) == 0 {
		return false
	}
	parts = append(parts, keyName)
	combo := strings.Join(parts, "+")
	binding := model.HotkeyBinding{
		Trigger: model.HotkeyTriggerCombo,
		Combo:   combo,
	}
	l.core.Dispatch(appcore.Action{
		Type:          appcore.ActionCompleteHotkeyCapture,
		Surface:       snap.RecordingHotkeySurface,
		ShortcutID:    snap.RecordingShortcutID,
		HotkeyBinding: &binding,
	})
	return true
}

func actionShortcutsKey(m map[string]model.HotkeyBinding) string {
	norm := model.NormalizeActionShortcuts(m)
	var b strings.Builder
	for _, id := range model.ActionShortcutOrder() {
		b.WriteString(id)
		b.WriteByte('=')
		b.WriteString(norm[id].Combo)
		b.WriteByte(';')
	}
	return b.String()
}

func parseComboToUI(combo string) (ui.Modifiers, ui.Key, bool) {
	combo = strings.TrimSpace(combo)
	if combo == "" {
		return 0, ui.KeyUnknown, false
	}
	var mods ui.Modifiers
	var key ui.Key = ui.KeyUnknown
	for _, part := range strings.Split(combo, "+") {
		p := strings.TrimSpace(part)
		switch strings.ToLower(p) {
		case "ctrl", "control":
			mods |= ui.Ctrl
		case "alt", "option":
			mods |= ui.Alt
		case "shift":
			mods |= ui.Shift
		case "super", "meta", "win", "cmd", "command":
			mods |= ui.Super
		default:
			if k := acceleratorNameToUIKey(p); k != ui.KeyUnknown {
				key = k
			}
		}
	}
	if key == ui.KeyUnknown {
		return 0, ui.KeyUnknown, false
	}
	return mods, key, true
}

func acceleratorNameToUIKey(name string) ui.Key {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "SPACE":
		return ui.KeySpace
	case "TAB":
		return ui.KeyTab
	case "ENTER", "RETURN":
		return ui.KeyEnter
	case "ESC", "ESCAPE":
		return ui.KeyEscape
	case ",", "COMMA":
		return ui.KeyComma
	case ".", "PERIOD":
		return ui.KeyPeriod
	case "/", "SLASH":
		return ui.KeySlash
	case "-", "MINUS":
		return ui.KeyMinus
	case "=", "EQUAL":
		return ui.KeyEqual
	case ";", "SEMICOLON":
		return ui.KeySemicolon
	case "0":
		return ui.Key0
	case "1":
		return ui.Key1
	case "2":
		return ui.Key2
	case "3":
		return ui.Key3
	case "4":
		return ui.Key4
	case "5":
		return ui.Key5
	case "6":
		return ui.Key6
	case "7":
		return ui.Key7
	case "8":
		return ui.Key8
	case "9":
		return ui.Key9
	case "A":
		return ui.KeyA
	case "B":
		return ui.KeyB
	case "C":
		return ui.KeyC
	case "D":
		return ui.KeyD
	case "E":
		return ui.KeyE
	case "F":
		return ui.KeyF
	case "G":
		return ui.KeyG
	case "H":
		return ui.KeyH
	case "I":
		return ui.KeyI
	case "J":
		return ui.KeyJ
	case "K":
		return ui.KeyK
	case "L":
		return ui.KeyL
	case "M":
		return ui.KeyM
	case "N":
		return ui.KeyN
	case "O":
		return ui.KeyO
	case "P":
		return ui.KeyP
	case "Q":
		return ui.KeyQ
	case "R":
		return ui.KeyR
	case "S":
		return ui.KeyS
	case "T":
		return ui.KeyT
	case "U":
		return ui.KeyU
	case "V":
		return ui.KeyV
	case "W":
		return ui.KeyW
	case "X":
		return ui.KeyX
	case "Y":
		return ui.KeyY
	case "Z":
		return ui.KeyZ
	case "F1":
		return ui.KeyF1
	case "F2":
		return ui.KeyF2
	case "F3":
		return ui.KeyF3
	case "F4":
		return ui.KeyF4
	case "F5":
		return ui.KeyF5
	case "F6":
		return ui.KeyF6
	case "F7":
		return ui.KeyF7
	case "F8":
		return ui.KeyF8
	case "F9":
		return ui.KeyF9
	case "F10":
		return ui.KeyF10
	case "F11":
		return ui.KeyF11
	case "F12":
		return ui.KeyF12
	}
	return ui.KeyUnknown
}

func uiKeyToAcceleratorName(k ui.Key) string {
	switch k {
	case ui.KeySpace:
		return "Space"
	case ui.KeyTab:
		return "Tab"
	case ui.KeyEnter:
		return "Enter"
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	case ui.KeyMinus:
		return "-"
	case ui.KeyEqual:
		return "="
	case ui.KeySemicolon:
		return ";"
	case ui.Key0:
		return "0"
	case ui.Key1:
		return "1"
	case ui.Key2:
		return "2"
	case ui.Key3:
		return "3"
	case ui.Key4:
		return "4"
	case ui.Key5:
		return "5"
	case ui.Key6:
		return "6"
	case ui.Key7:
		return "7"
	case ui.Key8:
		return "8"
	case ui.Key9:
		return "9"
	case ui.KeyA:
		return "A"
	case ui.KeyB:
		return "B"
	case ui.KeyC:
		return "C"
	case ui.KeyD:
		return "D"
	case ui.KeyE:
		return "E"
	case ui.KeyF:
		return "F"
	case ui.KeyG:
		return "G"
	case ui.KeyH:
		return "H"
	case ui.KeyI:
		return "I"
	case ui.KeyJ:
		return "J"
	case ui.KeyK:
		return "K"
	case ui.KeyL:
		return "L"
	case ui.KeyM:
		return "M"
	case ui.KeyN:
		return "N"
	case ui.KeyO:
		return "O"
	case ui.KeyP:
		return "P"
	case ui.KeyQ:
		return "Q"
	case ui.KeyR:
		return "R"
	case ui.KeyS:
		return "S"
	case ui.KeyT:
		return "T"
	case ui.KeyU:
		return "U"
	case ui.KeyV:
		return "V"
	case ui.KeyW:
		return "W"
	case ui.KeyX:
		return "X"
	case ui.KeyY:
		return "Y"
	case ui.KeyZ:
		return "Z"
	case ui.KeyF1:
		return "F1"
	case ui.KeyF2:
		return "F2"
	case ui.KeyF3:
		return "F3"
	case ui.KeyF4:
		return "F4"
	case ui.KeyF5:
		return "F5"
	case ui.KeyF6:
		return "F6"
	case ui.KeyF7:
		return "F7"
	case ui.KeyF8:
		return "F8"
	case ui.KeyF9:
		return "F9"
	case ui.KeyF10:
		return "F10"
	case ui.KeyF11:
		return "F11"
	case ui.KeyF12:
		return "F12"
	}
	return ""
}

// Keep edits ordered independently of search jobs. A previous snapshot can
// arrive between two keystrokes, even when the newer text is empty again.
// QuerySequence cannot be used here because it also changes on refreshes.
func (l *LauncherUI) editQuery(kind appcore.ActionType, text string) {
	vm := l.vm.Peek()
	seq, ack, current := &l.searchEdit, vm.SearchEdit, vm.RawQuery
	if kind == appcore.ActionLaunchpadFilter {
		seq, ack, current = &l.launchpadEdit, vm.LaunchpadEdit, vm.Launchpad.FilterQuery
	}
	if ack >= *seq && current == text {
		return
	}
	*seq = max(*seq, ack) + 1
	if kind == appcore.ActionLaunchpadFilter {
		l.lpCursor.Set("")
	} else {
		l.searchBrowsing = false
	}
	l.core.Dispatch(appcore.Action{Type: kind, Query: text, EditSequence: *seq})
}

// handleSearchTextKey handles navigation & configurable shortcuts inside the SearchField.
// CRITICAL (Spec QRY-006 / AC-UX-01): NEVER hijack keys during active IME composition!
func (l *LauncherUI) handleSearchTextKey(k ui.TextKey) bool {
	if l.composing.Load() || (l.searchInput != nil && l.searchInput.Composing()) {
		return false
	}
	if l.tryCaptureRecordedCombo(k.Mods, k.Key) {
		return true
	}
	if l.actionKey(k) {
		return true
	}
	if k.Mods != 0 && l.tryDispatchActionShortcut(k.Mods, k.Key) {
		return true
	}
	if k.Mods == ui.Ctrl && k.Key == ui.KeyRight && l.completeSyntax() {
		return true
	}
	if snap := l.vm.Peek(); snap.CompactCollapsed() {
		switch k.Key {
		case ui.KeyDown, ui.KeyUp, ui.KeyPageUp, ui.KeyPageDown, ui.KeyEnter:
			l.core.Dispatch(appcore.Action{Type: appcore.ActionExpandSearch, Enabled: true})
			return true
		}
	}
	switch k.Key {
	case ui.KeyLeft, ui.KeyRight:
		if k.Mods != 0 || !l.searchBrowsing && l.queryText.Peek() != "" {
			return false
		}
		return l.browse(k.Key)
	case ui.KeyUp, ui.KeyDown, ui.KeyPageDown, ui.KeyPageUp:
		return k.Mods == 0 && l.browse(k.Key)
	case ui.KeyHome:
		if snap := l.vm.Peek(); snap != nil && len(snap.FlatResults) > 0 && k.Mods == 0 && strings.TrimSpace(l.queryText.Peek()) == "" {
			l.keyboardScrollPending.Store(true)
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSelectResult, ResultID: snap.FlatResults[0].ResultID})
			return true
		}
	case ui.KeyEnd:
		if snap := l.vm.Peek(); snap != nil && len(snap.FlatResults) > 0 && k.Mods == 0 && strings.TrimSpace(l.queryText.Peek()) == "" {
			l.keyboardScrollPending.Store(true)
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSelectResult, ResultID: snap.FlatResults[len(snap.FlatResults)-1].ResultID})
			return true
		}
	case ui.KeyEnter:
		if k.Mods&ui.Ctrl != 0 || k.Mods&ui.Super != 0 {
			l.executeSelected(model.ActionReveal)
			return true
		}
		l.executeSelected(model.ActionOpen)
		return true
	case ui.KeyEscape:
		l.handleEscape()
		return true
	}
	if k.Mods == (ui.Ctrl|ui.Shift) && k.Key == ui.KeyTab {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: -1})
		return true
	}
	return false
}

// handleLaunchpadTextKey handles keys inside Launchpad's inline filter field (IME-safe!).
func (l *LauncherUI) handleLaunchpadTextKey(k ui.TextKey) bool {
	if l.composing.Load() || (l.lpInput != nil && l.lpInput.Composing()) {
		return false
	}
	snap := l.vm.Peek()
	if snap.Modal != appcore.ModalNone {
		if k.Key == ui.KeyEscape {
			l.handleEscape()
			return true
		}
		return k.Key == ui.KeyPageDown || k.Key == ui.KeyPageUp || k.Key == ui.KeyEnter
	}
	if k.Mods != 0 {
		return l.tryDispatchActionShortcut(k.Mods, k.Key)
	}
	switch k.Key {
	case ui.KeyEscape:
		if snap.Preview != nil || snap.Launchpad.OpenFolderID != "" {
			l.handleEscape()
			return true
		}
		if l.lpMultiSelect.Peek() {
			l.ToggleLaunchpadMultiSelect(false)
			return true
		}
		if strings.TrimSpace(l.lpFilterText.Peek()) != "" {
			l.lpFilterText.Set("")
			l.editQuery(appcore.ActionLaunchpadFilter, "")
			return true
		}
		l.handleEscape()
		return true
	case ui.KeyLeft, ui.KeyRight, ui.KeyHome, ui.KeyEnd:
		if l.lpCursor.Peek() == "" && l.lpFilterText.Peek() != "" && snap.Launchpad.OpenFolderID == "" {
			return false
		}
		return l.gridKey(k.Key)
	case ui.KeyEnter, ui.KeyUp, ui.KeyDown, ui.KeyPageUp, ui.KeyPageDown:
		return l.gridKey(k.Key)
	}
	return false
}

func (l *LauncherUI) handleEscape() {
	if l.HasOpenContextMenu() {
		l.CloseAllContextMenus()
		return
	}
	snap := l.vm.Peek()
	if snap.Preview != nil && snap.Modal == appcore.ModalNone {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview})
		return
	}
	if snap.Modal == appcore.ModalNone && l.syntaxOpen.Peek() {
		l.dismissSyntax()
		return
	}
	if snap.Config.Appearance.CompactSearch && snap.CompactExpanded && snap.ActiveView == appcore.ViewLauncher && snap.Modal == appcore.ModalNone && snap.Surface == model.SurfaceSearch {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionExpandSearch})
		return
	}
	if snap.Modal == appcore.ModalExtensions && snap.ExtensionSheet != nil {
		l.extensionOp(snap.ExtensionSheet, appcore.ExtensionAction{Op: "back"})
		return
	}
	if snap.Modal != appcore.ModalNone {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
		return
	}
	if snap.FileSelectMode && snap.ActiveView == appcore.ViewLauncher {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionFileMode})
		return
	}
	if snap.Launchpad.OpenFolderID != "" {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: ""})
		return
	}
	if snap.ActiveView == appcore.ViewSettings || snap.ActiveView == appcore.ViewDiagnostics || snap.ActiveView == appcore.ViewLibrary {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionViewBack})
		return
	}
	if snap.CommandPage && snap.Surface == model.SurfaceSearch {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCommandMode})
		return
	}
	if snap.ActiveView == appcore.ViewLauncher && snap.Surface != model.SurfaceLaunchpad && strings.TrimSpace(snap.RawQuery) != "" {
		l.queryText.Set("")
		l.editQuery(appcore.ActionSetQuery, "")
		return
	}
	if l.hooks.OnHidePanel != nil && !snap.WindowPinned {
		l.hooks.OnHidePanel()
	}
}

func (l *LauncherUI) executeSelected(kind model.ActionKind) {
	l.core.Dispatch(appcore.Action{
		Type:       appcore.ActionExecuteSelected,
		ItemAction: kind,
	})
}

func (l *LauncherUI) executeSelectedCopy() {
	snap := l.vm.Peek()
	kind := model.ActionCopyPath
	for _, it := range snap.FlatResults {
		if it.ResultID == snap.SelectedResultID {
			if it.Kind == model.ItemKindApp {
				kind = model.ActionCopyAppID
			}
			break
		}
	}
	l.core.Dispatch(appcore.Action{
		Type:       appcore.ActionExecuteSelected,
		ItemAction: kind,
	})
}

// buildItemContextActions constructs localized controls.ContextAction entries for a Search result row right-click menu.
func (l *LauncherUI) buildItemContextActions(loc i18n.Localizer, item model.SearchItem, isPinned bool) []controls.ContextAction {
	if vm := l.vm.Peek(); vm != nil && slices.Contains(vm.SelectedFiles, item.ResultID) {
		return l.appendExtensionActions(l.fileActions(loc, item.ResultID), loc, item, -1)
	}
	var actions []controls.ContextAction
	for _, act := range item.AvailableActions {
		act := act
		label := ActionLabelLoc(loc, act)
		if act == model.ActionPin && isPinned {
			label = loc.T("action.unpin")
		}
		actions = append(actions, controls.ContextAction{
			Label: label,
			Run: func() {
				l.dispatchItemAction(item, act, isPinned)
			},
		})
	}
	// A declarative previewer uses the same viewer as Space. Give it
	// the existing preview slot so installing it never duplicates the row.
	previewIndex := len(actions)
	actions = append(actions, controls.ContextAction{Label: loc.T("shortcut.preview"), Run: func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Enabled: true, ResultID: item.ResultID, ItemAction: model.ActionOpen})
	}})
	if item.Kind == model.ItemKindFile || item.Kind == model.ItemKindFolder || item.Kind == model.ItemKindContentHit {
		actions = append(actions, controls.ContextAction{Label: loc.T("files.copy"), Run: func() { l.dispatchItemAction(item, model.ActionCopyFiles, false) }})
		label := loc.T("dir.parent")
		if item.Kind == model.ItemKindFolder {
			label = loc.T("dir.inside")
		}
		actions = append(actions, controls.ContextAction{Label: label, Run: func() { l.dispatchItemAction(item, model.ActionSearchInside, false) }})
		actions = append(actions, controls.ContextAction{Label: loc.T("folder.jump"), Run: func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionFolderTools, FolderOp: "jump", ResultID: item.ResultID})
		}})
	}
	if (fileResult(item.Kind) || item.Kind == model.ItemKindCommand) && !item.Stale && !item.Offline && !item.Unavailable {
		label := "lib.add"
		if vm := l.vm.Peek(); vm != nil {
			if _, saved := vm.FavoriteForResult(item); saved {
				label = "lib.edit"
			}
		}
		actions = append(actions, controls.ContextAction{Label: loc.T(label), Run: func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "favorite", ResultID: item.ResultID})
		}})
	}
	if item.Kind == model.ItemKindApp && item.AppID != "" {
		actions = append(actions, controls.ContextAction{
			Label: loc.T("action.set_alias"),
			Run: func() {
				l.openAliasModal(item.AppID, item.DisplayName)
			},
		})
		if vm := l.vm.Peek(); vm != nil {
			for _, app := range vm.CatalogApps {
				if app.Entry.AppID == item.AppID {
					actions = l.appendOriginMenu(actions, loc, app)
					break
				}
			}
		}
	}
	return l.appendExtensionActions(actions, loc, item, previewIndex)
}

func (l *LauncherUI) appendExtensionActions(actions []controls.ContextAction, loc i18n.Localizer, item model.SearchItem, previewIndex int) []controls.ContextAction {
	if snap := l.vm.Peek(); snap != nil {
		targets := snap.ExtensionTargets(item)
		ids := make([]string, len(targets))
		for n, it := range targets {
			ids[n] = it.ResultID
		}
		for _, choice := range appcore.ExtensionSelection(snap.Extensions, targets) {
			label := extensionActionLabel(snap.Extensions, choice, loc)
			if len(targets) > 1 {
				label += fmt.Sprintf("  ·  %d", len(targets))
			}
			if choice.Preview {
				label = loc.T("shortcut.preview") + "  ·  " + label
			}
			action := controls.ContextAction{Label: label, Run: func() {
				a := appcore.Action{Type: appcore.ActionExtension, ResultID: item.ResultID, Enabled: true, Extension: appcore.ExtensionAction{Op: "context", ID: choice.ID, Revision: choice.Revision, ItemID: item.ResultID, ItemIDs: ids}}
				if choice.Preview {
					a.Type = appcore.ActionPreview
					a.ItemAction = model.ActionOpen
				}
				l.core.Dispatch(a)
			}}
			if choice.Native {
				action.Label = loc.T("builtin.text-preview")
				if previewIndex >= 0 {
					actions[previewIndex] = action
					continue
				}
			}
			actions = append(actions, action)
		}
	}
	return actions
}

// The checked item records the override. The parent shows the effective origin.
func (l *LauncherUI) appendOriginMenu(actions []controls.ContextAction, loc i18n.Localizer, app appcore.AppItemView) []controls.ContextAction {
	if app.Entry.Origin != model.AppOriginWindows && app.Entry.Origin != model.AppOriginWSL {
		return actions
	}
	menu := controls.ContextAction{Label: loc.T("action.origin") + " · " + map[model.AppOrigin]string{model.AppOriginWindows: "Windows", model.AppOriginWSL: "WSL"}[app.Entry.Origin]}
	for _, o := range []struct {
		origin model.AppOrigin
		name   string
	}{{"", loc.T("action.detect")}, {model.AppOriginWindows, "Windows"}, {model.AppOriginWSL, "WSL"}} {
		label := o.name
		active := o.origin == app.Override.Origin
		if active {
			label = "✓ " + label
		}
		menu.Children = append(menu.Children, controls.ContextAction{Label: label, Disabled: active, Run: func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetAppOrigin, AppID: app.Entry.AppID, AppOrigin: o.origin})
		}})
	}
	return append(actions, menu)
}

func (l *LauncherUI) buildAppTileContextActions(loc i18n.Localizer, app appcore.AppItemView) []controls.ContextAction {
	pinLabel := loc.T("action.pin")
	if app.Override.Pinned {
		pinLabel = loc.T("action.unpin")
	}
	actions := []controls.ContextAction{
		{
			Label: loc.T("action.launch"),
			Run: func() {
				l.core.Dispatch(appcore.Action{
					Type:       appcore.ActionInvokeItem,
					ResultID:   app.SearchItem.ResultID,
					ItemAction: model.ActionLaunch,
				})
			},
		}, {
			Label: loc.T("shortcut.preview"),
			Run: func() {
				l.lpCursor.Set(app.SearchItem.ResultID)
				l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Enabled: true, ResultID: app.SearchItem.ResultID})
			},
		},
		{
			Label: pinLabel,
			Run: func() {
				l.core.Dispatch(appcore.Action{
					Type:   appcore.ActionSetAppPin,
					AppID:  app.Entry.AppID,
					Pinned: !app.Override.Pinned,
				})
			},
		},
		{
			Label: loc.T("action.set_alias"),
			Run: func() {
				l.openAliasModalWithValue(app.Entry.AppID, app.Entry.DisplayName, strings.Join(app.Override.AllAliases(), ", "))
			},
		},
		{
			Label: loc.T("action.copy_app_id"),
			Run: func() {
				l.core.Dispatch(appcore.Action{
					Type:       appcore.ActionInvokeItem,
					ResultID:   app.SearchItem.ResultID,
					ItemAction: model.ActionCopyAppID,
				})
			},
		},
	}
	actions = l.appendOriginMenu(actions, loc, app)
	if app.Entry.SourceKind == model.AppSourceManual {
		actions = append(actions, controls.ContextAction{
			Label: loc.T("action.edit_app"),
			Run: func() {
				l.core.Dispatch(appcore.Action{
					Type:  appcore.ActionOpenModal,
					Modal: appcore.ModalEditApp,
					AppID: app.Entry.AppID,
				})
			},
		})
	}
	// Compact "移入文件夹 ▸" submenu (v0.1.6 REG-044: NEVER flattens N folders onto the top-level menu!)
	if snap := l.vm.Peek(); snap != nil {
		folderChildren := []controls.ContextAction{
			{
				Label: loc.T("folder.new_from_app"),
				Run: func() {
					l.core.Dispatch(appcore.Action{
						Type:        appcore.ActionCreateLaunchpadFolder,
						TargetAppID: app.Entry.AppID,
						Name:        loc.T("folder.default_name"),
					})
				},
			},
		}
		for _, fv := range snap.Launchpad.Folders {
			fv := fv
			folderChildren = append(folderChildren, controls.ContextAction{
				Label: fv.Folder.Name,
				Run: func() {
					l.core.Dispatch(appcore.Action{
						Type:     appcore.ActionAddAppToFolder,
						FolderID: fv.Folder.ID,
						AppID:    app.Entry.AppID,
					})
				},
			})
		}
		actions = append(actions, controls.ContextAction{
			Label:    loc.T("folder.move_to_submenu"),
			Children: folderChildren,
		})
	}
	actions = append(actions, controls.ContextAction{
		Label: loc.T("action.hide_app"),
		Run: func() {
			l.core.Dispatch(appcore.Action{
				Type:  appcore.ActionHideApp,
				AppID: app.Entry.AppID,
			})
		},
	})
	if app.Entry.SourceKind == model.AppSourceManual {
		actions = append(actions, l.removeManualAction(loc, app.Entry.AppID))
	}
	return actions
}

func (l *LauncherUI) removeManualAction(loc i18n.Localizer, id string) controls.ContextAction {
	return controls.ContextAction{Label: loc.T("manual.remove"), Run: func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalRemoveApp, AppID: id})
	}}
}

func (l *LauncherUI) openAliasModal(appID, displayName string) {
	existing := ""
	if snap := l.vm.Peek(); snap != nil {
		for _, av := range snap.CatalogApps {
			if av.Entry.AppID == appID {
				existing = strings.Join(av.Override.AllAliases(), ", ")
				break
			}
		}
	}
	l.openAliasModalWithValue(appID, displayName, existing)
}

func (l *LauncherUI) openAliasModalWithValue(appID, displayName, existing string) {
	l.aliasModalAppID.Set(appID)
	l.aliasModalName.Set(displayName)
	l.aliasModalInput.Set(existing)
	l.aliasModalOpen.Set(true)
}

func (l *LauncherUI) dispatchItemAction(item model.SearchItem, act model.ActionKind, isPinned bool) {
	switch act {
	case model.ActionDeleteManual:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalRemoveApp, AppID: item.AppID})
	case model.ActionPin:
		if item.AppID != "" {
			l.core.Dispatch(appcore.Action{
				Type:   appcore.ActionSetAppPin,
				AppID:  item.AppID,
				Pinned: !isPinned,
			})
		}
	case model.ActionHide:
		if item.AppID != "" {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionHideApp, AppID: item.AppID})
		}
	case model.ActionEdit:
		if item.AppID != "" {
			l.core.Dispatch(appcore.Action{
				Type:  appcore.ActionOpenModal,
				Modal: appcore.ModalEditApp,
				AppID: item.AppID,
			})
		}
	default:
		l.core.Dispatch(appcore.Action{
			Type:       appcore.ActionInvokeItem,
			ResultID:   item.ResultID,
			ItemAction: act,
		})
	}
}

func (l *LauncherUI) withNativeDialog(fn func()) {
	l.dialogDepth.Add(1)
	if l.hooks.OnDialogActive != nil {
		l.hooks.OnDialogActive(true)
	}
	defer func() {
		if l.dialogDepth.Add(-1) <= 0 && l.hooks.OnDialogActive != nil {
			l.hooks.OnDialogActive(false)
		}
	}()
	fn()
}

func (l *LauncherUI) pickDirectory(title string, onPicked func(path string)) {
	if l.hooks.PickDirectory == nil {
		return
	}
	go func() {
		l.withNativeDialog(func() {
			if p, ok := l.hooks.PickDirectory(title); ok && p != "" {
				l.postUI(func() { onPicked(p) })
			}
		})
	}()
}

func (l *LauncherUI) pickFile(title string, onPicked func(path string)) {
	go func() {
		l.withNativeDialog(func() {
			if l.hooks.PickFile != nil {
				if p, ok := l.hooks.PickFile(title); ok && p != "" {
					l.postUI(func() { onPicked(p) })
				}
				return
			}
			if desk := l.core.Desktop(); desk != nil {
				if p, err := desk.PickFile(title, []string{"*.exe", "*.lnk", "*.bat", "*.cmd", "*.desktop", "*"}); err == nil && p != "" {
					l.postUI(func() { onPicked(p) })
				}
			}
		})
	}()
}

func (l *LauncherUI) saveFile(title, defaultName string, onPicked func(path string)) {
	go func() {
		l.withNativeDialog(func() {
			if l.hooks.SaveFile != nil {
				if p, ok := l.hooks.SaveFile(title, defaultName); ok && p != "" {
					l.postUI(func() { onPicked(p) })
					return
				}
			}
			if desk := l.core.Desktop(); desk != nil {
				if p, err := desk.SaveFile(title, defaultName); err == nil && p != "" {
					l.postUI(func() { onPicked(p) })
				}
			}
		})
	}()
}

// Only decoded textures are read synchronously. Even a cached PNG
// requires decoding, which can stall the first frame of a new page.
func (l *LauncherUI) resolveItemIcon(item model.SearchItem, size int) *ui.Bitmap {
	if item.Kind == model.ItemKindCommand {
		return nil
	}
	return l.queueItemIcon(item, size, false)
}

func (l *LauncherUI) queueItemIcon(item model.SearchItem, size int, prefetch bool) *ui.Bitmap {
	if size <= 0 {
		size = 40
	}
	iconPath := item.NativePath
	if iconPath == "" || item.Kind == model.ItemKindApp && item.IconRef != "" {
		iconPath = item.IconRef
	}
	if iconPath == "" && item.Kind == model.ItemKindApp && item.AppID != "" {
		iconPath = item.DisplayPath
	}
	keyBase := iconPath
	if item.Kind == model.ItemKindApp && item.AppID != "" {
		keyBase = item.AppID + "\x00" + iconPath
	}
	if keyBase == "" {
		return nil
	}
	snap := l.vm.Peek()
	themeName := "light"
	if snap != nil && snap.ResolvedTheme != "" {
		themeName = snap.ResolvedTheme
	}
	// Reuse one high-resolution app bitmap at all tile and folder sizes.
	decodePx := min(48, size)
	if item.Kind == model.ItemKindApp {
		decodePx = 48
	}
	cacheKey := fmt.Sprintf("%s:%d:%s", keyBase, decodePx, themeName)
	if bmp, ok := l.textures.Get(cacheKey); ok {
		return bmp
	}

	desk := l.core.Desktop()
	if desk == nil || !l.visible.Load() {
		return nil
	}

	req := desktop.IconRequest{Key: item.AppID, Path: iconPath, Ext: item.Extension, Size: 48, DPI: 1, Theme: themeName}
	l.mu.Lock()
	ctx := l.iconCtx
	if l.loadingIcons[cacheKey] != nil {
		if !prefetch {
			l.visibleRequests[cacheKey] = true
		}
		l.mu.Unlock()
		return nil
	}
	if ctx.Err() != nil || time.Now().Before(l.failedIcons[cacheKey]) || len(l.loadingIcons) >= 192 || (prefetch && len(l.loadingIcons) >= 96) {
		l.mu.Unlock()
		return nil
	}
	if !prefetch {
		l.visibleRequests[cacheKey] = true
	}
	l.loadingIcons[cacheKey] = ctx
	l.mu.Unlock()
	go l.loadIcon(ctx, cacheKey, req, decodePx, prefetch)
	return nil
}

// Retire queued work on a page or query change. Keep decoded textures
// and the failure cooldown. A worker must still own its key to publish.
func (l *LauncherUI) retireIconWork() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.visible.Load() || len(l.loadingIcons) == 0 {
		return
	}
	l.iconCancel()
	clear(l.loadingIcons)
	clear(l.visibleRequests)
	l.iconCtx, l.iconCancel = context.WithCancel(context.Background())
}

func (l *LauncherUI) cancelIconLoads() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.iconCancel()
	clear(l.loadingIcons)
	clear(l.visibleRequests)
	clear(l.failedIcons)
}

func (l *LauncherUI) loadIcon(ctx context.Context, key string, req desktop.IconRequest, size int, prefetch bool) {
	if prefetch {
		select {
		case l.prefetchSlot <- struct{}{}:
			defer func() { <-l.prefetchSlot }()
		case <-ctx.Done():
			return
		}
	}
	select {
	case l.iconSlots <- struct{}{}:
		defer func() { <-l.iconSlots }()
	case <-ctx.Done():
		return
	}
	var bmp *ui.Bitmap
	if ctx.Err() == nil {
		desk := l.core.Desktop()
		data, hit := desk.IconCached(req)
		if !hit {
			data, _ = desk.GetIcon(ctx, req)
		}
		if len(data.Bytes) > 0 && ctx.Err() == nil {
			bmp, _ = ui.DecodeBitmapScaled(data.Bytes, size)
		}
	}
	l.mu.Lock()
	if l.loadingIcons[key] != ctx || ctx.Err() != nil || !l.visible.Load() {
		l.mu.Unlock()
		return
	}
	delete(l.loadingIcons, key)
	repaint := l.visibleRequests[key]
	delete(l.visibleRequests, key)
	if bmp == nil {
		if len(l.failedIcons) >= 512 {
			clear(l.failedIcons)
		}
		l.failedIcons[key] = time.Now().Add(30 * time.Second)
		l.mu.Unlock()
		return
	}
	l.textures.Put(key, bmp, int64(size*size*4))
	l.mu.Unlock()
	if repaint && l.iconRefreshPending.CompareAndSwap(false, true) {
		time.AfterFunc(25*time.Millisecond, func() {
			l.iconRefreshPending.Store(false)
			if l.visible.Load() {
				l.postUI(func() {
					if l.visible.Load() {
						l.iconRev.Set(l.iconRev.Peek() + 1)
					}
				})
			}
		})
	}
}

func scanStatusFromVM(vm appcore.ViewModel) scanStatusState {
	return scanStatusState{
		Active:       vm.IndexingActive,
		Stage:        vm.IndexingStage,
		SourceLabel:  vm.IndexingSourceLabel,
		ScannedCount: vm.IndexingScannedCount,
		Mode:         vm.IndexingMode,
		SummaryText:  vm.IndexingSummaryText,
	}
}

func contentStatusFromVM(vm appcore.ViewModel) contentStatusState {
	return contentStatusState{
		Active:       vm.ContentIndexingActive,
		Extracted:    vm.ContentExtractedCount,
		Pending:      vm.ContentPendingCount,
		Stage:        vm.ContentIndexingStage,
		ProgressText: vm.ContentProgressText,
	}
}

func searchStatusFromVM(vm appcore.ViewModel) searchStatusState {
	totalShown := int64(len(vm.FlatResults))
	if vm.ResultCount.Matched != nil && *vm.ResultCount.Matched > totalShown {
		totalShown = *vm.ResultCount.Matched
	}
	return searchStatusState{
		Searching:    vm.SearchInProgress || vm.LoadingApps || vm.LoadingFiles || vm.LoadingContent,
		IsEmptyInput: vm.IsEmptyInput,
		ElapsedMs:    vm.SearchElapsedMs,
		TotalShown:   totalShown,
	}
}

func toastFromVM(vm appcore.ViewModel) toastState {
	if vm.Toast == nil || vm.Toast.Message == "" {
		return toastState{}
	}
	return toastState{
		Seq:      vm.ToastSeq,
		Severity: vm.Toast.Severity,
		Message:  vm.Toast.Message,
	}
}

func indexStatusMap(list []model.IndexStatus) map[string]model.IndexStatus {
	out := make(map[string]model.IndexStatus, len(list))
	for _, st := range list {
		out[st.SourceID] = st
	}
	return out
}

func indexStatusMapsEqual(a, b map[string]model.IndexStatus) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || va.State != vb.State || va.Stage != vb.Stage || va.Counts != vb.Counts || va.Mode != vb.Mode || va.RequestedMode != vb.RequestedMode || va.FallbackReason != vb.FallbackReason || va.Reason != vb.Reason || va.ContentError != vb.ContentError || va.ContentDormant != vb.ContentDormant {
			return false
		}
	}
	return true
}

func (l *LauncherUI) renderToast(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, ts toastState) {
	if ts.Message == "" {
		return
	}
	palette := c.Theme()
	bg := palette.Surface
	fg := palette.Text
	border := sem.Divider
	switch ts.Severity {
	case "error":
		bg = sem.DangerSoft
		fg = sem.Danger
		border = sem.Danger.Alpha(0.35)
	case "warning":
		bg = sem.WarningSoft
		fg = sem.Warning
		border = sem.Warning.Alpha(0.35)
	case "success":
		border = sem.Success.Alpha(0.35)
	}
	// Reserve room for the taller of the search footer and the launchpad
	// pager. Use an opaque themed base so results do not bleed through.
	bg = bg.Over(palette.Surface.Alpha(1))
	clearance := max(32, searchFooterHeight(mat)) + float32(mat.Tokens.Padding) + 10
	ui.Overlay(func() {
		ui.Row().Key("toast-overlay").
			Role(ui.RoleStatus).
			PassThrough(true).
			Style(
				style.Position(style.Absolute),
				style.Bottom(func() float32 { return min(clearance, max(4, c.Size().Get().Height-80)) }),
				style.Left(0),
				style.Right(0),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.ZIndex(95),
			).Children(func() {
			ui.Row().Style(
				style.Padding(7, 14),
				style.Radius(16),
				style.Background(bg),
				style.BorderWidth(1),
				style.BorderColor(border),
				style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 14, Color: style.RGBA(0, 0, 0, 0.16)}),
				style.Align(style.Center),
				style.MaxWidth(func() float32 { return max(0, min(520, c.Size().Get().Width-32)) }),
				style.MinWidth(0),
			).Children(func() {
				ui.Text(ts.Message).Tooltip(ts.Message).Style(
					style.MinWidth(0),
					style.Wrap(true),
					style.TextColor(fg),
					style.FontSize(max(12, min(16, searchFooterFont(mat)))),
					style.FontWeight(style.Weight(500)),
					style.MaxLines(3),
					style.Ellipsis("…"),
				)
			})
		})
	})
	_ = uk
}

func (l *LauncherUI) loadAppFormFromEntry(ent model.AppEntry, ov *model.AppOverride) {
	l.appFormEditID.Set(ent.AppID)
	l.appFormName.Set(ent.DisplayName)
	aliasStr := ""
	catStr := ""
	pinned := false
	if ov != nil {
		aliasStr = strings.Join(ov.AllAliases(), ", ")
		catStr = ov.Category
		pinned = ov.Pinned
	}
	l.appFormAlias.Set(aliasStr)
	l.appFormKind.Set(string(ent.LaunchTarget.Kind))
	l.appFormCategory.Set(catStr)
	l.appFormPinned.Set(pinned)
	l.appFormAdvOpen.Set(false)
	l.appFormConsole.Set("auto")
	switch ent.LaunchTarget.Kind {
	case model.LaunchTargetExecutable:
		if ent.LaunchTarget.Executable != nil {
			l.appFormPath.Set(ent.LaunchTarget.Executable.Path)
			l.appFormArgs.Set(formatLaunchArgs(ent.LaunchTarget.Executable.Args))
			l.appFormCWD.Set(ent.LaunchTarget.Executable.CWD)
			l.appFormTerminal.Set(ent.LaunchTarget.Executable.RequiresTerminal)
			if ent.LaunchTarget.Executable.RequiresTerminal {
				l.appFormConsole.Set("show")
			} else if ent.LaunchTarget.Executable.HideTerminal {
				l.appFormConsole.Set("hide")
			}
		}
	case model.LaunchTargetShortcut:
		if ent.LaunchTarget.Shortcut != nil {
			l.appFormPath.Set(ent.LaunchTarget.Shortcut.Path)
			l.appFormArgs.Set("")
			l.appFormCWD.Set("")
			l.appFormTerminal.Set(false)
		}
	case model.LaunchTargetSystemApp:
		if ent.LaunchTarget.SystemApp != nil {
			l.appFormPath.Set(ent.LaunchTarget.SystemApp.PlatformID)
			l.appFormArgs.Set("")
			l.appFormCWD.Set("")
			l.appFormTerminal.Set(false)
		}
	}
}

func (l *LauncherUI) resetAppForm() {
	l.appFormEditID.Set("")
	l.appFormName.Set("")
	l.appFormAlias.Set("")
	l.appFormKind.Set(string(model.LaunchTargetExecutable))
	l.appFormPath.Set("")
	l.appFormArgs.Set("")
	l.appFormCWD.Set("")
	l.appFormTerminal.Set(false)
	l.appFormConsole.Set("auto")
	l.appFormCategory.Set("")
	l.appFormPinned.Set(false)
	l.appFormAdvOpen.Set(false)
}
