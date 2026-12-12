package mygoui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// HostHooks connects the MyGo native view to outer frameless window/dialog/backdrop/tray hooks
// provided by cmd/deziromenu (or headless ui.Tester in unit tests).
type HostHooks struct {
	OnHidePanel       func()
	OnShowPanel       func()
	OnMinimize        func()
	OnQuit            func()
	OnMaterialChanged func(model.ThemeMaterial)
	OnSurfaceChanged  func(model.SurfaceMode)
	OnLanguageChanged func(model.Language)
	PickDirectory     func(title string) (string, bool)
	PickFile          func(title string) (string, bool)
	SaveFile          func(title, defaultName string) (string, bool)
	OnDialogActive    func(active bool)
}

// LauncherUI owns all MyGo reactive UI state and renders DeziroMenu using authentic deziro-ui uikit + presets.
// It ONLY talks to appcore.Core (ViewModel snapshots + Action dispatch) and desktop.DesktopPort.
type LauncherUI struct {
	core     *appcore.Core
	hooks    HostHooks
	textures *TextureCache

	// Cached DeziroMenu squircle logo bitmap
	logoBitmap *ui.Bitmap

	// MyGo reactive signals (written ONLY on the UI thread)
	vm               *ui.Signal[*appcore.ViewModel]
	queryText        *ui.Signal[string]
	lpFilterText     *ui.Signal[string]
	focusSearch      *ui.Signal[bool]
	focusLP          *ui.Signal[bool]
	systemDark       *ui.Signal[bool]
	iconRev          *ui.Signal[uint64]
	settingsTab      *ui.Signal[string]
	recordingSurface *ui.Signal[string] // "", "search", or "launchpad"

	// Shared context menu open signals for Search rows & Launchpad tiles (deziro-ui uikit.AttachContextMenu)
	menuSignalsMu sync.Mutex
	menuSignals   map[string]*ui.Signal[bool]

	// Local UI interaction state (Spec §11.3)
	searchInput *ui.TextInputElement
	lpInput     *ui.TextInputElement
	listState   *patterns.VirtualListState
	composing   atomic.Bool
	visible     atomic.Bool
	dialogDepth atomic.Int32

	// Modal & Settings form signals
	appFormName      *ui.Signal[string]
	appFormAlias     *ui.Signal[string]
	appFormKind      *ui.Signal[string]
	appFormPath      *ui.Signal[string]
	appFormArgs      *ui.Signal[string]
	appFormCWD       *ui.Signal[string]
	appFormTerminal  *ui.Signal[bool]
	appFormCategory  *ui.Signal[string]
	appFormPinned    *ui.Signal[bool]
	appFormEditID    *ui.Signal[string]
	appFormLoadedRev uint64

	catNewName          *ui.Signal[string]
	resetRankingChk     *ui.Signal[bool]
	onboardingRoots     *ui.Signal[*[]string]
	onboardingCRoots    *ui.Signal[*[]string]
	onboardingFmts      *ui.Signal[*[]string]
	lastAppliedMaterial model.ThemeMaterial
	lastAppliedSurface  model.SurfaceMode
	lastAppliedLocale   model.Language
	lastThemeKey        string

	// Subscription & icon loading state
	mu           sync.Mutex
	uiCtx        *ui.Context
	lastRev      uint64
	lastHideSeq  uint64
	unsub        func()
	loadingIcons map[string]struct{}
	syncingQuery bool
	syncingLP    bool
}

// NewLauncherUI creates a LauncherUI bound to an existing AppCore instance.
func NewLauncherUI(core *appcore.Core, hooks HostHooks) *LauncherUI {
	initial := core.Snapshot()
	defaultRoots := make([]string, 0, len(initial.SuggestedRoots))
	for _, r := range initial.SuggestedRoots {
		if r.Recommended && r.NativePath != "" {
			defaultRoots = append(defaultRoots, r.NativePath)
		}
	}
	emptyCRoots := make([]string, 0)
	defaultFmts := []string{"txt", "md", "pdf", "docx", "xlsx", "pptx", "code"}

	var logoBmp *ui.Bitmap
	if bmp, err := ui.DecodeBitmapScaled(AppIconPNG(), 64); err == nil {
		logoBmp = bmp
	}

	budget := model.DefaultResourceLimits().GPUTextureBudgetBytes
	if budget <= 0 {
		budget = 32 * 1024 * 1024
	}

	l := &LauncherUI{
		core:             core,
		hooks:            hooks,
		textures:         NewTextureCache(budget),
		logoBitmap:       logoBmp,
		vm:               ui.NewSignal(&initial),
		queryText:        ui.NewSignal(initial.RawQuery),
		lpFilterText:     ui.NewSignal(initial.Launchpad.FilterQuery),
		focusSearch:      ui.NewSignal(true),
		focusLP:          ui.NewSignal(false),
		systemDark:       ui.NewSignal(false),
		iconRev:          ui.NewSignal(uint64(0)),
		settingsTab:      ui.NewSignal("appearance"),
		recordingSurface: ui.NewSignal(""),
		menuSignals:      make(map[string]*ui.Signal[bool]),
		listState:        &patterns.VirtualListState{},
		appFormName:      ui.NewSignal(""),
		appFormAlias:     ui.NewSignal(""),
		appFormKind:      ui.NewSignal(string(model.LaunchTargetExecutable)),
		appFormPath:      ui.NewSignal(""),
		appFormArgs:      ui.NewSignal(""),
		appFormCWD:       ui.NewSignal(""),
		appFormTerminal:  ui.NewSignal(false),
		appFormCategory:  ui.NewSignal(""),
		appFormPinned:    ui.NewSignal(false),
		appFormEditID:    ui.NewSignal(""),
		catNewName:       ui.NewSignal(""),
		resetRankingChk:  ui.NewSignal(false),
		onboardingRoots:  ui.NewSignal(&defaultRoots),
		onboardingCRoots: ui.NewSignal(&emptyCRoots),
		onboardingFmts:   ui.NewSignal(&defaultFmts),
		loadingIcons:     make(map[string]struct{}),
	}
	l.visible.Store(true)
	return l
}

// contextMenuSignal returns a stable *ui.Signal[bool] keyed by item/tile ID for uikit.AttachContextMenu.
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

// OpenContextMenuFor programmatically opens the right-click context menu for a given key (used in QA/smoke capture).
func (l *LauncherUI) OpenContextMenuFor(key string) {
	l.postUI(func() {
		sig := l.contextMenuSignal(key)
		sig.Set(true)
	})
}

// CloseAllContextMenus closes any open right-click context menu.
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

// SetSystemDark updates the detected OS dark-mode preference on the UI thread.
func (l *LauncherUI) SetSystemDark(dark bool) {
	l.postUI(func() {
		l.systemDark.Set(dark)
	})
}

// SetSettingsTab selects a specific section inside the Settings rail ("appearance", "startup", "sources", "history", "updates").
func (l *LauncherUI) SetSettingsTab(tab string) {
	if tab == "" {
		return
	}
	l.postUI(func() {
		l.settingsTab.Set(tab)
	})
}

// NotifyShown updates local visibility and focuses the active tab's input.
// Note: Window.Show() and Window.Focus() MUST already have been called synchronously
// inside the native activation callback (AC-UX-06) before calling this.
func (l *LauncherUI) NotifyShown() {
	l.visible.Store(true)
	l.core.Dispatch(appcore.Action{Type: appcore.ActionPanelShown})
	l.postUI(func() {
		snap := l.vm.Peek()
		if snap.Surface == model.SurfaceLaunchpad {
			l.focusLP.Set(true)
			if l.lpInput != nil {
				l.lpInput.Focus()
			}
		} else {
			l.focusSearchAndSelect()
		}
	})
}

// NotifyHidden updates local visibility, stops transient work, and releases GPU icon textures (Spec §9.3).
func (l *LauncherUI) NotifyHidden() {
	l.visible.Store(false)
	l.CloseAllContextMenus()
	l.textures.ReleaseAll()
	l.mu.Lock()
	clear(l.loadingIcons)
	l.mu.Unlock()
	l.core.Dispatch(appcore.Action{Type: appcore.ActionPanelHidden})
}

// HasActiveOverlay reports whether a modal, native file picker, context menu, hotkey recorder, or IME is active
// so click-outside-hide will NOT prematurely dismiss the launcher panel (Spec §2.2).
func (l *LauncherUI) HasActiveOverlay() bool {
	if l.dialogDepth.Load() > 0 || l.composing.Load() || l.HasOpenContextMenu() {
		return true
	}
	if l.recordingSurface.Peek() != "" {
		return true
	}
	snap := l.core.Snapshot()
	if snap.Modal != appcore.ModalNone {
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

// Close unsubscribes from AppCore and releases cached GPU textures.
func (l *LauncherUI) Close() {
	l.mu.Lock()
	unsub := l.unsub
	l.unsub = nil
	l.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	l.textures.ReleaseAll()
}

// Content returns the MyGo ui.Content for mygo.WindowOptions.Content.
func (l *LauncherUI) Content() *ui.Content {
	return ui.View(l.Render)
}

// Render mounts the root DeziroMenu native UI view (called once per window or ui.Tester).
func (l *LauncherUI) Render() {
	c := ui.Current()
	l.mu.Lock()
	l.uiCtx = c
	if l.unsub == nil {
		l.unsub = l.core.Subscribe(func(snap appcore.ViewModel) {
			cp := snap
			l.postUI(func() {
				l.applySnapshotOnUI(cp)
			})
		})
	}
	l.mu.Unlock()

	l.postUI(func() {
		l.applySnapshotOnUI(l.core.Snapshot())
	})

	// Register window-level §9.1 shortcuts + Launchpad paging + interactive hotkey recording shortcuts
	l.registerShortcuts()

	ui.Dynamic(func() {
		snapPtr := l.vm.Get()
		if snapPtr == nil {
			return
		}
		vm := *snapPtr
		sysDark := l.systemDark.Get()
		prefs := l.appearancePrefs(vm)
		uk, kit, mat := BuildDeziroKit(prefs, sysDark)
		loc := i18n.New(vm.ActiveLocale, "")

		// Apply authentic deziro-ui theme tokens ONLY when material/dark/scale changes (never inside reactive loop!)
		themeKey := fmt.Sprintf("%s:%v:%d", mat.Material, mat.Dark, mat.Tokens.FontSize)
		if l.lastThemeKey != themeKey {
			l.lastThemeKey = themeKey
			uk.Apply(c)
		}
		palette := kit.Theme(c)
		sem := DeriveSemanticColors(mat.Dark, palette)

		// Single unified window surface (ZERO card-inside-card nesting!)
		root := ui.Column().Key("deziromenu-root").
			Role(ui.RoleRegion).
			Label(loc.T("app.name")).
			Style(
				style.Width(style.Percent(100)),
				style.Height(style.Percent(100)),
				style.MinHeight(0),
				style.Background(mat.CanvasBg),
				style.TextColor(palette.Text),
				style.Font(deziroFontStack),
				style.FontSize(float32(mat.Tokens.FontSize)),
				style.Overflow(style.Clip),
			)

		root.Children(func() {
			// 1. Custom dezirclip-style frameless top bar (shared across ALL views!)
			l.renderDezirclipTopBar(c, uk, mat, sem, loc, vm)

			// 2. Active view content directly inside the single window backdrop (no wrapper card!)
			ui.Column().Key("deziromenu-body").
				Style(
					style.Grow(1),
					style.Width(style.Percent(100)),
					style.MinHeight(0),
					style.Overflow(style.Clip),
				).Children(func() {
				switch vm.ActiveView {
				case appcore.ViewOnboarding:
					l.renderOnboardingView(c, uk, kit, mat, sem, loc, vm)
				case appcore.ViewSettings:
					l.renderSettingsView(c, uk, kit, mat, sem, loc, vm)
				case appcore.ViewDiagnostics:
					l.renderDiagnosticsView(c, uk, kit, mat, sem, loc, vm)
				default:
					if vm.Surface == model.SurfaceLaunchpad {
						l.renderLaunchpadView(c, uk, kit, mat, sem, loc, vm)
					} else {
						l.renderSearchView(c, uk, kit, mat, sem, loc, vm)
					}
				}
			})

			// 3. Modals & non-focus-stealing toast
			l.renderModals(c, uk, kit, mat, sem, loc, vm)
			l.renderToast(c, uk, mat, sem, vm)
		})
	})
}

func (l *LauncherUI) appearancePrefs(vm appcore.ViewModel) AppearancePrefs {
	mat := vm.ResolvedMaterial
	if !mat.IsValid() || mat == model.MaterialSystem {
		mat = ResolveMaterial(vm.Material)
	}
	scheme := vm.ColorScheme
	if scheme == "" {
		scheme = ParseThemeMode(vm.Config.Appearance.Theme)
	}
	blur := false
	if vm.Capabilities.Desktop != nil {
		blur = vm.Capabilities.Desktop.BlurAvailable
	}
	return AppearancePrefs{
		Material:      mat,
		ThemeMode:     scheme,
		Density:       ParseDensity(vm.Config.Appearance.Density),
		FontScale:     float32(vm.Config.Appearance.FontScale),
		ReducedMotion: vm.Config.Appearance.ReducedMotion,
		BlurAvailable: blur,
	}
}

func (l *LauncherUI) postUI(fn func()) {
	l.mu.Lock()
	c := l.uiCtx
	l.mu.Unlock()
	if c != nil {
		c.Post(fn)
		return
	}
	fn()
}

func (l *LauncherUI) applySnapshotOnUI(snap appcore.ViewModel) {
	if snap.Revision < l.lastRev {
		return
	}
	l.lastRev = snap.Revision

	// Sync Search text input when AppCore updated query externally
	if snap.RawQuery != l.queryText.Peek() && !l.composing.Load() {
		l.syncingQuery = true
		l.queryText.Set(snap.RawQuery)
		l.syncingQuery = false
	}

	// Sync Launchpad filter input
	if snap.Launchpad.FilterQuery != l.lpFilterText.Peek() && !l.composing.Load() {
		l.syncingLP = true
		l.lpFilterText.Set(snap.Launchpad.FilterQuery)
		l.syncingLP = false
	}

	// Notify host window when resolved Material changes so native OS Vibrancy updates live
	effectiveMat := snap.ResolvedMaterial
	if !effectiveMat.IsValid() || effectiveMat == model.MaterialSystem {
		effectiveMat = ResolveMaterial(snap.Material)
	}
	if effectiveMat != l.lastAppliedMaterial {
		l.lastAppliedMaterial = effectiveMat
		if l.hooks.OnMaterialChanged != nil {
			l.hooks.OnMaterialChanged(effectiveMat)
		}
	}

	// Notify host when active surface tab changes
	if snap.Surface != "" && snap.Surface != l.lastAppliedSurface {
		l.lastAppliedSurface = snap.Surface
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

	// Sync modal form signals once when Add/Edit app modal opens
	if (snap.Modal == appcore.ModalAddApp || snap.Modal == appcore.ModalEditApp) && l.appFormLoadedRev != snap.Revision {
		if snap.EditingApp != nil {
			l.loadAppFormFromEntry(*snap.EditingApp, snap.EditingAppOverride)
			l.appFormLoadedRev = snap.Revision
		} else if snap.Modal == appcore.ModalAddApp && l.appFormEditID.Peek() != "" {
			l.resetAppForm()
			l.appFormLoadedRev = snap.Revision
		}
	}
	if snap.Modal == appcore.ModalNone {
		l.appFormLoadedRev = 0
	}

	cp := snap
	l.vm.Set(&cp)

	// Pre-warm icons for current and adjacent Launchpad pages asynchronously so page switching is instant!
	if snap.ActiveView == appcore.ViewLauncher && snap.Surface == model.SurfaceLaunchpad {
		l.prewarmLaunchpadIcons(snap)
	}

	// Honor panel hide signals from AppCore
	if snap.PanelHideSeq > l.lastHideSeq {
		l.lastHideSeq = snap.PanelHideSeq
		if l.hooks.OnHidePanel != nil {
			l.hooks.OnHidePanel()
		}
	}
}

func (l *LauncherUI) prewarmLaunchpadIcons(vm appcore.ViewModel) {
	if !l.visible.Load() {
		return
	}
	lp := vm.Launchpad
	if len(lp.AllFilteredApps) == 0 || lp.PageSize <= 0 {
		return
	}
	startPage := lp.Page - 1
	if startPage < 0 {
		startPage = 0
	}
	endPage := lp.Page + 1
	if endPage >= lp.TotalPages {
		endPage = lp.TotalPages - 1
	}
	startIdx := startPage * lp.PageSize
	endIdx := (endPage + 1) * lp.PageSize
	if endIdx > len(lp.AllFilteredApps) {
		endIdx = len(lp.AllFilteredApps)
	}
	if startIdx < endIdx {
		for _, app := range lp.AllFilteredApps[startIdx:endIdx] {
			_ = l.resolveItemIcon(app.SearchItem, 48)
		}
	}
}

func (l *LauncherUI) focusSearchAndSelect() {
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
	// Ctrl+L: focus & select active input (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.KeyL, func() {
		if l.tryCaptureRecordedCombo(ui.Ctrl, ui.KeyL) {
			return
		}
		vm := l.vm.Peek()
		if vm.ActiveView != appcore.ViewLauncher {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
		}
		if vm.Surface == model.SurfaceLaunchpad {
			l.focusLP.Set(true)
			if l.lpInput != nil {
				l.lpInput.Focus()
			}
			return
		}
		l.focusSearchAndSelect()
	})

	// Alt+Space / Ctrl+Space / Alt+L / Ctrl+Shift+Space common combo recording capture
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
	} {
		pair := pair
		ui.Shortcut(pair.mods, pair.key, func() {
			l.tryCaptureRecordedCombo(pair.mods, pair.key)
		})
	}

	// Ctrl+1..4: switch scope on Search tab (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.Key1, func() {
		if l.tryCaptureRecordedCombo(ui.Ctrl, ui.Key1) {
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
	})
	ui.Shortcut(ui.Ctrl, ui.Key2, func() {
		if l.tryCaptureRecordedCombo(ui.Ctrl, ui.Key2) {
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	})
	ui.Shortcut(ui.Ctrl, ui.Key3, func() {
		if l.tryCaptureRecordedCombo(ui.Ctrl, ui.Key3) {
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeFiles})
	})
	ui.Shortcut(ui.Ctrl, ui.Key4, func() {
		if l.tryCaptureRecordedCombo(ui.Ctrl, ui.Key4) {
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeContent})
	})

	// Ctrl+Tab / Ctrl+Shift+Tab: cycle scope (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.KeyTab, func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: 1})
	})
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyTab, func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: -1})
	})

	// Launchpad instant paging via Left/Right/PageUp/PageDown
	ui.Shortcut(0, ui.KeyPageUp, func() {
		if l.vm.Peek().Surface == model.SurfaceLaunchpad {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: -1})
		}
	})
	ui.Shortcut(0, ui.KeyPageDown, func() {
		if l.vm.Peek().Surface == model.SurfaceLaunchpad {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: 1})
		}
	})
	ui.Shortcut(0, ui.KeyLeft, func() {
		if l.vm.Peek().Surface == model.SurfaceLaunchpad && l.vm.Peek().ActiveView == appcore.ViewLauncher && strings.TrimSpace(l.lpFilterText.Peek()) == "" {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: -1})
		}
	})
	ui.Shortcut(0, ui.KeyRight, func() {
		if l.vm.Peek().Surface == model.SurfaceLaunchpad && l.vm.Peek().ActiveView == appcore.ViewLauncher && strings.TrimSpace(l.lpFilterText.Peek()) == "" {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: 1})
		}
	})

	// Ctrl+Enter: reveal selected file/entry (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.KeyEnter, func() {
		if l.composing.Load() {
			return
		}
		l.executeSelected(model.ActionReveal)
	})

	// Ctrl+Shift+C: copy path or explicit App ID (Spec §9.1, ACT-002)
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyC, func() {
		l.executeSelectedCopy()
	})

	// Escape: cancel recording / close context menu / IME first / modal / secondary view / hide panel
	ui.Shortcut(0, ui.KeyEscape, func() {
		if l.composing.Load() {
			return
		}
		if l.recordingSurface.Peek() != "" {
			l.recordingSurface.Set("")
			return
		}
		if l.HasOpenContextMenu() {
			l.CloseAllContextMenus()
			return
		}
		l.handleEscape()
	})
}

func (l *LauncherUI) tryCaptureRecordedCombo(mods ui.Modifiers, k ui.Key) bool {
	surfaceStr := l.recordingSurface.Peek()
	if surfaceStr == "" {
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
	surface := model.SurfaceSearch
	if surfaceStr == string(model.SurfaceLaunchpad) {
		surface = model.SurfaceLaunchpad
	}
	binding := model.HotkeyBinding{
		Trigger: model.HotkeyTriggerCombo,
		Combo:   combo,
	}
	l.recordingSurface.Set("")
	l.core.Dispatch(appcore.Action{
		Type:          appcore.ActionSetSurfaceHotkey,
		Surface:       surface,
		HotkeyBinding: &binding,
	})
	return true
}

func uiKeyToAcceleratorName(k ui.Key) string {
	switch k {
	case ui.KeySpace:
		return "Space"
	case ui.KeyTab:
		return "Tab"
	case ui.KeyEnter:
		return "Enter"
	case ui.KeyL:
		return "L"
	case ui.Key1:
		return "1"
	case ui.Key2:
		return "2"
	case ui.Key3:
		return "3"
	case ui.Key4:
		return "4"
	}
	return ""
}

// handleSearchTextKey handles navigation & shortcuts inside the SearchField.
// CRITICAL (Spec QRY-006 / AC-UX-01): NEVER hijack keys during active IME composition!
func (l *LauncherUI) handleSearchTextKey(k ui.TextKey) bool {
	if l.composing.Load() || (l.searchInput != nil && l.searchInput.Composing()) {
		return false
	}
	switch k.Key {
	case ui.KeyDown:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionMoveSelection, MoveDelta: 1})
		return true
	case ui.KeyUp:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionMoveSelection, MoveDelta: -1})
		return true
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
	if k.Mods&ui.Ctrl != 0 || k.Mods&ui.Super != 0 {
		switch k.Key {
		case ui.Key1:
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
			return true
		case ui.Key2:
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
			return true
		case ui.Key3:
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeFiles})
			return true
		case ui.Key4:
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeContent})
			return true
		case ui.KeyTab:
			delta := 1
			if k.Mods&ui.Shift != 0 {
				delta = -1
			}
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: delta})
			return true
		case ui.KeyC:
			if k.Mods&ui.Shift != 0 {
				l.executeSelectedCopy()
				return true
			}
		}
	}
	return false
}

// handleLaunchpadTextKey handles keys inside Launchpad's inline filter field (IME-safe!).
func (l *LauncherUI) handleLaunchpadTextKey(k ui.TextKey) bool {
	if l.composing.Load() || (l.lpInput != nil && l.lpInput.Composing()) {
		return false
	}
	snap := l.vm.Peek()
	switch k.Key {
	case ui.KeyEscape:
		if strings.TrimSpace(l.lpFilterText.Peek()) != "" {
			l.lpFilterText.Set("")
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadFilter, Query: ""})
			return true
		}
		l.handleEscape()
		return true
	case ui.KeyEnter:
		if len(snap.Launchpad.PageApps) > 0 {
			l.core.Dispatch(appcore.Action{
				Type:       appcore.ActionInvokeItem,
				ResultID:   snap.Launchpad.PageApps[0].SearchItem.ResultID,
				ItemAction: model.ActionLaunch,
			})
			return true
		}
	case ui.KeyPageDown:
		if snap.Launchpad.Page+1 < snap.Launchpad.TotalPages {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: 1})
			return true
		}
	case ui.KeyPageUp:
		if snap.Launchpad.Page > 0 {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: -1})
			return true
		}
	}
	return false
}

func (l *LauncherUI) handleEscape() {
	snap := l.vm.Peek()
	if snap.Modal != appcore.ModalNone {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
		return
	}
	if snap.ActiveView == appcore.ViewSettings || snap.ActiveView == appcore.ViewDiagnostics {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
		return
	}
	if snap.ActiveView == appcore.ViewLauncher && snap.Surface != model.SurfaceLaunchpad && strings.TrimSpace(snap.RawQuery) != "" {
		l.queryText.Set("")
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetQuery, Query: ""})
		return
	}
	if l.hooks.OnHidePanel != nil {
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

// buildItemContextActions constructs localized uikit.MenuAction entries for a Search result row right-click menu.
func (l *LauncherUI) buildItemContextActions(loc i18n.Localizer, item model.SearchItem, isPinned bool) []uikit.MenuAction {
	var actions []uikit.MenuAction
	for _, act := range item.AvailableActions {
		act := act
		label := ActionLabelLoc(loc, act)
		if act == model.ActionPin && isPinned {
			label = loc.T("action.unpin")
		}
		actions = append(actions, uikit.MenuAction{
			Label: label,
			Run: func() {
				l.dispatchItemAction(item, act, isPinned)
			},
		})
	}
	return actions
}

// buildAppTileContextActions constructs localized uikit.MenuAction entries for a Launchpad app tile right-click menu.
func (l *LauncherUI) buildAppTileContextActions(loc i18n.Localizer, app appcore.AppItemView) []uikit.MenuAction {
	pinLabel := loc.T("action.pin")
	if app.Override.Pinned {
		pinLabel = loc.T("action.unpin")
	}
	actions := []uikit.MenuAction{
		{
			Label: loc.T("action.launch"),
			Run: func() {
				l.core.Dispatch(appcore.Action{
					Type:       appcore.ActionInvokeItem,
					ResultID:   app.SearchItem.ResultID,
					ItemAction: model.ActionLaunch,
				})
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
	if app.Entry.SourceKind == model.AppSourceManual {
		actions = append(actions, uikit.MenuAction{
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
	actions = append(actions, uikit.MenuAction{
		Label: loc.T("action.hide_app"),
		Run: func() {
			l.core.Dispatch(appcore.Action{
				Type:  appcore.ActionHideApp,
				AppID: app.Entry.AppID,
			})
		},
	})
	return actions
}

func (l *LauncherUI) dispatchItemAction(item model.SearchItem, act model.ActionKind, isPinned bool) {
	switch act {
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
	if l.hooks.PickFile == nil {
		return
	}
	go func() {
		l.withNativeDialog(func() {
			if p, ok := l.hooks.PickFile(title); ok && p != "" {
				l.postUI(func() { onPicked(p) })
			}
		})
	}()
}

func (l *LauncherUI) saveFile(title, defaultName string, onPicked func(path string)) {
	if l.hooks.SaveFile == nil {
		return
	}
	go func() {
		l.withNativeDialog(func() {
			if p, ok := l.hooks.SaveFile(title, defaultName); ok && p != "" {
				l.postUI(func() { onPicked(p) })
			}
		})
	}()
}

func (l *LauncherUI) resolveItemIcon(item model.SearchItem, size int) *ui.Bitmap {
	if size <= 0 {
		size = 32
	}
	target := item.NativePath
	kind := "file"
	if item.Kind == model.ItemKindApp {
		kind = "app"
		if item.AppID != "" {
			target = item.AppID
		}
	} else if item.Kind == model.ItemKindFolder {
		kind = "folder"
	}
	if target == "" {
		return nil
	}
	cacheKey := fmt.Sprintf("%s:%d:%s", kind, size, target)
	if bmp, ok := l.textures.Get(cacheKey); ok {
		return bmp
	}

	desk := l.core.Desktop()
	if desk == nil || !l.visible.Load() {
		return nil
	}

	l.mu.Lock()
	if _, pending := l.loadingIcons[cacheKey]; pending {
		l.mu.Unlock()
		return nil
	}
	l.loadingIcons[cacheKey] = struct{}{}
	l.mu.Unlock()

	go func() {
		defer func() {
			l.mu.Lock()
			delete(l.loadingIcons, cacheKey)
			l.mu.Unlock()
		}()
		if !l.visible.Load() {
			return
		}
		iconPath := item.NativePath
		if iconPath == "" {
			iconPath = item.IconRef
		}
		if iconPath == "" && item.Kind == model.ItemKindApp && item.AppID != "" {
			iconPath = item.DisplayPath
		}
		data, err := desk.GetIcon(context.Background(), desktop.IconRequest{
			Key:  cacheKey,
			Path: iconPath,
			Ext:  item.Extension,
			Size: size,
		})
		if err != nil || len(data.Bytes) == 0 {
			return
		}
		bmp, err := ui.DecodeBitmapScaled(data.Bytes, size)
		if err != nil {
			return
		}
		estBytes := int64(size * size * 4)
		l.textures.Put(cacheKey, bmp, estBytes)
		l.postUI(func() {
			l.iconRev.Set(l.iconRev.Peek() + 1)
		})
	}()
	return nil
}

func (l *LauncherUI) renderToast(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, vm appcore.ViewModel) {
	if vm.Toast == nil || vm.Toast.Message == "" {
		return
	}
	ui.Box().Key("toast-overlay").
		Role(ui.RoleStatus).
		Style(
			style.Position(style.Absolute),
			style.Bottom(14),
			style.Right(18),
			style.ZIndex(90),
		).Children(func() {
		uk.Toast(c, vm.Toast.Message)
	})
	_ = mat
	_ = sem
}

func (l *LauncherUI) loadAppFormFromEntry(ent model.AppEntry, ov *model.AppOverride) {
	l.appFormEditID.Set(ent.AppID)
	l.appFormName.Set(ent.DisplayName)
	aliasStr := ""
	catStr := ""
	pinned := false
	if ov != nil {
		if len(ov.Aliases) > 0 {
			aliasStr = strings.Join(ov.Aliases, ", ")
		} else {
			aliasStr = ov.Alias
		}
		catStr = ov.Category
		pinned = ov.Pinned
	}
	l.appFormAlias.Set(aliasStr)
	l.appFormKind.Set(string(ent.LaunchTarget.Kind))
	l.appFormCategory.Set(catStr)
	l.appFormPinned.Set(pinned)
	switch ent.LaunchTarget.Kind {
	case model.LaunchTargetExecutable:
		if ent.LaunchTarget.Executable != nil {
			l.appFormPath.Set(ent.LaunchTarget.Executable.Path)
			l.appFormArgs.Set(strings.Join(ent.LaunchTarget.Executable.Args, " "))
			l.appFormCWD.Set(ent.LaunchTarget.Executable.CWD)
			l.appFormTerminal.Set(ent.LaunchTarget.Executable.RequiresTerminal)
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
	l.appFormCategory.Set("")
	l.appFormPinned.Set(false)
}
