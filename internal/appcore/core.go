package appcore

import (
	"context"
	"fmt"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	"maps"
	"os"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
)

// CoreOptions configures AppCore construction and dependency injection.
type CoreOptions struct {
	SeedExamples              bool
	ElevatedHost              bool
	WorkerPath                string
	CheckUpdatesOnShow        bool
	StartHidden               bool
	NeedsNTFSConsent          func(context.Context) bool
	DisableSystemRecents      bool
	Paths                     persistence.Paths
	Desktop                   desktop.DesktopPort
	Engine                    EngineClient
	Updater                   *updater.Client
	UpgradeHooks              updater.UpgradeHooks
	StopAllHelpers            func(context.Context) error
	OnQuitForUpgrade          func()
	OnHidePanel               func()
	OnPanelIdle               func(context.Context, bool)
	OnLocaleChanged           func(model.Language)
	OnHotkeyActivate          func()
	OnSearchHotkeyActivate    func()
	OnFloatingHotkeyActivate  func()
	OnLaunchpadHotkeyActivate func()
	OnCommandShortcuts        func([]extension.Shortcut)
	FileDebounceOverride      *time.Duration
	ContentDebounceOverride   *time.Duration
	ToastDurationOverride     *time.Duration
	Now                       func() time.Time
	DisableReconnectLoop      bool
}

// Channels keep their burst capacity without permanently allocating several
// hundred full-size actions and worker replies. Ownership passes to the
// single reader on send. Never pool references to input text or previews.
type messagePool[T any] struct{ idle sync.Pool }

func (p *messagePool[T]) acquire() *T {
	if v := p.idle.Get(); v != nil {
		return v.(*T)
	}
	return new(T)
}

func (p *messagePool[T]) release(v *T) {
	var zero T
	*v = zero
	p.idle.Put(v)
}

var actionSlots messagePool[actionEnvelope]
var eventSlots messagePool[internalEvent]

type actionEnvelope struct {
	barrier bool
	action  Action
	done    chan error
}

type internalEventKind int

const (
	evAppsDiscovered internalEventKind = iota + 1
	evCommand
	evCalculation
	evDirectory
	evFolder
	evPreview
	evLibrary
	evExtension
	evTemplate
	evSearchBatch
	evRecentFiles
	evRecentModified
	evActionCompleted
	evBackendConnected
	evBackendDisconnected
	evBackendSourcesLoaded
	evBackendEvent
	evDiagnosticsLoaded
	evAutostartLoaded
	evCapabilitiesLoaded
	evHotkeyUpdated
	evSurfaceHotkeyUpdated
	evUpdateChecked
	evUpdateProgress
	evUpdateFinished
	evHotkeyCaptured
	evHotkeyCaptureCancelled
	evIconsPrewarmed
	evNTFSLaunchFinished
	evNTFSProbed
	evToast
)

type internalEvent struct {
	folder         *folderReply
	template       *templateReply
	extension      *extensionReply
	library        *libraryReply
	previewSeq     uint64
	previewData    *worker.Preview
	directorySeq   uint64
	directoryValid bool
	command        commandReply
	modified       []model.SearchItem
	kind           internalEventKind

	// App discovery
	discoveredApps []model.AppEntry
	recents        []desktop.RecentFile
	recentSequence uint64

	// Search batch
	querySeq   uint64
	requestID  string
	instanceID string
	scope      model.SearchScope
	isLoadMore bool
	preview    bool
	batch      *model.SearchBatch

	// Action completion
	itemAction        model.ActionKind
	actedItem         *model.SearchItem
	actedRawQuery     string
	actedScope        model.SearchScope
	actedFilters      model.QueryFilters
	actedHistoryEpoch uint64
	hidePanel         bool
	toastMsg          string
	toastSeverity     string
	appUnavailableID  string
	unavailableMsg    string

	// Backend state
	hello           *protocol.HelloResult
	sourceRequestID uint64
	sourcesRes      *protocol.SourcesListResult
	statusesRes     *protocol.IndexStatusResult
	protocolFrame   *protocol.Frame
	diagnostics     *model.DiagnosticsSummary

	// Platform state
	autostart       bool
	desktopCap      *model.DesktopCapabilities
	hotkeySt        *desktop.HotkeyStatus
	hotkeySurface   model.SurfaceMode
	shortcutID      string
	capturedBinding *model.HotkeyBinding
	ntfsHelperInfo  *model.NTFSHelperInfo
	needsNTFS       bool

	// Updater state
	updateInfo      *model.UpdateInfo
	updateAvailable bool
	updateCheckID   uint64
	updateCheckedAt time.Time
	updateState     model.UpdateState
	updateProgress  int
	updatePath      string

	err error
}

type subscriber struct {
	panelOnly bool
	id        uint64
	wake      chan struct{}
	stopCh    chan struct{}
	doneCh    chan struct{}
}

// Core is the UI-agnostic single-writer business state machine for DeziroMenu (Spec §11.2-11.3).
// It MUST NOT import MyGo or deziro-ui packages and is 100% headlessly testable.
type Core struct {
	settingsParent, diagnosticsParent ViewKind
	commandReturn                     *savedSearchInput
	floatingReturn                    *savedSearchInput

	paste           pasteState
	templateSeq     uint64
	templateCancel  context.CancelFunc
	resolvedText    string
	resolvedCaret   int
	extensions      *extension.Manager
	access          *mcppolicy.Store
	extCancel       context.CancelFunc
	extSeq          uint64
	lastRename      *capfs.RenamePlan
	renameRefresh   renameRefresh
	renameBusy      bool
	workers         *worker.Supervisor
	preview         previewState
	probes          chan struct{}
	selectionAnchor string
	pendingOpen     []model.SearchItem
	transferCancel  context.CancelFunc
	folderCancel    context.CancelFunc
	directorySeq    uint64
	directoryStop   context.CancelFunc
	directoryValid  bool
	registry        atomic.Pointer[command.Registry]
	commandSeq      uint64
	commandCancel   context.CancelFunc
	ownerReads      chan access
	catalogReady    chan struct{}
	appWatchOnce    sync.Once
	appChanges      chan struct{}
	appRefreshAfter <-chan time.Time
	appRescan       bool
	indexWriteDone  <-chan struct{}
	modifiedReadAt  time.Time
	modifiedFiles   []model.SearchItem
	opts            CoreOptions
	desktop         desktop.DesktopPort
	engine          EngineClient
	updater         *updater.Client
	catalog         *AppCatalog
	history         *persistence.HistoryStore
	recentCancel    context.CancelFunc
	systemRecent    []desktop.RecentFile
	recentReadAt    time.Time
	recentSequence  uint64
	recentAfter     int64
	config          persistence.Config
	savedConfig     *persistence.Config

	// Single-writer event loop channels
	actionCh chan *actionEnvelope
	eventCh  chan *internalEvent
	stopCh   chan struct{}
	doneCh   chan struct{}

	// Loop-private mutable state (ONLY touched inside run())
	vm                       ViewModel
	querySeq                 uint64
	updateCheckID            uint64
	updateCheckCancel        context.CancelFunc
	requestSeq               uint64
	toastSeq                 uint64
	toastTimer               *time.Timer
	userMovedSelect          bool
	nextCursor               string
	loadingMoreCursor        string
	searchStartedAt          time.Time
	searchTimer              *time.Timer
	searchCancel             context.CancelFunc
	activeRequestID          string
	suspendedResults         uint64
	backendInstanceID        string
	lastEventSeq             uint64
	sourceRefreshID          atomic.Uint64
	subCancel                context.CancelFunc
	reconnectAttempt         int
	reconnectAfter           <-chan time.Time
	reconnectOnShow          bool
	ntfsPollCancel           context.CancelFunc
	ntfsProbing, ntfsOffered bool
	iconWarmCancel           context.CancelFunc
	deferredDiscovery        bool
	panelHidden              bool
	scanPollCancel           context.CancelFunc
	idleGCTimer              *time.Timer
	idleGCCancel             context.CancelFunc
	idleReleaseTimer         *time.Timer
	idleReleaseCancel        context.CancelFunc
	recentErrors             map[model.ErrorCode]int
	startedAt                time.Time
	rawFileResults           []model.SearchItem
	launchpadFiltered        []AppItemView
	launchpadFolders         []LaunchpadFolderView
	launchpadGridItems       []LaunchpadGridItem
	launchpadPages           []launchpadPage
	launchpadCacheDirty      bool

	// Lock-free published snapshot & subscriber registry
	latestSnap atomic.Pointer[ViewModel]

	subMu                     sync.RWMutex
	nextSubID                 uint64
	subscribers               map[uint64]*subscriber
	onHidePanel               func()
	onQuitForUpgrade          func()
	onLocaleChanged           func(model.Language)
	onHotkeyActivate          func()
	onSearchHotkeyActivate    func()
	onFloatingHotkeyActivate  func()
	onLaunchpadHotkeyActivate func()

	startOnce sync.Once
	closeOnce sync.Once
	loopCtx   context.Context
	loopStop  context.CancelFunc
}

// New creates and initializes a Core instance, loading persisted config, apps state, and history.
func New(opts CoreOptions) (*Core, error) {
	if opts.Desktop == nil {
		return nil, fmt.Errorf("appcore: DesktopPort is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	var cfg persistence.Config
	var err error
	if opts.Paths.ConfigFile != "" {
		cfg, err = persistence.LoadConfig(opts.Paths.ConfigFile)
		if err != nil {
			return nil, fmt.Errorf("load config: %w", err)
		}
	} else {
		cfg = persistence.DefaultConfig()
	}

	var appsSt persistence.AppsState
	if opts.Paths.AppsStateFile != "" {
		appsSt, err = persistence.LoadAppsState(opts.Paths.AppsStateFile)
		if err != nil {
			return nil, fmt.Errorf("load apps state: %w", err)
		}
	} else {
		appsSt = persistence.NewAppsState()
	}

	histStore, err := persistence.OpenHistoryStore(persistence.HistoryOptions{
		Path:           opts.Paths.HistoryStateFile,
		MaxQueries:     cfg.History.MaxQueries,
		RetentionDays:  cfg.History.RetentionDays,
		MaxRecentItems: cfg.History.MaxRecentItems,
		Recording:      cfg.History.Enabled,
	})
	if err != nil {
		return nil, fmt.Errorf("open history store: %w", err)
	}

	upd := opts.Updater
	if upd == nil {
		upd = updater.New(updater.Options{})
	}
	if cfg.AutoUpdate.Channel == "" && opts.CheckUpdatesOnShow && strings.Contains(model.AppVersion, "-") {
		cfg.AutoUpdate.Channel = "preview"
	}
	upd.SetPreview(cfg.AutoUpdate.Channel == "preview")
	c := &Core{
		workers: worker.New(opts.WorkerPath), probes: make(chan struct{}, 4),
		opts:       opts,
		desktop:    opts.Desktop,
		engine:     opts.Engine,
		updater:    upd,
		catalog:    NewAppCatalog(appsSt),
		history:    histStore,
		config:     cfg,
		ownerReads: make(chan access), appChanges: make(chan struct{}, 1),
		actionCh:                  make(chan *actionEnvelope, 128),
		eventCh:                   make(chan *internalEvent, 256),
		stopCh:                    make(chan struct{}),
		doneCh:                    make(chan struct{}),
		recentErrors:              make(map[model.ErrorCode]int),
		startedAt:                 opts.Now(),
		panelHidden:               opts.StartHidden,
		deferredDiscovery:         opts.StartHidden,
		launchpadCacheDirty:       true,
		subscribers:               make(map[uint64]*subscriber),
		onHidePanel:               opts.OnHidePanel,
		onQuitForUpgrade:          opts.OnQuitForUpgrade,
		onLocaleChanged:           opts.OnLocaleChanged,
		onHotkeyActivate:          opts.OnHotkeyActivate,
		onSearchHotkeyActivate:    opts.OnSearchHotkeyActivate,
		onFloatingHotkeyActivate:  opts.OnFloatingHotkeyActivate,
		onLaunchpadHotkeyActivate: opts.OnLaunchpadHotkeyActivate,
	}

	initialView := ViewLauncher
	deskCap := opts.Desktop.Capabilities(context.Background())
	searchHKSt := opts.Desktop.SurfaceHotkeyStatus(model.SurfaceSearch)
	if searchHKSt.CustomCommand == "" {
		searchHKSt.CustomCommand = opts.Desktop.CustomShortcutCommandFor(model.SurfaceSearch)
	}
	launchpadHKSt := opts.Desktop.SurfaceHotkeyStatus(model.SurfaceLaunchpad)
	if launchpadHKSt.CustomCommand == "" {
		launchpadHKSt.CustomCommand = opts.Desktop.CustomShortcutCommandFor(model.SurfaceLaunchpad)
	}
	activeLocale := i18n.ResolveLocale(cfg.Appearance.Language, i18n.DetectSystemLocale())
	resolvedTheme := resolveColorScheme(cfg.Appearance.ColorScheme, opts.Desktop.SystemTheme(context.Background()))

	c.vm = ViewModel{
		Revision:               1,
		StructuralRevision:     1,
		Surface:                model.SurfaceSearch,
		ActiveView:             initialView,
		Launchpad:              LaunchpadViewModel{UnifiedFilter: "all", PageSize: defaultLaunchpadPageSize, TotalPages: 1},
		Scope:                  model.ScopeAll,
		ScopeSubtitle:          i18n.T(activeLocale, "scope.all.subtitle"),
		Sort:                   model.SortRelevance,
		IsEmptyInput:           true,
		AppsExpanded:           true, // v0.1.3: show all matching apps directly without 5-item cap
		Config:                 cfg,
		Material:               cfg.Appearance.Material,
		ResolvedMaterial:       cfg.Appearance.Material,
		Opacity:                cfg.Appearance.Opacity,
		LaunchpadIconSize:      cfg.Appearance.LaunchpadIconSize,
		LaunchpadLabelMaxChars: cfg.Appearance.LaunchpadLabelMaxChars,
		FontFamily:             cfg.Appearance.FontFamily,
		AvailableFonts:         opts.Desktop.ListSystemFonts(),
		TaskbarResident:        cfg.Startup.TaskbarResident,
		TaskbarPosition:        model.NormalizeTaskbarPosition(cfg.Startup.TaskbarPosition),
		LowMemory:              cfg.EffectiveLowMemory(),
		ColorScheme:            cfg.Appearance.ColorScheme,
		ResolvedTheme:          resolvedTheme,
		Language:               cfg.Appearance.Language,
		ActiveLocale:           activeLocale,
		HotkeyStatus:           searchHKSt,
		SearchHotkey:           cfg.Startup.SearchHotkey,
		SearchHotkeyStatus:     searchHKSt,
		LaunchpadHotkey:        cfg.Startup.LaunchpadHotkey,
		LaunchpadHotkeyStatus:  launchpadHKSt,
		ActionShortcuts:        model.NormalizeActionShortcuts(cfg.Startup.ActionShortcuts),
		AutoUpdate:             cfg.AutoUpdate,
		UpdateStatus: model.UpdateStatus{
			State:          model.UpdateStateIdle,
			CurrentVersion: model.AppVersion,
		},
		SuggestedRoots: opts.Desktop.DefaultSearchRoots(context.Background()),
		Capabilities: model.Capability{
			Desktop: &deskCap,
		},
	}
	c.loadLibraryLocked()
	c.loadExtensionsLocked()
	if !opts.StartHidden {
		c.addExamplesLocked()
	}
	state := c.opts.Paths.StateDir
	if c.opts.ElevatedHost {
		state = ""
	}
	c.access = mcppolicy.Open(state)
	if opts.Paths.ConfigFile != "" {
		if _, err := os.Stat(opts.Paths.ConfigFile); err == nil {
			c.rememberConfigLocked()
		}
	}
	c.vm.Access = c.access.Snapshot()
	c.rebuildCommandsLocked()
	c.refreshEmptyStateLocked()
	c.refreshLaunchpadLocked()
	snap := c.vm.copySnapshot(false)
	c.latestSnap.Store(&snap)
	return c, nil
}

// Start launches the single-writer event loop and begins async app discovery & backend handshake.
func (c *Core) Start(ctx context.Context) {
	c.startOnce.Do(func() {
		if ctx == nil {
			ctx = context.Background()
		}
		c.loopCtx, c.loopStop = context.WithCancel(ctx)
		go c.run()

		c.spawnAutostartProbe()
		if c.engine != nil {
			c.spawnBackendHandshake()
		}
	})
}

// Close stops the single-writer event loop, cancels in-flight queries/subscriptions, and cleans up subscribers.
func (c *Core) Close() {
	c.closeOnce.Do(func() {
		if c.loopStop != nil {
			c.loopStop()
		}
		close(c.stopCh)
		// Wait only if Start was actually called.
		if c.loopCtx != nil {
			<-c.doneCh
		}
		c.workers.Close()
		c.subMu.Lock()
		subs := make([]*subscriber, 0, len(c.subscribers))
		for _, s := range c.subscribers {
			close(s.stopCh)
			subs = append(subs, s)
		}
		clear(c.subscribers)
		c.subMu.Unlock()
		for _, s := range subs {
			<-s.doneCh
		}
		if c.desktop != nil {
			_ = c.desktop.Close()
		}
	})
}

// SetOnSearchHotkeyActivate sets the synchronous activation callback for Search surface hotkeys.
func (c *Core) SetOnSearchHotkeyActivate(fn func()) {
	c.subMu.Lock()
	c.onSearchHotkeyActivate = fn
	c.subMu.Unlock()
}

// SetOnLaunchpadHotkeyActivate sets the synchronous activation callback for Launchpad surface hotkeys.
func (c *Core) SetOnLaunchpadHotkeyActivate(fn func()) {
	c.subMu.Lock()
	c.onLaunchpadHotkeyActivate = fn
	c.subMu.Unlock()
}

// SetOnHidePanel sets the callback invoked when a Launch/Open/Reveal action succeeds and the panel should hide.
func (c *Core) SetOnHidePanel(fn func()) {
	c.subMu.Lock()
	c.onHidePanel = fn
	c.subMu.Unlock()
}

// SetOnQuitForUpgrade sets the callback invoked right after PrepareAndLaunchUpgrade launches a verified installer
// so the host process exits cleanly and unlocks its executable for overwrite (v0.1.5).
func (c *Core) SetOnQuitForUpgrade(fn func()) {
	c.subMu.Lock()
	c.onQuitForUpgrade = fn
	c.subMu.Unlock()
}

// SetOnLocaleChanged sets the callback invoked whenever ActiveLocale changes so the host UI
// (e.g. tray menu in cmd/deziromenu) can rebuild localized menus immediately.
func (c *Core) SetOnLocaleChanged(fn func(model.Language)) {
	c.subMu.Lock()
	c.onLocaleChanged = fn
	c.subMu.Unlock()
}

// SetOnHotkeyActivate sets the synchronous native activation callback passed to DesktopPort.RegisterHotkey (AC-UX-06).
func (c *Core) SetOnHotkeyActivate(fn func()) {
	c.subMu.Lock()
	c.onHotkeyActivate = fn
	c.subMu.Unlock()
}

// WindowState is the value-only subset used by native window callbacks.
// Closing or repositioning a window must not clone the application catalog,
// every search result, saved item, plug-in and icon in the view model.
type WindowState struct {
	PanelVisible, WindowPinned, TaskbarResident bool
	TaskbarPosition                             string
	LowMemory                                   model.LowMemoryConfig
}

func (c *Core) WindowState() WindowState {
	s := c.latestSnap.Load()
	if s == nil {
		return WindowState{}
	}
	return WindowState{PanelVisible: s.PanelVisible, WindowPinned: s.WindowPinned,
		TaskbarResident: s.TaskbarResident, TaskbarPosition: s.TaskbarPosition, LowMemory: s.LowMemory}
}

// Snapshot returns the latest immutable ViewModel snapshot without blocking the event loop.
func (c *Core) Snapshot() ViewModel {
	ptr := c.latestSnap.Load()
	if ptr == nil {
		return ViewModel{}
	}
	return ptr.Clone()
}

// Subscribe registers a listener that receives immutable ViewModel snapshots in increasing Revision order.
// Slow subscribers automatically drop stale intermediate revisions so they never stall AppCore (Spec §11.3).
func (c *Core) Subscribe(fn func(ViewModel)) (unsubscribe func()) {
	return c.subscribe(fn, false)
}

// SubscribePanel omits hidden revisions before waking the renderer or
// copying data. PanelShown publishes the latest state on the next reveal.
// Other subscribers, including IPC and diagnostic consumers, are unaffected.
func (c *Core) SubscribePanel(fn func(ViewModel)) (unsubscribe func()) {
	return c.subscribe(fn, true)
}

func (c *Core) subscribe(fn func(ViewModel), panelOnly bool) (unsubscribe func()) {
	if fn == nil {
		return func() {}
	}
	s := &subscriber{
		panelOnly: panelOnly,
		wake:      make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}
	// Queue the initial read before exposing the listener to publishers.
	// Render may hold the very lock its callback needs until we return.
	s.wake <- struct{}{}

	c.subMu.Lock()
	select {
	case <-c.stopCh:
		c.subMu.Unlock()
		return func() {}
	default:
	}
	c.nextSubID++
	s.id = c.nextSubID
	c.subscribers[s.id] = s
	c.subMu.Unlock()

	go func() {
		defer close(s.doneCh)
		var lastRev uint64
		for {
			select {
			case <-s.stopCh:
				return
			case <-s.wake:
				select {
				case <-s.stopCh:
					return
				default:
				}
				vm := c.latestSnap.Load()
				if vm == nil || vm.Revision <= lastRev {
					continue
				}
				lastRev = vm.Revision
				fn(vm.copySnapshot(!s.panelOnly))
			}
		}
	}()

	return func() {
		// Removal and Close own the same lock. Only the one removing
		// this entry signals it, and neither waits under the lock.
		c.subMu.Lock()
		if _, ok := c.subscribers[s.id]; ok {
			delete(c.subscribers, s.id)
			close(s.stopCh)
		}
		c.subMu.Unlock()
		<-s.doneCh
	}
}

// Dispatch enqueues an Action asynchronously onto the single-writer reducer without blocking the UI thread (Spec §11.3).
func (c *Core) Dispatch(a Action) {
	env := actionSlots.acquire()
	env.action = a
	select {
	case <-c.stopCh:
		actionSlots.release(env)
	case c.actionCh <- env:
	default:
		// If channel is momentarily saturated, deliver in background to guarantee non-blocking UI call.
		go func() {
			select {
			case <-c.stopCh:
				actionSlots.release(env)
			case c.actionCh <- env:
			}
		}()
	}
}

// FlushActions waits for previously submitted UI edits before the owner
// stops the event loop. It does not create a new revision or call the UI.
func (c *Core) FlushActions(ctx context.Context) error {
	if c.loopCtx == nil {
		return nil
	}
	done := make(chan error, 1)
	env := actionSlots.acquire()
	env.barrier, env.done = true, done
	select {
	case <-ctx.Done():
		actionSlots.release(env)
		return ctx.Err()
	case <-c.doneCh:
		actionSlots.release(env)
		return context.Canceled
	case c.actionCh <- env:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.doneCh:
		return context.Canceled
	case <-done:
		return nil
	}
}

// DispatchSync enqueues an Action and waits for the single-writer reducer to apply it.
// Intended for deterministic headless tests and synchronous CLI flows (never call from UI main thread if blocked).
func (c *Core) DispatchSync(a Action) error {
	done := make(chan error, 1)
	env := actionSlots.acquire()
	env.action, env.done = a, done
	select {
	case <-c.stopCh:
		actionSlots.release(env)
		return context.Canceled
	case c.actionCh <- env:
	}
	select {
	case <-c.stopCh:
		return context.Canceled
	case err := <-done:
		return err
	}
}

// Desktop returns the bound DesktopPort for UI icon/hotkey wiring.
func (c *Core) Desktop() desktop.DesktopPort {
	return c.desktop
}

func (c *Core) run() {
	defer close(c.doneCh)
	defer c.cleanupTimersLocked()

	// A login launch starts hidden. There is no initial hide event to
	// schedule cleanup, and the first summon cancels this same timer.
	if c.panelHidden {
		c.scheduleIdleGCLocked()
	} else {
		c.spawnAppDiscovery()
	}

	for {
		select {
		case <-c.stopCh:
			return
		case <-c.loopCtx.Done():
			return
		case <-c.appChanges:
			// Installers create, replace and rename many entries in one burst.
			// A hidden launcher only needs to remember that its catalog is stale.
			c.deferredDiscovery = true
			if !c.panelHidden {
				c.appRefreshAfter = time.After(appChangeDelay)
			}
		case <-c.appRefreshAfter:
			c.appRefreshAfter = nil
			if c.catalogReady == nil {
				c.spawnAppDiscovery()
			}
			// When already reading, keep the dirty bit until the read
			// completes. Hiding the panel can still defer this refresh.
		case <-c.reconnectAfter:
			c.reconnectAfter = nil
			c.spawnBackendHandshake()
		case a := <-c.ownerReads:
			if a.ctx.Err() == nil {
				a.run()
			}
			close(a.done)
		case env := <-c.actionCh:
			if env.barrier {
				close(env.done)
				actionSlots.release(env)
				continue
			}
			err := c.handleActionLocked(env.action)
			structural := env.action.Type != ActionDismissToast
			done := env.done
			actionSlots.release(env)
			c.publishLocked(structural)
			if done != nil {
				done <- err
			}
		case ev := <-c.eventCh:
			structural := c.handleInternalEventLocked(*ev)
			eventSlots.release(ev)
			c.publishLocked(structural)
		}
	}
}

func (c *Core) cleanupTimersLocked() {
	c.closeExtensionsLocked()
	c.cancelPasteLocked()
	c.clearTemplateLocked()
	c.cancelPreviewLocked()
	c.cancelCommandLocked()
	c.resetRecentsLocked()
	if c.iconWarmCancel != nil {
		c.iconWarmCancel()
	}
	if c.toastTimer != nil {
		c.toastTimer.Stop()
		c.toastTimer = nil
	}
	c.cancelIdleGCLocked()
	if c.searchTimer != nil {
		c.searchTimer.Stop()
		c.searchTimer = nil
	}
	if c.searchCancel != nil {
		c.searchCancel()
		c.searchCancel = nil
	}
	c.reconnectAfter = nil
	if c.ntfsPollCancel != nil {
		c.ntfsPollCancel()
		c.ntfsPollCancel = nil
	}
	if c.scanPollCancel != nil {
		c.scanPollCancel()
		c.scanPollCancel = nil
	}
	if c.subCancel != nil {
		c.subCancel()
		c.subCancel = nil
	}
}

func (c *Core) emitInternal(ev internalEvent) {
	msg := eventSlots.acquire()
	*msg = ev
	select {
	case <-c.stopCh:
		eventSlots.release(msg)
	case c.eventCh <- msg:
	}
}

func (c *Core) publishLocked(structural bool) {
	if c.vm.Modal != ModalFolderTools && c.vm.FolderSheet != nil {
		if c.folderCancel != nil {
			c.folderCancel()
			c.folderCancel = nil
		}
		c.vm.FolderSheet = nil
	}
	if c.vm.Modal != ModalExtensions && c.vm.ExtensionSheet != nil {
		c.closeExtensionsLocked()
	}
	if c.vm.Modal != ModalLibrary {
		// The library itself is a page. Only editors, previews and confirmations
		// get a modal. Never retain a private editor or body match after leaving.
		list := c.vm.ActiveView == ViewLibrary && c.vm.Modal == ModalNone && !c.panelHidden
		if sheet := c.vm.LibrarySheet; sheet != nil && (!list || sheet.Page != "list") {
			c.vm.LibrarySheet = nil
			c.clearTemplateLocked()
		}
		if list && c.vm.LibrarySheet == nil {
			c.vm.LibrarySheet = &LibrarySheet{Page: "list"}
		}
	}
	c.syncPreviewLocked()
	if structural {
		c.pruneSelectionLocked()
	}
	c.vm.Revision++
	if structural {
		c.vm.StructuralRevision++
	}
	snap := c.vm.copySnapshot(false)
	c.latestSnap.Store(&snap)

	// A pending wake already covers the latest snapshot. Clone only
	// revisions that a subscriber actually consumes.
	c.subMu.RLock()
	for _, s := range c.subscribers {
		// A newly mounted window can receive data before PanelShown.
		// Suppress only the explicit hidden phase, not initial rendering.
		if s.panelOnly && c.panelHidden {
			continue
		}
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	c.subMu.RUnlock()
}

func (c *Core) handleActionLocked(a Action) error {
	switch a.Type {
	case ActionAllowPaste:
		c.config.Startup.AllowPaste = a.Enabled
		c.vm.Config = c.config
		if !a.Enabled {
			c.cancelPasteLocked()
			c.takePasteTarget()
		}
		c.persistConfigLocked()
		return nil
	case ActionPanelShown:
		if c.addExamplesLocked() {
			c.rebuildCommandsLocked()
		}
		c.cancelPasteLocked()
		if c.opts.CheckUpdatesOnShow && c.config.AutoUpdate.Enabled {
			ts := c.vm.UpdateStatus.LastCheckedAt
			if ts == nil || c.opts.Now().Sub(*ts) >= time.Duration(c.config.AutoUpdate.CheckIntervalHours)*time.Hour {
				_ = c.handleCheckUpdatesLocked(false)
			}
		}
		c.probeNTFSOnShowLocked()
		resume := c.panelHidden
		c.setPanelHiddenLocked(false)
		if c.vm.Surface == model.SurfaceSearch {
			if c.vm.IsEmptyInput {
				c.showRecentFilesLocked()
				c.loadRecentFilesLocked()
			} else if resume {
				if c.vm.Directory != "" {
					c.setDirectoryLocked(c.vm.Directory)
				}
				c.recomputeQueryLocked()
			}
		}
		c.cancelIdleGCLocked()
		c.vm.PanelVisible = true
		c.checkModifiedLocked()
		c.vm.ResolvedTheme = resolveColorScheme(c.config.Appearance.ColorScheme, c.desktop.SystemTheme(c.loopCtx))
		c.spawnCapabilitiesProbe()
		return nil

	case ActionPanelHidden:
		c.renameRefresh = renameRefresh{}
		c.suspendedResults = 0
		c.endFloatingSearchLocked()
		if c.vm.ActiveView == ViewLibrary {
			c.vm.ActiveView = ViewLauncher
		}
		if c.vm.Modal == ModalFolderTools {
			c.vm.Modal = ModalNone
		}
		c.deliverPasteLocked()
		c.commandReturn, c.vm.CommandPage = nil, false
		if c.vm.CommandMode {
			c.vm.RawQuery = ""
			c.vm.CommandMode = false
			c.vm.CommandResults = nil
			c.vm.FlatResults = nil
			c.vm.SelectedResultID = ""
			c.vm.IsEmptyInput = true
		}
		c.clearTemplateLocked()
		if c.vm.Modal == ModalExtensions {
			c.closeExtensionsLocked()
		}
		if c.vm.Modal == ModalLibrary {
			c.vm.LibrarySheet = nil
			c.vm.Modal = ModalNone
		}
		c.clearFileSelectionLocked()
		c.vm.CompactExpanded = false
		c.cancelCommandLocked()
		if c.panelHidden {
			return nil
		}
		c.setPanelHiddenLocked(true)
		if c.vm.Modal == ModalNTFSConsent {
			c.vm.Modal = ModalNone
		}
		if c.recentCancel != nil {
			c.resetRecentsLocked()
		}
		if c.iconWarmCancel != nil {
			c.iconWarmCancel()
			c.iconWarmCancel = nil
		}
		c.vm.PanelVisible = false
		c.cancelInFlightSearchLocked()
		c.querySeq++ // fence an already fired debounce or late service reply
		c.vm.QuerySequence = c.querySeq
		// A subsequent show revalidates the query. Release heavy
		// content snippets and old scroll pages while hidden.
		if c.vm.IsEmptyInput || c.vm.Scope == model.ScopeContent || len(c.vm.FlatResults) > defaultPageSize || c.config.PerformanceMode == model.PerformanceLow {
			c.vm.AppResults = nil
			c.vm.CommandResults = nil
			c.nextCursor = ""
			c.vm.HasMore = false
			c.rawFileResults = nil
			c.vm.FileResults = nil
			c.vm.ContentResults = nil
			c.vm.FlatResults = nil
		}
		if icons, ok := c.desktop.(interface{ PurgeHiddenIcons() }); ok && c.config.PerformanceMode == model.PerformanceLow {
			icons.PurgeHiddenIcons()
		} else {
			c.desktop.ReleaseHiddenCaches()
		}
		c.triggerLowMemoryOnHideLocked()
		c.scheduleIdleGCLocked()
		return nil

	case ActionOpenSearch, ActionOpenFloatingSearch:
		floating := a.Type == ActionOpenFloatingSearch
		if floating && (c.vm.Modal != ModalNone || c.vm.RecordingHotkeySurface != "" || c.vm.RecordingShortcutID != "") {
			return nil
		}
		c.vm.Launchpad.OpenFolderID = ""
		refresh := c.vm.FloatingSearch || c.panelHidden || c.vm.Surface != model.SurfaceSearch || c.vm.ActiveView == ViewLibrary
		// Returning from a sibling page can reuse the settled, visible
		// list (including lazily loaded rows). Never reuse a partial page,
		// a query invalidated by a refresh, or a previous panel session.
		retained := !c.panelHidden && !c.vm.FloatingSearch && c.suspendedResults != 0 && c.suspendedResults == c.querySeq && c.vm.ResultError == nil && (c.vm.Scope == model.ScopeApps || c.vm.BackendConnected)
		c.suspendedResults = 0
		c.vm.ActiveView = ViewLauncher
		c.setPanelHiddenLocked(false)
		c.cancelIdleGCLocked()
		c.vm.Surface = model.SurfaceSearch
		if floating {
			c.beginFloatingSearchLocked()
		} else {
			c.endFloatingSearchLocked()
			if refresh && c.vm.Directory != "" && c.directoryStop == nil {
				c.setDirectoryLocked(c.vm.Directory)
			}
		}
		if c.vm.IsEmptyInput {
			c.showRecentFilesLocked()
			c.loadRecentFilesLocked()
		} else if refresh && !retained {
			c.recomputeQueryLocked()
		}
		c.vm.PanelVisible = true
		c.checkModifiedLocked()
		c.vm.ResolvedTheme = resolveColorScheme(c.config.Appearance.ColorScheme, c.desktop.SystemTheme(c.loopCtx))
		c.spawnCapabilitiesProbe()
		return nil

	case ActionOpenLaunchpad:
		c.endFloatingSearchLocked()
		c.leaveSearchLocked()
		c.setPanelHiddenLocked(false)
		c.cancelIdleGCLocked()
		c.vm.Surface = model.SurfaceLaunchpad
		c.vm.ActiveView = ViewLauncher
		c.vm.PanelVisible = true
		c.vm.ResolvedTheme = resolveColorScheme(c.config.Appearance.ColorScheme, c.desktop.SystemTheme(c.loopCtx))
		c.refreshLaunchpadLocked()
		c.spawnCapabilitiesProbe()
		return nil

	case ActionToggleSurface:
		if c.vm.ActiveView != ViewLauncher || c.vm.Modal != ModalNone || c.vm.CommandPage {
			return nil
		}
		target := ActionOpenLaunchpad
		if c.vm.Surface == model.SurfaceLaunchpad {
			target = ActionOpenSearch
		}
		return c.handleActionLocked(Action{Type: target})

	case ActionLaunchpadSetPage:
		if c.vm.Modal != ModalNone || c.vm.Launchpad.OpenFolderID != "" {
			return nil
		}
		// O(1) instant page switch: NEVER re-filter, re-sort, or recompute Pinyin!
		if a.MoveDelta != 0 {
			c.vm.Launchpad.Page += a.MoveDelta
		} else {
			c.vm.Launchpad.Page = a.Page
		}
		if c.launchpadCacheDirty {
			c.refreshLaunchpadLocked()
		} else {
			c.sliceLaunchpadPageLocked()
		}
		return nil

	case ActionLaunchpadSetPageSize:
		if a.PageSize > 0 {
			lp := &c.vm.Launchpad
			cols, rows := gridSize(a.PageSize, a.GridColumns, a.GridRows)
			if c.launchpadCacheDirty {
				c.refreshLaunchpadLocked()
			}
			if lp.Columns != cols || lp.Rows != rows {
				anchor := 0
				if lp.Page >= 0 && lp.Page < len(c.launchpadPages) {
					anchor = c.launchpadPages[lp.Page].start
				}
				lp.Columns, lp.Rows, lp.PageSize = cols, rows, cols*rows
				c.reflowLaunchpadLocked(anchor)
				c.sliceLaunchpadPageLocked()
			}
		}
		return nil

	case ActionLaunchpadFilter:
		if a.EditSequence != 0 {
			if a.EditSequence <= c.vm.LaunchpadEdit {
				return nil
			}
			c.vm.LaunchpadEdit = a.EditSequence
		}
		if c.vm.Launchpad.FilterQuery != a.Query {
			c.vm.Launchpad.FilterQuery = a.Query
			c.vm.Launchpad.Page = 0
			c.markLaunchpadDirtyLocked()
			c.refreshLaunchpadLocked()
		}
		return nil

	case ActionLaunchpadSetCategory:
		nextUnified := deriveUnifiedFilter(a.CategoryID, c.vm.Launchpad.OriginFilter)
		if c.vm.Launchpad.ActiveCategoryID != a.CategoryID || c.vm.Launchpad.UnifiedFilter != nextUnified {
			c.vm.Launchpad.ActiveCategoryID = a.CategoryID
			c.vm.Launchpad.UnifiedFilter = nextUnified
			c.vm.Launchpad.Page = 0
			c.markLaunchpadDirtyLocked()
			c.refreshLaunchpadLocked()
		}
		return nil

	case ActionLaunchpadSetOriginFilter:
		nextUnified := deriveUnifiedFilter(c.vm.Launchpad.ActiveCategoryID, a.OriginFilter)
		if c.vm.Launchpad.OriginFilter != a.OriginFilter || c.vm.Launchpad.UnifiedFilter != nextUnified {
			c.vm.Launchpad.OriginFilter = a.OriginFilter
			c.vm.Launchpad.UnifiedFilter = nextUnified
			c.vm.Launchpad.Page = 0
			c.markLaunchpadDirtyLocked()
			c.refreshLaunchpadLocked()
		}
		return nil

	case ActionLaunchpadSetUnifiedFilter:
		unified, catID, origin := normalizeUnifiedFilter(a.UnifiedFilter)
		if c.vm.Launchpad.UnifiedFilter != unified ||
			c.vm.Launchpad.ActiveCategoryID != catID ||
			c.vm.Launchpad.OriginFilter != origin {
			c.vm.Launchpad.UnifiedFilter = unified
			c.vm.Launchpad.ActiveCategoryID = catID
			c.vm.Launchpad.OriginFilter = origin
			c.vm.Launchpad.Page = 0
			c.markLaunchpadDirtyLocked()
			c.refreshLaunchpadLocked()
		}
		return nil

	case ActionLaunchpadReorderApp:
		return c.handleLaunchpadReorderLocked(a)

	case ActionCreateLaunchpadFolder:
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = i18n.T(c.vm.ActiveLocale, "folder.default_name")
		}
		f, err := c.catalog.CreateFolder(a.TargetAppID, a.DraggedAppID, name)
		if err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		// Text and pinned-only views intentionally flatten folders. Reveal
		// the new folder so it can be named and populated immediately.
		c.vm.Launchpad.FilterQuery = ""
		if c.vm.Launchpad.UnifiedFilter == "pinned" {
			c.vm.Launchpad.UnifiedFilter = "all"
		}
		c.persistAppsStateLocked()
		c.markLaunchpadDirtyLocked()
		c.refreshLaunchpadLocked()
		for _, g := range c.vm.Launchpad.AllGridItems {
			if g.Folder != nil && g.Folder.Folder.ID == f.ID {
				c.vm.Launchpad.Page = g.Page
				c.vm.Launchpad.OpenFolderID = f.ID
				c.sliceLaunchpadPageLocked()
				break
			}
		}
		return nil

	case ActionAddAppToFolder:
		if err := c.catalog.AddAppToFolder(a.FolderID, a.AppID); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.markLaunchpadDirtyLocked()
		c.refreshLaunchpadLocked()
		return nil

	case ActionRemoveAppFromFolder:
		dissolved, err := c.catalog.RemoveAppFromFolder(a.FolderID, a.AppID)
		if err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		if dissolved && c.vm.Launchpad.OpenFolderID == a.FolderID {
			c.vm.Launchpad.OpenFolderID = ""
		}
		c.persistAppsStateLocked()
		c.markLaunchpadDirtyLocked()
		c.refreshLaunchpadLocked()
		return nil

	case ActionRenameLaunchpadFolder:
		if err := c.catalog.RenameFolder(a.FolderID, a.Name); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.markLaunchpadDirtyLocked()
		c.refreshLaunchpadLocked()
		return nil

	case ActionResizeLaunchpadFolder:
		if err := c.catalog.ResizeFolder(a.FolderID, a.FolderSize); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.markLaunchpadDirtyLocked()
		c.refreshLaunchpadLocked()
		return nil

	case ActionDeleteLaunchpadFolder:
		if err := c.catalog.DeleteFolder(a.FolderID); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		if c.vm.Launchpad.OpenFolderID == a.FolderID {
			c.vm.Launchpad.OpenFolderID = ""
		}
		c.persistAppsStateLocked()
		c.markLaunchpadDirtyLocked()
		c.refreshLaunchpadLocked()
		return nil

	case ActionOpenLaunchpadFolder:
		c.vm.Launchpad.OpenFolderID = a.FolderID
		return nil

	case ActionViewBack:
		switch c.vm.ActiveView {
		case ViewLibrary:
			target := ActionOpenSearch
			if c.vm.Surface == model.SurfaceLaunchpad {
				target = ActionOpenLaunchpad
			}
			return c.handleActionLocked(Action{Type: target})
		case ViewSettings:
			a.View = c.settingsParent
		case ViewDiagnostics:
			a.View = c.diagnosticsParent
		}
		if a.View == "" {
			a.View = ViewLauncher
		}
		fallthrough
	case ActionSetView:
		c.cancelCommandLocked()
		if a.View == ViewLibrary {
			return c.libraryActionLocked(Action{Type: ActionLibrary})
		}
		if a.Type == ActionSetView && a.View != c.vm.ActiveView {
			switch a.View {
			case ViewSettings:
				c.settingsParent = ViewLauncher
				if c.vm.ActiveView == ViewLibrary {
					c.settingsParent = ViewLibrary
				}
			case ViewDiagnostics:
				c.diagnosticsParent = c.vm.ActiveView
			}
		}
		c.vm.ActiveView = a.View
		if a.View == ViewDiagnostics {
			c.spawnDiagnosticsRefresh(a.IncludeUnsanitize)
		}
		return nil

	case ActionOpenModal:
		c.vm.SourceCandidate = a.NativeRoot
		c.vm.Modal = a.Modal
		c.vm.EditingApp = nil
		c.vm.EditingAppOverride = nil
		if a.Modal == ModalRemoveApp {
			if ent, _, ok := c.catalog.Get(a.AppID); !ok || ent.SourceKind != model.AppSourceManual {
				c.vm.Modal = ModalNone
				return model.NewError(model.ErrActionUnsupported, "only manual entries can be removed")
			}
		}
		if (a.Modal == ModalEditApp || a.Modal == ModalRemoveApp) && a.AppID != "" {
			if ent, ov, ok := c.catalog.Get(a.AppID); ok {
				cpE := ent
				cpE.LaunchTarget = ent.LaunchTarget.Clone()
				cpO := ov
				c.vm.EditingApp = &cpE
				c.vm.EditingAppOverride = &cpO
			}
		}
		return nil

	case ActionExtension:
		return c.extensionActionLocked(a.Extension)
	case ActionLibrary:
		return c.libraryActionLocked(a)
	case ActionCloseModal:
		c.clearTemplateLocked()
		c.vm.LibrarySheet = nil
		c.pendingOpen = nil
		c.vm.SourceCandidate = ""
		c.vm.Modal = ModalNone
		c.vm.EditingApp = nil
		c.vm.EditingAppOverride = nil
		return nil

	case ActionDismissToast:
		if a.ToastSeq == 0 || a.ToastSeq == c.vm.ToastSeq {
			c.vm.Toast = nil
		}
		return nil

	// Query / Scope / Filter / Selection / Paging
	case ActionExpandSearch:
		c.vm.CompactExpanded = a.Enabled
		if a.Enabled && c.vm.IsEmptyInput {
			c.showRecentFilesLocked()
			c.loadRecentFilesLocked()
		}
		return nil
	case ActionCompactMode:
		c.config.Appearance.CompactSearch = a.Enabled
		c.vm.Config = c.config
		c.vm.CompactExpanded = false
		if !c.panelHidden && c.vm.Surface == model.SurfaceSearch && c.vm.IsEmptyInput && !c.vm.CompactCollapsed() {
			c.showRecentFilesLocked()
			c.loadRecentFilesLocked()
		}
		c.persistConfigLocked()
		return nil
	case ActionPreview:
		return c.openPreviewLocked(a)
	case ActionFileTransfer, ActionConfirmOpenFiles:
		return c.transferLocked(a)
	case ActionFileSelect:
		return c.selectFilesLocked(a)
	case ActionFileMode:
		c.clearFileSelectionLocked()
		c.vm.FileSelectMode = a.Enabled
		return nil
	case ActionFolderTools:
		return c.folderToolsLocked(a)
	case ActionSearchDirectory:
		return c.searchDirectoryLocked(a.NativeRoot, a.Query, a.Scope)
	case ActionCommandMode:
		return c.switchCommandPageLocked()
	case ActionSetQuery:
		if a.EditSequence != 0 {
			if a.EditSequence <= c.vm.SearchEdit {
				return nil
			}
			c.vm.SearchEdit = a.EditSequence
		}
		// An explicit query (including CLI activation) starts a search.
		// Refreshes from the index still stay suspended behind Favorites.
		if c.vm.ActiveView == ViewLibrary {
			c.vm.ActiveView, c.vm.Surface = ViewLauncher, model.SurfaceSearch
		}
		c.vm.CompactExpanded = false
		c.vm.RawQuery = a.Query
		c.userMovedSelect = false
		c.recomputeQueryLocked()
		return nil

	case ActionSetScope:
		c.setScopeLocked(a.Scope)
		return nil

	case ActionCycleScope:
		c.cycleScopeLocked(a.CycleDelta)
		return nil

	case ActionToggleFilterButton:
		return c.toggleFilterButtonLocked(a)
	case ActionFilterVisibility, ActionResetFilterVisibility, ActionHideAllFilters:
		return c.filterVisibilityLocked(a)
	case ActionClearFilterChips, ActionSetFilterChips:
		if a.Type == ActionClearFilterChips {
			a.FilterChips = model.QueryFilters{}
			c.vm.Sort = model.SortRelevance
		}
		c.userMovedSelect = false
		c.vm.FilterChips = sanitizeFilterChips(c.vm.FilterChips, a.FilterChips, c.vm.Scope)
		c.recomputeQueryLocked()
		return nil

	case ActionClearIncompatibleFilter:
		c.clearIncompatibleFiltersLocked()
		return nil

	case ActionSetSort:
		if !a.Sort.ValidFor(c.vm.Scope) {
			return model.NewError(model.ErrInvalidQuery, "invalid sort order")
		}
		if a.Sort != c.vm.Sort {
			c.userMovedSelect = false
			c.vm.Sort = a.Sort
			c.recomputeQueryLocked()
		}
		return nil

	case ActionSetSearchOptions:
		if a.IncludePathMatch != nil {
			c.vm.IncludePathMatch = *a.IncludePathMatch
		}
		if a.EnableFuzzy != nil {
			c.vm.EnableFuzzy = *a.EnableFuzzy
		}
		c.recomputeQueryLocked()
		return nil

	case ActionSelectResult:
		c.vm.SelectedResultID = a.ResultID
		c.userMovedSelect = true
		return nil

	case ActionMoveSelection:
		c.moveSelectionLocked(a.MoveDelta)
		return nil

	case ActionToggleExpandApps:
		c.vm.AppsExpanded = !c.vm.AppsExpanded
		c.rebuildFlatResultsLocked()
		return nil

	case ActionLoadMore:
		c.triggerLoadMoreLocked()
		return nil

	case ActionApplyHistoryQuery:
		return c.applyHistoryQueryLocked(a.HistoryEntryID)

	// Execution & Actions
	case ActionExecuteSelected:
		if len(c.vm.SelectedFiles) > 0 {
			if a.ItemAction != model.ActionCopyFiles && a.ItemAction != model.ActionCopyPath && a.ItemAction != model.ActionOpen {
				return model.NewError(model.ErrActionUnsupported, "invalid multi-selection action")
			}
			return c.transferLocked(a)
		}
		return c.executeSelectedLocked(a.ItemAction)

	case ActionInvokeItem:
		return c.invokeItemActionLocked(a.ResultID, a.ItemAction)

	// App Catalog Management
	case ActionRefreshApps:
		c.spawnAppDiscovery()
		return nil

	case ActionSetActiveCategory:
		c.vm.ActiveCategoryID = a.CategoryID
		c.refreshEmptyStateLocked()
		return nil

	case ActionAddManualApp:
		return c.handleAddManualAppLocked(a.ManualApp)

	case ActionUpdateManualApp:
		return c.handleUpdateManualAppLocked(a.ManualApp)

	case ActionDeleteManualApp:
		if err := c.catalog.DeleteManualApp(a.AppID); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		if c.vm.Modal == ModalRemoveApp {
			c.vm.Modal = ModalNone
			c.vm.EditingApp = nil
			c.vm.EditingAppOverride = nil
		}
		c.persistAppsStateLocked()
		c.refreshCatalogViewsAndQueryLocked()
		return nil

	case ActionHideApp:
		if err := c.catalog.HideApp(a.AppID); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshCatalogViewsAndQueryLocked()
		c.setToastLocked("info", "已隐藏此应用，可在设置中随时恢复")
		return nil

	case ActionRestoreApp:
		if err := c.catalog.RestoreApp(a.AppID); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshCatalogViewsAndQueryLocked()
		c.setToastLocked("success", i18n.Tf(c.vm.ActiveLocale, "toast.batch_restored", 1))
		return nil

	case ActionBatchHideApps:
		n := c.catalog.BatchHideApps(a.AppIDs)
		if n > 0 {
			c.persistAppsStateLocked()
			c.refreshCatalogViewsAndQueryLocked()
			c.setToastLocked("info", i18n.Tf(c.vm.ActiveLocale, "toast.batch_hidden", n))
		}
		return nil

	case ActionBatchRestoreApps:
		n := c.catalog.BatchRestoreApps(a.AppIDs)
		if n > 0 {
			c.persistAppsStateLocked()
			c.refreshCatalogViewsAndQueryLocked()
			c.setToastLocked("success", i18n.Tf(c.vm.ActiveLocale, "toast.batch_restored", n))
		}
		return nil

	case ActionSetAppPin:
		if err := c.catalog.SetPinned(a.AppID, a.Pinned); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshCatalogViewsAndQueryLocked()
		return nil

	case ActionReorderApp:
		if err := c.catalog.SetOrder(a.AppID, a.Order); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshCatalogViewsAndQueryLocked()
		return nil

	case ActionSetAppAlias, ActionSetAppAliases:
		if err := c.catalog.SetAlias(a.AppID, a.Alias, a.Aliases); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshCatalogViewsAndQueryLocked()
		c.setToastLocked("success", i18n.T(c.vm.ActiveLocale, "toast.alias_saved"))
		return nil

	case ActionSetAppOrigin:
		if err := c.catalog.SetOrigin(a.AppID, a.AppOrigin); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshCatalogViewsAndQueryLocked()
		return nil

	case ActionSetAppCategory:
		if err := c.catalog.SetAppCategory(a.AppID, a.CategoryID); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshCatalogViewsAndQueryLocked()
		return nil

	case ActionAddCategory:
		if _, err := c.catalog.AddCategory(a.Name); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshEmptyStateLocked()
		return nil

	case ActionRenameCategory:
		if err := c.catalog.RenameCategory(a.CategoryID, a.Name); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshEmptyStateLocked()
		return nil

	case ActionMoveCategory:
		if err := c.catalog.MoveCategory(a.CategoryID, a.Order); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.persistAppsStateLocked()
		c.refreshEmptyStateLocked()
		return nil

	case ActionDeleteCategory:
		if err := c.catalog.DeleteCategory(a.CategoryID); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		if c.vm.ActiveCategoryID == a.CategoryID {
			c.vm.ActiveCategoryID = ""
		}
		if c.vm.Launchpad.ActiveCategoryID == a.CategoryID {
			c.vm.Launchpad.ActiveCategoryID = ""
			c.vm.Launchpad.UnifiedFilter = deriveUnifiedFilter("", c.vm.Launchpad.OriginFilter)
		}
		c.persistAppsStateLocked()
		c.refreshEmptyStateLocked()
		c.markLaunchpadDirtyLocked()
		c.refreshLaunchpadLocked()
		return nil

	// Onboarding, Sources & Indexing
	case ActionCompleteOnboarding:
		return c.handleCompleteOnboardingLocked(a.Onboarding)

	case ActionAddSource:
		return c.handleAddSourceLocked(a)

	case ActionUpdateSource:
		return c.handleUpdateSourceLocked(a)

	case ActionRemoveSource:
		return c.handleRemoveSourceLocked(a.SourceID)

	case ActionPauseIndex:
		return c.handleIndexControlLocked("pause", a.SourceID, "")

	case ActionResumeIndex:
		return c.handleIndexControlLocked("resume", a.SourceID, "")

	case ActionRebuildIndex:
		return c.handleIndexControlLocked("rebuild", a.SourceID, a.RebuildScope)

	case ActionConfigureContent:
		return c.handleConfigureContentLocked(a)

	case ActionClearContentIndex:
		return c.handleClearContentLocked(a.SourceID)

	case ActionSetDefaultIndexMode:
		return c.handleSetDefaultIndexModeLocked(a.SourceMode)

	// Settings, Materials, i18n, Gesture Hotkeys, Auto-Update, History, Import/Export, Diagnostics
	case ActionUpdateAppearance:
		return c.handleUpdateAppearanceLocked(a.Appearance)

	case ActionSetMaterial:
		return c.handleSetMaterialLocked(a.Material)

	case ActionSetOpacity:
		return c.handleSetOpacityLocked(a.Opacity)

	case ActionSetLaunchpadIconSize:
		return c.handleSetLaunchpadIconSizeLocked(a.IconSize)

	case ActionSetLaunchpadLabelMaxChars:
		return c.handleSetLaunchpadLabelMaxCharsLocked(a.LabelMaxChars)

	case ActionSetFontFamily:
		return c.handleSetFontFamilyLocked(a.FontFamily)

	case ActionSetFontSize:
		// A delayed slider commit must preserve newer changes to other settings.
		appearance := c.config.Appearance
		appearance.FontSize = max(11, min(22, a.FontSize))
		return c.handleUpdateAppearanceLocked(&appearance)

	case ActionEnableFloatingHotkey:
		c.config.Startup.DisableFloatingHotkey = !a.Enabled
		c.vm.Config = c.config
		c.persistConfigLocked()
		return c.syncFloatingHotkeyLocked()

	case ActionSetTaskbarResident:
		return c.handleSetTaskbarResidentLocked(a.TaskbarResident || a.Enabled)

	case ActionSetTaskbarPosition:
		return c.handleSetTaskbarPositionLocked(a.TaskbarPosition)

	case ActionSetActionShortcut:
		return c.handleSetActionShortcutLocked(a.ShortcutID, a.HotkeyBinding)

	case ActionResetActionShortcuts:
		return c.handleResetActionShortcutsLocked()

	case ActionTrimEngineMemoryNow:
		return c.handleTrimEngineMemoryNowLocked()

	case ActionToggleWindowPin:
		c.vm.WindowPinned = !c.vm.WindowPinned
		return nil

	case ActionSetWindowPin:
		c.vm.WindowPinned = a.Pinned
		return nil

	case ActionSetPerformanceMode:
		if !a.PerformanceMode.Valid() {
			return model.NewError(model.ErrInvalidQuery, "invalid performance mode")
		}
		c.config.PerformanceMode = a.PerformanceMode
		c.applyPerformanceLocked()
		return nil
	case ActionSetIdleSeconds:
		if a.IdleSeconds < 1 || a.IdleSeconds > 86400 {
			return model.NewError(model.ErrInvalidQuery, "invalid idle delay")
		}
		if c.config.LowMemory.IdleSeconds != a.IdleSeconds {
			// A trailing text edit changes the stored preference, never
			// the newly chosen preset or the other advanced switches.
			c.config.LowMemory.IdleSeconds = a.IdleSeconds
			c.vm.Config = c.config
			if c.config.PerformanceMode == model.PerformanceAdvanced {
				c.vm.LowMemory = c.config.EffectiveLowMemory()
				if c.panelHidden {
					c.scheduleIdleReleaseLocked()
				}
			}
			c.persistConfigLocked()
		}
		return nil
	case ActionSetLowMemoryConfig:
		return c.handleSetLowMemoryConfigLocked(a.LowMemory)

	case ActionSetTheme:
		return c.handleSetThemeLocked(a.ColorScheme)

	case ActionSetLanguage:
		err := c.handleSetLanguageLocked(a.Language)
		if err == nil {
			c.rebuildCommandsLocked()
			if c.vm.CommandMode {
				c.recomputeQueryLocked()
			}
		}
		return err

	case ActionUpdateHotkey:
		return c.handleUpdateHotkeyLocked(a.Hotkey)

	case ActionSetSurfaceHotkey:
		return c.handleSetSurfaceHotkeyLocked(a.Surface, a.HotkeyBinding)

	case ActionStartHotkeyCapture:
		return c.handleStartHotkeyCaptureLocked(a.Surface, a.HotkeyTrigger, a.ShortcutID)

	case ActionCancelHotkeyCapture:
		c.desktop.StopHotkeyCapture()
		c.vm.RecordingShortcutID = ""
		c.vm.RecordingHotkeySurface = ""
		c.vm.RecordingHotkeyTrigger = ""
		return nil

	case ActionCompleteHotkeyCapture:
		c.desktop.StopHotkeyCapture()
		c.vm.RecordingShortcutID = ""
		c.vm.RecordingHotkeySurface = ""
		c.vm.RecordingHotkeyTrigger = ""
		if strings.TrimSpace(a.ShortcutID) != "" {
			return c.handleSetActionShortcutLocked(a.ShortcutID, a.HotkeyBinding)
		}
		return c.handleSetSurfaceHotkeyLocked(a.Surface, a.HotkeyBinding)

	case ActionSetStopPrivilegedServiceOnExit:
		c.config.Indexing.StopPrivilegedServiceOnExit = a.Enabled
		c.vm.Config = c.config
		c.persistConfigLocked()
		return nil
	case ActionConfirmNTFS:
		if c.vm.Modal != ModalNTFSConsent || c.panelHidden {
			return nil
		}
		c.vm.Modal = ModalNone
		return c.handleLaunchNTFSHelperElevatedLocked("")
	case ActionLaunchNTFSHelperElevated:
		c.ntfsOffered = true
		return c.handleLaunchNTFSHelperElevatedLocked(a.HelperPath)

	case ActionExportDiagnosticsJSON:
		return c.handleExportDiagnosticsJSONLocked(a.ExportPath)

	case ActionCopySurfaceHotkeyCommand:
		cmd := c.desktop.CustomShortcutCommandFor(a.Surface)
		if err := c.desktop.CopyText(c.loopCtx, cmd); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.setToastLocked("success", i18n.Tf(c.vm.ActiveLocale, "toast.copied_command", cmd))
		return nil

	case ActionSetAutostart:
		return c.handleSetAutostartLocked(a.Enabled)

	case ActionCheckUpdates:
		return c.handleCheckUpdatesLocked(a.ManualCheck)

	case ActionInstallUpdate:
		return c.handleInstallUpdateLocked()

	case ActionSkipUpdate:
		return c.handleSkipUpdateLocked()

	case ActionSetPreviewChannel:
		return c.handleSetPreviewChannelLocked(a.Enabled)
	case ActionSetAutoUpdate:
		return c.handleSetAutoUpdateLocked(a.Enabled, a.CheckIntervalHours)

	case ActionSetHistoryEnabled:
		c.config.History.Enabled = a.Enabled
		c.vm.Config = c.config
		c.history.SetRecording(a.Enabled)
		c.resetRecentsLocked()
		if a.Enabled {
			c.recentAfter = c.opts.Now().UnixNano()
		}
		c.refreshEmptyStateLocked()
		c.loadRecentFilesLocked()
		c.persistConfigLocked()
		return nil

	case ActionSetIncognito:
		if c.access != nil {
			if err := c.access.Private(a.Enabled); err != nil {
				c.setErrorToastLocked(err)
				return err
			}
			c.vm.Access = c.access.Snapshot()
		}
		c.history.SetIncognito(a.Enabled)
		if c.vm.Incognito && !a.Enabled {
			c.recentAfter = c.opts.Now().UnixNano()
		}
		c.vm.Incognito = a.Enabled
		c.resetRecentsLocked()
		c.refreshEmptyStateLocked()
		c.loadRecentFilesLocked()
		if a.Enabled {
			c.setToastLocked("info", "已开启本次会话无痕模式，退出后不补写记录")
		} else {
			c.setToastLocked("info", "已退出无痕模式")
		}
		return nil

	case ActionDeleteHistoryQuery:
		if err := c.history.DeleteQuery(a.HistoryEntryID); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.refreshEmptyStateLocked()
		return nil

	case ActionClearHistory:
		if _, err := c.history.ClearHistory(a.ResetUsageRanking); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.resetRecentsLocked()
		c.refreshEmptyStateLocked()
		c.setToastLocked("success", "已清除搜索历史")
		return nil

	case ActionResetUsageRanking:
		if _, err := c.history.ResetUsageRanking(); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		if !c.vm.IsEmptyInput {
			c.recomputeQueryLocked()
		}
		c.setToastLocked("success", "已重置使用排序统计")
		return nil

	case ActionExportConfig:
		return c.handleExportConfigLocked(a.ExportPath)

	case ActionImportConfig:
		return c.handleImportConfigLocked(a.ImportPath, a.ImportBytes)

	case ActionRefreshDiagnostics:
		c.spawnDiagnosticsRefresh(a.IncludeUnsanitize)
		return nil

	case ActionCopyDiagnostics:
		return c.handleCopyDiagnosticsLocked()

	case ActionCopyCustomHotkeyCommand:
		cmd := c.desktop.CustomShortcutCommand()
		if err := c.desktop.CopyText(c.loopCtx, cmd); err != nil {
			c.setErrorToastLocked(err)
			return err
		}
		c.setToastLocked("success", "已复制自定义快捷键命令: "+cmd)
		return nil

	case ActionStopDaemon:
		return c.handleStopDaemonLocked()

	default:
		return model.NewError(model.ErrActionUnsupported, fmt.Sprintf("unknown action %q", a.Type))
	}
}

func (c *Core) handleInternalEventLocked(ev internalEvent) bool {
	switch ev.kind {
	case evTemplate:
		c.finishTemplateLocked(ev)
		return true
	case evExtension:
		return c.finishExtensionLocked(ev.extension, ev.err)
	case evLibrary:
		c.finishLibraryLocked(ev)
		return true
	case evPreview:
		return c.finishPreviewLocked(ev)
	case evFolder:
		return c.finishFolderLocked(ev.folder)
	case evDirectory:
		if ev.directorySeq != c.directorySeq {
			return false
		}
		c.directoryStop = nil
		c.directoryValid = ev.directoryValid
		if !c.panelHidden {
			c.recomputeQueryLocked()
		}
		return true
	case evCalculation:
		return c.finishCalculationLocked(ev.command)
	case evCommand:
		c.finishCommandLocked(ev.command, ev.err)
		return true
	case evAppsDiscovered:
		defer c.finishAppDiscoveryLocked()
		if ev.err != nil {
			c.recordErrorLocked(model.ErrInternal)
			return false
		}
		c.catalog.MergeDiscovered(ev.discoveredApps)
		c.catalog.RevalidateManualApps(func(ent model.AppEntry) (bool, string) {
			return c.desktop.ValidateAppTarget(c.loopCtx, ent)
		})
		c.refreshCatalogViewsAndQueryLocked()
		c.spawnPrewarmAppIconsLocked()
		return true

	case evRecentModified:
		if ev.recentSequence != c.recentSequence {
			return false
		}
		c.recentCancel = nil
		c.modifiedFiles = ev.modified
		if c.panelHidden || !c.vm.IsEmptyInput {
			return false
		}
		c.showRecentFilesLocked()
		return true
	case evRecentFiles:
		if ev.recentSequence != c.recentSequence {
			return false
		}
		c.recentCancel = nil
		c.systemRecent = ev.recents
		if !c.vm.IsEmptyInput || c.panelHidden {
			return false
		}
		c.showRecentFilesLocked()
		return true
	case evSearchBatch:
		if !c.acceptSearchEventLocked(ev) {
			return false
		}
		c.handleSearchBatchEventLocked(ev)
		return true

	case evActionCompleted:
		c.handleActionCompletedLocked(ev)
		return true

	case evBackendConnected:
		c.handleBackendConnectedLocked(ev)
		return true

	case evBackendDisconnected:
		c.handleBackendDisconnectedLocked(ev.err)
		return true

	case evBackendSourcesLoaded:
		return c.handleBackendSourcesLoadedLocked(ev)

	case evBackendEvent:
		return c.handleProtocolEventLocked(ev.protocolFrame)

	case evDiagnosticsLoaded:
		c.handleDiagnosticsLoadedLocked(ev)
		return true

	case evAutostartLoaded:
		if ev.err == nil {
			c.vm.AutostartEnabled = ev.autostart
			c.config.Startup.LaunchOnLogin = ev.autostart
			c.vm.Config = c.config
		}
		return true

	case evCapabilitiesLoaded:
		if ev.desktopCap != nil {
			cp := *ev.desktopCap
			c.vm.Capabilities.Desktop = &cp
		}
		return true

	case evHotkeyUpdated:
		if ev.hotkeySt != nil {
			c.vm.HotkeyStatus = *ev.hotkeySt
			c.vm.SearchHotkeyStatus = *ev.hotkeySt
			if c.vm.Capabilities.Desktop != nil {
				c.vm.Capabilities.Desktop.HotkeyState = ev.hotkeySt.State
				c.vm.Capabilities.Desktop.HotkeyBinding = ev.hotkeySt.Bound
				c.vm.Capabilities.Desktop.HotkeyReason = ev.hotkeySt.Reason
			}
		}
		return true

	case evSurfaceHotkeyUpdated:
		if ev.hotkeySt != nil {
			if ev.hotkeySurface == model.FloatingSearchHotkey {
				c.vm.FloatingHotkeyStatus = *ev.hotkeySt
			} else if ev.hotkeySurface == model.SurfaceLaunchpad {
				c.vm.LaunchpadHotkeyStatus = *ev.hotkeySt
			} else {
				c.vm.SearchHotkeyStatus = *ev.hotkeySt
				c.vm.HotkeyStatus = *ev.hotkeySt
				if c.vm.Capabilities.Desktop != nil {
					c.vm.Capabilities.Desktop.HotkeyState = ev.hotkeySt.State
					c.vm.Capabilities.Desktop.HotkeyBinding = ev.hotkeySt.Bound
					c.vm.Capabilities.Desktop.HotkeyReason = ev.hotkeySt.Reason
				}
			}
		}
		return true

	case evUpdateChecked:
		c.handleUpdateCheckedLocked(ev)
		return true

	case evUpdateProgress:
		if ev.updateState != "" {
			c.vm.UpdateStatus.State = ev.updateState
		}
		c.vm.UpdateStatus.ProgressPct = ev.updateProgress
		if ev.updatePath != "" {
			c.vm.UpdateStatus.DownloadedPath = ev.updatePath
		}
		return true

	case evUpdateFinished:
		c.vm.UpdateStatus.State = ev.updateState
		if ev.updatePath != "" {
			c.vm.UpdateStatus.DownloadedPath = ev.updatePath
		}
		if ev.err != nil {
			c.vm.UpdateStatus.Error = ev.err.Error()
			c.setToastLocked("error", ev.err.Error())
		} else {
			c.vm.UpdateStatus.Error = ""
			c.vm.UpdateStatus.ProgressPct = 100
		}
		return true

	case evHotkeyCaptured:
		c.vm.RecordingShortcutID = ""
		c.vm.RecordingHotkeySurface = ""
		c.vm.RecordingHotkeyTrigger = ""
		if ev.capturedBinding != nil {
			if ev.shortcutID != "" {
				_ = c.handleSetActionShortcutLocked(ev.shortcutID, ev.capturedBinding)
			} else {
				_ = c.handleSetSurfaceHotkeyLocked(ev.hotkeySurface, ev.capturedBinding)
			}
		}
		return true

	case evHotkeyCaptureCancelled:
		c.vm.RecordingShortcutID = ""
		c.vm.RecordingHotkeySurface = ""
		c.vm.RecordingHotkeyTrigger = ""
		return true

	case evIconsPrewarmed:
		c.vm.IconsReadySeq++
		return false

	case evNTFSProbed:
		c.ntfsProbing = false
		if c.panelHidden || c.ntfsOffered {
			return false
		}
		if !ev.needsNTFS {
			c.ntfsOffered = true
			return false
		}
		if c.vm.Modal != ModalNone || c.vm.RecordingHotkeySurface != "" || c.vm.RecordingShortcutID != "" || c.vm.Launchpad.OpenFolderID != "" {
			return false
		}
		c.ntfsOffered = true
		c.vm.Modal = ModalNTFSConsent
		return true
	case evNTFSLaunchFinished:
		if c.ntfsPollCancel != nil {
			c.ntfsPollCancel()
			c.ntfsPollCancel = nil
		}
		if ev.err != nil {
			c.setErrorToastLocked(ev.err)
		} else {
			c.setToastLocked("success", i18n.T(c.vm.ActiveLocale, "toast.ntfs_helper_launched"))
			c.handleNTFSHelperOnlineLocked(ev.ntfsHelperInfo)
		}
		return true

	case evToast:
		c.setToastLocked(ev.toastSeverity, ev.toastMsg)
		return false
	}
	return false
}

func (c *Core) handleAddManualAppLocked(in *ManualAppInput) error {
	if in == nil {
		return model.NewError(model.ErrInvalidQuery, "missing manual app payload")
	}
	appID, reused, err := c.catalog.AddManualApp(*in)
	if err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	// Validate target availability immediately without losing the entry.
	if ent, _, ok := c.catalog.Get(appID); ok && ent.SourceKind == model.AppSourceManual {
		c.catalog.RevalidateManualApps(func(e model.AppEntry) (bool, string) {
			if e.AppID != appID {
				return e.Available, e.UnavailableReason
			}
			return c.desktop.ValidateAppTarget(c.loopCtx, e)
		})
	}
	c.persistAppsStateLocked()
	c.vm.Modal = ModalNone
	c.refreshCatalogViewsAndQueryLocked()
	if reused {
		c.setToastLocked("success", "已固定到启动台（复用系统应用入口）")
	} else {
		c.setToastLocked("success", "已添加到启动台")
	}
	return nil
}

func (c *Core) handleUpdateManualAppLocked(in *ManualAppInput) error {
	if in == nil {
		return model.NewError(model.ErrInvalidQuery, "missing manual app payload")
	}
	if err := c.catalog.UpdateManualApp(*in); err != nil {
		c.setErrorToastLocked(err)
		return err
	}
	c.catalog.RevalidateManualApps(func(e model.AppEntry) (bool, string) {
		if e.AppID != in.AppID {
			return e.Available, e.UnavailableReason
		}
		return c.desktop.ValidateAppTarget(c.loopCtx, e)
	})
	c.persistAppsStateLocked()
	c.vm.Modal = ModalNone
	c.vm.EditingApp = nil
	c.vm.EditingAppOverride = nil
	c.refreshCatalogViewsAndQueryLocked()
	c.setToastLocked("success", "已更新手动应用")
	return nil
}

func (c *Core) refreshEmptyStateLocked() {
	pinned, catalogApps, hidden := c.catalog.Views(c.vm.ActiveCategoryID)
	c.vm.PinnedApps = pinned
	c.vm.Categories = c.catalog.Categories()
	c.vm.CatalogApps = catalogApps
	c.vm.HiddenApps = hidden

	hiddenIDs := c.catalog.HiddenAppIDs()
	histSnap := c.history.Snapshot(hiddenIDs)
	// Scope-relevant history: in Content scope show recent content queries first; otherwise recent queries.
	if c.vm.Scope == model.ScopeContent {
		var contentQ []model.QueryHistoryEntry
		for _, q := range histSnap.Queries {
			if q.Scope == model.ScopeContent {
				contentQ = append(contentQ, q)
			}
		}
		c.vm.RecentQueries = contentQ
	} else {
		c.vm.RecentQueries = histSnap.Queries
	}
	c.vm.RecentItems = histSnap.RecentItems
	c.recentAfter = max(c.recentAfter, histSnap.RecentAfter)
	if c.vm.Incognito || !c.config.History.Enabled {
		c.vm.RecentItems = nil
		c.vm.RecentQueries = nil
	}
	c.showRecentFilesLocked()
	c.refreshContentCoverageSummaryLocked()
}

func (c *Core) refreshCatalogViewsAndQueryLocked() {
	c.refreshEmptyStateLocked()
	c.markLaunchpadDirtyLocked()
	c.refreshLaunchpadLocked()
	if !c.vm.CommandMode && !c.vm.IsEmptyInput && (c.vm.Scope == model.ScopeAll || c.vm.Scope == model.ScopeApps) {
		c.runLocalAppSearchLocked()
		c.rebuildFlatResultsLocked()
	}
}

func (c *Core) notifyLocaleChangedAsync(loc model.Language) {
	c.subMu.RLock()
	cb := c.onLocaleChanged
	c.subMu.RUnlock()
	if cb != nil {
		go cb(loc)
	}
}

func resolveColorScheme(scheme model.ColorScheme, sysTheme string) string {
	switch scheme {
	case model.ColorSchemeLight:
		return "light"
	case model.ColorSchemeDark:
		return "dark"
	default:
		if sysTheme == "dark" {
			return "dark"
		}
		return "light"
	}
}

func (c *Core) refreshContentCoverageSummaryLocked() {
	enabledCount := 0
	var extracted, pending, skipped, failed int64
	statusByID := make(map[string]model.IndexStatus, len(c.vm.IndexStatuses))
	for _, st := range c.vm.IndexStatuses {
		statusByID[st.SourceID] = st
	}
	for _, src := range c.vm.Sources {
		if src.ContentPolicy.Enabled {
			enabledCount++
			if st, ok := statusByID[src.SourceID]; ok {
				extracted += st.Counts.Extracted
				pending += st.Counts.PendingExtract
				skipped += st.Counts.Skipped + st.Counts.FormatUnsupported + st.Counts.EncodingUnsupported
				failed += st.Counts.Failed
			}
		}
	}
	c.vm.ContentConfigured = enabledCount > 0
	if enabledCount == 0 {
		c.vm.ContentCoverageSummary = "尚未配置内容索引目录；点击下方按钮选择要索引正文的文件夹。"
	} else {
		c.vm.ContentCoverageSummary = fmt.Sprintf("已启用 %d 个内容索引位置：已提取 %d，待提取 %d，跳过 %d，失败 %d",
			enabledCount, extracted, pending, skipped, failed)
	}
}

func (c *Core) persistAppsStateLocked() {
	if c.opts.Paths.AppsStateFile == "" {
		return
	}
	st := c.catalog.ExportState()
	if err := persistence.SaveAppsState(c.opts.Paths.AppsStateFile, st); err != nil {
		c.recordErrorLocked(model.ErrInternal)
		c.setToastLocked("error", "保存启动台状态失败: "+err.Error())
	}
}

func (c *Core) rememberConfigLocked() {
	saved := c.config
	saved.Startup.ActionShortcuts = maps.Clone(saved.Startup.ActionShortcuts)
	saved.FilterVisibility = maps.Clone(saved.FilterVisibility)
	saved.Indexing.GlobalNameExcludeGlobs = slices.Clone(saved.Indexing.GlobalNameExcludeGlobs)
	saved.Indexing.GlobalContentExcludeGlobs = slices.Clone(saved.Indexing.GlobalContentExcludeGlobs)
	c.savedConfig = &saved
}

func (c *Core) persistConfigLocked() {
	if c.opts.Paths.ConfigFile == "" {
		return
	}
	if c.savedConfig != nil && reflect.DeepEqual(*c.savedConfig, c.config) {
		return
	}
	if err := persistence.SaveConfig(c.opts.Paths.ConfigFile, c.config); err != nil {
		c.recordErrorLocked(model.ErrInternal)
		c.setToastLocked("error", "保存配置失败: "+err.Error())
	} else {
		c.rememberConfigLocked()
	}
}

func (c *Core) setToastLocked(severity, msg string) {
	c.toastSeq++
	seq := c.toastSeq
	c.vm.ToastSeq = seq
	c.vm.Toast = &ToastMessage{
		ID:       seq,
		Severity: severity,
		Message:  msg,
		At:       c.opts.Now(),
	}
	if c.toastTimer != nil {
		c.toastTimer.Stop()
	}
	dur := 2800 * time.Millisecond
	if c.opts.ToastDurationOverride != nil {
		dur = *c.opts.ToastDurationOverride
	}
	if dur > 0 {
		c.toastTimer = time.AfterFunc(dur, func() {
			c.Dispatch(Action{Type: ActionDismissToast, ToastSeq: seq})
		})
	}
}

func (c *Core) setErrorToastLocked(err error) {
	if err == nil {
		return
	}
	if appErr, ok := err.(*model.AppError); ok {
		c.recordErrorLocked(appErr.Code)
		c.setToastLocked("error", appErr.Message)
		return
	}
	c.recordErrorLocked(model.ErrInternal)
	c.setToastLocked("error", err.Error())
}

func (c *Core) recordErrorLocked(code model.ErrorCode) {
	if code == "" {
		return
	}
	c.recentErrors[code]++
}

func (c *Core) spawnAutostartProbe() {
	ctx := c.loopCtx
	go func() {
		enabled, err := c.desktop.AutostartEnabled(ctx)
		c.emitInternal(internalEvent{
			kind:      evAutostartLoaded,
			autostart: enabled,
			err:       err,
		})
	}()
}

func (c *Core) spawnCapabilitiesProbe() {
	ctx := c.loopCtx
	go func() {
		cap := c.desktop.Capabilities(ctx)
		c.emitInternal(internalEvent{
			kind:       evCapabilitiesLoaded,
			desktopCap: &cap,
		})
	}()
}

// Warm just one small row while the search surface is empty. The
// launchpad owns page and folder prefetch and shares the 48px cache.
func (c *Core) spawnPrewarmAppIconsLocked() {
	if c.panelHidden || c.config.ReduceEffects() || c.vm.ActiveView != ViewLauncher || c.vm.RawQuery != "" {
		return
	}
	if c.iconWarmCancel != nil {
		c.iconWarmCancel()
	}
	if c.desktop == nil || c.loopCtx == nil {
		return
	}
	apps := c.launchpadFiltered
	if len(apps) == 0 {
		return
	}
	maxEagerPrewarmApps := 8
	if c.vm.Surface == model.SurfaceLaunchpad {
		maxEagerPrewarmApps = min(32, max(8, c.vm.Launchpad.PageSize))
	}
	if len(apps) > maxEagerPrewarmApps {
		apps = apps[:maxEagerPrewarmApps]
	}
	reqs := make([]desktop.IconRequest, 0, len(apps))
	const size = 48
	themeName := c.vm.ResolvedTheme
	for _, av := range apps {
		ref := av.Override.CustomIcon
		if ref == "" {
			ref = av.Entry.IconRef
		}
		if ref == "" {
			ref = av.Entry.EntryPath
		}
		if ref == "" {
			continue
		}
		reqs = append(reqs, desktop.IconRequest{
			Key:   av.Entry.AppID,
			Path:  ref,
			Size:  size,
			DPI:   1.0,
			Theme: themeName,
		})
	}
	ctx, cancel := context.WithCancel(c.loopCtx)
	c.iconWarmCancel = cancel
	go func() {
		defer cancel()
		decodedInBatch := 0
		for _, req := range reqs {
			if ctx.Err() != nil {
				return
			}
			if _, hit := c.desktop.IconCached(req); hit {
				continue
			}
			if _, err := c.desktop.GetIcon(ctx, req); err == nil {
				decodedInBatch++
				if decodedInBatch >= 24 {
					decodedInBatch = 0
					c.emitInternal(internalEvent{kind: evIconsPrewarmed})
				}
			}
		}
		if decodedInBatch > 0 && ctx.Err() == nil {
			c.emitInternal(internalEvent{kind: evIconsPrewarmed})
		}
	}()
}

type idleReleaser interface {
	ReleaseIdle(context.Context, bool, bool) error
}

// A worker with live background maintenance can pause it without evicting
// the hot index. Older clients only support a single trim request.
type idlePauser interface {
	PauseIdle(context.Context) error
}

type idlePlanner interface {
	PauseUntil(context.Context, time.Time, bool) (bool, error)
}

func (c *Core) triggerLowMemoryOnHideLocked() {
	lm := c.vm.LowMemory
	_, delayed := c.engine.(idleReleaser)
	if !delayed && lm.TrimEngineMemoryOnHide && c.engine != nil && c.vm.BackendConnected {
		eng := c.engine
		ctx := c.loopCtx
		go func() {
			tCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			_, _ = callEngineTrimMemory(tCtx, eng)
		}()
	}
}

func (c *Core) cancelIdleReleaseLocked() {
	if c.idleReleaseCancel != nil {
		c.idleReleaseCancel()
		c.idleReleaseCancel = nil
	}
	if c.idleReleaseTimer != nil {
		c.idleReleaseTimer.Stop()
		c.idleReleaseTimer = nil
	}
}
func (c *Core) cancelIdleGCLocked() {
	if c.idleGCCancel != nil {
		c.idleGCCancel()
		c.idleGCCancel = nil
	}
	if c.idleGCTimer != nil {
		c.idleGCTimer.Stop()
		c.idleGCTimer = nil
	}
	c.cancelIdleReleaseLocked()
}

// Pausing background work and clearing the search cache are independent.
// Resolve the active preset once so changes can cancel the entire request.
func (c *Core) scheduleIdleReleaseLocked() {
	c.cancelIdleReleaseLocked()
	eng, ok := c.engine.(idleReleaser)
	if !ok || !c.vm.BackendConnected || !c.panelHidden || c.loopCtx == nil {
		return
	}
	ctx, stop := context.WithCancel(c.loopCtx)
	c.idleReleaseCancel = stop
	lm := c.vm.LowMemory
	delay := time.Duration(lm.IdleDelaySeconds()) * time.Second
	first := delay
	pauser, canPause := eng.(idlePauser)
	if canPause {
		first = 350 * time.Millisecond
	}
	deadline := time.Now().Add(delay)
	c.idleReleaseTimer = time.AfterFunc(first, func() {
		if ctx.Err() != nil {
			return
		}
		if canPause {
			// Stop journal replay and extraction after the hide animation.
			// Keep the user's full delay for cache eviction and unloading.
			paused := false
			if planner, ok := eng.(idlePlanner); ok && lm.TrimEngineMemoryOnHide {
				// Acknowledged plans are owned by the connection. Leave
				// ctx live for a possible reopen, with no second GUI timer.
				armed, err := planner.PauseUntil(ctx, deadline, lm.UnloadWorkersOnHide)
				if armed && err == nil {
					return
				}
				// An older daemon can acknowledge just the pause.
				paused = err == nil
			}
			if !paused && ctx.Err() == nil {
				req, cancel := context.WithTimeout(ctx, min(time.Until(deadline), 2*time.Second))
				paused = pauser.PauseIdle(req) == nil
				cancel()
			}
			if paused && !lm.TrimEngineMemoryOnHide {
				return
			}
			timer := time.NewTimer(time.Until(deadline))
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
		if ctx.Err() != nil {
			return
		}
		defer stop()
		req, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = eng.ReleaseIdle(req, lm.TrimEngineMemoryOnHide, lm.UnloadWorkersOnHide)
	})
}

// Wait for the last hide frame and queued icon releases before reclaiming
// the GUI working set. A quick reopen cancels the entire operation.
func (c *Core) scheduleIdleGCLocked() {
	c.cancelIdleGCLocked()
	c.scheduleIdleReleaseLocked()
	if c.loopCtx == nil {
		return
	}
	ctx, stop := context.WithCancel(c.loopCtx)
	c.idleGCCancel = stop
	trim := c.vm.LowMemory.TrimWorkingSetOnHide
	custom := c.config.PerformanceMode == model.PerformanceAdvanced
	desk := c.desktop
	delay := 3 * time.Second
	if lm := c.vm.LowMemory; c.opts.OnPanelIdle != nil && !c.vm.WindowPinned && lm.Enabled && lm.DestroyWindowOnHide {
		// Disposing of a window also drops its graphics device. Avoid
		// rebuilding it between quick hotkey activations and do one
		// collection only after the window releases its resources.
		delay = time.Duration(lm.IdleDelaySeconds()) * time.Second
	} else if trim {
		delay = 700 * time.Millisecond
	}
	c.idleGCTimer = time.AfterFunc(delay, func() {
		if ctx.Err() != nil {
			return
		}
		if c.opts.OnPanelIdle != nil {
			c.opts.OnPanelIdle(ctx, trim || !custom)
		} else if trim && desk != nil {
			_ = desk.TrimWorkingSet()
		} else {
			debug.FreeOSMemory()
		}
	})
}

func (c *Core) applyHistoryQueryLocked(entryID string) error {
	histSnap := c.history.Snapshot(c.catalog.HiddenAppIDs())
	for _, q := range histSnap.Queries {
		if q.ID == entryID {
			c.setDirectoryLocked("")
			c.vm.Scope = q.Scope
			c.vm.ScopeSubtitle = c.scopeSubtitleLocked(q.Scope)
			c.vm.RawQuery = q.RawQuery
			c.vm.FilterChips = q.Filters
			c.userMovedSelect = false
			c.recomputeQueryLocked()
			return nil
		}
	}
	return model.NewError(model.ErrNotFound, "history entry not found")
}

func (c *Core) scopeSubtitleLocked(scope model.SearchScope) string {
	if scope == model.ScopeAll {
		return i18n.T(c.vm.ActiveLocale, "scope.all.subtitle")
	}
	return ""
}

func fileExistsQuick(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// Pause outstanding requests without losing the user's search when
// moving to a different primary page.
func (c *Core) leaveSearchLocked() {
	c.clearFileSelectionLocked()
	c.cancelCommandLocked()
	if c.recentCancel != nil {
		c.resetRecentsLocked()
	}
	if c.vm.Surface == model.SurfaceSearch {
		vm := &c.vm
		settled := !c.panelHidden && !vm.FloatingSearch && !vm.CommandMode && !vm.IsEmptyInput && !vm.SearchInProgress &&
			vm.QueryError == nil && vm.ResultError == nil && vm.Coverage.Complete && !vm.Coverage.Partial &&
			!vm.Coverage.Building && (vm.Directory == "" || vm.DirectoryState == LocationReady)
		c.cancelInFlightSearchLocked()
		c.querySeq++
		vm.QuerySequence = c.querySeq
		c.suspendedResults = 0
		if settled {
			c.suspendedResults = c.querySeq
		}
	}
}
