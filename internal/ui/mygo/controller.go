package mygoui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// HostHooks connects the MyGo native view to outer window/dialog/backdrop lifecycle hooks
// provided by cmd/deziromenu (or headless ui.Tester in unit tests).
type HostHooks struct {
	OnHidePanel       func()
	OnShowPanel       func()
	OnQuit            func()
	OnMaterialChanged func(model.ThemeMaterial)
	OnSurfaceChanged  func(model.SurfaceMode)
	PickDirectory     func(title string) (string, bool)
	PickFile          func(title string) (string, bool)
	SaveFile          func(title, defaultName string) (string, bool)
	OnDialogActive    func(active bool)
}

// LauncherUI owns all MyGo reactive UI state and renders DeziroMenu using compiled deziro-ui Native themes.
// It ONLY talks to appcore.Core (ViewModel snapshots + Action dispatch) and desktop.DesktopPort.
type LauncherUI struct {
	core     *appcore.Core
	hooks    HostHooks
	textures *TextureCache

	// Cached DeziroMenu squircle logo bitmap
	logoBitmap *ui.Bitmap

	// MyGo reactive signals (written ONLY on the UI thread)
	vm           *ui.Signal[*appcore.ViewModel]
	queryText    *ui.Signal[string]
	lpFilterText *ui.Signal[string]
	focusSearch  *ui.Signal[bool]
	focusLP      *ui.Signal[bool]
	systemDark   *ui.Signal[bool]
	iconRev      *ui.Signal[uint64]
	settingsTab  *ui.Signal[string]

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

	catNewName           *ui.Signal[string]
	searchComboDraft     *ui.Signal[string]
	launchpadComboDraft  *ui.Signal[string]
	resetRankingChk      *ui.Signal[bool]
	onboardingRoots      *ui.Signal[*[]string]
	onboardingCRoots     *ui.Signal[*[]string]
	onboardingFmts       *ui.Signal[*[]string]
	lastAppliedMaterial  model.ThemeMaterial
	lastAppliedSurface   model.SurfaceMode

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

// NewLauncherUI creates the native MyGo UI controller bound to core.
func NewLauncherUI(core *appcore.Core, hooks HostHooks) *LauncherUI {
	initial := core.Snapshot()
	sysDark := false
	if core.Desktop() != nil {
		sysDark = strings.EqualFold(core.Desktop().SystemTheme(context.Background()), "dark")
	}

	budget := initial.Config.Advanced.GPUTextureBudgetBytes
	if budget <= 0 {
		budget = model.DefaultResourceLimits().GPUTextureBudgetBytes
	}

	defaultRoots := make([]string, 0, len(initial.SuggestedRoots))
	for _, r := range initial.SuggestedRoots {
		if r.Recommended && r.NativePath != "" {
			defaultRoots = append(defaultRoots, r.NativePath)
		}
	}
	defaultFmts := []string{"text", "html", "pdf", "ooxml"}
	emptyCRoots := []string{}
	initialCopy := initial

	logoBmp, _ := ui.DecodeBitmapScaled(AppIconPNG(), 64)

	searchCombo := initial.SearchHotkey.Combo
	if searchCombo == "" {
		searchCombo = desktop.DefaultHotkey
	}
	lpCombo := initial.LaunchpadHotkey.Combo
	if lpCombo == "" {
		lpCombo = "Ctrl+Alt+Space"
	}

	l := &LauncherUI{
		core:                core,
		hooks:               hooks,
		textures:            NewTextureCache(budget),
		logoBitmap:          logoBmp,
		vm:                  ui.NewSignal(&initialCopy),
		queryText:           ui.NewSignal(initial.RawQuery),
		lpFilterText:        ui.NewSignal(initial.Launchpad.FilterQuery),
		focusSearch:         ui.NewSignal(false),
		focusLP:             ui.NewSignal(false),
		systemDark:          ui.NewSignal(sysDark),
		iconRev:             ui.NewSignal(uint64(0)),
		settingsTab:         ui.NewSignal("appearance"),
		listState:           &patterns.VirtualListState{},
		appFormName:         ui.NewSignal(""),
		appFormAlias:        ui.NewSignal(""),
		appFormKind:         ui.NewSignal(string(model.LaunchTargetExecutable)),
		appFormPath:         ui.NewSignal(""),
		appFormArgs:         ui.NewSignal(""),
		appFormCWD:          ui.NewSignal(""),
		appFormTerminal:     ui.NewSignal(false),
		appFormCategory:     ui.NewSignal(""),
		appFormPinned:       ui.NewSignal(false),
		appFormEditID:       ui.NewSignal(""),
		catNewName:          ui.NewSignal(""),
		searchComboDraft:    ui.NewSignal(searchCombo),
		launchpadComboDraft: ui.NewSignal(lpCombo),
		resetRankingChk:     ui.NewSignal(false),
		onboardingRoots:     ui.NewSignal(&defaultRoots),
		onboardingCRoots:    ui.NewSignal(&emptyCRoots),
		onboardingFmts:      ui.NewSignal(&defaultFmts),
		lastAppliedMaterial: initial.Material,
		lastAppliedSurface:  initial.Surface,
		loadingIcons:        make(map[string]struct{}),
		lastRev:             initial.Revision,
		lastHideSeq:         initial.PanelHideSeq,
	}
	l.visible.Store(true)
	return l
}

// SetSystemDark updates the detected OS dark-mode preference on the UI thread.
func (l *LauncherUI) SetSystemDark(dark bool) {
	l.postUI(func() {
		l.systemDark.Set(dark)
	})
}

// SetSettingsTab selects a specific tab inside the Settings view ("appearance", "startup", "sources", "history", "updates").
func (l *LauncherUI) SetSettingsTab(tab string) {
	if tab == "" {
		return
	}
	l.postUI(func() {
		l.settingsTab.Set(tab)
	})
}

// NotifyShown updates local visibility and focuses the active surface's input.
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
	l.textures.ReleaseAll()
	l.mu.Lock()
	clear(l.loadingIcons)
	l.mu.Unlock()
	l.core.Dispatch(appcore.Action{Type: appcore.ActionPanelHidden})
}

// HasActiveOverlay reports whether a modal, native file picker, or IME composition is active
// so click-outside-hide will NOT prematurely dismiss the launcher panel (Spec §2.2).
func (l *LauncherUI) HasActiveOverlay() bool {
	if l.dialogDepth.Load() > 0 || l.composing.Load() {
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
		l.unsub = l.core.Subscribe(l.onViewModel)
	}
	l.mu.Unlock()

	// Sync initial snapshot asynchronously on the next UI turn so we never write signals inside Render().
	l.postUI(func() {
		l.applySnapshotOnUI(l.core.Snapshot())
	})

	// Window-level §9.1 + Launchpad paging shortcuts.
	l.registerShortcuts()

	// Root themed canvas styled by active compiled deziro-ui material × Light/Dark.
	root := ui.Column().Key("deziromenu-root").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				kit, mat := l.activeKit()
				p := kit.Theme(c)
				return style.Of(
					mat.ApplyCanvasStyle(),
					style.TextColor(p.Text),
					style.Font(p.Font),
					style.FontSize(float32(mat.Tokens.FontSize)),
				)
			}),
		)

	root.Children(func() {
		ui.Dynamic(func() {
			vm := *l.vm.Get()
			kit, mat := l.activeKit()
			sem := DeriveSemanticColors(kit.Theme(c))
			loc := l.localizerFor(vm)

			kit.Scope(c).Style(
				style.Width(style.Percent(100)),
				style.Height(style.Percent(100)),
				style.MinHeight(0),
			).Children(func() {
				switch vm.ActiveView {
				case appcore.ViewOnboarding:
					l.renderOnboardingView(c, kit, mat, sem, loc, vm)
				case appcore.ViewSettings:
					l.renderSettingsView(c, kit, mat, sem, loc, vm)
				case appcore.ViewDiagnostics:
					l.renderDiagnosticsView(c, kit, mat, sem, loc, vm)
				default:
					if vm.Surface == model.SurfaceLaunchpad {
						l.renderLaunchpadView(c, kit, mat, sem, loc, vm)
					} else {
						l.renderSearchView(c, kit, mat, sem, loc, vm)
					}
				}

				// Modals render over the current view while keeping the panel open (Spec §2.2).
				l.renderModals(c, kit, mat, sem, loc, vm)
			})
		})
	})
}

func (l *LauncherUI) localizerFor(vm appcore.ViewModel) i18n.Localizer {
	if vm.ActiveLocale != "" && vm.ActiveLocale != model.LangSystem {
		return i18n.Localizer{Locale: vm.ActiveLocale}
	}
	return i18n.New(vm.Language, "")
}

func (l *LauncherUI) activeKit() (controls.Kit, MaterialSpec) {
	vm := *l.vm.Get()
	blur := true
	if vm.Capabilities.Desktop != nil {
		blur = vm.Capabilities.Desktop.BlurAvailable
	}
	mat := vm.Material
	if !mat.IsValid() {
		mat = ParseMaterial(string(vm.Config.Appearance.Material))
	}
	scheme := vm.ColorScheme
	if !scheme.IsValid() {
		scheme = ParseThemeMode(vm.Config.Appearance.Theme)
	}
	prefs := AppearancePrefs{
		Material:      mat,
		ThemeMode:     scheme,
		Density:       ParseDensity(vm.Config.Appearance.Density),
		FontScale:     float32(vm.Config.Appearance.FontScale),
		ReducedMotion: vm.Config.Appearance.ReducedMotion,
		BlurAvailable: blur,
	}
	return BuildMaterialKit(prefs, l.systemDark.Get())
}

func (l *LauncherUI) onViewModel(next appcore.ViewModel) {
	l.postUI(func() {
		l.applySnapshotOnUI(next)
	})
}

func (l *LauncherUI) applySnapshotOnUI(next appcore.ViewModel) {
	if next.Revision < l.lastRev {
		return
	}
	l.lastRev = next.Revision

	// Synchronize search input text if AppCore changed RawQuery.
	if !l.composing.Load() && l.queryText.Peek() != next.RawQuery {
		l.syncingQuery = true
		l.queryText.Set(next.RawQuery)
		l.syncingQuery = false
	}

	// Synchronize launchpad filter text if AppCore changed Launchpad.FilterQuery.
	if !l.composing.Load() && l.lpFilterText.Peek() != next.Launchpad.FilterQuery {
		l.syncingLP = true
		l.lpFilterText.Set(next.Launchpad.FilterQuery)
		l.syncingLP = false
	}

	// Notify host window if material or surface changed (for live Vibrancy & Search vs Launchpad sizing).
	if next.Material.IsValid() && next.Material != l.lastAppliedMaterial {
		l.lastAppliedMaterial = next.Material
		if l.hooks.OnMaterialChanged != nil {
			l.hooks.OnMaterialChanged(next.Material)
		}
	}
	if next.Surface.IsValid() && next.Surface != l.lastAppliedSurface {
		l.lastAppliedSurface = next.Surface
		if l.hooks.OnSurfaceChanged != nil {
			l.hooks.OnSurfaceChanged(next.Surface)
		}
	}

	// Sync modal edit form when opening ModalAddApp or ModalEditApp.
	if (next.Modal == appcore.ModalAddApp || next.Modal == appcore.ModalEditApp) && l.appFormLoadedRev != next.Revision {
		l.loadAppModalForm(next)
		l.appFormLoadedRev = next.Revision
	}
	if next.Modal == appcore.ModalNone {
		l.appFormLoadedRev = 0
	}

	// Trigger panel hide if PanelHideSeq advanced (Launch/Open/Reveal; Copy keeps panel open).
	if next.PanelHideSeq > l.lastHideSeq {
		l.lastHideSeq = next.PanelHideSeq
		if l.hooks.OnHidePanel != nil {
			l.hooks.OnHidePanel()
		}
	}

	snapCopy := next
	l.vm.Set(&snapCopy)
}

func (l *LauncherUI) postUI(fn func()) {
	l.mu.Lock()
	c := l.uiCtx
	l.mu.Unlock()
	if c != nil {
		c.Post(fn)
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
	// Ctrl+L: focus & select search input (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.KeyL, func() {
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

	// Ctrl+1..4: switch scope on Search surface (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.Key1, func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
	})
	ui.Shortcut(ui.Ctrl, ui.Key2, func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	})
	ui.Shortcut(ui.Ctrl, ui.Key3, func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeFiles})
	})
	ui.Shortcut(ui.Ctrl, ui.Key4, func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeContent})
	})

	// Ctrl+Tab / Ctrl+Shift+Tab: cycle scope (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.KeyTab, func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: 1})
	})
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyTab, func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: -1})
	})

	// Launchpad paging via PageUp / PageDown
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

	// Ctrl+Enter: reveal selected file/entry (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.KeyEnter, func() {
		if l.composing.Load() {
			return
		}
		l.dispatchSelectedAction(model.ActionReveal)
	})

	// Ctrl+Shift+C: copy path or explicit App ID (Spec §9.1, ACT-002)
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyC, func() {
		l.dispatchSelectedCopy()
	})

	// Escape: IME first, then modal/secondary view, else hide panel (Spec §9.1)
	ui.Shortcut(0, ui.KeyEscape, func() {
		if l.composing.Load() {
			return
		}
		l.handleEscape()
	})
}

func (l *LauncherUI) handleSearchTextKey(k ui.TextKey) bool {
	// Never hijack active IME composition (Spec QRY-006, AC-UX-01).
	if l.composing.Load() || (l.searchInput != nil && l.searchInput.Composing()) {
		return false
	}

	if k.Key == ui.KeyL && k.Mods == ui.Ctrl {
		l.focusSearchAndSelect()
		return true
	}
	if k.Mods == ui.Ctrl {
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
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: 1})
			return true
		case ui.KeyEnter:
			l.dispatchSelectedAction(model.ActionReveal)
			return true
		}
	}
	if k.Mods == ui.Ctrl|ui.Shift {
		switch k.Key {
		case ui.KeyTab:
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCycleScope, CycleDelta: -1})
			return true
		case ui.KeyC:
			l.dispatchSelectedCopy()
			return true
		}
	}

	if k.Mods != 0 {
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
		l.dispatchSelectedDefault()
		return true
	case ui.KeyEscape:
		l.handleEscape()
		return true
	}
	return false
}

func (l *LauncherUI) handleLaunchpadTextKey(k ui.TextKey) bool {
	if l.composing.Load() || (l.lpInput != nil && l.lpInput.Composing()) {
		return false
	}
	if k.Mods == 0 {
		switch k.Key {
		case ui.KeyEscape:
			l.handleEscape()
			return true
		case ui.KeyPageUp:
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: -1})
			return true
		case ui.KeyPageDown:
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: 1})
			return true
		case ui.KeyEnter:
			vm := l.vm.Peek()
			if len(vm.Launchpad.PageApps) > 0 {
				l.core.Dispatch(appcore.Action{
					Type:       appcore.ActionInvokeItem,
					ResultID:   vm.Launchpad.PageApps[0].SearchItem.ResultID,
					ItemAction: model.ActionLaunch,
				})
				return true
			}
		}
	}
	return false
}

func (l *LauncherUI) handleEscape() {
	vm := l.vm.Peek()
	if vm.Modal != appcore.ModalNone {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
		return
	}
	if vm.ActiveView != appcore.ViewLauncher {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
		return
	}
	if l.hooks.OnHidePanel != nil {
		l.hooks.OnHidePanel()
	}
}

func (l *LauncherUI) dispatchSelectedDefault() {
	vm := l.vm.Peek()
	if vm.SelectedResultID == "" {
		return
	}
	l.core.Dispatch(appcore.Action{
		Type:     appcore.ActionExecuteSelected,
		ResultID: vm.SelectedResultID,
	})
}

func (l *LauncherUI) dispatchSelectedAction(kind model.ActionKind) {
	vm := l.vm.Peek()
	if vm.SelectedResultID == "" {
		return
	}
	l.core.Dispatch(appcore.Action{
		Type:       appcore.ActionInvokeItem,
		ResultID:   vm.SelectedResultID,
		ItemAction: kind,
	})
}

func (l *LauncherUI) dispatchSelectedCopy() {
	vm := l.vm.Peek()
	if vm.SelectedResultID == "" {
		return
	}
	action := model.ActionCopyPath
	for _, it := range vm.FlatResults {
		if it.ResultID == vm.SelectedResultID {
			if it.Kind == model.ItemKindApp && hasAction(it.AvailableActions, model.ActionCopyAppID) && !hasAction(it.AvailableActions, model.ActionCopyPath) {
				action = model.ActionCopyAppID
			}
			break
		}
	}
	l.core.Dispatch(appcore.Action{
		Type:       appcore.ActionInvokeItem,
		ResultID:   vm.SelectedResultID,
		ItemAction: action,
	})
}

func (l *LauncherUI) runWithNativeDialog(fn func()) {
	l.dialogDepth.Add(1)
	if l.hooks.OnDialogActive != nil {
		l.hooks.OnDialogActive(true)
	}
	go func() {
		defer func() {
			if l.dialogDepth.Add(-1) == 0 && l.hooks.OnDialogActive != nil {
				l.hooks.OnDialogActive(false)
			}
		}()
		fn()
	}()
}

// resolveItemIcon returns a cached decoded *ui.Bitmap or triggers an async DesktopPort icon fetch.
func (l *LauncherUI) resolveItemIcon(item model.SearchItem, dark bool, size int) *ui.Bitmap {
	if !l.visible.Load() || l.core.Desktop() == nil {
		return nil
	}
	if size <= 0 {
		size = 32
	}
	themeKey := "light"
	if dark {
		themeKey = "dark"
	}
	target := item.IconRef
	if target == "" {
		target = item.NativePath
	}
	if target == "" && item.Extension == "" {
		return nil
	}
	cacheKey := fmt.Sprintf("%s|%s|%s|%d", target, item.Extension, themeKey, size)
	if bmp, ok := l.textures.Get(cacheKey); ok {
		return bmp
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
		data, err := l.core.Desktop().GetIcon(context.Background(), desktop.IconRequest{
			Key:   cacheKey,
			Path:  target,
			Ext:   item.Extension,
			Size:  size,
			DPI:   1.0,
			Theme: themeKey,
		})
		if err != nil || len(data.Bytes) == 0 || !l.visible.Load() {
			return
		}
		if _, ok := l.textures.PutPNG(cacheKey, data.Bytes); ok {
			l.postUI(func() {
				l.iconRev.Set(l.iconRev.Peek() + 1)
			})
		}
	}()
	return nil
}

func hasAction(actions []model.ActionKind, target model.ActionKind) bool {
	for _, a := range actions {
		if a == target {
			return true
		}
	}
	return false
}
