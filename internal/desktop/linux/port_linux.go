//go:build linux

package linux

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const (
	hotkeyShortcutID  = "toggle-launcher"
	hotkeyDescription = "Toggle DeziroMenu launcher"
	layerShellLibName = "libgtk4-layer-shell.so.0"
)

// Port implements desktop.DesktopPort on Linux (Cinnamon/X11, GNOME/Wayland, KDE/Wayland)
// per Spec §2, §4, §8, §9, §17.2, and v0.1.0 multi-surface hotkeys.
type Port struct {
	opts      desktop.PortOptions
	iconCache *desktop.IconCache
	hotkeys   *desktop.HotkeyManager
	terminal  *DefaultTerminalLauncher

	mu               sync.Mutex
	activeHotkeyAcc  string
	registeredWithMG bool
	surfaceHotkeys   map[model.SurfaceMode]*desktop.HotkeyManager
	surfaceComboAccs map[model.SurfaceMode]string
	gestures         *gestureSource
	gestureActions   map[model.SurfaceMode]func()
}

// NewPort creates a Linux DesktopPort implementation.
func NewPort(opts desktop.PortOptions) *Port {
	if opts.CustomShortcutCommand == "" {
		opts.CustomShortcutCommand = desktop.DefaultCustomShortcutCommand
	}
	searchHM := desktop.NewHotkeyManager(opts.CustomShortcutCommand)
	launchpadHM := desktop.NewHotkeyManager(desktop.DefaultCustomLaunchpadShortcutCommand)
	return &Port{
		opts:      opts,
		iconCache: desktop.NewIconCache(opts.IconCacheMaxBytes),
		hotkeys:   searchHM,
		terminal:  NewTerminalLauncher(),
		surfaceHotkeys: map[model.SurfaceMode]*desktop.HotkeyManager{
			model.SurfaceSearch:        searchHM,
			model.SurfaceLaunchpad:     launchpadHM,
			model.FloatingSearchHotkey: desktop.NewHotkeyManager(desktop.DefaultCustomFloatingShortcutCommand),
		},
		surfaceComboAccs: make(map[model.SurfaceMode]string),
	}
}

// Capabilities probes live Linux session/compositor/portal/tray capabilities (never permanent startup cache, Spec §2, §17.3).
func (p *Port) Capabilities(_ context.Context) model.DesktopCapabilities {
	sessionType := detectSessionType()
	desktopEnv := strings.TrimSpace(os.Getenv("XDG_CURRENT_DESKTOP"))
	layerShell := sessionType == model.SessionWayland && probeSharedLibrary(layerShellLibName)
	portalAvail := sessionType == model.SessionWayland && probeGlobalShortcutsPortal()
	trayAvail := probeTrayAvailable(sessionType)

	windowMode := model.WindowModeNormalWindow
	clickOutsideHide := false
	switch sessionType {
	case model.SessionX11:
		windowMode = model.WindowModeX11Utility
		clickOutsideHide = true
	case model.SessionWayland:
		if layerShell && !isGNOMEDesktop(desktopEnv) {
			windowMode = model.WindowModeLayerShell
			// Spec §2.2: layer-shell exclusive keyboard MUST NOT rely on OnBlur for click-outside hide.
			clickOutsideHide = false
		} else {
			windowMode = model.WindowModeNormalWindow
			clickOutsideHide = false
		}
	}

	hk := p.hotkeys.Status()
	return model.DesktopCapabilities{
		SessionType:                    sessionType,
		DesktopEnv:                     desktopEnv,
		WindowMode:                     windowMode,
		LayerShellAvailable:            layerShell,
		GlobalShortcutsPortalAvailable: portalAvail,
		TrayAvailable:                  trayAvail,
		BlurAvailable:                  false, // Solid fallback default unless compositor explicitly provides blur
		ClickOutsideHideSupported:      clickOutsideHide,
		FileRevealSupported:            probeFileManager1(),
		TerminalLauncherAvailable:      p.terminal.Available(),
		HotkeyState:                    hk.State,
		HotkeyBinding:                  hk.Bound,
		HotkeyReason:                   hk.Reason,
		GTKVersion:                     detectGTK4Version(),
	}
}

// DiscoverApps discovers visible Linux applications via XDG desktop entries and MyGo/GIO metadata (Spec APP-001, APP-004).
// Obeys Hidden, NoDisplay, OnlyShowIn, NotShowIn, localized Name, and read-only Categories.
func (p *Port) DiscoverApps(ctx context.Context) ([]model.AppEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	locale := detectLocale()
	desktops := ParseCurrentDesktops(os.Getenv("XDG_CURRENT_DESKTOP"))
	parsedByID := make(map[string]*ParsedDesktopEntry)
	suppressedID := make(map[string]bool)

	// Scan XDG application directories in priority order (user overrides system entries with same Desktop ID).
	for _, root := range xdgApplicationDirs() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".desktop") {
				return nil
			}
			id := ComputeDesktopID(root, path)
			if _, already := parsedByID[id]; already || suppressedID[id] {
				// Higher-priority directory already defined or hid this Desktop ID.
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			parsed, visible := ParseDesktopEntry(id, path, raw, locale, desktops)
			if !visible {
				suppressedID[id] = true
				return nil
			}
			if parsed.TryExec != "" {
				if _, err := exec.LookPath(parsed.TryExec); err != nil {
					if _, statErr := os.Stat(parsed.TryExec); statErr != nil {
						suppressedID[id] = true
						return nil
					}
				}
			}
			parsedByID[id] = parsed
			return nil
		})
	}

	var entries []model.AppEntry
	seen := make(map[string]bool)

	// If MyGo runtime is active, start from GIO Shell.InstalledApps() and enrich with parsed read-only metadata.
	if p.opts.UseMyGoRuntime {
		if apps, err := mygo.Shell.InstalledApps(); err == nil {
			for _, app := range apps {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				id := strings.TrimSpace(app.ID)
				if id == "" || suppressedID[id] || seen[id] {
					continue
				}
				seen[id] = true
				ent := model.AppEntry{
					AppID:       "xdg:" + id,
					SourceKind:  model.AppSourceSystem,
					Origin:      model.AppOriginLinux,
					PlatformID:  id,
					DisplayName: strings.TrimSpace(app.Name),
					LaunchTarget: model.LaunchTarget{
						Kind: model.LaunchTargetSystemApp,
						SystemApp: &model.SystemAppRef{
							PlatformID:  id,
							DesktopFile: app.Path,
						},
					},
					IconRef:   app.Path,
					EntryPath: app.Path,
					Available: true,
				}
				// Enrich read-only Categories/Keywords/ExecutablePath from parsed .desktop file (Spec APP-004).
				if parsed, ok := parsedByID[id]; ok {
					if ent.DisplayName == "" {
						ent.DisplayName = parsed.Name
					}
					ent.SystemCategories = append([]string(nil), parsed.Categories...)
					ent.Keywords = append([]string(nil), parsed.Keywords...)
					ent.RequiresTerminal = parsed.Terminal
					ent.ExecutablePath = parsed.ExecBinary
					if ent.EntryPath == "" {
						ent.EntryPath = parsed.FilePath
					}
				}
				if ent.DisplayName != "" {
					entries = append(entries, ent)
				}
			}
		}
	}

	// Add remaining visible entries discovered from XDG directories (also covers headless mode).
	for id, parsed := range parsedByID {
		if seen[id] {
			continue
		}
		seen[id] = true
		entries = append(entries, parsed.ToAppEntry())
	}

	return entries, nil
}

// ValidateAppTarget re-verifies target existence and executable permissions without mutating file bits (Spec APP-002, ACT-001).
func (p *Port) ValidateAppTarget(_ context.Context, entry model.AppEntry) (bool, string) {
	if err := entry.LaunchTarget.Validate(); err != nil {
		return false, err.Error()
	}
	switch entry.LaunchTarget.Kind {
	case model.LaunchTargetSystemApp:
		ref := entry.LaunchTarget.SystemApp
		if ref.DesktopFile != "" {
			if _, err := os.Stat(ref.DesktopFile); err != nil {
				return false, fmt.Sprintf("desktop entry not found: %v", err)
			}
		}
		return true, ""
	case model.LaunchTargetExecutable:
		ref := entry.LaunchTarget.Executable
		info, err := os.Stat(ref.Path)
		if err != nil {
			return false, fmt.Sprintf("executable not found: %v", err)
		}
		if info.IsDir() {
			return false, "target path is a directory, not an executable"
		}
		// Spec APP-002: NEVER silently chmod +x; report clear executable-bit guidance instead.
		if info.Mode().Perm()&0o111 == 0 {
			return false, "file is not executable (missing +x permission); set executable permission or select an explicit interpreter"
		}
		if ref.CWD != "" {
			if cwdInfo, err := os.Stat(ref.CWD); err != nil || !cwdInfo.IsDir() {
				return false, fmt.Sprintf("working directory is unavailable: %s", ref.CWD)
			}
		}
		return true, ""
	case model.LaunchTargetShortcut:
		ref := entry.LaunchTarget.Shortcut
		if ref.Path != "" {
			if _, err := os.Stat(ref.Path); err != nil {
				return false, fmt.Sprintf("shortcut file not found: %v", err)
			}
		}
		return true, ""
	default:
		return false, fmt.Sprintf("unsupported launch target kind %q", entry.LaunchTarget.Kind)
	}
}

// ValidateFilePath re-verifies native path existence using raw bytes when present (Spec ACT-001, AC-ACT-03).
func (p *Port) ValidateFilePath(_ context.Context, nativePath string, nativeBytes []byte) (bool, string) {
	target := resolveNativeString(nativePath, nativeBytes)
	if target == "" {
		return false, "empty file path"
	}
	if _, err := os.Stat(target); err != nil {
		if os.IsPermission(err) {
			return false, "permission denied accessing target path"
		}
		return false, fmt.Sprintf("target no longer exists: %v", err)
	}
	return true, ""
}

// LaunchApp launches a Linux system app via GIO/MyGo, manual executable with structured argv (zero shell),
// or manual terminal executable via TerminalLauncher (Spec APP-002/005).
func (p *Port) LaunchApp(ctx context.Context, entry model.AppEntry) error {
	if ok, reason := p.ValidateAppTarget(ctx, entry); !ok {
		return model.NewError(model.ErrTargetMissing, reason)
	}

	switch entry.LaunchTarget.Kind {
	case model.LaunchTargetSystemApp:
		ref := entry.LaunchTarget.SystemApp
		if p.opts.UseMyGoRuntime {
			err := mygo.Shell.LaunchApp(mygo.InstalledApp{
				Name: entry.DisplayName,
				ID:   ref.PlatformID,
				Path: ref.DesktopFile,
			})
			if err != nil {
				return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("launch desktop entry %q: %v", ref.PlatformID, err))
			}
			return nil
		}
		// Headless fallback: gtk-launch <desktop-id> (GIO-compatible, no shell).
		if gtkLaunch, err := exec.LookPath("gtk-launch"); err == nil {
			cmd := exec.Command(gtkLaunch, ref.PlatformID)
			if err := startAndReap(ctx, cmd); err != nil {
				return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("gtk-launch %q: %v", ref.PlatformID, err))
			}
			return nil
		}
		return model.NewError(model.ErrLaunchFailed, "no GIO launcher available (run inside desktop session or install gtk-launch)")

	case model.LaunchTargetExecutable:
		ref := entry.LaunchTarget.Executable
		if ref.RequiresTerminal {
			return p.terminal.LaunchInTerminal(ctx, *ref)
		}
		// Direct execve with structured argv — NEVER via sh -c!
		cmd := exec.Command(ref.Path, ref.Args...)
		if ref.CWD != "" {
			cmd.Dir = ref.CWD
		}
		if err := startAndReap(ctx, cmd); err != nil {
			return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("launch executable %q: %v", ref.Path, err))
		}
		return nil

	case model.LaunchTargetShortcut:
		ref := entry.LaunchTarget.Shortcut
		if strings.HasSuffix(ref.Path, ".desktop") {
			if gtkLaunch, err := exec.LookPath("gtk-launch"); err == nil {
				cmd := exec.Command(gtkLaunch, filepath.Base(ref.Path))
				if err := startAndReap(ctx, cmd); err == nil {
					return nil
				}
			}
		}
		return p.OpenPath(ctx, ref.Path, nil)

	default:
		return model.NewError(model.ErrActionUnsupported, fmt.Sprintf("unsupported target kind %q", entry.LaunchTarget.Kind))
	}
}

// OpenPath opens a file or folder with the default Linux handler without shell interpolation (Spec ACT-001).
func (p *Port) OpenPath(ctx context.Context, nativePath string, nativeBytes []byte) error {
	if ok, reason := p.ValidateFilePath(ctx, nativePath, nativeBytes); !ok {
		return model.NewError(model.ErrTargetMissing, reason)
	}
	target := resolveNativeString(nativePath, nativeBytes)
	if p.opts.UseMyGoRuntime {
		if err := mygo.Shell.OpenPath(target); err != nil {
			return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("open path: %v", err))
		}
		return nil
	}
	cmd := exec.Command("xdg-open", target)
	if err := startAndReap(ctx, cmd); err != nil {
		return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("xdg-open: %v", err))
	}
	return nil
}

// RevealPath selects the item via FileManager1/MyGo or falls back to opening its parent directory with a capability note (Spec ACT-001).
func (p *Port) RevealPath(ctx context.Context, nativePath string, nativeBytes []byte) (desktop.RevealResult, error) {
	if ok, reason := p.ValidateFilePath(ctx, nativePath, nativeBytes); !ok {
		return desktop.RevealResult{}, model.NewError(model.ErrTargetMissing, reason)
	}
	target := resolveNativeString(nativePath, nativeBytes)
	if p.opts.UseMyGoRuntime {
		mygo.Shell.ShowItemInFolder(target)
		return desktop.RevealResult{SelectedInManager: true}, nil
	}
	if dbusSend, err := exec.LookPath("dbus-send"); err == nil {
		uri := (&url.URL{Scheme: "file", Path: target}).String()
		cmd := exec.Command(dbusSend,
			"--session", "--dest=org.freedesktop.FileManager1", "--type=method_call",
			"/org/freedesktop/FileManager1", "org.freedesktop.FileManager1.ShowItems",
			"array:string:"+uri, "string:")
		if err := cmd.Run(); err == nil {
			return desktop.RevealResult{SelectedInManager: true}, nil
		}
	}
	// Fallback: open parent directory and report explicit capability note (Spec ACT-001).
	parent := filepath.Dir(target)
	if err := p.OpenPath(ctx, parent, nil); err != nil {
		return desktop.RevealResult{}, err
	}
	return desktop.RevealResult{
		OpenedParentOnly: true,
		Note:             "file manager item selection unavailable; opened parent directory instead",
	}, nil
}

// CopyText writes UTF-8 text to the Linux clipboard (MyGo clipboard or wl-copy/xclip fallback).
func (p *Port) CopyText(_ context.Context, text string) error {
	if p.opts.UseMyGoRuntime {
		mygo.Clipboard.WriteText(text)
		return nil
	}
	if detectSessionType() == model.SessionWayland {
		if wlCopy, err := exec.LookPath("wl-copy"); err == nil {
			cmd := exec.Command(wlCopy)
			cmd.Stdin = strings.NewReader(text)
			return cmd.Run()
		}
	}
	if xclip, err := exec.LookPath("xclip"); err == nil {
		cmd := exec.Command(xclip, "-selection", "clipboard")
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	}
	return model.NewError(model.ErrActionUnsupported, "no clipboard backend available in headless session")
}

// GetIcon fetches icons through the bounded 16 MiB LRU cache keyed by target+size+DPI+theme.
func (p *Port) GetIcon(ctx context.Context, req desktop.IconRequest) (desktop.IconData, error) {
	if err := ctx.Err(); err != nil {
		return desktop.IconData{}, err
	}
	key := desktop.CacheKey(req)
	if cached, ok := p.iconCache.Get(key); ok {
		return cached, nil
	}
	if !p.opts.UseMyGoRuntime {
		return desktop.IconData{}, model.NewError(model.ErrActionUnsupported, "icon lookup requires active MyGo desktop runtime")
	}
	size := req.Size
	if size <= 0 {
		size = 32
	}
	if req.DPI > 1.0 {
		size = int(float64(size)*req.DPI + 0.5)
	}
	var raw []byte
	var err error
	if req.Path != "" {
		raw, err = mygo.Shell.FileIcon(req.Path, size)
	}
	if (err != nil || len(raw) == 0) && req.Ext != "" {
		ext := req.Ext
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		raw, err = mygo.Shell.TypeIcon(ext, size)
	}
	if err != nil || len(raw) == 0 {
		if err == nil {
			err = fmt.Errorf("empty icon returned")
		}
		return desktop.IconData{}, err
	}
	data := desktop.IconData{
		Bytes:  raw,
		Format: "png",
		Width:  size,
		Height: size,
	}
	p.iconCache.Put(key, data)
	return data, nil
}

// IconCached performs a pure O(1) non-blocking icon cache lookup (v0.1.2).
func (p *Port) IconCached(req desktop.IconRequest) (desktop.IconData, bool) {
	return p.iconCache.Get(desktop.CacheKey(req))
}

// IconCacheStats returns live icon cache statistics.
func (p *Port) IconCacheStats() desktop.IconCacheStats {
	return p.iconCache.Stats()
}

// ReleaseHiddenCaches trims half the icon cache when the launcher panel hides.
func (p *Port) ReleaseHiddenCaches() {
	stats := p.iconCache.Stats()
	p.iconCache.ShrinkTo(stats.MaxBytes / 2)
}

// PurgeHiddenIcons releases decoded launcher assets without tearing down
// the window, tray, global shortcuts or application catalog.
func (p *Port) PurgeHiddenIcons() { p.iconCache.ShrinkTo(0) }

// RegisterHotkey registers the global hotkey on X11 or via the Wayland GlobalShortcuts portal (Spec §2.3, AC-UX-06).
// On Wayland, never repeatedly prompts the portal if already prompted once without user-initiated change;
// actual bound keys arrive asynchronously via OnKeys callback.
func (p *Port) RegisterHotkey(_ context.Context, accelerator string, onActivate func()) (desktop.HotkeyStatus, error) {
	acc := strings.TrimSpace(accelerator)
	if acc == "" {
		_ = p.UnregisterHotkey(context.Background())
		return p.hotkeys.SetUnbound("global shortcut disabled by user"), nil
	}

	session := detectSessionType()
	if session == model.SessionHeadless {
		return p.hotkeys.SetUnavailable("no graphical session detected; use " + p.opts.CustomShortcutCommand), nil
	}

	if session == model.SessionWayland && !probeGlobalShortcutsPortal() {
		return p.hotkeys.SetUnavailable(
			"GlobalShortcuts portal unavailable in this Wayland session; bind a custom desktop shortcut to: " + p.opts.CustomShortcutCommand,
		), nil
	}

	if !p.opts.UseMyGoRuntime {
		return p.hotkeys.SetUnavailable("global hotkey requires active MyGo desktop runtime"), nil
	}

	isWayland := session == model.SessionWayland
	p.mu.Lock()
	prevAcc := p.activeHotkeyAcc
	wasReg := p.registeredWithMG
	p.mu.Unlock()

	if wasReg && prevAcc != "" {
		mygo.GlobalShortcut.Unregister(prevAcc)
	}

	p.hotkeys.BeginRegistering(acc, isWayland)

	opts := mygo.GlobalShortcutOptions{
		ID:          hotkeyShortcutID,
		Description: hotkeyDescription,
	}
	if isWayland {
		opts.OnKeys = func(boundKeys string) {
			p.hotkeys.HandleWaylandPortalKeys(boundKeys)
		}
	}

	err := mygo.GlobalShortcut.RegisterWith(acc, opts, func() {
		// AC-UX-06: execute activation synchronously in callback scope while Wayland activation token is live!
		if onActivate != nil {
			onActivate()
		}
	})
	if err != nil {
		state := desktop.ClassifyRegistrationError(err)
		var st desktop.HotkeyStatus
		switch state {
		case model.HotkeyConflict:
			st = p.hotkeys.SetConflict(acc, err.Error())
		case model.HotkeyUnavailable:
			st = p.hotkeys.SetUnavailable(err.Error())
		default:
			st = p.hotkeys.SetError(err.Error())
		}
		return st, err
	}

	p.mu.Lock()
	p.activeHotkeyAcc = acc
	p.registeredWithMG = true
	p.mu.Unlock()

	if isWayland {
		// Spec §2.3: portal submission success does NOT imply authorization yet; wait for OnKeys callback.
		return p.hotkeys.Status(), nil
	}
	return p.hotkeys.SetActive(acc), nil
}

// UnregisterHotkey releases the active Linux global shortcut.
func (p *Port) UnregisterHotkey(_ context.Context) error {
	p.mu.Lock()
	acc := p.activeHotkeyAcc
	wasReg := p.registeredWithMG
	p.activeHotkeyAcc = ""
	p.registeredWithMG = false
	p.mu.Unlock()

	if wasReg && acc != "" && p.opts.UseMyGoRuntime {
		mygo.GlobalShortcut.Unregister(acc)
	}
	p.hotkeys.SetUnbound("global shortcut unregistered")
	return nil
}

// HotkeyStatus returns the current hotkey status snapshot for Search.
func (p *Port) HotkeyStatus() desktop.HotkeyStatus {
	return p.SurfaceHotkeyStatus(model.SurfaceSearch)
}

// RegisterSurfaceHotkey uses XI2 for gestures on X11. Wayland users can
// register a combo or assign the displayed command in desktop settings.
func (p *Port) RegisterSurfaceHotkey(ctx context.Context, surface model.SurfaceMode, binding model.HotkeyBinding, onActivate func()) (desktop.HotkeyStatus, error) {
	if !surface.IsHotkeyTarget() {
		surface = model.SurfaceSearch
	}
	hm := p.managerForSurface(surface)
	customCmd := desktop.CustomShortcutCommandForSurface(surface)
	if err := binding.Validate(); err != nil {
		st := hm.SetError(err.Error())
		st.Trigger = binding.Trigger
		st.CustomCommand = customCmd
		return st, err
	}

	_ = p.UnregisterSurfaceHotkey(ctx, surface)

	session := detectSessionType()
	if session == model.SessionHeadless {
		st := hm.SetUnavailable("no graphical session detected; bind a custom shortcut to: " + customCmd)
		st.Trigger = binding.Trigger
		st.CustomCommand = customCmd
		return st, nil
	}

	// XWayland cannot provide global events outside its own X server.
	if binding.Trigger == model.HotkeyTriggerDoubleTap || binding.Trigger == model.HotkeyTriggerLongPress {
		if session == model.SessionX11 {
			fn := onActivate
			if p.opts.UseMyGoRuntime && fn != nil {
				fn = func() { mygo.App.WhenReady(onActivate) }
			}
			if err := p.bindGesture(surface, &binding, fn); err != nil {
				st := hm.SetUnavailable(err.Error() + "; " + customCmd)
				st.Trigger = binding.Trigger
				return st, nil
			}
			hm.BeginRegistering(binding.DisplayString(), false)
			hm.SetActive(binding.DisplayString())
			return p.SurfaceHotkeyStatus(surface), nil
		}
		reason := fmt.Sprintf("global %s modifier hooks are restricted on Linux %s; select a Combo shortcut or bind a desktop shortcut to: %s",
			binding.DisplayString(), session, customCmd)
		st := hm.SetUnavailable(reason)
		st.Trigger = binding.Trigger
		st.Requested = binding.DisplayString()
		st.CustomCommand = customCmd
		st.GestureSupported = false
		return st, nil
	}

	// Combo shortcut path (X11 direct or Wayland GlobalShortcuts portal).
	if session == model.SessionWayland && !probeGlobalShortcutsPortal() {
		st := hm.SetUnavailable("GlobalShortcuts portal unavailable in this Wayland session; bind a custom desktop shortcut to: " + customCmd)
		st.Trigger = binding.Trigger
		st.CustomCommand = customCmd
		return st, nil
	}
	if !p.opts.UseMyGoRuntime {
		st := hm.SetUnavailable("global hotkey requires active MyGo desktop runtime")
		st.Trigger = binding.Trigger
		st.CustomCommand = customCmd
		return st, nil
	}

	isWayland := session == model.SessionWayland
	hm.BeginRegistering(binding.Combo, isWayland)

	opts := mygo.GlobalShortcutOptions{
		ID:          hotkeyShortcutID + "-" + string(surface),
		Description: hotkeyDescription + " (" + string(surface) + ")",
	}
	if isWayland {
		opts.OnKeys = func(boundKeys string) {
			hm.HandleWaylandPortalKeys(boundKeys)
		}
	}

	err := mygo.GlobalShortcut.RegisterWith(binding.Combo, opts, func() {
		if onActivate != nil {
			onActivate()
		}
	})
	if err != nil {
		state := desktop.ClassifyRegistrationError(err)
		var st desktop.HotkeyStatus
		switch state {
		case model.HotkeyConflict:
			st = hm.SetConflict(binding.Combo, err.Error())
		case model.HotkeyUnavailable:
			st = hm.SetUnavailable(err.Error())
		default:
			st = hm.SetError(err.Error())
		}
		st.Trigger = binding.Trigger
		st.CustomCommand = customCmd
		return st, err
	}

	p.mu.Lock()
	p.surfaceComboAccs[surface] = binding.Combo
	if surface == model.SurfaceSearch {
		p.activeHotkeyAcc = binding.Combo
		p.registeredWithMG = true
	}
	p.mu.Unlock()

	if isWayland {
		st := hm.Status()
		st.Trigger = binding.Trigger
		st.CustomCommand = customCmd
		return st, nil
	}
	st := hm.SetActive(binding.Combo)
	st.Trigger = binding.Trigger
	st.CustomCommand = customCmd
	return st, nil
}

// UnregisterSurfaceHotkey releases the shortcut for surface on Linux.
func (p *Port) UnregisterSurfaceHotkey(_ context.Context, surface model.SurfaceMode) error {
	if !surface.IsHotkeyTarget() {
		surface = model.SurfaceSearch
	}
	if err := p.bindGesture(surface, nil, nil); err != nil {
		return err
	}
	p.mu.Lock()
	prev := p.surfaceComboAccs[surface]
	delete(p.surfaceComboAccs, surface)
	if surface == model.SurfaceSearch && prev != "" {
		p.activeHotkeyAcc = ""
		p.registeredWithMG = false
	}
	p.mu.Unlock()

	if prev != "" && p.opts.UseMyGoRuntime {
		mygo.GlobalShortcut.Unregister(prev)
	}
	p.managerForSurface(surface).SetUnbound("global shortcut unregistered")
	return nil
}

// SurfaceHotkeyStatus returns the current hotkey status for Search or Launchpad.
func (p *Port) SurfaceHotkeyStatus(surface model.SurfaceMode) desktop.HotkeyStatus {
	st := p.managerForSurface(surface).Status()
	p.mu.Lock()
	if p.gestures != nil {
		if b, ok := p.gestures.bindings[surface]; ok {
			st.Trigger = b.Trigger
			st.GestureSupported = true
		}
	}
	p.mu.Unlock()
	st.CustomCommand = desktop.CustomShortcutCommandForSurface(surface)
	return st
}

// CustomShortcutCommand returns "deziromenu --search".
func (p *Port) CustomShortcutCommand() string {
	return p.opts.CustomShortcutCommand
}

// CustomShortcutCommandFor returns "deziromenu --search" or "deziromenu --launchpad".
func (p *Port) CustomShortcutCommandFor(surface model.SurfaceMode) string {
	return desktop.CustomShortcutCommandForSurface(surface)
}

// StartHotkeyCapture marks capture state on Linux (global raw hooks are compositor-restricted; UI in-window
// keydown capture completes via ActionCompleteHotkeyCapture cleanly).
func (p *Port) StartHotkeyCapture(_ model.HotkeyTrigger, _ int, _ func(model.HotkeyBinding), _ func()) error {
	return nil
}

// StopHotkeyCapture ends any active capture session on Linux.
func (p *Port) StopHotkeyCapture() {}

// PickFile opens a native Linux file dialog using zenity or kdialog when available (v0.1.2).
func (p *Port) PickFile(title string, _ []string) (string, error) {
	if zenity, err := exec.LookPath("zenity"); err == nil {
		out, err := exec.Command(zenity, "--file-selection", "--title="+title).Output()
		if err != nil {
			return "", nil
		}
		return strings.TrimSpace(string(out)), nil
	}
	if kdialog, err := exec.LookPath("kdialog"); err == nil {
		out, err := exec.Command(kdialog, "--getopenfilename", ".", "--title", title).Output()
		if err != nil {
			return "", nil
		}
		return strings.TrimSpace(string(out)), nil
	}
	return "", model.NewError(model.ErrActionUnsupported, "no native file dialog helper found (install zenity or kdialog)")
}

// SaveFile opens a native Linux save-file dialog using zenity or kdialog when available (v0.1.2).
func (p *Port) SaveFile(title, defaultName string) (string, error) {
	if zenity, err := exec.LookPath("zenity"); err == nil {
		args := []string{"--file-selection", "--save", "--confirm-overwrite", "--title=" + title}
		if defaultName != "" {
			args = append(args, "--filename="+defaultName)
		}
		out, err := exec.Command(zenity, args...).Output()
		if err != nil {
			return "", nil
		}
		return strings.TrimSpace(string(out)), nil
	}
	if kdialog, err := exec.LookPath("kdialog"); err == nil {
		start := defaultName
		if start == "" {
			start = "."
		}
		out, err := exec.Command(kdialog, "--getsavefilename", start, "--title", title).Output()
		if err != nil {
			return "", nil
		}
		return strings.TrimSpace(string(out)), nil
	}
	return "", model.NewError(model.ErrActionUnsupported, "no native save dialog helper found (install zenity or kdialog)")
}

// LaunchNTFSHelperElevated is Windows-only and returns ErrActionUnsupported on Linux.
func (p *Port) LaunchNTFSHelperElevated(_ string) error {
	return model.NewError(model.ErrActionUnsupported, "NTFS privileged helper is only available on Windows")
}

var trimNative = sync.OnceValue(func() func(uintptr) int32 {
	var trim func(uintptr) int32
	if addr, err := purego.Dlsym(purego.RTLD_DEFAULT, "malloc_trim"); err == nil && addr != 0 {
		purego.RegisterFunc(&trim, addr)
	}
	return trim
})

func (p *Port) TrimWorkingSet() error {
	debug.FreeOSMemory()
	// GTK, fonts and decoders also allocate through libc. glibc can
	// return free arenas without destroying the hotkey/window owner.
	if trim := trimNative(); trim != nil {
		trim(0)
	}
	return nil
}

// Close releases Linux DesktopPort resources cleanly.
func (p *Port) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gestures.close()
	p.gestures = nil
	p.gestureActions = nil
	return nil
}

func (p *Port) managerForSurface(surface model.SurfaceMode) *desktop.HotkeyManager {
	if hm, ok := p.surfaceHotkeys[surface]; ok {
		return hm
	}
	return p.hotkeys
}

// AutostartEnabled checks the single XDG autostart desktop entry (Spec §17.2).
func (p *Port) AutostartEnabled(_ context.Context) (bool, error) {
	path, err := autostartDesktopPath()
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if strings.Contains(string(data), "Hidden=true") || strings.Contains(string(data), "X-GNOME-Autostart-enabled=false") {
		return false, nil
	}
	return true, nil
}

// SetAutostart manages the single XDG autostart file under $XDG_CONFIG_HOME/autostart/io.deziro.DeziroMenu.desktop (Spec §17.2).
func (p *Port) SetAutostart(_ context.Context, enabled bool) error {
	path, err := autostartDesktopPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	exe := p.opts.ExecutablePath
	if exe == "" {
		exe, err = os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable path: %w", err)
		}
	}
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=%s
Comment=Fast cross-platform launcher and local search
Exec="%s" --background
Terminal=false
StartupNotify=false
X-GNOME-Autostart-enabled=true
`, model.AppName, strings.ReplaceAll(exe, `"`, `\"`))
	return os.WriteFile(path, []byte(content), 0o600)
}

// DefaultSearchRoots returns accessible standard user folders on Linux for onboarding (Spec §3.2).
func (p *Port) DefaultSearchRoots(ctx context.Context) []desktop.SuggestedRoot {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil
	}
	dirs := personalDirs(home)
	seen := map[string]bool{}
	var out []desktop.SuggestedRoot
	for _, c := range []struct {
		label       string
		recommended bool
	}{{"Documents", true}, {"Desktop", true}, {"Downloads", true}, {"Pictures", false}} {
		if ctx.Err() != nil {
			break
		}
		full := dirs[c.label]
		if full == "" || seen[full] {
			continue
		}
		seen[full] = true
		if info, err := os.Stat(full); err == nil && info.IsDir() {
			out = append(out, desktop.SuggestedRoot{Label: c.label, NativePath: full, Recommended: c.recommended})
		}
	}
	return out
}

// SystemTheme returns "dark" or "light" based on common GTK/desktop settings.
func (p *Port) SystemTheme(_ context.Context) string {
	if gtkTheme := strings.ToLower(os.Getenv("GTK_THEME")); strings.Contains(gtkTheme, "dark") {
		return "dark"
	}
	return "light"
}

// DispatchMain schedules fn on the UI main thread if a dispatcher was configured.
func (p *Port) DispatchMain(fn func()) {
	if fn == nil {
		return
	}
	if p.opts.DispatchMain != nil {
		p.opts.DispatchMain(fn)
		return
	}
	fn()
}

// ListSystemFonts enumerates installed Linux UI font families via fc-list or font directory scan
// with curated Linux UI fallbacks, deduplicated and prioritized for crisp CJK/UI rendering (v0.1.4).
func (p *Port) ListSystemFonts() []string {
	seen := make(map[string]string)
	addFont := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || strings.HasPrefix(name, ".") {
			return
		}
		low := strings.ToLower(name)
		if _, exists := seen[low]; !exists {
			seen[low] = name
		}
	}

	// Fast Fontconfig lookup when fc-list is available.
	if fcList, err := exec.LookPath("fc-list"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		out, cmdErr := exec.CommandContext(ctx, fcList, ":", "family").Output()
		cancel()
		if cmdErr == nil {
			for _, line := range strings.Split(string(out), "\n") {
				for _, fam := range strings.Split(line, ",") {
					addFont(fam)
				}
			}
		}
	}

	// Fallback: bounded scan of standard Linux font directories.
	if len(seen) == 0 {
		fontDirs := []string{"/usr/share/fonts", "/usr/local/share/fonts"}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			fontDirs = append(fontDirs, filepath.Join(home, ".local", "share", "fonts"))
		}
		scanned := 0
		for _, dir := range fontDirs {
			_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				if scanned >= 400 {
					return filepath.SkipAll
				}
				ext := strings.ToLower(filepath.Ext(d.Name()))
				if ext != ".ttf" && ext != ".otf" && ext != ".ttc" {
					return nil
				}
				scanned++
				base := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
				if idx := strings.IndexByte(base, '-'); idx > 0 {
					base = base[:idx]
				}
				addFont(strings.ReplaceAll(base, "_", " "))
				return nil
			})
		}
	}

	if len(seen) == 0 {
		for _, fallback := range []string{"Noto Sans CJK SC", "Noto Sans", "Ubuntu", "Cantarell", "DejaVu Sans", "Liberation Sans", "Inter"} {
			addFont(fallback)
		}
	}

	preferred := []string{
		"Noto Sans CJK SC",
		"Noto Sans SC",
		"Source Han Sans SC",
		"Sarasa UI SC",
		"Sarasa Gothic SC",
		"HarmonyOS Sans SC",
		"Ubuntu",
		"Cantarell",
		"Inter",
		"Noto Sans",
		"DejaVu Sans",
		"Liberation Sans",
		"JetBrains Mono",
	}
	priorityRank := make(map[string]int, len(preferred))
	for i, name := range preferred {
		priorityRank[strings.ToLower(name)] = i + 1
	}

	out := make([]string, 0, len(seen))
	for _, fam := range seen {
		out = append(out, fam)
	}
	sort.Slice(out, func(i, j int) bool {
		li := strings.ToLower(out[i])
		lj := strings.ToLower(out[j])
		ri := priorityRank[li]
		rj := priorityRank[lj]
		if ri != 0 && rj != 0 {
			return ri < rj
		}
		if ri != 0 {
			return true
		}
		if rj != 0 {
			return false
		}
		return li < lj
	})
	return out
}

// TaskbarBounds returns a sensible bottom-edge taskbar fallback on Linux desktops (v0.1.4).
func (p *Port) TaskbarBounds() desktop.TaskbarInfo {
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

// BringWindowToFront is a no-op on Linux where compositor activation tokens govern focus (v0.1.6).
func (p *Port) BringWindowToFront(_ uintptr, _ bool) {}

func resolveNativeString(nativePath string, nativeBytes []byte) string {
	if len(nativeBytes) > 0 {
		return string(nativeBytes)
	}
	return nativePath
}

func detectSessionType() model.SessionType {
	st := strings.ToLower(strings.TrimSpace(os.Getenv("XDG_SESSION_TYPE")))
	switch st {
	case "wayland":
		return model.SessionWayland
	case "x11":
		return model.SessionX11
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return model.SessionWayland
	}
	if os.Getenv("DISPLAY") != "" {
		return model.SessionX11
	}
	return model.SessionHeadless
}

func isGNOMEDesktop(desktopEnv string) bool {
	return strings.Contains(strings.ToUpper(desktopEnv), "GNOME")
}

func probeSharedLibrary(libName string) bool {
	searchDirs := []string{
		"/usr/lib/x86_64-linux-gnu",
		"/usr/lib64",
		"/usr/lib",
		"/lib/x86_64-linux-gnu",
		"/lib64",
		"/usr/local/lib",
	}
	if ldPath := os.Getenv("LD_LIBRARY_PATH"); ldPath != "" {
		searchDirs = append(strings.Split(ldPath, ":"), searchDirs...)
	}
	for _, dir := range searchDirs {
		if dir == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, libName)); err == nil {
			return true
		}
	}
	return false
}

func probeGlobalShortcutsPortal() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir == "" {
			return false
		} else if _, err := os.Stat(filepath.Join(runtimeDir, "bus")); err != nil {
			return false
		}
	}
	// Check whether xdg-desktop-portal service is installed on the host.
	portalDirs := []string{
		"/usr/share/dbus-1/services",
		"/usr/local/share/dbus-1/services",
	}
	for _, dir := range portalDirs {
		if _, err := os.Stat(filepath.Join(dir, "org.freedesktop.portal.Desktop.service")); err == nil {
			return true
		}
	}
	return false
}

func probeTrayAvailable(session model.SessionType) bool {
	if session == model.SessionHeadless {
		return false
	}
	if session == model.SessionX11 {
		return true
	}
	// On Wayland, KDE and Cinnamon expose StatusNotifierWatcher; vanilla GNOME often lacks tray host.
	de := strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP"))
	if strings.Contains(de, "KDE") || strings.Contains(de, "CINNAMON") || strings.Contains(de, "XFCE") {
		return true
	}
	return false
}

func probeFileManager1() bool {
	_, err := exec.LookPath("dbus-send")
	return err == nil
}

func detectGTK4Version() string {
	// Best-effort pkg-config probe when present; non-fatal if absent.
	if pkgConfig, err := exec.LookPath("pkg-config"); err == nil {
		out, err := exec.Command(pkgConfig, "--modversion", "gtk4").Output()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
	}
	return ""
}

func detectLocale() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func xdgApplicationDirs() []string {
	var dirs []string
	seen := make(map[string]bool)
	add := func(d string) {
		d = filepath.Clean(d)
		if seen[d] {
			return
		}
		if filepath.IsAbs(d) {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}

	if xdgDataHome := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdgDataHome != "" {
		add(filepath.Join(xdgDataHome, "applications"))
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".local", "share", "applications"))
	}

	xdgDataDirs := strings.TrimSpace(os.Getenv("XDG_DATA_DIRS"))
	if xdgDataDirs == "" {
		xdgDataDirs = "/usr/local/share:/usr/share"
	}
	for _, base := range strings.Split(xdgDataDirs, ":") {
		if strings.TrimSpace(base) != "" {
			add(filepath.Join(base, "applications"))
		}
	}
	return dirs
}

func autostartDesktopPath() (string, error) {
	cfgHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfgHome == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("cannot resolve home directory for autostart")
		}
		cfgHome = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgHome, "autostart", model.AppID+".desktop"), nil
}

func (p *Port) FileTransferCapabilities() desktop.FileTransferCapabilities {
	return desktop.FileTransferCapabilities{Clipboard: p.opts.UseMyGoRuntime, Drag: p.opts.UseMyGoRuntime}
}
func (p *Port) CopyFiles(ctx context.Context, paths []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !p.opts.UseMyGoRuntime || len(paths) == 0 || len(paths) > 200 {
		return fmt.Errorf("native transfer unavailable")
	}
	return mygo.Clipboard.WriteFiles(paths...)
}
