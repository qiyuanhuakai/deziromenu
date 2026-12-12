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
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	mygoui "github.com/qiyuanhuakai/deziromenu/internal/ui/mygo"
)

var version = model.AppVersion

type cliFlags struct {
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
	fs.BoolVar(&f.show, "show", false, "show and focus the launcher panel")
	fs.BoolVar(&f.toggle, "toggle", false, "toggle launcher panel visibility")
	fs.StringVar(&f.query, "query", "", "prefill search query and show panel")
	fs.BoolVar(&f.portable, "portable", false, "run in portable mode using .\\data next to the executable")
	fs.StringVar(&f.portableDir, "portable-dir", "", "explicit portable writable data directory")
	fs.StringVar(&f.ipcOverride, "ipc", "", "override user-private IPC address")
	fs.BoolVar(&f.noDaemon, "no-daemon", false, "do not auto-start deziromenud")
	fs.BoolVar(&f.showVersion, "version", false, "print version information and exit")
	fs.StringVar(&f.smokeCapture, "smoke-capture", "", "capture live UI verification screenshots into dir and exit")
	if err := fs.Parse(args); err != nil {
		return f, err
	}
	return f, nil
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
		win        *mygo.Window
		tray       *mygo.Tray
		launcherUI *mygoui.LauncherUI
		core       *appcore.Core
		quitting   atomic.Bool
		dialogOpen atomic.Bool
	)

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

	var engineArg appcore.EngineClient
	if engineClient != nil {
		engineArg = engineClient
	}

	core, err = appcore.New(appcore.CoreOptions{
		Paths:   paths,
		Desktop: deskPort,
		Engine:  engineArg,
		OnHidePanel: func() {
			mygo.App.WhenReady(hidePanelSync)
		},
		// AC-UX-06: invoked synchronously inside MyGo's hotkey activation callback!
		OnHotkeyActivate: func() {
			togglePanelSync()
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

	// Forwarded second-instance arguments (--show, --toggle, --query).
	// CRITICAL (AC-UX-06): Show/Focus runs synchronously inside OnSecondInstance before async AppCore dispatch!
	mygo.App.OnSecondInstance(func(args []string, _ string) {
		parsed, parseErr := parseFlags(args)
		if parseErr != nil {
			showPanelSync()
			return
		}
		if parsed.toggle {
			togglePanelSync()
			return
		}
		showPanelSync()
		if parsed.query != "" {
			core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
			core.Dispatch(appcore.Action{Type: appcore.ActionSetQuery, Query: parsed.query})
		}
	})

	// Clean quit sequence (Spec §11.1): stop GUI-owned engine with checkpoint; leave independent daemon running.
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

		// Spec §2.2: NEVER set DisableFocus on the search panel!
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           model.AppName,
			Width:           780,
			Height:          580,
			MinWidth:        640,
			MinHeight:       460,
			Panel:           usePanel,
			DisableFocus:    false,
			SkipTaskbar:     usePanel,
			CornerRadius:    12,
			BackgroundColor: "light-dark(#f3f3f3, #202124)",
			StateKey:        "deziromenu-main",
			Content:         launcherUI.Content(),
		})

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
			trayMenu := mygo.NewMenu([]*mygo.MenuItem{
				{
					Label: "显示 / 隐藏 DeziroMenu",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) { togglePanelSync() },
				},
				{
					Label: "设置…",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showPanelSync()
						core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
					},
				},
				{
					Label: "诊断信息",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						showPanelSync()
						core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
						core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics})
					},
				},
				{Type: mygo.MenuItemSeparator},
				{
					Label: "退出应用",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						quitting.Store(true)
						mygo.App.Quit()
					},
				},
			})
			if t, trayErr := mygo.NewTray(mygo.TrayOptions{
				ID:      model.AppID,
				Icon:    mygoui.TrayIconPNG(),
				ToolTip: "DeziroMenu (" + desktop.DefaultHotkey + ")",
				Menu:    trayMenu,
			}); trayErr == nil {
				tray = t
				tray.OnClick(func() {
					// Synchronous activation inside tray callback (AC-UX-06).
					togglePanelSync()
				})
			} else {
				log.Printf("deziromenu: tray unavailable (continuing without tray): %v", trayErr)
			}
		}

		// Start AppCore single-writer event loop and register global hotkey.
		core.Start(appCtx)
		if flags.query != "" {
			core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
			core.Dispatch(appcore.Action{Type: appcore.ActionSetQuery, Query: flags.query})
		}

		showPanelSync()

		// Optional live screenshot capture mode for visual verification (captures real GPU-rendered PNGs).
		if flags.smokeCapture != "" {
			go runSmokeCapture(flags.smokeCapture, win, core, func() {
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

func runSmokeCapture(outDir string, win *mygo.Window, core *appcore.Core, done func()) {
	defer done()
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		log.Printf("smoke-capture mkdir failed: %v", err)
		return
	}

	capture := func(name string) {
		time.Sleep(450 * time.Millisecond)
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

	// Wait for initial system app discovery to populate.
	time.Sleep(700 * time.Millisecond)

	// 1. Ensure we are on Main Launcher Light theme
	_ = core.DispatchSync(appcore.Action{
		Type:       appcore.ActionCompleteOnboarding,
		Onboarding: &appcore.OnboardingInput{},
	})
	_ = core.DispatchSync(appcore.Action{
		Type: appcore.ActionUpdateAppearance,
		Appearance: &persistence.AppearanceConfig{
			Theme:     "light",
			Density:   "comfortable",
			FontScale: 1.0,
		},
	})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeAll})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: ""})
	capture("01-launcher-light.png")

	// 2. Search results (Light theme)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "a"})
	capture("02-search-results-light.png")

	// 3. Main Launcher + Search Results (Dark theme)
	_ = core.DispatchSync(appcore.Action{
		Type: appcore.ActionUpdateAppearance,
		Appearance: &persistence.AppearanceConfig{
			Theme:     "dark",
			Density:   "comfortable",
			FontScale: 1.0,
		},
	})
	capture("03-search-results-dark.png")

	// 4. Settings View (Dark theme, 4 groups visible)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	capture("04-settings-dark.png")
}
