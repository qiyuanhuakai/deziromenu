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
	searchWindowWidth     = 800
	searchWindowHeight    = 600
	launchpadWindowWidth  = 1040
	launchpadWindowHeight = 680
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
	fs.BoolVar(&f.search, "search", false, "open and focus the Card-List Search window")
	fs.BoolVar(&f.launchpad, "launchpad", false, "open and focus the macOS-style Launchpad window")
	fs.BoolVar(&f.show, "show", false, "show and focus the active DeziroMenu surface")
	fs.BoolVar(&f.toggle, "toggle", false, "toggle window visibility")
	fs.StringVar(&f.query, "query", "", "prefill search query and show the Search window")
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
	switch mat {
	case model.MaterialLiquidGlass:
		return mygo.VibrancyGlass
	case model.MaterialMica:
		return mygo.VibrancyMica
	case model.MaterialAcrylic:
		return mygo.VibrancyAcrylic
	case model.MaterialFlat:
		return mygo.VibrancyNone
	default:
		return mygo.VibrancyGlass
	}
}

func materialWindowBackground(mat model.ThemeMaterial) string {
	switch mat {
	case model.MaterialFlat:
		return "light-dark(#f4f5f8, #161820)"
	case model.MaterialLiquidGlass:
		return "light-dark(#eef1f8, #121524)"
	case model.MaterialMica:
		return "light-dark(#f3f4f8, #1a1c24)"
	case model.MaterialAcrylic:
		return "light-dark(#eff2f9, #151722)"
	default:
		return "light-dark(#eef1f8, #121524)"
	}
}

func surfaceDimensions(surface model.SurfaceMode) (int, int) {
	if surface == model.SurfaceLaunchpad {
		return launchpadWindowWidth, launchpadWindowHeight
	}
	return searchWindowWidth, searchWindowHeight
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

	mygo.App.SetName(model.AppName)
	mygo.App.SetVersion(version)

	// Single-instance enforcement with Wayland activation token forwarding (Spec §13.4, AC-UX-06).
	if flags.smokeCapture == "" {
		if !mygo.App.RequestSingleInstanceLock() {
			return
		}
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
		win            *mygo.Window
		tray           *mygo.Tray
		launcherUI     *mygoui.LauncherUI
		core           *appcore.Core
		quitting       atomic.Bool
		dialogOpen     atomic.Bool
		currentSurface atomic.Value // model.SurfaceMode
	)
	currentSurface.Store(model.SurfaceSearch)

	applySurfaceGeometry := func(surface model.SurfaceMode) {
		if win == nil {
			return
		}
		prev, _ := currentSurface.Load().(model.SurfaceMode)
		currentSurface.Store(surface)
		if prev == surface {
			return
		}
		w, h := surfaceDimensions(surface)
		win.SetSize(w, h)
		win.Center()
	}

	applyMaterialBackdrop := func(mat model.ThemeMaterial) {
		if win == nil {
			return
		}
		win.SetVibrancy(materialToVibrancy(mat))
		_ = win.SetBackgroundColor(materialWindowBackground(mat))
	}

	// Synchronous window Show/Focus helper executed directly inside native activation callbacks
	// (hotkey, second-instance, tray) so Wayland activation tokens remain valid (AC-UX-06).
	showPanelSync := func() {
		if win == nil {
			return
		}
		win.Show()
		win.Focus()
		if launcherUI != nil {
			launcherUI.NotifyShown()
		}
	}

	hidePanelSync := func() {
		if win == nil {
			return
		}
		win.Hide()
		if launcherUI != nil {
			launcherUI.NotifyHidden()
		}
	}

	togglePanelSync := func() {
		if win == nil {
			return
		}
		if win.IsVisible() {
			hidePanelSync()
		} else {
			showPanelSync()
		}
	}

	// openOrToggleSurfaceSync handles separated Search vs Launchpad activation synchronously (AC-UX-06).
	// If the requested surface is already visible and active on Launcher view, pressing its hotkey hides it;
	// if hidden or on the other surface, it switches geometry, shows & focuses immediately, then dispatches AppCore.
	openOrToggleSurfaceSync := func(target model.SurfaceMode) {
		if win == nil {
			return
		}
		snap := core.Snapshot()
		if win.IsVisible() && snap.ActiveView == appcore.ViewLauncher && snap.Surface == target {
			hidePanelSync()
			return
		}
		applySurfaceGeometry(target)
		// Show + Focus MUST run synchronously inside native activation callback before async AppCore dispatch!
		showPanelSync()
		if target == model.SurfaceLaunchpad {
			core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
		} else {
			core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
		}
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
		OnSurfaceChanged: func(surface model.SurfaceMode) {
			mygo.App.WhenReady(func() {
				applySurfaceGeometry(surface)
			})
		},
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
				applySurfaceGeometry(model.SurfaceLaunchpad)
				showPanelSync()
				core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
			}
			return
		}
		if parsed.search || parsed.query != "" {
			if parsed.toggle && parsed.query == "" {
				openOrToggleSurfaceSync(model.SurfaceSearch)
			} else {
				applySurfaceGeometry(model.SurfaceSearch)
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

	// Keep app alive in tray when main window hides (Spec §11.1).
	mygo.App.OnWindowAllClosed(func() {
		if quitting.Load() {
			mygo.App.Quit()
		}
	})

	appCtx, cancelApp := context.WithCancel(context.Background())
	defer cancelApp()

	mygo.App.WhenReady(func() {
		caps := deskPort.Capabilities(context.Background())
		usePanel := caps.WindowMode == model.WindowModePanel || caps.WindowMode == model.WindowModeLayerShell

		initialSnap := core.Snapshot()
		initSurface := model.SurfaceSearch
		if flags.launchpad {
			initSurface = model.SurfaceLaunchpad
		}
		currentSurface.Store(initSurface)
		initW, initH := surfaceDimensions(initSurface)
		initMat := initialSnap.Material
		if initMat == "" {
			initMat = model.MaterialLiquidGlass
		}

		// Spec §2.2: NEVER set DisableFocus on the search/launchpad panel!
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           model.AppName,
			Width:           initW,
			Height:          initH,
			MinWidth:        680,
			MinHeight:       480,
			Panel:           usePanel,
			DisableFocus:    false,
			SkipTaskbar:     usePanel,
			CornerRadius:    16,
			Vibrancy:        materialToVibrancy(initMat),
			BackgroundColor: materialWindowBackground(initMat),
			StateKey:        "deziromenu-main",
			Content:         launcherUI.Content(),
		})
		_ = win.SetIcon(mygoui.AppIconPNG())

		// Close button hides the panel instead of exiting the background launcher (Spec §11.1).
		win.OnClose(func(e *mygo.CloseEvent) {
			if quitting.Load() {
				return
			}
			e.PreventDefault()
			hidePanelSync()
		})

		// Click-outside hide ONLY when supported by platform and NO dialog/modal/menu/IME is active (Spec §2.2).
		win.OnBlur(func() {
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

		// Follow OS light/dark changes live (Spec §9.3).
		launcherUI.SetSystemDark(mygo.Theme.IsDark())
		mygo.Theme.OnUpdated(func() {
			launcherUI.SetSystemDark(mygo.Theme.IsDark())
		})

		// System tray (convenience entry; graceful degradation if no tray host exists, Spec §2.2, AC-UX-03).
		if flags.smokeCapture == "" {
			loc := initialSnap.ActiveLocale
			if loc == "" {
				loc = i18n.ResolveLocale(model.LangSystem, "")
			}
			trayMenu := mygo.NewMenu([]*mygo.MenuItem{
				{
					Label: i18n.T(loc, "tray.open_search"),
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						applySurfaceGeometry(model.SurfaceSearch)
						showPanelSync()
						core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
					},
				},
				{
					Label: i18n.T(loc, "tray.open_launchpad"),
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						applySurfaceGeometry(model.SurfaceLaunchpad)
						showPanelSync()
						core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
					},
				},
				{Type: mygo.MenuItemSeparator},
				{
					Label: i18n.T(loc, "tray.settings"),
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showPanelSync()
						core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
					},
				},
				{
					Label: i18n.T(loc, "tray.check_updates"),
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showPanelSync()
						launcherUI.SetSettingsTab("updates")
						core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
						core.Dispatch(appcore.Action{Type: appcore.ActionCheckUpdates, ManualCheck: true})
					},
				},
				{
					Label: i18n.T(loc, "nav.diagnostics"),
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showPanelSync()
						core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
						core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics})
					},
				},
				{Type: mygo.MenuItemSeparator},
				{
					Label: i18n.T(loc, "tray.quit"),
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						quitting.Store(true)
						mygo.App.Quit()
					},
				},
			})
			if t, trayErr := mygo.NewTray(mygo.TrayOptions{
				ID:      model.AppID,
				Icon:    mygoui.TrayIconPNG(),
				ToolTip: fmt.Sprintf("%s %s", model.AppName, version),
				Menu:    trayMenu,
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

	// Wait for initial system app discovery (AppsFolder + Start Menu) to populate.
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if len(core.Snapshot().Launchpad.PageApps) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Complete onboarding so all main surfaces and settings can be captured cleanly.
	_ = core.DispatchSync(appcore.Action{
		Type:       appcore.ActionCompleteOnboarding,
		Onboarding: &appcore.OnboardingInput{},
	})

	// 1. Launchpad — Liquid Glass Dark (zh-CN) with full real Windows app grid & icons
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: "dark"})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	time.Sleep(900 * time.Millisecond) // allow real Windows app icons to decode into texture cache
	capture("01-launchpad-liquid-glass-dark.png")

	// 2. Launchpad — Mica Light (en)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangEn})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialMica})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: "light"})
	capture("02-launchpad-mica-light.png")

	// 3. Card-List Search with results — Liquid Glass Dark (zh-CN)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: "dark"})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "a"})
	time.Sleep(500 * time.Millisecond)
	capture("03-search-cards-liquid-glass-dark.png")

	// 4. Card-List Search with results — FlatWhite Light (en)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangEn})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialFlat})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: "light"})
	capture("04-search-cards-flat-light.png")

	// 5. Card-List Search with results — Acrylic Dark (zh-CN)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialAcrylic})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: "dark"})
	capture("05-search-cards-acrylic-dark.png")

	// 6. Settings — 4 Materials + Language (zh-CN, Liquid Glass Dark)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: "dark"})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	uiCtrl.SetSettingsTab("appearance")
	capture("06-settings-materials-zh.png")

	// 7. Settings — Dual Gesture Hotkeys (en, Mica Light)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangEn})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialMica})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: "light"})
	uiCtrl.SetSettingsTab("startup")
	capture("07-settings-hotkeys-en.png")

	// 8. Settings — Software Updates in Esperanto (eo, Liquid Glass Dark)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangEo})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: "dark"})
	uiCtrl.SetSettingsTab("updates")
	capture("08-settings-updates-eo.png")
}
