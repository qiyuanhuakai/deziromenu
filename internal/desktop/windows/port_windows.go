//go:build windows

package windows

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/seekfs"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath        = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName      = model.AppName
	personalizeKey    = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	dwmKey            = `Software\Microsoft\Windows\DWM`
	lxssKeyPath       = `Software\Microsoft\Windows\CurrentVersion\Lxss`
	fontsKeyPath      = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`
	createNewConsole  = 0x00000010
	hotkeyShortcutID  = "toggle-launcher"
	hotkeyDescription = "Toggle DeziroMenu launcher"
)

var (
	user32                    = windows.NewLazySystemDLL("user32.dll")
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	shell32                   = windows.NewLazySystemDLL("shell32.dll")
	comdlg32                  = windows.NewLazySystemDLL("comdlg32.dll")
	psapi                     = windows.NewLazySystemDLL("psapi.dll")
	procOpenClipboard         = user32.NewProc("OpenClipboard")
	procCloseClipboard        = user32.NewProc("CloseClipboard")
	procEmptyClipboard        = user32.NewProc("EmptyClipboard")
	procSetClipboardData      = user32.NewProc("SetClipboardData")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procGetSystemMetrics      = user32.NewProc("GetSystemMetrics")
	procGetDpiForSystem       = user32.NewProc("GetDpiForSystem")
	procSHAppBarMessage       = shell32.NewProc("SHAppBarMessage")
	procGlobalAlloc           = kernel32.NewProc("GlobalAlloc")
	procGlobalLock            = kernel32.NewProc("GlobalLock")
	procGlobalUnlock          = kernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory         = kernel32.NewProc("RtlMoveMemory")
	procSetWorkingSet         = kernel32.NewProc("SetProcessWorkingSetSize")
	procEmptyWorkingSet       = psapi.NewProc("EmptyWorkingSet")
	procGetOpenFileNameW      = comdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW      = comdlg32.NewProc("GetSaveFileNameW")
)

// Port implements desktop.DesktopPort on Windows 11 x64/arm64 (Spec §2, §4, §8, §9, §17.2, v0.1.0 gestures).
type Port struct {
	opts      desktop.PortOptions
	iconCache *desktop.IconCache
	hotkeys   *desktop.HotkeyManager

	mu                sync.Mutex
	activeHotkeyAcc   string
	registeredWithMG  bool
	surfaceHotkeys    map[model.SurfaceMode]*desktop.HotkeyManager
	surfaceComboAccs  map[model.SurfaceMode]string
	gestureRecognizer *desktop.GestureRecognizer
	keyboardHook      *keyboardHook
	panelHeap         hiddenHeap
}

// NewPort creates a Windows DesktopPort implementation.
func NewPort(opts desktop.PortOptions) *Port {
	if opts.CustomShortcutCommand == "" {
		opts.CustomShortcutCommand = desktop.DefaultCustomShortcutCommand
	}
	searchHM := desktop.NewHotkeyManager(opts.CustomShortcutCommand)
	launchpadHM := desktop.NewHotkeyManager(desktop.DefaultCustomLaunchpadShortcutCommand)
	rec := desktop.NewGestureRecognizer(nil, true)
	return &Port{
		opts:      opts,
		iconCache: desktop.NewIconCache(opts.IconCacheMaxBytes),
		hotkeys:   searchHM,
		surfaceHotkeys: map[model.SurfaceMode]*desktop.HotkeyManager{
			model.SurfaceSearch:        searchHM,
			model.SurfaceLaunchpad:     launchpadHM,
			model.FloatingSearchHotkey: desktop.NewHotkeyManager(desktop.DefaultCustomFloatingShortcutCommand),
		},
		surfaceComboAccs:  make(map[model.SurfaceMode]string),
		gestureRecognizer: rec,
		keyboardHook:      newKeyboardHook(rec),
	}
}

// Capabilities probes live Windows desktop capabilities (never relies on permanent startup cache, Spec §17.3).
func (p *Port) Capabilities(_ context.Context) model.DesktopCapabilities {
	hk := p.hotkeys.Status()
	return model.DesktopCapabilities{
		SessionType:                    model.SessionWindows,
		DesktopEnv:                     "Windows",
		WindowMode:                     model.WindowModePanel,
		LayerShellAvailable:            false,
		GlobalShortcutsPortalAvailable: false,
		TrayAvailable:                  true,
		BlurAvailable:                  detectTransparencyEnabled(),
		ClickOutsideHideSupported:      true,
		FileRevealSupported:            true,
		TerminalLauncherAvailable:      true,
		HotkeyState:                    hk.State,
		HotkeyBinding:                  hk.Bound,
		HotkeyReason:                   hk.Reason,
	}
}

// DiscoverApps enumerates installed Windows applications via MyGo Shell.InstalledApps (AppsFolder)
// with a Start Menu .lnk fallback scan (Spec APP-001).
func (p *Port) DiscoverApps(ctx context.Context) ([]model.AppEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var entries []model.AppEntry
	seenID := make(map[string]struct{})
	seenName := make(map[string]struct{})
	wslDistros := enumerateWSLDistros()

	// Pre-index Start Menu .lnk hints by normalized app name so Shell.InstalledApps() entries
	// (which only provide AUMID + Name) can still be accurately classified as WSL vs Windows (v0.1.3).
	startMenuHints := make(map[string]struct {
		lnkPath string
		hint    string
	})
	for _, root := range startMenuDirs() {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d == nil || d.IsDir() || !strings.EqualFold(filepath.Ext(d.Name()), ".lnk") {
				return nil
			}
			base := strings.TrimSpace(strings.TrimSuffix(d.Name(), filepath.Ext(d.Name())))
			if base == "" {
				return nil
			}
			low := strings.ToLower(base)
			if _, ok := startMenuHints[low]; !ok {
				startMenuHints[low] = struct {
					lnkPath string
					hint    string
				}{lnkPath: path, hint: sniffLnkTargetHint(path)}
			}
			return nil
		})
	}

	if p.opts.UseMyGoRuntime {
		if apps, err := mygo.Shell.InstalledApps(); err == nil {
			for _, app := range apps {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				id := strings.TrimSpace(app.ID)
				name := strings.TrimSpace(app.Name)
				if id == "" || name == "" {
					continue
				}
				normID := strings.ToLower(id)
				if _, dup := seenID[normID]; dup {
					continue
				}
				seenID[normID] = struct{}{}
				seenName[strings.ToLower(name)] = struct{}{}

				entryPath := strings.TrimSpace(app.Path)
				if entryPath == "" {
					entryPath = `shell:AppsFolder\` + id
				}
				lnkHint := ""
				lnkPath := entryPath
				if sm, ok := startMenuHints[strings.ToLower(name)]; ok {
					lnkHint = sm.hint
					if strings.HasPrefix(strings.ToLower(lnkPath), "shell:") {
						lnkPath = sm.lnkPath
					}
				}
				origin := ClassifyWindowsAppOriginWithDistros(name, id, lnkPath, lnkHint, wslDistros)
				sysCats := []string{"Windows"}
				if origin == model.AppOriginWSL {
					sysCats = []string{"WSL"}
				}
				entries = append(entries, model.AppEntry{
					AppID:            "win:" + id,
					SourceKind:       model.AppSourceSystem,
					Origin:           origin,
					PlatformID:       id,
					DisplayName:      name,
					SystemCategories: sysCats,
					LaunchTarget: model.LaunchTarget{
						Kind: model.LaunchTargetSystemApp,
						SystemApp: &model.SystemAppRef{
							PlatformID:   id,
							SupportsArgs: false,
							SupportsCWD:  false,
						},
					},
					IconRef:   entryPath,
					EntryPath: entryPath,
					Available: true,
				})
			}
		}
	}

	// Start Menu .lnk fallback for desktop entries not exposed by AppsFolder or when running headlessly.
	for _, root := range startMenuDirs() {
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
			if d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".lnk") {
				return nil
			}
			base := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
			base = strings.TrimSpace(base)
			if base == "" {
				return nil
			}
			lowerName := strings.ToLower(base)
			if strings.Contains(lowerName, "uninstall") || strings.Contains(lowerName, "卸载") {
				return nil
			}
			if _, exists := seenName[lowerName]; exists {
				return nil
			}
			seenName[lowerName] = struct{}{}

			rel, _ := filepath.Rel(root, path)
			appID := "winlnk:" + strings.ToLower(filepath.ToSlash(rel))
			if _, dup := seenID[appID]; dup {
				return nil
			}
			seenID[appID] = struct{}{}

			origin := ClassifyWindowsAppOriginWithDistros(base, appID, path, sniffLnkTargetHint(path), wslDistros)
			sysCats := []string{"Windows"}
			if origin == model.AppOriginWSL {
				sysCats = []string{"WSL"}
			}
			entries = append(entries, model.AppEntry{
				AppID:            appID,
				SourceKind:       model.AppSourceSystem,
				Origin:           origin,
				PlatformID:       path,
				DisplayName:      base,
				SystemCategories: sysCats,
				LaunchTarget: model.LaunchTarget{
					Kind: model.LaunchTargetShortcut,
					Shortcut: &model.ShortcutRef{
						Path:     path,
						NativeID: appID,
					},
				},
				IconRef:   path,
				EntryPath: path,
				Available: true,
			})
			return nil
		})
	}

	return entries, nil
}

// ValidateAppTarget re-verifies that an application target is still present before launch (Spec ACT-001).
func (p *Port) ValidateAppTarget(_ context.Context, entry model.AppEntry) (bool, string) {
	if err := entry.LaunchTarget.Validate(); err != nil {
		return false, err.Error()
	}
	switch entry.LaunchTarget.Kind {
	case model.LaunchTargetSystemApp:
		// AppsFolder entries are resolved by AUMID via Shell; non-empty platform_id is required.
		if strings.TrimSpace(entry.LaunchTarget.SystemApp.PlatformID) == "" {
			return false, "missing Windows AppUserModelID"
		}
		if entry.EntryPath != "" && !strings.HasPrefix(strings.ToLower(entry.EntryPath), "shell:") {
			if _, err := os.Stat(entry.EntryPath); err != nil {
				return false, fmt.Sprintf("application entry not found: %v", err)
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
				return false, fmt.Sprintf("shortcut not found: %v", err)
			}
		}
		return true, ""
	default:
		return false, fmt.Sprintf("unsupported launch target kind %q", entry.LaunchTarget.Kind)
	}
}

// ValidateFilePath re-verifies a native file or folder exists and is accessible (Spec AC-ACT-03).
func (p *Port) ValidateFilePath(_ context.Context, nativePath string, _ []byte) (bool, string) {
	if strings.TrimSpace(nativePath) == "" {
		return false, "empty file path"
	}
	if _, err := os.Stat(nativePath); err != nil {
		if os.IsPermission(err) {
			return false, "permission denied accessing target path"
		}
		return false, fmt.Sprintf("target no longer exists: %v", err)
	}
	return true, ""
}

// LaunchApp launches a system app, structured-argv executable (ZERO shell interpolation), or shortcut (Spec APP-002/005).
func (p *Port) LaunchApp(ctx context.Context, entry model.AppEntry) error {
	if ok, reason := p.ValidateAppTarget(ctx, entry); !ok {
		return model.NewError(model.ErrTargetMissing, reason)
	}

	switch entry.LaunchTarget.Kind {
	case model.LaunchTargetSystemApp:
		ref := entry.LaunchTarget.SystemApp
		appPath := entry.EntryPath
		if appPath == "" {
			appPath = `shell:AppsFolder\` + ref.PlatformID
		}
		if p.opts.UseMyGoRuntime {
			err := mygo.Shell.LaunchApp(mygo.InstalledApp{
				Name: entry.DisplayName,
				ID:   ref.PlatformID,
				Path: appPath,
			})
			if err != nil {
				return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("launch system app %q: %v", entry.DisplayName, err))
			}
			return nil
		}
		// Headless fallback: explorer.exe shell:AppsFolder\<AUMID> without shell command parsing or console flash.
		cmd := exec.Command("explorer.exe", `shell:AppsFolder\`+ref.PlatformID)
		configureLaunchCmd(cmd, false)
		if err := cmd.Start(); err != nil {
			return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("launch system app %q: %v", entry.DisplayName, err))
		}
		return nil

	case model.LaunchTargetExecutable:
		ref := entry.LaunchTarget.Executable
		// Structured argv only — NEVER pass user args through cmd.exe /c or PowerShell!
		cmd := exec.Command(ref.Path, ref.Args...)
		if ref.CWD != "" {
			cmd.Dir = ref.CWD
		}
		configureLaunchCmd(cmd, ref.RequiresTerminal)
		if err := cmd.Start(); err != nil {
			return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("launch executable %q: %v", ref.Path, err))
		}
		return nil

	case model.LaunchTargetShortcut:
		ref := entry.LaunchTarget.Shortcut
		if p.opts.UseMyGoRuntime {
			if err := mygo.Shell.OpenPath(ref.Path); err != nil {
				return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("open shortcut %q: %v", ref.Path, err))
			}
			return nil
		}
		if err := shellExecuteOpen(ref.Path); err != nil {
			return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("open shortcut %q: %v", ref.Path, err))
		}
		return nil

	default:
		return model.NewError(model.ErrActionUnsupported, fmt.Sprintf("unsupported target kind %q", entry.LaunchTarget.Kind))
	}
}

// OpenPath opens a file or folder with the default Windows handler (no shell interpolation, Spec ACT-001).
func (p *Port) OpenPath(ctx context.Context, nativePath string, nativeBytes []byte) error {
	if ok, reason := p.ValidateFilePath(ctx, nativePath, nativeBytes); !ok {
		return model.NewError(model.ErrTargetMissing, reason)
	}
	if p.opts.UseMyGoRuntime {
		if err := mygo.Shell.OpenPath(nativePath); err != nil {
			return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("open path: %v", err))
		}
		return nil
	}
	if err := shellExecuteOpen(nativePath); err != nil {
		return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("open path: %v", err))
	}
	return nil
}

// RevealPath selects the file/folder in Windows Explorer (Spec ACT-001).
func (p *Port) RevealPath(ctx context.Context, nativePath string, nativeBytes []byte) (desktop.RevealResult, error) {
	if ok, reason := p.ValidateFilePath(ctx, nativePath, nativeBytes); !ok {
		return desktop.RevealResult{}, model.NewError(model.ErrTargetMissing, reason)
	}
	if p.opts.UseMyGoRuntime {
		mygo.Shell.ShowItemInFolder(nativePath)
		return desktop.RevealResult{SelectedInManager: true}, nil
	}
	// Pass /select,<path> directly to explorer.exe via CreateProcess without shell parsing or console flash.
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       fmt.Sprintf(`explorer.exe /select,"%s"`, strings.ReplaceAll(nativePath, `"`, "")),
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		// Fallback to opening parent directory.
		parent := filepath.Dir(nativePath)
		if openErr := shellExecuteOpen(parent); openErr != nil {
			return desktop.RevealResult{}, model.NewError(model.ErrLaunchFailed, fmt.Sprintf("reveal path: %v", err))
		}
		return desktop.RevealResult{
			OpenedParentOnly: true,
			Note:             "opened parent folder because item selection failed",
		}, nil
	}
	return desktop.RevealResult{SelectedInManager: true}, nil
}

// CopyText writes UTF-8 text to the Windows clipboard (Spec ACT-002).
func (p *Port) CopyText(_ context.Context, text string) error {
	if p.opts.UseMyGoRuntime {
		mygo.Clipboard.WriteText(text)
		return nil
	}
	return writeWindowsClipboardUTF16(text)
}

// GetIcon returns cached or freshly fetched icon PNG bytes bounded by the 16 MiB LRU cache (Spec §9.3, §15.2).
func (p *Port) GetIcon(ctx context.Context, req desktop.IconRequest) (desktop.IconData, error) {
	if err := ctx.Err(); err != nil {
		return desktop.IconData{}, err
	}
	key := desktop.CacheKey(req)
	if cached, ok := p.iconCache.Get(key); ok {
		return cached, nil
	}
	if !p.opts.UseMyGoRuntime {
		return desktop.IconData{}, model.NewError(model.ErrActionUnsupported, "icon lookup requires desktop shell runtime")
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

// ReleaseHiddenCaches trims half the icon cache when the launcher hides (Spec §9.3, §15.2).
func (p *Port) ReleaseHiddenCaches() {
	stats := p.iconCache.Stats()
	p.iconCache.ShrinkTo(stats.MaxBytes / 2)
}

// PurgeHiddenIcons releases decoded launcher assets without tearing down
// the window, tray, global shortcuts or application catalog.
func (p *Port) PurgeHiddenIcons() { p.iconCache.ShrinkTo(0) }

// RegisterHotkey registers a global hotkey on Windows and updates the 6-state HotkeyManager (Spec §2.3, AC-UX-06).
func (p *Port) RegisterHotkey(_ context.Context, accelerator string, onActivate func()) (desktop.HotkeyStatus, error) {
	acc := strings.TrimSpace(accelerator)
	if acc == "" {
		_ = p.UnregisterHotkey(context.Background())
		return p.hotkeys.SetUnbound("global shortcut disabled by user"), nil
	}

	p.mu.Lock()
	prevAcc := p.activeHotkeyAcc
	wasRegistered := p.registeredWithMG
	p.mu.Unlock()

	if wasRegistered && prevAcc != "" && p.opts.UseMyGoRuntime {
		mygo.GlobalShortcut.Unregister(prevAcc)
	}

	p.hotkeys.BeginRegistering(acc, false)

	if !p.opts.UseMyGoRuntime {
		st := p.hotkeys.SetUnavailable("global hotkey requires active MyGo desktop runtime")
		return st, nil
	}

	err := mygo.GlobalShortcut.RegisterWith(acc, mygo.GlobalShortcutOptions{
		ID:          hotkeyShortcutID,
		Description: hotkeyDescription,
	}, func() {
		// AC-UX-06: invoke caller synchronously inside native activation callback!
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

	return p.hotkeys.SetActive(acc), nil
}

// UnregisterHotkey releases the active Windows global shortcut.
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

// HotkeyStatus returns the current hotkey state for Search.
func (p *Port) HotkeyStatus() desktop.HotkeyStatus {
	return p.SurfaceHotkeyStatus(model.SurfaceSearch)
}

// RegisterSurfaceHotkey registers a Combo, Double-Tap, or Long-Press global hotkey on Windows (v0.1.0).
// Gesture bindings (Double-Tap / Long-Press) run via a non-blocking WH_KEYBOARD_LL message-loop hook;
// Combo bindings run via MyGo GlobalShortcut.
func (p *Port) RegisterSurfaceHotkey(ctx context.Context, surface model.SurfaceMode, binding model.HotkeyBinding, onActivate func()) (desktop.HotkeyStatus, error) {
	if !surface.IsHotkeyTarget() {
		surface = model.SurfaceSearch
	}
	hm := p.managerForSurface(surface)
	if err := binding.Validate(); err != nil {
		st := hm.SetError(err.Error())
		st.Trigger = binding.Trigger
		st.GestureSupported = true
		return st, err
	}

	// Clean up previous registration for this surface first.
	_ = p.UnregisterSurfaceHotkey(ctx, surface)

	hm.BeginRegistering(binding.DisplayString(), false)

	switch binding.Trigger {
	case model.HotkeyTriggerCombo:
		if !p.opts.UseMyGoRuntime {
			st := hm.SetUnavailable("combo hotkey requires active MyGo desktop runtime")
			st.Trigger = binding.Trigger
			st.GestureSupported = true
			return st, nil
		}
		scID := hotkeyShortcutID + "-" + string(surface)
		err := mygo.GlobalShortcut.RegisterWith(binding.Combo, mygo.GlobalShortcutOptions{
			ID:          scID,
			Description: hotkeyDescription + " (" + string(surface) + ")",
		}, func() {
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
			st.GestureSupported = true
			return st, err
		}
		p.mu.Lock()
		p.surfaceComboAccs[surface] = binding.Combo
		if surface == model.SurfaceSearch {
			p.activeHotkeyAcc = binding.Combo
			p.registeredWithMG = true
		}
		p.mu.Unlock()
		st := hm.SetActive(binding.Combo)
		st.Trigger = binding.Trigger
		st.GestureSupported = true
		return st, nil

	case model.HotkeyTriggerDoubleTap, model.HotkeyTriggerLongPress:
		// Dispatch activation asynchronously so WH_KEYBOARD_LL returns in microseconds!
		wrappedActivate := func() {
			if onActivate != nil {
				go p.DispatchMain(onActivate)
			}
		}
		p.gestureRecognizer.SetSlot(string(surface), binding, wrappedActivate)
		if p.opts.UseMyGoRuntime {
			if err := p.keyboardHook.Start(); err != nil {
				p.gestureRecognizer.RemoveSlot(string(surface))
				st := hm.SetError(err.Error())
				st.Trigger = binding.Trigger
				st.GestureSupported = true
				return st, err
			}
		}
		st := hm.SetActive(binding.DisplayString())
		st.Trigger = binding.Trigger
		st.GestureSupported = true
		return st, nil

	default:
		err := fmt.Errorf("unsupported hotkey trigger %q", binding.Trigger)
		st := hm.SetError(err.Error())
		return st, err
	}
}

// UnregisterSurfaceHotkey releases the active Combo or Gesture hotkey for surface.
func (p *Port) UnregisterSurfaceHotkey(_ context.Context, surface model.SurfaceMode) error {
	if !surface.IsHotkeyTarget() {
		surface = model.SurfaceSearch
	}
	p.mu.Lock()
	prevCombo := p.surfaceComboAccs[surface]
	delete(p.surfaceComboAccs, surface)
	if surface == model.SurfaceSearch && prevCombo != "" {
		p.activeHotkeyAcc = ""
		p.registeredWithMG = false
	}
	p.mu.Unlock()

	if prevCombo != "" && p.opts.UseMyGoRuntime {
		mygo.GlobalShortcut.Unregister(prevCombo)
	}
	p.gestureRecognizer.RemoveSlot(string(surface))
	if !p.gestureRecognizer.HasActiveSlots() && p.keyboardHook != nil {
		p.keyboardHook.Stop()
	}
	p.managerForSurface(surface).SetUnbound("global shortcut unregistered")
	return nil
}

// SurfaceHotkeyStatus returns the current status for Search or Launchpad.
func (p *Port) SurfaceHotkeyStatus(surface model.SurfaceMode) desktop.HotkeyStatus {
	st := p.managerForSurface(surface).Status()
	st.GestureSupported = true
	return st
}

// CustomShortcutCommand returns the copyable CLI command for Search.
func (p *Port) CustomShortcutCommand() string {
	return p.opts.CustomShortcutCommand
}

// CustomShortcutCommandFor returns the copyable CLI command for Search or Launchpad.
func (p *Port) CustomShortcutCommandFor(surface model.SurfaceMode) string {
	return desktop.CustomShortcutCommandForSurface(surface)
}

// StartHotkeyCapture starts REAL live global hotkey recording via WH_KEYBOARD_LL on Windows (v0.1.2).
func (p *Port) StartHotkeyCapture(trigger model.HotkeyTrigger, thresholdMs int, onCaptured func(model.HotkeyBinding), onCancel func()) error {
	if !trigger.IsValid() {
		return fmt.Errorf("invalid hotkey trigger %q", trigger)
	}
	stopHookIfUnused := func() {
		if !p.gestureRecognizer.HasActiveSlots() && p.keyboardHook != nil {
			p.keyboardHook.Stop()
		}
	}
	wrappedCaptured := func(b model.HotkeyBinding) {
		go func() {
			stopHookIfUnused()
			if onCaptured != nil {
				onCaptured(b)
			}
		}()
	}
	wrappedCancel := func() {
		go func() {
			stopHookIfUnused()
			if onCancel != nil {
				onCancel()
			}
		}()
	}
	p.gestureRecognizer.StartCapture(trigger, thresholdMs, wrappedCaptured, wrappedCancel)
	if p.opts.UseMyGoRuntime && p.keyboardHook != nil {
		if err := p.keyboardHook.Start(); err != nil {
			p.gestureRecognizer.StopCapture()
			return err
		}
	}
	return nil
}

// StopHotkeyCapture cancels any active live hotkey capture session.
func (p *Port) StopHotkeyCapture() {
	if p.gestureRecognizer != nil {
		p.gestureRecognizer.StopCapture()
		if !p.gestureRecognizer.HasActiveSlots() && p.keyboardHook != nil {
			p.keyboardHook.Stop()
		}
	}
}

// PickFile opens a native Windows Open File dialog via comdlg32.dll GetOpenFileNameW (zero console flash, v0.1.2).
func (p *Port) PickFile(title string, filters []string) (string, error) {
	return openWindowsFileDialog(false, title, "", filters)
}

// SaveFile opens a native Windows Save File dialog via comdlg32.dll GetSaveFileNameW (zero console flash, v0.1.2).
func (p *Port) SaveFile(title, defaultName string) (string, error) {
	return openWindowsFileDialog(true, title, defaultName, []string{"JSON (*.json)|*.json", "All Files (*.*)|*.*"})
}

// The UI can request elevation but cannot supply a program or its arguments.
func (p *Port) LaunchNTFSHelperElevated(_ string) error {
	if err := seekfs.SessionProfile(p.opts.PortableID).EnsureSession(); err != nil {
		return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("seekfs: %v", err))
	}
	return nil
}

// TrimWorkingSet trims the current GUI process working set via SetProcessWorkingSetSize(-1, -1) (v0.1.2).
func (p *Port) TrimWorkingSet() error {
	debug.FreeOSMemory()
	return trimWorkingSet()
}

func trimWorkingSet() error {
	hProc := windows.CurrentProcess()
	allOnes := ^uintptr(0)
	r, _, err := procSetWorkingSet.Call(uintptr(hProc), allOnes, allOnes)
	if r == 0 {
		r2, _, err2 := procEmptyWorkingSet.Call(uintptr(hProc))
		if r2 == 0 {
			if err != nil {
				return err
			}
			return err2
		}
	}
	return nil
}

// Close cleanly stops any running WH_KEYBOARD_LL background hook thread.
func (p *Port) Close() error {
	p.ResumePanel()
	if p.gestureRecognizer != nil {
		p.gestureRecognizer.Reset()
	}
	if p.keyboardHook != nil {
		p.keyboardHook.Stop()
	}
	return nil
}

func (p *Port) managerForSurface(surface model.SurfaceMode) *desktop.HotkeyManager {
	if hm, ok := p.surfaceHotkeys[surface]; ok {
		return hm
	}
	return p.hotkeys
}

// AutostartEnabled checks the single HKCU Run registry path for DeziroMenu (Spec §17.2).
func (p *Port) AutostartEnabled(_ context.Context) (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		if err == registry.ErrNotExist {
			return false, nil
		}
		return false, err
	}
	defer k.Close()

	val, _, err := k.GetStringValue(runValueName)
	if err != nil {
		if err == registry.ErrNotExist {
			return false, nil
		}
		return false, err
	}
	return strings.TrimSpace(val) != "", nil
}

// SetAutostart configures single-path user login startup in HKCU\...\Run (never duplicates in Startup folder, Spec §17.2).
func (p *Port) SetAutostart(_ context.Context, enabled bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("open HKCU Run key: %w", err)
	}
	defer k.Close()

	if !enabled {
		if err := k.DeleteValue(runValueName); err != nil && err != registry.ErrNotExist {
			return fmt.Errorf("remove autostart registry value: %w", err)
		}
		return nil
	}

	exe := p.opts.ExecutablePath
	if exe == "" {
		exe, err = os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable path for autostart: %w", err)
		}
	}
	cmdLine := fmt.Sprintf(`"%s" --background`, exe)
	if err := k.SetStringValue(runValueName, cmdLine); err != nil {
		return fmt.Errorf("write autostart registry value: %w", err)
	}
	return nil
}

// DefaultSearchRoots returns accessible standard user folders for onboarding (Spec §3.2).
func (p *Port) DefaultSearchRoots(ctx context.Context) []desktop.SuggestedRoot {
	seen := map[string]bool{}
	var out []desktop.SuggestedRoot
	for _, c := range []struct {
		label       string
		recommended bool
	}{{"Documents", true}, {"Desktop", true}, {"Downloads", true}, {"Pictures", false}} {
		if ctx.Err() != nil {
			break
		}
		full := platform.PersonalFolder(c.label)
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

// SystemTheme reads Windows AppsUseLightTheme from registry.
func (p *Port) SystemTheme(_ context.Context) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, personalizeKey, registry.QUERY_VALUE)
	if err != nil {
		return "light"
	}
	defer k.Close()
	val, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return "light"
	}
	if val == 0 {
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

// ListSystemFonts enumerates installed Windows font families from HKLM and HKCU Fonts registry keys,
// strips format/style suffixes, deduplicates, and prioritizes crisp CJK/UI fonts (v0.1.4).
func (p *Port) ListSystemFonts() []string {
	seen := make(map[string]string) // lower -> canonical display name
	readKey := func(root registry.Key) {
		k, err := registry.OpenKey(root, fontsKeyPath, registry.QUERY_VALUE)
		if err != nil {
			return
		}
		defer k.Close()
		names, err := k.ReadValueNames(-1)
		if err != nil {
			return
		}
		for _, raw := range names {
			for _, fam := range parseWindowsFontFamilyNames(raw) {
				low := strings.ToLower(fam)
				if _, exists := seen[low]; !exists {
					seen[low] = fam
				}
			}
		}
	}
	readKey(registry.LOCAL_MACHINE)
	readKey(registry.CURRENT_USER)

	if len(seen) == 0 {
		return []string{"Microsoft YaHei UI", "Segoe UI"}
	}

	preferred := []string{
		"Microsoft YaHei UI",
		"Microsoft YaHei",
		"Segoe UI Variable",
		"Segoe UI",
		"Sarasa UI SC",
		"Sarasa Gothic SC",
		"HarmonyOS Sans SC",
		"MiSans",
		"PingFang SC",
		"Noto Sans CJK SC",
		"Noto Sans SC",
		"Source Han Sans SC",
		"Inter",
		"DengXian",
		"SimHei",
		"Cascadia Code",
		"Consolas",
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

var windowsFontStyleSuffixes = []string{
	"bold italic",
	"bold oblique",
	"semibold italic",
	"semi bold italic",
	"semilight italic",
	"semi light italic",
	"extralight italic",
	"extra light italic",
	"extrabold italic",
	"extra bold italic",
	"ultralight italic",
	"ultrabold italic",
	"demibold italic",
	"light italic",
	"medium italic",
	"black italic",
	"heavy italic",
	"thin italic",
	"condensed italic",
	"narrow italic",
	"semibold",
	"semi bold",
	"semilight",
	"semi light",
	"extralight",
	"extra light",
	"extrabold",
	"extra bold",
	"ultralight",
	"ultrabold",
	"demibold",
	"regular",
	"normal",
	"medium",
	"bold",
	"italic",
	"oblique",
	"light",
	"black",
	"heavy",
	"thin",
	"book",
	"condensed",
	"narrow",
	"extended",
	"slanted",
	"variable",
}

func parseWindowsFontFamilyNames(raw string) []string {
	s := strings.TrimRight(strings.TrimSpace(raw), ";, \t")
	if s == "" {
		return nil
	}
	// Strip trailing parenthesized format tag such as " (TrueType)", " (OpenType)", " (All res)".
	if idx := strings.LastIndex(s, "("); idx > 0 && strings.HasSuffix(s, ")") {
		s = strings.TrimRight(strings.TrimSpace(s[:idx]), ";, \t")
	}
	// TTC collections list multiple families separated by " & ".
	parts := strings.Split(s, " & ")
	var out []string
	for _, part := range parts {
		fam := strings.TrimRight(strings.TrimSpace(part), ";, \t")
		if fam == "" || strings.HasPrefix(fam, "@") {
			continue
		}
		if idx := strings.LastIndex(fam, "("); idx > 0 && strings.HasSuffix(fam, ")") {
			fam = strings.TrimRight(strings.TrimSpace(fam[:idx]), ";, \t")
		}
		// Repeatedly strip trailing weight/style suffixes while keeping base family intact.
		for {
			trimmed := false
			low := strings.ToLower(fam)
			for _, suf := range windowsFontStyleSuffixes {
				needle := " " + suf
				if strings.HasSuffix(low, needle) && len(fam) > len(needle) {
					fam = strings.TrimSpace(fam[:len(fam)-len(needle)])
					trimmed = true
					break
				}
			}
			if !trimmed {
				break
			}
		}
		fam = strings.TrimSpace(fam)
		if fam != "" && !strings.HasPrefix(fam, "@") {
			out = append(out, fam)
		}
	}
	return out
}

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type appBarData struct {
	cbSize           uint32
	hWnd             uintptr
	uCallbackMessage uint32
	uEdge            uint32
	rc               winRect
	lParam           uintptr
}

// TaskbarBounds queries real Windows taskbar edge (SHAppBarMessage), monitor work area
// (SystemParametersInfoW SPI_GETWORKAREA), screen size, and DPI scale (v0.1.4).
func (p *Port) TaskbarBounds() desktop.TaskbarInfo {
	const (
		abmGetTaskbarPos = 0x00000005
		abeLeft          = 0
		abeTop           = 1
		abeRight         = 2
		abeBottom        = 3
		spiGetWorkArea   = 0x0030
		smCxScreen       = 0
		smCyScreen       = 1
	)

	info := desktop.TaskbarInfo{
		Edge:  "bottom",
		Scale: 1.0,
	}

	var abd appBarData
	abd.cbSize = uint32(unsafe.Sizeof(abd))
	if r, _, _ := procSHAppBarMessage.Call(abmGetTaskbarPos, uintptr(unsafe.Pointer(&abd))); r != 0 {
		switch abd.uEdge {
		case abeLeft:
			info.Edge = "left"
		case abeTop:
			info.Edge = "top"
		case abeRight:
			info.Edge = "right"
		case abeBottom:
			info.Edge = "bottom"
		}
	}

	var work winRect
	if r, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0); r != 0 {
		info.WorkX = int(work.Left)
		info.WorkY = int(work.Top)
		info.WorkW = int(work.Right - work.Left)
		info.WorkH = int(work.Bottom - work.Top)
	}

	if w, _, _ := procGetSystemMetrics.Call(smCxScreen); w > 0 {
		info.ScreenW = int(w)
	}
	if h, _, _ := procGetSystemMetrics.Call(smCyScreen); h > 0 {
		info.ScreenH = int(h)
	}
	if info.WorkW <= 0 && info.ScreenW > 0 {
		info.WorkW = info.ScreenW
	}
	if info.WorkH <= 0 && info.ScreenH > 0 {
		info.WorkH = info.ScreenH
	}

	if procGetDpiForSystem.Find() == nil {
		if dpi, _, _ := procGetDpiForSystem.Call(); dpi > 0 {
			info.Scale = float64(dpi) / 96.0
		}
	}
	return info
}

// configureLaunchCmd sets Windows process creation flags so non-terminal launches never flash
// an unintended console window (CREATE_NO_WINDOW does not suppress GUI windows), while
// requiresTerminal=true explicitly allocates a fresh console (CREATE_NEW_CONSOLE).
func configureLaunchCmd(cmd *exec.Cmd, requiresTerminal bool) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	if requiresTerminal {
		cmd.SysProcAttr.CreationFlags |= createNewConsole
	} else {
		cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	}
}

// enumerateWSLDistros reads registered WSL distribution names directly from
// HKCU\Software\Microsoft\Windows\CurrentVersion\Lxss\* with ZERO subprocess spawn (v0.1.3).
func enumerateWSLDistros() []string {
	k, err := registry.OpenKey(registry.CURRENT_USER, lxssKeyPath, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	subkeys, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	for _, sk := range subkeys {
		sub, err := registry.OpenKey(registry.CURRENT_USER, lxssKeyPath+`\`+sk, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, valErr := sub.GetStringValue("DistributionName")
		sub.Close()
		name = strings.TrimSpace(name)
		if valErr == nil && name != "" && !seen[strings.ToLower(name)] {
			seen[strings.ToLower(name)] = true
			out = append(out, name)
		}
	}
	return out
}

// ClassifyWindowsAppOrigin distinguishes native Windows applications from WSLg / WSL entries.
func ClassifyWindowsAppOrigin(displayName, platformID, entryPath, targetHint string) model.AppOrigin {
	return ClassifyWindowsAppOriginWithDistros(displayName, platformID, entryPath, targetHint, nil)
}

// ClassifyWindowsAppOriginWithDistros classifies an app as Windows vs WSL using .lnk/path targets,
// Start Menu distro folders, and registered Lxss distribution names (incl. Windows 11 WSLg "App (Distro)" suffix, v0.1.3).
func ClassifyWindowsAppOriginWithDistros(displayName, platformID, entryPath, targetHint string, wslDistros []string) model.AppOrigin {
	combined := strings.ToLower(displayName + " " + platformID + " " + entryPath + " " + targetHint)
	if strings.Contains(combined, "wslg.exe") ||
		strings.Contains(combined, "wsl.exe") ||
		strings.Contains(combined, `\\wsl$`) ||
		strings.Contains(combined, `\\wsl.localhost`) ||
		strings.Contains(combined, "--distro-id") ||
		(strings.Contains(combined, "msrdc.exe") && strings.Contains(combined, "wsl")) {
		return model.AppOriginWSL
	}

	lowName := strings.ToLower(strings.TrimSpace(displayName))
	lowEntry := strings.ToLower(filepath.ToSlash(entryPath))

	// Check against registered Lxss WSL distro names (both "(Distro)" WSLg suffix and Start Menu folder).
	for _, distro := range wslDistros {
		ld := strings.ToLower(strings.TrimSpace(distro))
		if ld == "" {
			continue
		}
		if strings.HasSuffix(lowName, "("+ld+")") {
			return model.AppOriginWSL
		}
		if strings.Contains(lowEntry, "/programs/"+ld+"/") || strings.Contains(lowEntry, "/"+ld+"/") && strings.Contains(lowEntry, "/start menu/") {
			return model.AppOriginWSL
		}
		if strings.Contains(strings.ToLower(targetHint), "-d "+ld) {
			return model.AppOriginWSL
		}
	}

	if strings.Contains(lowEntry, "/start menu/programs/") {
		wslDistroFolders := []string{
			"/programs/ubuntu",
			"/programs/debian",
			"/programs/arch",
			"/programs/fedora",
			"/programs/opensuse",
			"/programs/kali",
			"/programs/alpine",
			"/programs/wsl",
		}
		for _, marker := range wslDistroFolders {
			if strings.Contains(lowEntry, marker) {
				return model.AppOriginWSL
			}
		}
	}
	return model.AppOriginWindows
}

// sniffLnkTargetHint performs a bounded read (32 KiB) of a .lnk ShellLink file to extract ASCII & UTF-16LE
// target path and argument hints (e.g. wslg.exe, --distro-id, -d Ubuntu) without shell COM calls (v0.1.3).
func sniffLnkTargetHint(lnkPath string) string {
	f, err := os.Open(lnkPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 32*1024)
	n, _ := f.Read(buf)
	if n <= 0 {
		return ""
	}
	raw := buf[:n]
	// Extract both ASCII and UTF-16LE printable characters (skipping null high bytes in UTF-16LE).
	var sb strings.Builder
	sb.Grow(n)
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b >= 0x20 && b <= 0x7E {
			sb.WriteByte(b)
		} else if b == 0 && i > 0 && raw[i-1] >= 0x20 && raw[i-1] <= 0x7E {
			continue // UTF-16LE null high byte inside ASCII string
		} else {
			sb.WriteByte(' ')
		}
	}
	return sb.String()
}

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        unsafe.Pointer
	dwReserved        uint32
	flagsEx           uint32
}

func openWindowsFileDialog(save bool, title, defaultName string, filters []string) (string, error) {
	const (
		ofnPathMustExist   = 0x00000800
		ofnFileMustExist   = 0x00001000
		ofnOverwritePrompt = 0x00000002
		ofnNoChangeDir     = 0x00000008
	)

	fileBuf := make([]uint16, 4096)
	if defaultName != "" {
		if u, err := windows.UTF16FromString(defaultName); err == nil {
			copy(fileBuf, u)
		}
	}

	var titlePtr *uint16
	if title != "" {
		titlePtr, _ = windows.UTF16PtrFromString(title)
	}

	var filterUTF16 []uint16
	if len(filters) == 0 {
		filters = []string{"Applications (*.exe;*.lnk;*.bat;*.cmd)|*.exe;*.lnk;*.bat;*.cmd", "All Files (*.*)|*.*"}
	}
	for _, f := range filters {
		parts := strings.SplitN(f, "|", 2)
		label := parts[0]
		pat := "*.*"
		if len(parts) == 2 {
			pat = parts[1]
		}
		if u1, err := windows.UTF16FromString(label); err == nil {
			filterUTF16 = append(filterUTF16, u1...)
		}
		if u2, err := windows.UTF16FromString(pat); err == nil {
			filterUTF16 = append(filterUTF16, u2...)
		}
	}
	filterUTF16 = append(filterUTF16, 0)

	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		lpstrFilter: &filterUTF16[0],
		lpstrFile:   &fileBuf[0],
		nMaxFile:    uint32(len(fileBuf)),
		lpstrTitle:  titlePtr,
		flags:       ofnNoChangeDir,
	}
	var ret uintptr
	if save {
		ofn.flags |= ofnOverwritePrompt
		ret, _, _ = procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	} else {
		ofn.flags |= ofnPathMustExist | ofnFileMustExist
		ret, _, _ = procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	}
	if ret == 0 {
		return "", nil // User cancelled dialog.
	}
	return windows.UTF16ToString(fileBuf), nil
}

func startMenuDirs() []string {
	var dirs []string
	if appData := os.Getenv("APPDATA"); appData != "" {
		d := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs")
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			dirs = append(dirs, d)
		}
	}
	if progData := os.Getenv("ProgramData"); progData != "" {
		d := filepath.Join(progData, "Microsoft", "Windows", "Start Menu", "Programs")
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

func detectTransparencyEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, personalizeKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetIntegerValue("EnableTransparency")
	if err != nil {
		return false
	}
	return val != 0
}

func shellExecuteOpen(target string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

func writeWindowsClipboardUTF16(text string) error {
	utf16Data, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	sizeBytes := uintptr(len(utf16Data) * 2)

	r, _, callErr := procOpenClipboard.Call(0)
	if r == 0 {
		return fmt.Errorf("OpenClipboard failed: %w", callErr)
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	const gmemMoveable = 0x0002
	const cfUnicodeText = 13

	hMem, _, allocErr := procGlobalAlloc.Call(gmemMoveable, sizeBytes)
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed: %w", allocErr)
	}
	ptr, _, lockErr := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return fmt.Errorf("GlobalLock failed: %w", lockErr)
	}
	if len(utf16Data) > 0 {
		procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&utf16Data[0])), sizeBytes)
	}
	procGlobalUnlock.Call(hMem)

	res, _, setErr := procSetClipboardData.Call(cfUnicodeText, hMem)
	if res == 0 {
		return fmt.Errorf("SetClipboardData failed: %w", setErr)
	}
	return nil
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
