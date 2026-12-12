package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop/native"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	mygoui "github.com/qiyuanhuakai/deziromenu/internal/ui/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
)

var version = model.AppVersion

const (
	unifiedWindowWidth  = 920
	unifiedWindowHeight = 640
)

type cliFlags struct {
	search       bool
	launchpad    bool
	show         bool
	toggle       bool
	query        string
	portable     bool
	portableDir  string
	ipcOverride  string
	noDaemon     bool
	showVersion  bool
	smokeCapture string
}

func parseFlags(args []string) (cliFlags, error) {
	var f cliFlags
	fs := flag.NewFlagSet("deziromenu", flag.ContinueOnError)
	fs.BoolVar(&f.search, "search", false, "open and focus the unified window on the Search tab")
	fs.BoolVar(&f.launchpad, "launchpad", false, "open and focus the unified window on the Launchpad tab")
	fs.BoolVar(&f.show, "show", false, "show and focus the unified DeziroMenu window")
	fs.BoolVar(&f.toggle, "toggle", false, "toggle window visibility")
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
	return f, nil
}

func materialToVibrancy(mat model.ThemeMaterial) mygo.Vibrancy {
	switch mygoui.ResolveMaterial(mat) {
	case model.MaterialLiquidGlass:
		return mygo.VibrancyGlassClear
	case model.MaterialMica:
		return mygo.VibrancyMica
	case model.MaterialAcrylic:
		return mygo.VibrancyAcrylic
	case model.MaterialFlat:
		return mygo.VibrancyNone
	default:
		return mygo.VibrancyMica
	}
}

// computeTaskbarAnchor calculates the DIP target and slide-out start coordinates anchored cleanly
// flush to the detected OS taskbar edge with a 12px margin (v0.1.4 Taskbar Resident mode).
func computeTaskbarAnchor(tb desktop.TaskbarInfo, winW, winH int) (targetX, targetY, startX, startY int) {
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

	switch strings.ToLower(strings.TrimSpace(tb.Edge)) {
	case "top":
		targetX = workX + (workW-winW)/2
		targetY = workY + margin
		startX = targetX
		startY = targetY - slideDist
	case "left":
		targetX = workX + margin
		targetY = workY + (workH-winH)/2
		startX = targetX - slideDist
		startY = targetY
	case "right":
		targetX = workX + workW - winW - margin
		targetY = workY + (workH-winH)/2
		startX = targetX + slideDist
		startY = targetY
	default: // "bottom"
		targetX = workX + (workW-winW)/2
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

func materialWindowBackground(mat model.ThemeMaterial) string {
	switch mygoui.ResolveMaterial(mat) {
	case model.MaterialFlat:
		return "light-dark(#f5f6f9, #16181e)"
	default:
		// Translucent materials MUST use transparent window clear color so 0%..100% opacity
		// scales linearly from pure OS vibrancy (alpha=0) to solid without an opaque veil!
		return "transparent"
	}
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
	flags, err := parseFlags(os.Args[1:])
	if err != nil {
		os.Exit(2)
	}
	if flags.showVersion {
		v := model.CurrentVersionInfo()
		fmt.Printf("%s %s (app_id=%s, protocol=v%d, config=v%d, index=v%d, seekfs=%s, %s/%s, native-ui/no-webview)\n",
			v.AppName, version, v.AppID, v.ProtocolVersion, v.ConfigSchemaVersion, v.IndexFormatVersion,
			v.SeekfsBaseline, v.Platform, v.Arch)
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
		if earlyCfg.LowMemory.Enabled && earlyCfg.LowMemory.SoftwareRendering {
			_ = os.Setenv("MYGO_GPU", "0")
		}
	}

	mygo.App.SetName(model.AppName)
	mygo.App.SetVersion(version)

	// Single-instance enforcement with Wayland activation token forwarding (Spec §13.4, AC-UX-06).
	if flags.smokeCapture == "" {
		if !mygo.App.RequestSingleInstanceLock() {
			return
		}
	}

	exePath, _ := os.Executable()
	deskPort := native.New(desktop.PortOptions{
		IconCacheMaxBytes:     model.DefaultResourceLimits().IconCacheBytes,
		ExecutablePath:        exePath,
		CustomShortcutCommand: desktop.DefaultCustomShortcutCommand,
		DispatchMain:          mygo.App.WhenReady,
		UseMyGoRuntime:        true,
	})

	var engineClient *client.Client
	var autoStartMu sync.Mutex
	var autoStartedGUIEngine atomic.Bool

	if !flags.noDaemon && flags.smokeCapture == "" {
		engineClient = client.New(client.Options{
			IPCAddress:    paths.IPCAddress,
			ClientName:    "deziromenu-gui",
			ClientVersion: version,
			AutoStart: func(ctx context.Context) error {
				autoStartMu.Lock()
				defer autoStartMu.Unlock()
				if err := spawnGUIOwnedDaemon(exePath, portableDir, paths.IPCAddress); err != nil {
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
		win        *mygo.Window
		tray       *mygo.Tray
		launcherUI *mygoui.LauncherUI
		core       *appcore.Core
		caps       model.DesktopCapabilities
		quitting   atomic.Bool
		dialogOpen atomic.Bool
	)

	applyMaterialBackdrop := func(mat model.ThemeMaterial) {
		if win == nil {
			return
		}
		win.SetVibrancy(materialToVibrancy(mat))
		_ = win.SetBackgroundColor(materialWindowBackground(mat))
	}

	var ensureWindow func() *mygo.Window

	// Synchronous window Show/Focus helper executed directly inside native activation callbacks
	// (hotkey, second-instance, tray) so Wayland activation tokens remain valid (AC-UX-06).
	showPanelSync := func() {
		w := ensureWindow()
		if w == nil {
			return
		}
		snap := core.Snapshot()
		if snap.TaskbarResident && flags.smokeCapture == "" {
			tb := deskPort.TaskbarBounds()
			tx, ty, sx, sy := computeTaskbarAnchor(tb, unifiedWindowWidth, unifiedWindowHeight)
			if snap.Config.Appearance.ReducedMotion {
				w.SetPosition(tx, ty)
				w.Show()
				w.Focus()
			} else {
				w.SetPosition(sx, sy)
				w.Show()
				w.Focus()
				// Smooth 110ms ease-out slide reveal out of the taskbar edge!
				targetWin := w
				go func() {
					const steps = 6
					for i := 1; i <= steps; i++ {
						time.Sleep(18 * time.Millisecond)
						t := float64(i) / float64(steps)
						ease := 1.0 - (1.0-t)*(1.0-t)
						cx := sx + int(float64(tx-sx)*ease)
						cy := sy + int(float64(ty-sy)*ease)
						mygo.App.WhenReady(func() {
							if !targetWin.IsDestroyed() && targetWin.IsVisible() {
								targetWin.SetPosition(cx, cy)
							}
						})
					}
				}()
			}
		} else {
			w.Show()
			w.Focus()
		}
		if launcherUI != nil {
			launcherUI.NotifyShown()
		}
	}

	hidePanelSync := func() {
		if win == nil {
			return
		}
		snap := core.Snapshot()
		if snap.LowMemory.Enabled && snap.LowMemory.DestroyWindowOnHide && flags.smokeCapture == "" && !snap.WindowPinned {
			// Low-Memory Mode (#168): hide immediately, unsubscribe & detach UI signals, then destroy
			// oldWin cleanly AFTER the current Win32 event callback unwinds. OnWindowAllClosed keeps the
			// main process + system tray + global hotkey hook 100% ALIVE (ZERO process exit)!
			if launcherUI != nil {
				launcherUI.NotifyHidden()
				launcherUI.ResetWindowBinding()
			}
			oldWin := win
			win = nil
			oldWin.Hide()
			time.AfterFunc(30*time.Millisecond, func() {
				mygo.App.WhenReady(func() {
					if !oldWin.IsDestroyed() {
						oldWin.Destroy()
					}
					runtime.GC()
					debug.FreeOSMemory()
					_ = deskPort.TrimWorkingSet()
				})
			})
			return
		}
		win.Hide()
		if launcherUI != nil {
			launcherUI.NotifyHidden()
		}
	}

	togglePanelSync := func() {
		if win != nil && win.IsVisible() {
			hidePanelSync()
		} else {
			showPanelSync()
		}
	}

	// openOrToggleSurfaceSync switches tabs inside the SINGLE unified window synchronously (AC-UX-06).
	openOrToggleSurfaceSync := func(target model.SurfaceMode) {
		snap := core.Snapshot()
		if win != nil && win.IsVisible() && snap.ActiveView == appcore.ViewLauncher && snap.Surface == target && !snap.WindowPinned {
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

	refreshTrayLocale := func(loc model.Language) {
		mygo.App.WhenReady(func() {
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

	core, err = appcore.New(appcore.CoreOptions{
		Paths:   paths,
		Desktop: deskPort,
		Engine:  engineArg,
		Updater: updClient,
		UpgradeHooks: updater.UpgradeHooks{
			CommitCheckpoint: func(ctx context.Context) error {
				if engineClient == nil {
					return nil
				}
				_, err := engineClient.DaemonStop(ctx, "pre-upgrade checkpoint")
				return err
			},
			StopEngine: func(ctx context.Context) error {
				if engineClient == nil {
					return nil
				}
				_, err := engineClient.DaemonStop(ctx, "upgrade stop")
				return err
			},
		},
		OnHidePanel: func() {
			mygo.App.WhenReady(hidePanelSync)
		},
		OnLocaleChanged: refreshTrayLocale,
		// AC-UX-06: invoked synchronously inside native hotkey callbacks!
		OnHotkeyActivate: func() {
			togglePanelSync()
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

	launcherUI = mygoui.NewLauncherUI(core, mygoui.HostHooks{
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
		OnMaterialChanged: func(mat model.ThemeMaterial) {
			mygo.App.WhenReady(func() {
				applyMaterialBackdrop(mat)
			})
		},
		OnPinChanged: func(pinned bool) {
			mygo.App.WhenReady(func() {
				if win != nil {
					win.SetAlwaysOnTop(pinned)
				}
			})
		},
		OnTaskbarResidentChanged: func(resident bool) {
			mygo.App.WhenReady(func() {
				if win != nil && !win.IsDestroyed() {
					win.SetSkipTaskbar(!resident)
				}
			})
		},
		OnLanguageChanged: refreshTrayLocale,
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
		if !initMat.IsValid() || initMat == model.MaterialSystem {
			initMat = mygoui.ResolveMaterial(snap.Material)
		}

		// Exact dezirclip custom frameless top-bar window options (Spec §2.2: NEVER DisableFocus!)
		// When TaskbarResident is enabled, show on the OS Taskbar (SkipTaskbar=false, Panel=false on Windows)!
		panelFlag := usePanel && !snap.TaskbarResident
		skipTaskbar := usePanel && !snap.TaskbarResident
		winOpts := mygo.WindowOptions{
			Title:             model.AppName,
			Width:             unifiedWindowWidth,
			Height:            unifiedWindowHeight,
			MinWidth:          760,
			MinHeight:         540,
			Panel:             panelFlag,
			DisableFocus:      false,
			SkipTaskbar:       skipTaskbar,
			Transparent:       true,
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
			CornerRadius:      14,
			Vibrancy:          materialToVibrancy(initMat),
			BackgroundColor:   materialWindowBackground(initMat),
			StateKey:          "deziromenu-unified-v014",
			Content:           launcherUI.Content(),
		}
		if caps.SessionType == model.SessionWayland {
			winOpts.Frameless = true
		}

		w := mygo.NewWindow(winOpts)
		_ = w.SetIcon(mygoui.AppIconPNG())
		if snap.WindowPinned {
			w.SetAlwaysOnTop(true)
		}

		// Close button hides (or destroys in Low-Memory mode) the panel instead of exiting (Spec §11.1).
		w.OnClose(func(e *mygo.CloseEvent) {
			if quitting.Load() {
				return
			}
			e.PreventDefault()
			hidePanelSync()
		})

		// Click-outside hide ONLY when supported and NO dialog/modal/menu/pin/recorder/IME is active (Spec §2.2).
		w.OnBlur(func() {
			if quitting.Load() || flags.smokeCapture != "" {
				return
			}
			if !caps.ClickOutsideHideSupported {
				return
			}
			if dialogOpen.Load() || launcherUI.HasActiveOverlay() {
				return
			}
			hidePanelSync()
		})

		win = w
		return win
	}

	// Forwarded second-instance arguments (--search, --launchpad, --show, --toggle, --query).
	// CRITICAL (AC-UX-06): Show/Focus runs synchronously inside OnSecondInstance before async AppCore dispatch!
	mygo.App.OnSecondInstance(func(args []string, _ string) {
		parsed, parseErr := parseFlags(args)
		if parseErr != nil {
			showPanelSync()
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
				if parsed.query != "" {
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

	// Clean quit sequence (Spec §11.1): stop GUI-owned engine with checkpoint; unhook keyboard gesture hooks.
	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		quitting.Store(true)
		snap := core.Snapshot()
		if engineClient != nil && (snap.BackendOwnerMode == model.OwnerModeGUI || autoStartedGUIEngine.Load()) {
			stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = engineClient.DaemonStop(stopCtx, "gui_exit")
			cancel()
		}
		if launcherUI != nil {
			launcherUI.Close()
		}
		core.Close()
		_ = deskPort.Close()
		if engineClient != nil {
			_ = engineClient.Close()
		}
		if tray != nil {
			tray.Destroy()
		}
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

		// Create initial unified frameless window
		ensureWindow()

		// Follow OS light/dark changes live (Spec §9.3).
		launcherUI.SetSystemDark(mygo.Theme.IsDark())
		mygo.Theme.OnUpdated(func() {
			launcherUI.SetSystemDark(mygo.Theme.IsDark())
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
		startSnap := core.Snapshot()
		searchHK := startSnap.SearchHotkey
		lpHK := startSnap.LaunchpadHotkey
		core.Dispatch(appcore.Action{Type: appcore.ActionSetSurfaceHotkey, Surface: model.SurfaceSearch, HotkeyBinding: &searchHK})
		core.Dispatch(appcore.Action{Type: appcore.ActionSetSurfaceHotkey, Surface: model.SurfaceLaunchpad, HotkeyBinding: &lpHK})

		if flags.launchpad {
			core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
		} else if flags.search || flags.query != "" {
			core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
			if flags.query != "" {
				core.Dispatch(appcore.Action{Type: appcore.ActionSetQuery, Query: flags.query})
			}
		}

		showPanelSync()

		// Optional live screenshot capture mode for visual verification (captures real GPU-rendered PNGs).
		if flags.smokeCapture != "" {
			go runSmokeCapture(flags.smokeCapture, win, core, launcherUI, func() {
				quitting.Store(true)
				mygo.App.Quit()
			})
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatalf("deziromenu: event loop error: %v", err)
	}
}

func spawnGUIOwnedDaemon(guiExePath, portableDir, ipcAddr string) error {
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
	return cmd.Start()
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

	// 1. Liquid Glass Search (crystal-clear specular glass aesthetic, distinct from Acrylic!)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "a"})
	if snap := core.Snapshot(); len(snap.FlatResults) > 1 {
		uiCtrl.SetHoveredResultID(snap.FlatResults[1].ResultID)
	}
	capture("01-search-v014-liquid-glass.png")

	// 2. Acrylic Search (matte frosted translucent aesthetic — side-by-side distinct from Liquid Glass!)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialAcrylic})
	capture("02-search-v014-acrylic.png")
	uiCtrl.SetHoveredResultID("")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialSystem})

	// 3. Launchpad: uniform 32x32 bordered toolbar icons + shorter 12-char labels + Alias displayed + alphabetically sorted folder!
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	var folderID string
	if snap := core.Snapshot(); len(snap.Launchpad.PageApps) >= 3 {
		// Give 3rd app a custom alias so screenshot proves Alias displays as primary label on Launchpad!
		_ = core.DispatchSync(appcore.Action{
			Type:    appcore.ActionSetAppAliases,
			AppID:   snap.Launchpad.PageApps[2].Entry.AppID,
			Aliases: []string{"快捷别名"},
		})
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
	capture("03-launchpad-v014-uniform-alias-folder.png")

	// 4. Launchpad Multi-Select batch bar (100% uniform 32px button heights, ZERO giant white box!)
	uiCtrl.ToggleLaunchpadMultiSelect(true)
	capture("04-launchpad-v014-batch-uniform.png")
	uiCtrl.ToggleLaunchpadMultiSelect(false)

	// 5. iPadOS / Tablet-Style Folder Overlay (icon grid + clickable title + top-right Dissolve & single Close icon!)
	if folderID != "" {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: folderID})
		capture("05-launchpad-v014-tablet-folder-overlay.png")
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: ""})
	}

	// 6. Settings — Appearance (Font Family selector + Launchpad Label Length slider + Opacity/IconSize/FontScale sliders!)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	uiCtrl.SetSettingsTab("appearance")
	capture("06-settings-v014-appearance-font-labels.png")

	// 7. Settings — Startup (Taskbar Resident "常驻任务栏" toggle + clean hotkeys!)
	uiCtrl.SetSettingsTab("startup")
	capture("07-settings-v014-startup-taskbar.png")

	// 8. Settings — Sources (Light Mode uniform 34px NTFS buttons + solid-blue high-contrast checked checkboxes!)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: model.ColorSchemeLight})
	uiCtrl.SetSettingsTab("sources")
	capture("08-settings-v014-sources-uniform-ntfs.png")

	// 9. Content Indexing Setup Modal in Light Mode (shows all 4 crisp solid-blue checked checkboxes clearly!)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalContentSetup})
	capture("09-modal-v014-light-checkboxes-contrast.png")
}
