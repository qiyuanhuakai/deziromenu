package main

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop/native"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop/taskbar"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
	mygoui "github.com/qiyuanhuakai/deziromenu/internal/ui/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

var version = model.AppVersion

const (
	unifiedWindowWidth  = 920
	unifiedWindowHeight = 640
)

type cliFlags struct {
	directory        string
	search           bool
	floating         bool
	quitInstallation string
	background       bool
	launchpad        bool
	show             bool
	toggle           bool
	query            string
	portable         bool
	portableDir      string
	ipcOverride      string
	noDaemon         bool
	showVersion      bool
	smokeCapture     string
}

func instanceName(stateDir string) string {
	if stateDir == "" {
		return model.AppName
	}
	key := filepath.Clean(stateDir)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%s-%x", model.AppName, sum[:10])
}

func parseFlags(args []string) (cliFlags, error) { return parseAt(args, "") }
func parseAt(args []string, cwd string) (cliFlags, error) {
	var f cliFlags
	fs := flag.NewFlagSet("deziromenu", flag.ContinueOnError)
	fs.BoolVar(&f.floating, "floating-search", false, "open a temporary, collapsed floating search box")
	fs.BoolVar(&f.search, "search", false, "open and focus the unified window on the Search tab")
	fs.BoolVar(&f.launchpad, "launchpad", false, "open and focus the unified window on the Launchpad tab")
	fs.StringVar(&f.quitInstallation, "quit-installation", "", "request a graceful exit of the matching installed executable")
	fs.BoolVar(&f.background, "background", false, "start in the tray without showing the panel")
	fs.BoolVar(&f.show, "show", false, "show and focus the unified DeziroMenu window")
	fs.BoolVar(&f.toggle, "toggle", false, "toggle window visibility")
	fs.StringVar(&f.directory, "in", "", "search inside a local directory or file URI")
	fs.StringVar(&f.query, "query", "", "prefill search query and show the Search tab")
	fs.BoolVar(&f.portable, "portable", false, "use isolated .\\data directory next to executable (dev/testing)")
	fs.StringVar(&f.portableDir, "portable-dir", "", "explicit isolated writable data directory (dev/testing)")
	fs.StringVar(&f.ipcOverride, "ipc", "", "override user-private IPC address")
	fs.BoolVar(&f.noDaemon, "no-daemon", false, "do not auto-start deziromenud")
	fs.BoolVar(&f.showVersion, "version", false, "print version information and exit")
	fs.StringVar(&f.smokeCapture, "smoke-capture", "", "capture live UI verification screenshots into dir and exit")
	if err := fs.Parse(args); err != nil {
		return f, err
	}
	hasDirectory := false
	fs.Visit(func(v *flag.Flag) {
		if v.Name == "in" {
			hasDirectory = true
		}
	})
	if hasDirectory {
		dir, err := query.ResolveDirectory(f.directory, cwd)
		if err != nil {
			return f, err
		}
		f.directory = dir
		f.search = true
		f.launchpad = false
		f.toggle = false
	}
	if f.floating && (f.launchpad || f.directory != "" || f.query != "") {
		return f, fmt.Errorf("--floating-search opens an empty search, use --search for --in or --query")
	}
	if f.floating || f.show || f.launchpad || f.search || f.query != "" || f.toggle || f.smokeCapture != "" {
		f.background = false
	}
	return f, nil
}

// A transparent Windows surface keeps a DirectComposition device alive even
// after the last panel is destroyed. The opaque recipes can use a normal
// swap chain. A smoke session captures multiple recipes on a single handle.
func needsAlphaSurface(osName string, material model.ThemeMaterial, smoke bool) bool {
	return osName != "windows" || smoke || material.Translucent()
}

// Only Cove uses a native effect. Windows uses the clipped WCA policy
// below instead of a second DWM material supplied by MyGo.
func materialToVibrancy(mat model.ThemeMaterial, blur bool) mygo.Vibrancy {
	if mat == model.MaterialCove && blur && runtime.GOOS != "windows" {
		return mygo.VibrancyGlassClear
	}
	return mygo.VibrancyNone
}

// Drop both the blur and its region when leaving Cove, including while
// maximized. A transparent swap chain alone must never request blur.
func (clip *backdropClip) apply(hwnd uintptr, mat model.ThemeMaterial, blur, square bool) bool {
	if mat != model.MaterialCove || !blur {
		clip.reset(hwnd)
		clearSystemBlur(hwnd)
		return false
	}
	if square {
		clip.reset(hwnd)
		return applyCoveBlur(hwnd)
	}
	return clip.enable(hwnd, int(mygoui.WindowRadius(mat)))
}

// Anchor the popup in the usable work area, including vertical taskbars and
// custom positions. Windows reports screen pixels while MyGo expects DIPs.
func panelTaskbarBounds(primary desktop.TaskbarInfo) desktop.TaskbarInfo {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return primary
	}
	d := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	if d.Primary && runtime.GOOS == "windows" || d.WorkArea.Width <= 0 || d.WorkArea.Height <= 0 {
		return primary
	}
	return displayTaskbarBounds(d)
}

// MyGo has already converted the entire virtual desktop into logical units.
func displayTaskbarBounds(d mygo.Display) desktop.TaskbarInfo {
	w, b := d.WorkArea, d.Bounds
	edge := "bottom"
	switch {
	case w.X > b.X:
		edge = "left"
	case w.Y > b.Y:
		edge = "top"
	case w.X+w.Width < b.X+b.Width:
		edge = "right"
	}
	return desktop.TaskbarInfo{WorkX: w.X, WorkY: w.Y, WorkW: w.Width, WorkH: w.Height, ScreenW: b.Width, ScreenH: b.Height, Scale: 1, Edge: edge}
}

// Keep the input still while results expand below it. Work areas can have
// negative origins and the Windows primary display may be in physical pixels.
func floatingAnchor(tb desktop.TaskbarInfo, width, height int) (int, int) {
	scale := tb.Scale
	if scale <= 0 {
		scale = 1
	}
	x, y := int(float64(tb.WorkX)/scale), int(float64(tb.WorkY)/scale)
	w, h := int(float64(tb.WorkW)/scale), int(float64(tb.WorkH)/scale)
	return x + max(0, (w-width)/2), y + max(0, min(h/6, (h-height)/2))
}

func computeTaskbarAnchor(tb desktop.TaskbarInfo, position string, winW, winH int) (targetX, targetY, startX, startY int) {
	scale := tb.Scale
	if scale <= 0 {
		scale = 1.0
	}
	workX := int(float64(tb.WorkX) / scale)
	workY := int(float64(tb.WorkY) / scale)
	workW := int(float64(tb.WorkW) / scale)
	workH := int(float64(tb.WorkH) / scale)
	if workW <= 0 {
		workW = 1920
	}
	if workH <= 0 {
		workH = 1040
	}
	const margin = 12
	const slideDist = 36
	alignment := model.TaskbarPermille(position)
	align := func(start, available, size int) int {
		room := max(0, available-size)
		pad := min(margin, room/2)
		return start + max(pad, min(room-pad, available*alignment/1000-size/2))
	}
	alignX, alignY := align(workX, workW, winW), align(workY, workH, winH)

	switch strings.ToLower(strings.TrimSpace(tb.Edge)) {
	case "top":
		targetX = alignX
		targetY = workY + margin
		startX = targetX
		startY = targetY - slideDist
	case "left":
		targetX = workX + margin
		targetY = alignY
		startX = targetX - slideDist
		startY = targetY
	case "right":
		targetX = workX + workW - winW - margin
		targetY = alignY
		startX = targetX + slideDist
		startY = targetY
	default: // "bottom"
		targetX = alignX
		targetY = workY + workH - winH - margin
		startX = targetX
		startY = targetY + slideDist
	}
	if targetX < workX {
		targetX = workX
	}
	if targetY < workY {
		targetY = workY
	}
	return targetX, targetY, startX, startY
}

// trayMenuLabels returns the localized labels for the system tray menu in loc.
func trayMenuLabels(loc model.Language) (openSearch, openLaunchpad, settings, checkUpdates, quit string) {
	if loc == "" || loc == model.LangSystem {
		loc = i18n.ResolveLocale(model.LangSystem, i18n.DetectSystemLocale())
	}
	return i18n.T(loc, "tray.open_search"),
		i18n.T(loc, "tray.open_launchpad"),
		i18n.T(loc, "tray.settings"),
		i18n.T(loc, "tray.check_updates"),
		i18n.T(loc, "tray.quit")
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--selector-child" {
		os.Exit(selectorMain(false))
	}
	if len(os.Args) == 2 && os.Args[1] == "--dmenu" && runtime.GOOS == "linux" {
		os.Exit(selectorMain(true))
	}
	flags, err := parseFlags(os.Args[1:])
	if err != nil {
		os.Exit(2)
	}
	if flags.quitInstallation != "" {
		platform.NotifyReplacement(flags.quitInstallation)
		if runtime.GOOS == "windows" && !flags.showVersion {
			// No profile access, lock handoff or UAC on installer requests.
			return
		}
	}
	if flags.showVersion {
		v := model.CurrentVersionInfo()
		fmt.Printf("%s %s (app_id=%s, protocol=v%d, config=v%d, backend=%s, %s/%s, native-ui/no-webview)\n",
			v.AppName, version, v.AppID, v.ProtocolVersion, v.ConfigSchemaVersion, v.BackendLabel(), v.Platform, v.Arch)
		return
	}

	portableDir := strings.TrimSpace(flags.portableDir)
	if flags.portable && portableDir == "" {
		if exe, exeErr := os.Executable(); exeErr == nil {
			portableDir = filepath.Join(filepath.Dir(exe), "data")
		} else {
			portableDir = "data"
		}
	}

	paths, err := persistence.ResolvePaths(persistence.PathOptions{
		PortableDir: portableDir,
	})
	if err != nil {
		log.Fatalf("deziromenu: resolve paths failed: %v", err)
	}
	if flags.ipcOverride != "" {
		paths.IPCAddress = flags.ipcOverride
	}
	if err := paths.EnsureAllDirs(); err != nil {
		log.Fatalf("deziromenu: ensure private dirs failed: %v", err)
	}

	// Early config read BEFORE creating MyGo windows: honor LowMemory.SoftwareRendering via MYGO_GPU=0!
	if earlyCfg, cfgErr := persistence.LoadConfig(paths.ConfigFile); cfgErr == nil {
		if lm := earlyCfg.EffectiveLowMemory(); lm.Enabled && lm.SoftwareRendering {
			_ = os.Setenv("MYGO_GPU", "0")
		}
	}

	setProcessAppUserModelID("Deziro.DeziroMenu")
	// MyGo otherwise shares both the installed window-state.json and
	// the second-instance forwarding socket across portable profiles.
	// Keep the normal product title once the socket has been claimed.
	var profile string
	if portableDir != "" {
		profile = paths.StateDir
		mygo.App.SetPath(mygo.PathUserData, profile)
	}
	mygo.App.SetName(instanceName(profile))
	mygo.App.SetVersion(version)

	// Single-instance enforcement with Wayland activation token forwarding (Spec §13.4, AC-UX-06).
	if flags.smokeCapture == "" {
		if !mygo.App.RequestSingleInstanceLock() {
			return
		}
	}

	mygo.App.SetName(model.AppName)
	if flags.quitInstallation != "" {
		return
	}
	exePath, _ := os.Executable()
	deskPort := native.New(desktop.PortOptions{
		IconCacheMaxBytes:     model.DefaultResourceLimits().IconCacheBytes,
		ExecutablePath:        exePath,
		PortableID:            paths.PortableID,
		CustomShortcutCommand: desktop.DefaultCustomShortcutCommand,
		DispatchMain:          mygo.App.WhenReady,
		UseMyGoRuntime:        true,
	})
	// Windows can retain keyboard focus on a hidden child. Clear it on
	// hide and change the GUI heap policy only after the idle delay.
	windowsPanel, _ := deskPort.(interface {
		ReleaseHiddenFocus(uintptr)
		ReclaimHiddenPanel()
		PauseHiddenPanel()
		TaskbarMeasured(time.Duration)
		ResumePanel()
	})

	var engineClient *client.Client
	var autoStartMu sync.Mutex
	var autoStartedGUIEngine atomic.Bool
	var quitting atomic.Bool
	daemonSup := newDaemonSupervisor()

	if !flags.noDaemon && flags.smokeCapture == "" {
		engineClient = client.New(client.Options{
			IPCAddress:    paths.IPCAddress,
			ClientName:    "deziromenu-gui",
			ClientVersion: version,
			AutoStart: func(ctx context.Context) error {
				if quitting.Load() {
					return context.Canceled
				}
				autoStartMu.Lock()
				defer autoStartMu.Unlock()
				if quitting.Load() {
					return context.Canceled
				}
				if err := spawnGUIOwnedDaemon(exePath, portableDir, paths.IPCAddress, daemonSup); err != nil {
					return err
				}
				autoStartedGUIEngine.Store(true)
				return nil
			},
		})
	} else if !flags.noDaemon {
		engineClient = client.New(client.Options{
			IPCAddress:    paths.IPCAddress,
			ClientName:    "deziromenu-gui",
			ClientVersion: version,
		})
	}

	var (
		win          *mygo.Window
		tray         *mygo.Tray
		menuService  *menuapi.Server
		launcherUI   *mygoui.LauncherUI
		core         *appcore.Core
		caps         model.DesktopCapabilities
		dialogOpen   atomic.Bool
		shutdownOnce sync.Once
		residentIcon taskbar.Icon
	)

	opaqueDesktop := func() bool {
		p := mygo.Theme.Preferences()
		return p.ReduceTransparency || p.HighContrast
	}
	var squareCorners bool
	var clip backdropClip // UI thread only, scoped to the current native window.
	var backdropMaterial model.ThemeMaterial
	var backdropBlur bool
	applyMaterialBackdrop := func(mat model.ThemeMaterial, blur bool) {
		if win == nil || win.IsDestroyed() {
			return
		}
		resolved := mygoui.ResolveMaterial(mat)
		backdropMaterial, backdropBlur = resolved, blur
		blur = blur && !opaqueDesktop()
		win.SetVibrancy(materialToVibrancy(resolved, blur))
		available := clip.apply(win.NativeHandle(), resolved, blur, squareCorners)
		if launcherUI != nil {
			launcherUI.SetBackdropAvailable(available)
		}
	}

	var ensureWindow func() *mygo.Window
	var alphaSurface, replacingSurface bool
	const compactHeight = 76
	expandedHeight := unifiedWindowHeight
	collapsed, floatingLayout := false, false
	// Placement belongs to this visible window session. Switching pages
	// ends the temporary query, but must never dock an open floating panel.
	floatingPanel := false
	var floatingScreen desktop.TaskbarInfo
	var resizeGeneration uint64
	restoringForShow := false
	// The UI thread owns native visibility. AppCore publishes PanelShown and
	// PanelHidden asynchronously, sometimes after a taskbar refresh.
	panelWanted := !flags.background
	var focusChange uint64
	resizeSearch := func(compact bool) {
		floating := floatingPanel
		// SetContentSize on an iconic Windows window changes the small
		// minimized rectangle, not the restored window. Do not cache that
		// as a successful layout. Explicit show and taskbar restore both
		// apply the current layout after restoration.
		if win == nil || win.IsDestroyed() || win.IsMinimized() || compact == collapsed && floating == floatingLayout {
			return
		}
		w := win
		cw, ch := w.ContentSize()
		if compact && ch >= 540 {
			expandedHeight = ch
		}
		wasFloating := floatingLayout
		collapsed, floatingLayout = compact, floating
		resizeGeneration++
		if w.IsMaximized() {
			w.Unmaximize()
		}
		cw = max(760, cw)
		height := expandedHeight
		if compact {
			height = compactHeight
			w.SetMinimumSize(760, compactHeight)
		} else {
			w.SetMinimumSize(760, 540)
		}
		w.SetContentSize(cw, height)
		if caps.SessionType != model.SessionWayland && w.IsVisible() {
			current := core.Snapshot()
			if floating {
				// Keep any position the user dragged the panel to.
				if !wasFloating {
					w.SetPosition(floatingAnchor(floatingScreen, cw, expandedHeight))
				}
			} else if current.TaskbarResident && flags.smokeCapture == "" {
				tb := panelTaskbarBounds(deskPort.TaskbarBounds())
				x, y, _, _ := computeTaskbarAnchor(tb, current.TaskbarPosition, cw, height)
				w.SetPosition(x, y)
			} else if !compact {
				tb := panelTaskbarBounds(deskPort.TaskbarBounds())
				x, y := w.Position()
				if tb.WorkH > 0 && y+height > tb.WorkY+tb.WorkH {
					w.SetPosition(x, max(tb.WorkY, tb.WorkY+tb.WorkH-height))
				}
			}
		}
	}

	// Synchronous window Show/Focus + Win32 Foreground Z-order helper executed directly inside native
	// activation callbacks (hotkey, second-instance, tray, taskbar restore) (AC-UX-06, REG-046).
	showPanelAt := func(openFloating bool) {
		floatingPanel = openFloating || (floatingPanel && panelWanted && win != nil && !win.IsDestroyed() && win.IsVisible() && !win.IsMinimized())
		if openFloating {
			floatingScreen = panelTaskbarBounds(deskPort.TaskbarBounds())
		}
		focusChange++
		panelWanted = true
		if windowsPanel != nil {
			windowsPanel.ResumePanel()
		}
		if flags.smokeCapture == "" && (win == nil || win.IsDestroyed() || !win.IsVisible() || win.IsMinimized()) {
			core.CapturePasteTarget()
		}
		w := ensureWindow()
		if w == nil {
			return
		}
		snap := core.Snapshot()
		resizeGeneration++ // cancel an in-flight taskbar reveal even at the same size
		if w.IsMinimized() {
			restoringForShow = true
			w.Restore()
			restoringForShow = false
		}
		resizeSearch(openFloating || snap.CompactCollapsed())
		winW, winH := w.ContentSize()
		if winW < 400 {
			winW = unifiedWindowWidth
		}
		if openFloating || snap.CompactCollapsed() {
			winH = compactHeight
		} else if winH < 320 {
			winH = unifiedWindowHeight
		}
		if floatingPanel {
			if openFloating && caps.SessionType != model.SessionWayland {
				w.SetPosition(floatingAnchor(floatingScreen, winW, expandedHeight))
			}
			w.Show()
			w.Focus()
			deskPort.BringWindowToFront(w.NativeHandle(), snap.WindowPinned)
		} else if snap.TaskbarResident && flags.smokeCapture == "" {
			tb := panelTaskbarBounds(deskPort.TaskbarBounds())
			tx, ty, sx, sy := computeTaskbarAnchor(tb, snap.TaskbarPosition, winW, winH)
			if snap.Config.ReduceEffects() {
				w.SetPosition(tx, ty)
				w.Show()
				w.Focus()
				deskPort.BringWindowToFront(w.NativeHandle(), snap.WindowPinned)
			} else {
				w.SetPosition(sx, sy)
				w.Show()
				w.Focus()
				deskPort.BringWindowToFront(w.NativeHandle(), snap.WindowPinned)
				// Smooth 110ms ease-out slide reveal out of the taskbar edge!
				targetWin := w
				gen := resizeGeneration
				go func() {
					const steps = 6
					for i := 1; i <= steps; i++ {
						time.Sleep(18 * time.Millisecond)
						t := float64(i) / float64(steps)
						ease := 1.0 - (1.0-t)*(1.0-t)
						cx := sx + int(float64(tx-sx)*ease)
						cy := sy + int(float64(ty-sy)*ease)
						mygo.App.WhenReady(func() {
							if gen == resizeGeneration && !targetWin.IsDestroyed() && targetWin.IsVisible() && !targetWin.IsMinimized() {
								targetWin.SetPosition(cx, cy)
							}
						})
					}
				}()
			}
		} else {
			w.Show()
			w.Focus()
			deskPort.BringWindowToFront(w.NativeHandle(), snap.WindowPinned)
		}
		if launcherUI != nil {
			launcherUI.NotifyShown()
		}
	}

	showPanelSync := func() { showPanelAt(false) }

	hidePanelSync := func() {
		focusChange++
		panelWanted = false
		floatingPanel = false
		resizeGeneration++
		if win == nil || win.IsDestroyed() {
			return
		}
		snap := core.WindowState()
		// Only the Windows-managed button needs a minimized application
		// window. The separate movable icon survives a full panel teardown.
		if snap.TaskbarResident && residentIcon.Native() && flags.smokeCapture == "" {
			win.Minimize()
		} else {
			win.Hide()
		}
		if windowsPanel != nil && win != nil && !win.IsDestroyed() {
			windowsPanel.ReleaseHiddenFocus(win.NativeHandle())
		}
		if launcherUI != nil {
			launcherUI.NotifyHidden()
		}
	}

	// MyGo fixes transparency when creating the native window. Only the
	// first transition to a translucent recipe needs a new surface. Keep
	// AppCore, the settings page, hotkeys and the taskbar button attached.
	// Run after the material event, outside the old view's callback.
	upgradeSurface := func() {
		old := win
		visible, focused := panelWanted && old.IsVisible(), old.IsFocused()
		minimized, maximized, full := old.IsMinimized(), old.IsMaximized(), old.IsFullScreen()
		bounds := old.Bounds()
		focusChange++
		resizeGeneration++
		win = nil // Ignore focus and minimize callbacks from the outgoing HWND.
		launcherUI.ResetWindowBinding()
		old.Destroy()

		replacingSurface = true
		w := ensureWindow()
		replacingSurface = false
		if !minimized && !maximized && !full {
			w.SetBounds(bounds)
		}
		if minimized {
			w.Minimize()
		} else if visible {
			if focused {
				w.Show()
				w.Focus()
				deskPort.BringWindowToFront(w.NativeHandle(), core.WindowState().WindowPinned)
			} else {
				w.ShowInactive()
			}
			if maximized {
				w.Maximize()
			}
			if full {
				w.SetFullScreen(true)
			}
		}
	}

	openFloatingSearch := func(toggle bool) {
		if quitting.Load() || dialogOpen.Load() || core == nil {
			return
		}
		snap := core.Snapshot()
		if snap.Modal != appcore.ModalNone || snap.RecordingHotkeySurface != "" || snap.RecordingShortcutID != "" {
			showPanelSync()
			return
		}
		// A page change ends the temporary query but the floating hotkey
		// still owns this visible window until it is hidden.
		if toggle && floatingPanel && win != nil && !win.IsDestroyed() && win.IsVisible() && !win.IsMinimized() {
			hidePanelSync()
			return
		}
		// Queue the new empty search before PanelShown can resume an old
		// directory query. Focus still happens in this activation callback.
		core.Dispatch(appcore.Action{Type: appcore.ActionOpenFloatingSearch})
		showPanelAt(true)
	}
	togglePanelSync := func() {
		if win != nil && !win.IsDestroyed() && win.IsVisible() && !win.IsMinimized() {
			hidePanelSync()
		} else {
			showPanelSync()
		}
	}

	// Both tray quit and upgrades obey the same opt-in. A user-installed
	// external service is never controlled through this private channel.
	var stopOnce sync.Once
	stopSessionOnExit := func(context.Context) error {
		if core != nil && ownsSession(flags) {
			stop := shouldStopSession(flags, core.Snapshot().Config.Indexing.StopPrivilegedServiceOnExit)
			if !stop && !autoStartedGUIEngine.Load() && core.Snapshot().BackendOwnerMode != model.OwnerModeGUI {
				return nil
			}
			stopOnce.Do(func() {
				if err := endManagedSeekFS(paths.PortableID, stop); err != nil {
					log.Printf("deziromenu: release seekfs session: %v", err)
				}
			})
		}
		return nil
	}
	keys := commandKeys{driver: mygo.GlobalShortcut, fire: func(b extension.Shortcut) {
		if quitting.Load() || dialogOpen.Load() || core == nil || core.Snapshot().Modal != appcore.ModalNone {
			return
		}
		showPanelSync()
		core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
		core.Dispatch(appcore.Action{Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: "hotkey", ID: b.ID, Code: b.Combo}})
	}}
	syncKeys := func(bindings []extension.Shortcut) {
		if flags.smokeCapture != "" {
			return
		}
		mygo.App.WhenReady(func() {
			if quitting.Load() {
				return
			}
			conflicts := keys.sync(bindings)
			core.Dispatch(appcore.Action{Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: "shortcut_status", Conflicts: conflicts}})
		})
	}
	shutdownAll := func(reason string) {
		shutdownOnce.Do(func() {
			quitting.Store(true)
			residentIcon.Close()
			var ownerMode model.OwnerMode
			if core != nil {
				vm := core.Snapshot()
				ownerMode = vm.BackendOwnerMode
			}
			if engineClient != nil && (ownerMode == model.OwnerModeGUI || autoStartedGUIEngine.Load()) {
				stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_, _ = engineClient.DaemonStop(stopCtx, reason)
				cancel()
			}
			// Always wait briefly then terminate/close the Win32 Job Object so scanning processes cannot linger!
			daemonSup.TerminateAndClose(2 * time.Second)
			_ = stopSessionOnExit(context.Background())
			if launcherUI != nil {
				menuService.Close()
				launcherUI.Close()
			}
			if core != nil {
				core.Close()
			}
			_ = deskPort.Close()
			if engineClient != nil {
				_ = engineClient.Close()
			}
			if tray != nil {
				tray.Destroy()
				tray = nil
			}
		})
	}

	// openOrToggleSurfaceSync switches tabs inside the SINGLE unified window synchronously (AC-UX-06).
	openOrToggleSurfaceSync := func(target model.SurfaceMode) {
		snap := core.Snapshot()
		if win != nil && !win.IsDestroyed() && win.IsVisible() && !win.IsMinimized() && snap.ActiveView == appcore.ViewLauncher && snap.Surface == target && !snap.FloatingSearch && !snap.WindowPinned {
			hidePanelSync()
			return
		}
		// Show + Focus MUST run synchronously inside native activation callback before async AppCore dispatch!
		showPanelSync()
		if target == model.SurfaceLaunchpad {
			core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
		} else {
			core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
		}
	}

	// Sizing, hiding or destroying the launcher doesn't change the lifetime
	// of a manually positioned taskbar icon.
	syncNativeButton := func() {
		if quitting.Load() || flags.smokeCapture != "" {
			return
		}
		vm := core.WindowState()
		native := vm.TaskbarResident && residentIcon.Native()
		if native && win == nil {
			ensureWindow()
		}
		if win == nil || win.IsDestroyed() {
			return
		}
		win.SetSkipTaskbar(!native)
		if native && !panelWanted && !win.IsMinimized() {
			win.Minimize()
			if caps.SessionType == model.SessionX11 && !win.IsVisible() {
				// Map the taskbar window without GTK presenting it at login.
				win.ShowInactive()
			}
		} else if !native && win.IsMinimized() {
			win.Hide()
		}
	}
	syncResident := func() {
		if quitting.Load() || flags.smokeCapture != "" {
			return
		}
		vm := core.WindowState()
		if !vm.TaskbarResident {
			residentIcon.Close()
		} else {
			residentIcon.Configure(vm.TaskbarPosition, mygoui.AppIconPNG(), taskbar.Callbacks{
				Post: mygo.App.WhenReady,
				Activate: func(launchpad bool) {
					if launchpad {
						openOrToggleSurfaceSync(model.SurfaceLaunchpad)
					} else {
						openOrToggleSurfaceSync(model.SurfaceSearch)
					}
				},
				Moved: func(pos string) {
					core.Dispatch(appcore.Action{Type: appcore.ActionSetTaskbarPosition, TaskbarPosition: pos})
				},
				Changed: func() { mygo.App.WhenReady(syncNativeButton) },
				Measured: func() {
					if windowsPanel == nil || panelWanted || quitting.Load() || dialogOpen.Load() {
						return
					}
					state := core.WindowState()
					if !state.PanelVisible {
						windowsPanel.TaskbarMeasured(time.Duration(state.LowMemory.IdleDelaySeconds()) * time.Second)
					}
				},
			})
		}
		syncNativeButton()
	}

	buildTrayMenu := func(loc model.Language) *mygo.Menu {
		openSearch, openLaunchpad, settings, checkUpdates, quit := trayMenuLabels(loc)
		return mygo.NewMenu([]*mygo.MenuItem{
			{
				Label: openSearch,
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					showPanelSync()
					core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
				},
			},
			{
				Label: openLaunchpad,
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					showPanelSync()
					core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
				},
			},
			{Type: mygo.MenuItemSeparator},
			{
				Label: settings,
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					showPanelSync()
					core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
				},
			},
			{
				Label: checkUpdates,
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					showPanelSync()
					launcherUI.SetSettingsTab("updates")
					core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
					core.Dispatch(appcore.Action{Type: appcore.ActionCheckUpdates, ManualCheck: true})
				},
			},
			{Type: mygo.MenuItemSeparator},
			{
				Label: quit,
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					quitting.Store(true)
					mygo.App.Quit()
				},
			},
		})
	}

	refreshLocale := func(loc model.Language) {
		mygo.App.WhenReady(func() {
			native.SetControlLanguage(loc)
			if tray != nil {
				tray.SetMenu(buildTrayMenu(loc))
			}
		})
	}

	var engineArg appcore.EngineClient
	if engineClient != nil {
		engineArg = engineClient
	}

	updClient := updater.New(updater.Options{
		CurrentVersion: version,
	})

	upgradeHooks := buildUpgradeHooks(&quitting, func(ctx context.Context, reason string) error {
		if engineClient == nil {
			return nil
		}
		_, err := engineClient.DaemonStop(ctx, reason)
		return err
	}, daemonSup, stopSessionOnExit)

	var offerNTFS func(context.Context) bool
	if runtime.GOOS == "windows" && !flags.noDaemon && flags.smokeCapture == "" && flags.ipcOverride == "" {
		offerNTFS = func(ctx context.Context) bool { return needsNTFSConsent(ctx, paths.PortableID) }
	}
	core, err = appcore.New(appcore.CoreOptions{
		SeedExamples:         true,
		ElevatedHost:         worker.ElevatedHost(),
		CheckUpdatesOnShow:   flags.smokeCapture == "" && !flags.noDaemon,
		NeedsNTFSConsent:     offerNTFS,
		StartHidden:          flags.background,
		DisableSystemRecents: flags.smokeCapture != "",
		Paths:                paths,
		Desktop:              deskPort,
		Engine:               engineArg,
		Updater:              updClient,
		UpgradeHooks:         upgradeHooks,
		StopAllHelpers:       upgradeHooks.StopAllHelpers,
		OnQuitForUpgrade: func() {
			quitting.Store(true)
			mygo.App.WhenReady(func() {
				shutdownAll("upgrade_exit")
				mygo.App.Quit()
			})
			// Hard safety net so deziromenu.exe unlocks its own .exe promptly for NSIS even if GUI loop stalls.
			time.AfterFunc(800*time.Millisecond, func() {
				os.Exit(0)
			})
		},
		OnHidePanel: func() {
			mygo.App.WhenReady(hidePanelSync)
		},
		OnPanelIdle: func(ctx context.Context, trim bool) {
			mygo.App.WhenReady(func() {
				if ctx.Err() != nil || quitting.Load() || flags.smokeCapture != "" || dialogOpen.Load() {
					return
				}
				state := core.WindowState()
				if panelWanted || state.PanelVisible {
					return
				}
				if win != nil && !win.IsDestroyed() && !win.IsMinimized() {
					if win.IsVisible() {
						return
					}
					// Use the same cancellable deadline as idle collection.
					// Quick toggles keep the device and UI bindings warm.
					if state.LowMemory.Enabled && state.LowMemory.DestroyWindowOnHide &&
						!state.WindowPinned && !(state.TaskbarResident && residentIcon.Native()) &&
						launcherUI != nil && !launcherUI.FileDragActive() {
						old := win
						win = nil
						launcherUI.ResetWindowBinding()
						old.Destroy()
					}
				}
				if !trim {
					if windowsPanel != nil {
						windowsPanel.PauseHiddenPanel()
					}
				} else if windowsPanel != nil {
					windowsPanel.ReclaimHiddenPanel()
				} else {
					go func() { _ = deskPort.TrimWorkingSet() }()
				}
			})
		},
		OnLocaleChanged: refreshLocale,
		// AC-UX-06: invoked synchronously inside native hotkey callbacks!
		OnHotkeyActivate: func() {
			togglePanelSync()
		},
		OnCommandShortcuts: syncKeys,
		OnFloatingHotkeyActivate: func() {
			snap := core.Snapshot()
			if snap.TaskbarResident && !snap.Config.Startup.DisableFloatingHotkey {
				openFloatingSearch(true)
			}
		},
		OnSearchHotkeyActivate: func() {
			openOrToggleSurfaceSync(model.SurfaceSearch)
		},
		OnLaunchpadHotkeyActivate: func() {
			openOrToggleSurfaceSync(model.SurfaceLaunchpad)
		},
	})
	if err != nil {
		log.Fatalf("deziromenu: init AppCore failed: %v", err)
	}

	native.SetControlLanguage(core.Snapshot().ActiveLocale)
	launcherUI = mygoui.NewLauncherUI(core, mygoui.HostHooks{
		OnCompactChanged: func(_ bool) {
			mygo.App.WhenReady(func() {
				snap := core.Snapshot()
				resizeSearch(snap.CompactCollapsed())
			})
		},
		OnHidePanel: func() {
			mygo.App.WhenReady(hidePanelSync)
		},
		OnShowPanel: func() {
			mygo.App.WhenReady(showPanelSync)
		},
		OnQuit: func() {
			quitting.Store(true)
			mygo.App.Quit()
		},
		OnMaterialChanged: func(mat model.ThemeMaterial, blur bool) {
			mygo.App.WhenReady(func() {
				if quitting.Load() || win == nil || win.IsDestroyed() {
					return
				}
				if core.Snapshot().ResolvedMaterial != mat {
					return // A queued Cove change must not frost a newly selected theme.
				}
				if !alphaSurface && mat.Translucent() {
					upgradeSurface()
				}
				applyMaterialBackdrop(mat, blur)
			})
		},
		OnPinChanged: func(pinned bool) {
			mygo.App.WhenReady(func() {
				if win != nil {
					win.SetAlwaysOnTop(pinned)
				}
			})
		},
		OnTaskbarResidentChanged: func(bool) { mygo.App.WhenReady(syncResident) },
		OnTaskbarPositionChanged: func(pos string) {
			mygo.App.WhenReady(func() {
				syncResident()
				snap := core.Snapshot()
				if snap.TaskbarResident && !floatingPanel && win != nil && !win.IsDestroyed() && win.IsVisible() && !win.IsMinimized() {
					winW, winH := win.ContentSize()
					if winW < 400 {
						winW = unifiedWindowWidth
					}
					if winH < 320 {
						winH = unifiedWindowHeight
					}
					tb := panelTaskbarBounds(deskPort.TaskbarBounds())
					tx, ty, _, _ := computeTaskbarAnchor(tb, pos, winW, winH)
					resizeGeneration++ // retire any reveal targeting the old edge
					win.SetPosition(tx, ty)
				}
			})
		},
		OnLanguageChanged: refreshLocale,
		OnDialogActive: func(active bool) {
			dialogOpen.Store(active)
		},
		PickDirectory: func(title string) (string, bool) {
			picked, pickErr := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:    win,
				Title:     title,
				Directory: true,
			})
			if pickErr != nil || len(picked) == 0 {
				return "", false
			}
			return picked[0], true
		},
		PickFile: func(title string) (string, bool) {
			picked, pickErr := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent: win,
				Title:  title,
			})
			if pickErr != nil || len(picked) == 0 {
				return "", false
			}
			return picked[0], true
		},
		SaveFile: func(title, defaultName string) (string, bool) {
			picked, pickErr := mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:      win,
				Title:       title,
				DefaultPath: defaultName,
			})
			if pickErr != nil || picked == "" {
				return "", false
			}
			return picked, true
		},
	})

	ensureWindow = func() *mygo.Window {
		if win != nil && !win.IsDestroyed() {
			return win
		}
		usePanel := caps.WindowMode == model.WindowModePanel || caps.WindowMode == model.WindowModeLayerShell
		snap := core.Snapshot()
		initMat := snap.ResolvedMaterial
		if !initMat.IsValid() {
			initMat = mygoui.ResolveMaterial(snap.Material)
		}

		// Exact dezirclip custom frameless top-bar window options (Spec §2.2: NEVER DisableFocus!)
		nativeButton := snap.TaskbarResident && residentIcon.Native()
		panelFlag := usePanel && !nativeButton
		skipTaskbar := usePanel && !nativeButton
		alphaSurface = replacingSurface || needsAlphaSurface(runtime.GOOS, initMat, flags.smokeCapture != "")
		initBlur := mygoui.WantsSystemBlur(initMat, snap.Opacity, snap.Config.ReduceEffects())
		winOpts := mygo.WindowOptions{
			Title:             model.AppName,
			Hidden:            replacingSurface || caps.SessionType == model.SessionX11 && !panelWanted,
			Width:             unifiedWindowWidth,
			Height:            unifiedWindowHeight,
			MinWidth:          760,
			MinHeight:         540,
			Panel:             panelFlag,
			DisableFocus:      false,
			SkipTaskbar:       skipTaskbar,
			Transparent:       alphaSurface,
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
			CornerRadius:      int(mygoui.WindowRadius(initMat)),
			Vibrancy:          materialToVibrancy(initMat, initBlur && !opaqueDesktop()),
			BackgroundColor:   "transparent", // The recipe paints the only window background.
			StateKey:          "deziromenu-unified-v014",
			Content:           launcherUI.Content(),
		}
		// MyGo fixes the GTK clip at creation. The themed root can follow
		// live switches between different window radii instead.
		if runtime.GOOS == "linux" {
			winOpts.CornerRadius = 0
		}
		if caps.SessionType == model.SessionWayland {
			winOpts.Frameless = true
		}

		if flags.smokeCapture != "" {
			winOpts.StateKey = ""
		}
		clip = backdropClip{}
		w := mygo.NewWindow(winOpts)
		_ = w.SetIcon(mygoui.AppIconPNG())
		if snap.WindowPinned {
			w.SetAlwaysOnTop(true)
		}

		// Sync viewport resize -> Launchpad dynamically grows BOTH cols and rows (v0.1.6 REG-039)!
		w.OnResize(func() {
			if w.IsDestroyed() || w.IsMinimized() {
				return
			}
			if w == win && clip.active() {
				launcherUI.SetBackdropAvailable(clip.resize(w.NativeHandle()))
			}
			cw, ch := w.ContentSize()
			if launcherUI != nil && cw >= 400 && ch >= 320 {
				launcherUI.SetWindowSize(cw, ch)
			}
		})

		// Unminimizing is synchronous on Windows. With GTK the restore
		// notification can arrive after showPanelAt has returned.
		restored := func() {
			if w != win || quitting.Load() {
				return
			}
			alreadyShown := panelWanted
			focusChange++
			panelWanted = true
			if windowsPanel != nil {
				windowsPanel.ResumePanel()
			}
			cur := core.Snapshot()
			if cur.ResolvedMaterial.Translucent() {
				applyMaterialBackdrop(cur.ResolvedMaterial, mygoui.WantsSystemBlur(cur.ResolvedMaterial, cur.Opacity, cur.Config.ReduceEffects()))
			}
			// A shortcut/IPC show owns focus, placement and PanelShown.
			// A direct click on the native taskbar button has no outer show.
			if restoringForShow {
				return
			}
			resizeSearch(cur.CompactCollapsed())
			if !floatingLayout && cur.TaskbarResident && flags.smokeCapture == "" {
				cw, ch := w.ContentSize()
				if cw < 400 {
					cw = unifiedWindowWidth
				}
				if ch < 320 && !cur.CompactCollapsed() {
					ch = unifiedWindowHeight
				}
				tb := panelTaskbarBounds(deskPort.TaskbarBounds())
				tx, ty, _, _ := computeTaskbarAnchor(tb, cur.TaskbarPosition, cw, ch)
				w.SetPosition(tx, ty)
			}
			deskPort.BringWindowToFront(w.NativeHandle(), cur.WindowPinned)
			if launcherUI != nil && !alreadyShown {
				launcherUI.NotifyShown()
			}
		}
		// Mapping a minimized GTK window on X11 can emit a transient
		// restore between two minimizations. Wait for a real activation
		// before starting search, update checks or application discovery.
		pendingRestore := false
		w.OnMinimize(func() {
			pendingRestore = false
			// Windows can minimize a pinned window directly, without an
			// intervening blur or our own Hide. Leave the native taskbar
			// window intact and make the same idle transition exactly once.
			if windowsPanel == nil || w != win || !panelWanted || quitting.Load() || flags.smokeCapture != "" {
				return
			}
			focusChange++
			resizeGeneration++
			panelWanted = false
			floatingPanel = false
			windowsPanel.ReleaseHiddenFocus(w.NativeHandle())
			launcherUI.NotifyHidden()
		})
		w.OnRestore(func() {
			pendingRestore = caps.SessionType == model.SessionX11 && !panelWanted && !w.IsFocused()
			if !pendingRestore {
				restored()
			}
		})
		w.OnFocus(func() {
			focusChange++
			if pendingRestore && !w.IsMinimized() {
				pendingRestore = false
				restored()
			}
		})

		// Close button hides (or minimizes in TaskbarResident mode / destroys in Low-Memory mode) instead of exiting (Spec §11.1).
		w.OnClose(func(e *mygo.CloseEvent) {
			if w != win || quitting.Load() {
				return
			}
			e.PreventDefault()
			hidePanelSync()
		})

		// Click-outside hide ONLY when supported and NO dialog/modal/menu/pin/recorder/IME is active (Spec §2.2).
		mayDismiss := func() bool {
			return w == win && panelWanted && !quitting.Load() && flags.smokeCapture == "" &&
				caps.ClickOutsideHideSupported && !dialogOpen.Load() && !launcherUI.HasActiveOverlay()
		}
		w.OnBlur(func() {
			if !mayDismiss() {
				return
			}
			if caps.SessionType != model.SessionX11 {
				hidePanelSync()
				return
			}
			// X11 passive key grabs deliver FocusOut before the hotkey
			// callback, then FocusIn on release. Only dismiss on a lasting
			// focus transfer. Never hide a newer activation of this window.
			focusChange++
			seq := focusChange
			time.AfterFunc(75*time.Millisecond, func() {
				mygo.App.WhenReady(func() {
					if focusChange == seq && mayDismiss() && !w.IsDestroyed() && !w.IsFocused() {
						hidePanelSync()
					}
				})
			})
		})

		win = w
		squareCorners = w.IsMaximized() || w.IsFullScreen()
		launcherUI.SetSquareCorners(squareCorners)
		syncCorners := func() {
			if w != win || w.IsDestroyed() {
				return
			}
			next := w.IsMaximized() || w.IsFullScreen()
			if squareCorners != next {
				squareCorners = next
				launcherUI.SetSquareCorners(next)
				if backdropMaterial == model.MaterialCove {
					applyMaterialBackdrop(backdropMaterial, backdropBlur)
				}
			}
		}
		w.OnMaximize(syncCorners)
		w.OnUnmaximize(syncCorners)
		w.OnEnterFullScreen(syncCorners)
		w.OnLeaveFullScreen(syncCorners)
		collapsed, floatingLayout = false, false
		resizeSearch(snap.CompactCollapsed())
		if cw, ch := w.ContentSize(); launcherUI != nil && cw >= 400 && ch >= 320 {
			launcherUI.SetWindowSize(cw, ch)
		}
		applyMaterialBackdrop(initMat, initBlur)
		return win
	}

	// Forwarded second-instance arguments (--search, --launchpad, --show, --toggle, --query).
	// CRITICAL (AC-UX-06): Show/Focus runs synchronously inside OnSecondInstance before async AppCore dispatch!
	mygo.App.OnSecondInstance(func(args []string, cwd string) {
		parsed, parseErr := parseAt(args, cwd)
		if parseErr != nil {
			showPanelSync()
			return
		}
		if parsed.quitInstallation != "" {
			if strings.EqualFold(filepath.Clean(parsed.quitInstallation), filepath.Clean(exePath)) {
				quitting.Store(true)
				mygo.App.Quit()
			}
			return
		}
		if parsed.background {
			return
		}
		if parsed.floating {
			openFloatingSearch(parsed.toggle)
			return
		}
		if parsed.launchpad {
			if parsed.toggle {
				openOrToggleSurfaceSync(model.SurfaceLaunchpad)
			} else {
				showPanelSync()
				core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
			}
			return
		}
		if parsed.search || parsed.query != "" {
			if parsed.toggle && parsed.query == "" {
				openOrToggleSurfaceSync(model.SurfaceSearch)
			} else {
				showPanelSync()
				core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
				if parsed.directory != "" {
					core.Dispatch(appcore.Action{Type: appcore.ActionSearchDirectory, NativeRoot: parsed.directory, Query: parsed.query})
				} else if parsed.query != "" {
					core.Dispatch(appcore.Action{Type: appcore.ActionSetQuery, Query: parsed.query})
				}
			}
			return
		}
		if parsed.toggle {
			togglePanelSync()
			return
		}
		showPanelSync()
	})

	// Clean quit sequence (Spec §11.1 + v0.1.5 REG-035): checkpoint + Win32 Job Object forced daemon termination.
	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		keys.sync(nil)
		shutdownAll("gui_exit")
	})

	// Keep app alive in tray when main window hides or is destroyed in Low-Memory Mode (Spec §11.1).
	mygo.App.OnWindowAllClosed(func() {
		if quitting.Load() {
			mygo.App.Quit()
		}
	})

	appCtx, cancelApp := context.WithCancel(context.Background())
	defer cancelApp()

	mygo.App.WhenReady(func() {
		caps = deskPort.Capabilities(context.Background())
		initialSnap := core.Snapshot()

		if initialSnap.TaskbarResident && flags.smokeCapture == "" {
			syncResident()
		}
		// At login only the native button needs a window. The tray and
		// movable icon can defer all renderer allocation until activation.
		if !flags.background {
			ensureWindow()
		}

		// Only changes to accessibility preferences affect Cove's native blur.
		launcherUI.SetSystemDark(mygo.Theme.IsDark())
		opaque := opaqueDesktop()
		mygo.Theme.OnUpdated(func() {
			launcherUI.SetSystemDark(mygo.Theme.IsDark())
			if next := opaqueDesktop(); next != opaque {
				opaque = next
				applyMaterialBackdrop(backdropMaterial, backdropBlur)
			}
		})
		// System tray built in the REAL resolved OS locale (zh-CN on Chinese Windows, NEVER eo by default!)
		if flags.smokeCapture == "" {
			loc := initialSnap.ActiveLocale
			if loc == "" {
				loc = i18n.ResolveLocale(model.LangSystem, i18n.DetectSystemLocale())
			}
			if t, trayErr := mygo.NewTray(mygo.TrayOptions{
				ID:      model.AppID,
				Icon:    mygoui.TrayIconPNG(),
				ToolTip: fmt.Sprintf("%s %s", model.AppName, version),
				Menu:    buildTrayMenu(loc),
			}); trayErr == nil {
				tray = t
				tray.OnClick(func() {
					// Synchronous activation inside tray callback (AC-UX-06).
					openOrToggleSurfaceSync(model.SurfaceSearch)
				})
			} else {
				log.Printf("deziromenu: tray unavailable (continuing without tray): %v", trayErr)
			}
		}

		// Start AppCore single-writer event loop and register global dual gesture hotkeys (Double Ctrl + Double Alt).
		core.Start(appCtx)
		if flags.smokeCapture == "" {
			var menuErr error
			menuService, menuErr = menuapi.Listen(appCtx, paths, core.HandleMenu)
			if menuErr != nil {
				log.Print("menu IPC unavailable")
			}
		}
		startSnap := core.Snapshot()
		searchHK := startSnap.SearchHotkey
		lpHK := startSnap.LaunchpadHotkey
		core.Dispatch(appcore.Action{Type: appcore.ActionSetSurfaceHotkey, Surface: model.SurfaceSearch, HotkeyBinding: &searchHK})
		core.Dispatch(appcore.Action{Type: appcore.ActionSetSurfaceHotkey, Surface: model.SurfaceLaunchpad, HotkeyBinding: &lpHK})

		if startSnap.TaskbarResident && !startSnap.Config.Startup.DisableFloatingHotkey && flags.smokeCapture == "" {
			binding := startSnap.Config.Startup.FloatingHotkey
			core.Dispatch(appcore.Action{Type: appcore.ActionSetSurfaceHotkey, Surface: model.FloatingSearchHotkey, HotkeyBinding: &binding})
		}
		if bindings := startSnap.Extensions.Shortcuts(); len(bindings) > 0 {
			syncKeys(bindings)
		}
		if flags.launchpad {
			core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
		} else if flags.search || flags.query != "" {
			core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
			if flags.directory != "" {
				core.Dispatch(appcore.Action{Type: appcore.ActionSearchDirectory, NativeRoot: flags.directory, Query: flags.query})
			} else if flags.query != "" {
				core.Dispatch(appcore.Action{Type: appcore.ActionSetQuery, Query: flags.query})
			}
		}

		if flags.floating {
			openFloatingSearch(false)
		} else if !flags.background {
			showPanelSync()
		} else {
			launcherUI.NotifyHidden()
		}

		// Optional live screenshot capture mode for visual verification (captures real GPU-rendered PNGs).
		if flags.smokeCapture != "" {
			go runSmokeCapture(flags.smokeCapture, win, core, launcherUI, func() {
				quitting.Store(true)
				mygo.App.Quit()
			})
		}
	})

	// Watch our own installation even with a hidden window, portable
	// profile, or no single-instance socket. On Windows the installer
	// signals the directory, on Linux the package manager replaces our inode.
	if flags.smokeCapture == "" {
		installation, stop := platform.InstallationContext()
		defer stop()
		detach := context.AfterFunc(installation, func() {
			mygo.App.WhenReady(func() {
				if !quitting.Swap(true) {
					mygo.App.Quit()
				}
			})
		})
		defer detach()
	}
	if err := mygo.App.Run(); err != nil {
		log.Fatalf("deziromenu: event loop error: %v", err)
	}
}

func shouldStopSession(flags cliFlags, optedIn bool) bool {
	return optedIn && ownsSession(flags)
}
func ownsSession(flags cliFlags) bool {
	return !flags.noDaemon && flags.smokeCapture == "" && flags.ipcOverride == ""
}

// buildUpgradeHooks creates crash-safe upgrade hooks (v0.1.5 REG-032):
//   - Sets quitting=true BEFORE stopping the engine so AutoStart NEVER respawns deziromenud during upgrade.
//   - Calls DaemonStop ONCE in StopEngine (CommitCheckpoint is nil) with a 2s timeout, treating already-stopped/offline
//     IPC errors as nil so upgrades NEVER abort before launching the verified installer.
//   - Always closes the Win32 Job Object and honors the service exit preference.
func buildUpgradeHooks(
	quitting *atomic.Bool,
	stopDaemon func(context.Context, string) error,
	sup *daemonSupervisor,
	onShutdown func(context.Context) error,
) updater.UpgradeHooks {
	return updater.UpgradeHooks{
		StopWrites: func(context.Context) error {
			if quitting != nil {
				quitting.Store(true)
			}
			return nil
		},
		CommitCheckpoint: nil,
		StopEngine: func(ctx context.Context) error {
			if quitting != nil {
				quitting.Store(true)
			}
			if stopDaemon == nil {
				return nil
			}
			stopCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			// Ignore already-stopped / offline IPC errors; StopAllHelpers enforces clean process termination next.
			_ = stopDaemon(stopCtx, "upgrade stop")
			return nil
		},
		StopAllHelpers: func(ctx context.Context) error {
			if quitting != nil {
				quitting.Store(true)
			}
			if sup != nil {
				sup.TerminateAndClose(1500 * time.Millisecond)
			}
			if onShutdown != nil {
				return onShutdown(ctx)
			}
			return nil
		},
	}
}

func spawnGUIOwnedDaemon(guiExePath, portableDir, ipcAddr string, sup *daemonSupervisor) error {
	daemonName := "deziromenud"
	if runtime.GOOS == "windows" {
		daemonName += ".exe"
	}
	candidates := []string{
		filepath.Join(filepath.Dir(guiExePath), daemonName),
	}
	if p, err := exec.LookPath(daemonName); err == nil {
		candidates = append(candidates, p)
	}
	var bin string
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			bin = c
			break
		}
	}
	if bin == "" {
		return fmt.Errorf("sibling %s not found", daemonName)
	}

	args := []string{"serve", "--foreground", "--owner", string(model.OwnerModeGUI)}
	if portableDir != "" {
		args = append(args, "--portable", portableDir)
	}
	if ipcAddr != "" {
		args = append(args, "--ipc", ipcAddr)
	}
	cmd := exec.Command(bin, args...)
	configureDaemonCmd(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	if sup != nil {
		sup.Track(cmd)
	}
	return nil
}

func runSmokeCapture(outDir string, win *mygo.Window, core *appcore.Core, uiCtrl *mygoui.LauncherUI, done func()) {
	defer done()
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		log.Printf("smoke-capture mkdir failed: %v", err)
		return
	}

	capture := func(name string) {
		time.Sleep(550 * time.Millisecond)
		pngBytes, err := win.CapturePage()
		if err != nil {
			log.Printf("smoke-capture %s failed: %v", name, err)
			return
		}
		target := filepath.Join(outDir, name)
		if err := os.WriteFile(target, pngBytes, 0o644); err != nil {
			log.Printf("smoke-capture write %s failed: %v", target, err)
			return
		}
		log.Printf("smoke-capture saved %s (%d bytes)", target, len(pngBytes))
	}

	// Wait for initial system app discovery & background icon pre-warmer to populate.
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		snap := core.Snapshot()
		if len(snap.Launchpad.PageApps) > 0 && snap.IconsReadySeq > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Complete onboarding while preserving pure Follow-System defaults!
	_ = core.DispatchSync(appcore.Action{
		Type:       appcore.ActionCompleteOnboarding,
		Onboarding: &appcore.OnboardingInput{},
	})

	// 1. Liquid Glass search uses per-pixel alpha with no OS blur.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeLight})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: ""})
	capture("00-search-home.png")
	// Use the same command path as Enter on a search result. A preference
	// toggle alone cannot catch a command left in the query field.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "> core.layout.compact"})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionExecuteSelected, ItemAction: model.ActionOpen})
	for until := time.Now().Add(3 * time.Second); core.Snapshot().CommandBusy && time.Now().Before(until); {
		time.Sleep(20 * time.Millisecond)
	}
	if vm := core.Snapshot(); !vm.CompactCollapsed() {
		log.Print("smoke-capture compact command failed")
	}
	capture("11-compact.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCommandMode})
	capture("12-commands.png")
	uiCtrl.ShowActionMenu()
	capture("13-actions.png")
	uiCtrl.CloseAllContextMenus()
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompactMode, Enabled: false})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "a"})
	if snap := core.Snapshot(); len(snap.FlatResults) > 1 {
		uiCtrl.SetHoveredResultID(snap.FlatResults[1].ResultID)
	}
	capture("01-search-v016-liquid-glass.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "save_query"})
	capture("15-save-search.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "new_link"})
	capture("16-new-link.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "new_snippet"})
	capture("17-new-snippet.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionExtension})
	capture("18-extensions.png")
	for _, page := range []string{"guide", "builtins"} {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: page}})
		capture("18-" + page + ".png")
		if s := core.Snapshot().ExtensionSheet; s == nil || s.Page != page {
			log.Print("smoke-capture " + page + " failed")
		}
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: "new"}})
	capture("19-script.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCloseModal})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: "access"}})
	capture("20-access.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCloseModal})
	if dir, err := os.MkdirTemp("", "deziromenu-smoke-"); err == nil {
		defer os.RemoveAll(dir)
		export := filepath.Join(dir, "bookmarks.html")
		data := `<!DOCTYPE NETSCAPE-Bookmark-file-1><DL><DT><H3>工作</H3><DL>
			<DT><A HREF="https://example.org/docs">项目文档</A>
			<DT><A HREF="https://example.org/docs">重复项</A>
			<DT><A HREF="https://example.net/?q=private">私密查询</A>
			<DT><A HREF="file:///invalid">忽略</A></DL></DL>`
		_ = os.WriteFile(export, []byte(data), 0600)
		_ = os.Mkdir(filepath.Join(dir, "近期项目"), 0700)
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "list"})
		capture("21-favorites.png")
		if snap := core.Snapshot(); snap.ActiveView != appcore.ViewLibrary || snap.Modal != appcore.ModalNone {
			log.Print("smoke-capture favorites page failed")
		}
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "review_bookmarks", ImportPath: export, LibraryFrom: core.Snapshot().LibrarySheet})
		capture("21-bookmarks.png")
		if sheet := core.Snapshot().LibrarySheet; sheet == nil || sheet.Bookmarks == nil || sheet.Bookmarks.Added != 2 {
			log.Print("smoke-capture bookmarks failed")
		}
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCloseModal})
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSearchDirectory, NativeRoot: dir, Query: "a"})
		for until := time.Now().Add(3 * time.Second); core.Snapshot().DirectoryState == appcore.LocationPending && time.Now().Before(until); {
			time.Sleep(20 * time.Millisecond)
		}
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionFolderTools, FolderOp: "browse", NativeRoot: dir})
		capture("22-folder.png")
		if sheet := core.Snapshot().FolderSheet; sheet == nil || len(sheet.Entries) != 2 {
			log.Print("smoke-capture folder failed")
		}
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCloseModal})
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSearchDirectory, Query: "a"})
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
	}
	prevOpacity := core.Snapshot().Opacity
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0})
	capture("01b-glass-transparent.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeDark})
	capture("01c-glass-dark.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: "access"}})
	capture("20-access-dark.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCloseModal})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: prevOpacity})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeLight})
	uiCtrl.SetHoveredResultID("")

	// 2. Launchpad standard 920x640 with themed search filter and folder.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	var folderID string
	if snap := core.Snapshot(); len(snap.Launchpad.PageApps) >= 3 {
		_ = core.DispatchSync(appcore.Action{
			Type:         appcore.ActionCreateLaunchpadFolder,
			TargetAppID:  snap.Launchpad.PageApps[0].Entry.AppID,
			DraggedAppID: snap.Launchpad.PageApps[1].Entry.AppID,
			Name:         "常用工具",
		})
		if after := core.Snapshot(); len(after.Launchpad.Folders) > 0 {
			folderID = after.Launchpad.Folders[0].Folder.ID
		}
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: ""})
	}
	capture("02-launchpad-v016-themed-select-grid.png")
	if folderID != "" {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: folderID, FolderSize: model.FolderSize2x2})
		for _, grid := range core.Snapshot().Launchpad.AllGridItems {
			if grid.Folder != nil && grid.Folder.Folder.ID == folderID {
				_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: grid.Page})
				break
			}
		}
		capture("02b-launchpad-2x2.png")
	}

	// 3. Launchpad partial last page (top-left aligned exact cols-column fixed-height row, NEVER stretched!)
	if snap := core.Snapshot(); snap.Launchpad.TotalPages > 1 {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: snap.Launchpad.TotalPages - 1})
		capture("03-launchpad-v016-last-page-aligned.png")
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: 0})
	}

	// 4. Launchpad resized taller (920x860 -> dynamically grows from 4 rows to 6+ rows!)
	mygo.App.WhenReady(func() {
		win.SetContentSize(920, 860)
		uiCtrl.SetWindowSize(920, 860)
	})
	capture("04-launchpad-v016-tall-dynamic-rows.png")
	mygo.App.WhenReady(func() {
		win.SetContentSize(unifiedWindowWidth, unifiedWindowHeight)
		uiCtrl.SetWindowSize(unifiedWindowWidth, unifiedWindowHeight)
	})

	// 5. Tablet Folder Overlay (frosted glass + segmented sizes + themed toolbar controls)
	if folderID != "" {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: folderID})
		capture("05-launchpad-v016-tablet-folder.png")
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: ""})
	}

	// 6. Check glass panels with both system palettes and live opacity.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	uiCtrl.SetSettingsTab("appearance")
	capture("06-settings-v016-authentic-themed-selects.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: .02})
	capture("06-settings-glass-02.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0.5})
	capture("06-settings-glass-half.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0})
	capture("06-settings-glass-clear.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeDark})
	capture("06-settings-glass-dark.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: .02})
	capture("06-settings-glass-dark-02.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0.5})
	capture("06-settings-glass-dark-half.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 1})
	capture("06-settings-glass-dark-solid.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: prevOpacity})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeLight})
	uiCtrl.SetSettingsTab("history")
	capture("06-settings-history.png")
	uiCtrl.SetSettingsTab("plugins")
	capture("06-settings-plugins.png")
	uiCtrl.SetSettingsTab("filters")
	capture("06-settings-filters.png")

	// 7. Settings — Startup & Hotkeys (Native Taskbar Residency + Left/Center position + authentic themed selects!)
	uiCtrl.SetSettingsTab("startup")
	capture("07-settings-v016-startup-native-taskbar.png")

	// 8. Settings — Sources (Authentic themed NTFS mode select + uniform 34px Liquid Glass buttons + content progress!)
	uiCtrl.SetSettingsTab("sources")
	capture("08-settings-v016-sources-themed-select.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddSource, NativeRoot: outDir})
	capture("14-add-location.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCloseModal})

	// 9. Verify that all appearance controls switch to FlatWhite.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialFlat})
	uiCtrl.SetSettingsTab("appearance")
	capture("09-settings-flatwhite.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeDark})
	capture("09-settings-flatwhite-dark.png")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeLight})

	// Switch in place through the remaining skins, including clear/solid
	// endpoints and a return to the original opaque theme.
	for _, mat := range []model.ThemeMaterial{model.MaterialSciFi, model.MaterialCove, model.MaterialFolio} {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: mat})
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
		uiCtrl.SetSettingsTab("appearance")
		capture("09-settings-" + string(mat) + ".png")
		if mat == model.MaterialCove {
			_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0})
			capture("09-settings-cove-clear.png")
			_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 1})
			capture("09-settings-cove-solid.png")
			_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: prevOpacity})
		}
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeDark})
		capture("09-settings-" + string(mat) + "-dark.png")
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "a"})
		capture("09-search-" + string(mat) + "-dark.png")
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeLight})
		capture("09-search-" + string(mat) + ".png")
	}

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialFlat})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics})
	capture("10-diagnostics.png")
}
