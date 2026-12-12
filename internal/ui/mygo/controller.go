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
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// HostHooks connects the MyGo native view to outer window/dialog lifecycle hooks
// provided by cmd/deziromenu (or headless ui.Tester in unit tests).
type HostHooks struct {
	OnHidePanel    func()
	OnShowPanel    func()
	OnQuit         func()
	PickDirectory  func(title string) (string, bool)
	PickFile       func(title string) (string, bool)
	SaveFile       func(title, defaultName string) (string, bool)
	OnDialogActive func(active bool)
}

// LauncherUI owns all MyGo reactive UI state and renders DeziroMenu using deziro-ui Native.
// It ONLY talks to appcore.Core (ViewModel snapshots + Action dispatch) and desktop.DesktopPort.
type LauncherUI struct {
	core     *appcore.Core
	hooks    HostHooks
	textures *TextureCache

	// MyGo reactive signals (written ONLY on the UI thread)
	vm          *ui.Signal[*appcore.ViewModel]
	queryText   *ui.Signal[string]
	focusSearch *ui.Signal[bool]
	systemDark  *ui.Signal[bool]
	iconRev     *ui.Signal[uint64]
	settingsTab *ui.Signal[string]

	// Local UI interaction state (Spec §11.3: composition, focus, scroll stay local to UI)
	searchInput *ui.TextInputElement
	listState   *patterns.VirtualListState
	composing   atomic.Bool
	visible     atomic.Bool
	dialogDepth atomic.Int32

	// Modal form signals (kept across re-renders)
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

	catNewName       *ui.Signal[string]
	hotkeyDraft      *ui.Signal[string]
	resetRankingChk  *ui.Signal[bool]
	onboardingRoots  *ui.Signal[*[]string]
	onboardingCRoots *ui.Signal[*[]string]
	onboardingFmts   *ui.Signal[*[]string]

	// Subscription & icon loading state
	mu            sync.Mutex
	uiCtx         *ui.Context
	lastRev       uint64
	lastHideSeq   uint64
	unsub         func()
	loadingIcons  map[string]struct{}
	syncingQuery  bool
	extFilterOpen *ui.Signal[bool]
	extDraft      *ui.Signal[string]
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

	hotkey := initial.Config.Startup.Hotkey
	if hotkey == "" {
		hotkey = desktop.DefaultHotkey
	}

	defaultFmts := []string{"text", "html", "pdf", "ooxml"}
	emptyCRoots := []string{}
	initialCopy := initial
	l := &LauncherUI{
		core:             core,
		hooks:            hooks,
		textures:         NewTextureCache(budget),
		vm:               ui.NewSignal(&initialCopy),
		queryText:        ui.NewSignal(initial.RawQuery),
		focusSearch:      ui.NewSignal(false),
		systemDark:       ui.NewSignal(sysDark),
		iconRev:          ui.NewSignal(uint64(0)),
		settingsTab:      ui.NewSignal("sources"),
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
		hotkeyDraft:      ui.NewSignal(hotkey),
		resetRankingChk:  ui.NewSignal(false),
		onboardingRoots:  ui.NewSignal(&defaultRoots),
		onboardingCRoots: ui.NewSignal(&emptyCRoots),
		onboardingFmts:   ui.NewSignal(&defaultFmts),
		loadingIcons:     make(map[string]struct{}),
		extFilterOpen:    ui.NewSignal(false),
		extDraft:         ui.NewSignal(""),
		lastRev:          initial.Revision,
		lastHideSeq:      initial.PanelHideSeq,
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

// NotifyShown updates local visibility and requests focus on the search field.
// Note: Window.Show() and Window.Focus() MUST already have been called synchronously
// inside the native activation callback (AC-UX-06) before calling this.
func (l *LauncherUI) NotifyShown() {
	l.visible.Store(true)
	l.core.Dispatch(appcore.Action{Type: appcore.ActionPanelShown})
	l.postUI(func() {
		l.focusSearchAndSelect()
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

	// Window-level §9.1 keyboard shortcuts (active regardless of which subcontrol holds focus).
	l.registerShortcuts()

	// Root themed surface using deziro-ui Native tokens (never hardcoded single-theme colors).
	root := ui.Column().Key("deziromenu-root").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				kit, tokens, _ := l.activeKit()
				p := kit.Theme(c)
				return style.Of(
					style.Background(p.Background),
					style.TextColor(p.Text),
					style.Font(p.Font),
					style.FontSize(float32(tokens.FontSize)),
				)
			}),
		)

	root.Children(func() {
		ui.Dynamic(func() {
			vm := *l.vm.Get()
			kit, tokens, _ := l.activeKit()
			sem := DeriveSemanticColors(kit.Theme(c))

			kit.Scope(c).Style(
				style.Width(style.Percent(100)),
				style.Height(style.Percent(100)),
				style.MinHeight(0),
			).Children(func() {
				switch vm.ActiveView {
				case appcore.ViewOnboarding:
					l.renderOnboardingView(c, kit, tokens, sem, vm)
				case appcore.ViewSettings:
					l.renderSettingsView(c, kit, tokens, sem, vm)
				case appcore.ViewDiagnostics:
					l.renderDiagnosticsView(c, kit, tokens, sem, vm)
				default:
					l.renderLauncherView(c, kit, tokens, sem, vm)
				}

				// Modals render over the current view while keeping the panel open (Spec §2.2).
				l.renderModals(c, kit, tokens, sem, vm)
			})
		})
	})
}

func (l *LauncherUI) activeKit() (controls.Kit, theme.Tokens, bool) {
	vm := *l.vm.Get()
	blur := false
	if vm.Capabilities.Desktop != nil {
		blur = vm.Capabilities.Desktop.BlurAvailable
	}
	prefs := AppearancePrefs{
		ThemeMode:     ParseThemeMode(vm.Config.Appearance.Theme),
		Density:       ParseDensity(vm.Config.Appearance.Density),
		FontScale:     float32(vm.Config.Appearance.FontScale),
		ReducedMotion: vm.Config.Appearance.ReducedMotion,
		BlurAvailable: blur,
	}
	return BuildKit(prefs, l.systemDark.Get())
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

	// Synchronize search input text if AppCore changed RawQuery (e.g., applying history query or --query).
	if !l.composing.Load() && l.queryText.Peek() != next.RawQuery {
		l.syncingQuery = true
		l.queryText.Set(next.RawQuery)
		l.syncingQuery = false
	}

	// Sync modal edit form when opening ModalAddApp or ModalEditApp.
	if (next.Modal == appcore.ModalAddApp || next.Modal == appcore.ModalEditApp) && l.appFormLoadedRev != next.Revision {
		l.loadAppModalForm(next)
		l.appFormLoadedRev = next.Revision
	}
	if next.Modal == appcore.ModalNone {
		l.appFormLoadedRev = 0
	}

	// Sync hotkey draft if not currently edited.
	if next.Config.Startup.Hotkey != "" && l.hotkeyDraft.Peek() == "" {
		l.hotkeyDraft.Set(next.Config.Startup.Hotkey)
	}

	// Trigger panel hide if PanelHideSeq advanced (successful Launch/Open/Reveal; Copy does NOT increment it).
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
		return
	}
	// Before Render mounts (e.g. unit setup), ignore or let Render pull latest snapshot.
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
	// Ctrl+L: focus and select query text (Spec §9.1)
	ui.Shortcut(ui.Ctrl, ui.KeyL, func() {
		vm := l.vm.Peek()
		if vm.ActiveView != appcore.ViewLauncher {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
		}
		l.focusSearchAndSelect()
	})

	// Ctrl+1..4: switch scope (Spec §9.1)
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

	// Escape: IME first (handled by text editor), then modal/secondary view, else hide panel (Spec §9.1)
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

	// Ctrl+L: select all query text
	if k.Key == ui.KeyL && k.Mods == ui.Ctrl {
		l.focusSearchAndSelect()
		return true
	}
	// Ctrl+1..4: switch scope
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
func (l *LauncherUI) resolveItemIcon(item model.SearchItem, dark bool) *ui.Bitmap {
	if !l.visible.Load() || l.core.Desktop() == nil {
		return nil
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
	cacheKey := fmt.Sprintf("%s|%s|%s|32", target, item.Extension, themeKey)
	if img, ok := l.textures.Get(cacheKey); ok {
		return img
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
			Size:  32,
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
