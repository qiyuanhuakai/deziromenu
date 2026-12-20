package desktop

import (
	"context"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// DefaultHotkey is the preferred initial global shortcut per Spec §2.3.
const DefaultHotkey = "Alt+Space"

// DefaultCustomShortcutCommand is the copyable CLI fallback when Wayland GlobalShortcuts
// portal is unavailable or declined (Spec §2.3).
const (
	DefaultCustomShortcutCommand          = "deziromenu --search"
	DefaultCustomLaunchpadShortcutCommand = "deziromenu --launchpad"
	DefaultCustomFloatingShortcutCommand  = "deziromenu --floating-search --toggle"
)

// CustomShortcutCommandForSurface returns the copyable CLI command for activating surface.
func CustomShortcutCommandForSurface(surface model.SurfaceMode) string {
	if surface == model.FloatingSearchHotkey {
		return DefaultCustomFloatingShortcutCommand
	}
	if surface == model.SurfaceLaunchpad {
		return DefaultCustomLaunchpadShortcutCommand
	}
	return DefaultCustomShortcutCommand
}

// PortOptions configures platform DesktopPort implementations.
type PortOptions struct {
	IconCacheMaxBytes     int64
	ExecutablePath        string
	PortableID            string
	CustomShortcutCommand string
	DispatchMain          func(func())
	// UseMyGoRuntime enables MyGo Shell/Clipboard/GlobalShortcut bindings.
	// Set to true in cmd/deziromenu after MyGo initialization; leave false in headless tests.
	UseMyGoRuntime bool
}

// IconRequest identifies a requested icon variant keyed by target, size, DPI, and theme (Spec §9.3, §15.2).
type IconRequest struct {
	Key   string  // Stable cache key (app_id, path, or ext); derived from Path/Ext if empty.
	Path  string  // Native path or AppsFolder path (shell:AppsFolder\<ID>)
	Ext   string  // File extension fallback (e.g. ".pdf" or "pdf")
	Size  int     // Logical pixel size (default 32)
	DPI   float64 // Display scale factor (default 1.0)
	Theme string  // "light" or "dark"
}

// IconData contains encoded icon bytes (typically PNG) returned by the platform adapter.
type IconData struct {
	Bytes  []byte
	Format string // e.g. "png"
	Width  int
	Height int
}

// IconCacheStats reports live icon cache occupancy and eviction metrics for diagnostics (Spec §15.2).
type IconCacheStats struct {
	UsedBytes int64
	MaxBytes  int64
	Entries   int
	Hits      uint64
	Misses    uint64
	Evictions uint64
}

// HotkeyStatus reports the live state of a global launcher hotkey (Spec §2.3, v0.1.0 gestures).
type HotkeyStatus struct {
	State            model.HotkeyState   `json:"state"`
	Trigger          model.HotkeyTrigger `json:"trigger,omitempty"`
	Requested        string              `json:"requested,omitempty"`
	Bound            string              `json:"bound,omitempty"`
	Reason           string              `json:"reason,omitempty"`
	CustomCommand    string              `json:"custom_command"`
	PortalPrompted   bool                `json:"portal_prompted,omitempty"`
	GestureSupported bool                `json:"gesture_supported,omitempty"`
}

// RevealResult describes how a file/entry reveal action completed (Spec ACT-001).
type RevealResult struct {
	SelectedInManager bool
	OpenedParentOnly  bool
	Note              string
}

// SuggestedRoot represents a common local directory suggested during onboarding (Spec §3.2).
type SuggestedRoot struct {
	Label       string `json:"label"`
	NativePath  string `json:"native_path"`
	Recommended bool   `json:"recommended"`
}

// TaskbarInfo describes the OS taskbar edge, work area, screen dimensions, and DPI scale (v0.1.4).
type TaskbarInfo struct {
	Edge    string  `json:"edge"` // "bottom", "top", "left", "right"
	WorkX   int     `json:"work_x"`
	WorkY   int     `json:"work_y"`
	WorkW   int     `json:"work_w"`
	WorkH   int     `json:"work_h"`
	ScreenW int     `json:"screen_w"`
	ScreenH int     `json:"screen_h"`
	Scale   float64 `json:"scale"`
}

// TerminalLauncher launches manual executables that require an interactive terminal on Linux
// (and console allocation on Windows) without shell string interpolation (Spec APP-002).
type TerminalLauncher interface {
	Available() bool
	PreferredTerminal() string
	LaunchInTerminal(ctx context.Context, execRef model.ExecutableRef) error
}

// DesktopPort defines the OS/desktop platform boundary consumed by AppCore and UI (Spec §11.2-11.3).
// Implementations live under internal/desktop/windows and internal/desktop/linux and are responsible
// for any required main-thread marshaling so worker goroutines never directly touch UI-thread APIs.
type DesktopPort interface {
	// Capabilities probes live desktop/session capabilities (never assumes startup-only permanence, Spec §17.3).
	Capabilities(ctx context.Context) model.DesktopCapabilities

	// DiscoverApps enumerates visible OS-registered applications (Windows AppsFolder + Start Menu fallback;
	// Linux XDG/GIO desktop entries obeying Hidden, NoDisplay, OnlyShowIn, NotShowIn, localized Name).
	DiscoverApps(ctx context.Context) ([]model.AppEntry, error)

	// ValidateAppTarget re-validates an application target right before execution (Spec ACT-001).
	ValidateAppTarget(ctx context.Context, entry model.AppEntry) (bool, string)

	// ValidateFilePath re-validates a native file/folder path right before open/reveal/copy (Spec AC-ACT-03).
	ValidateFilePath(ctx context.Context, nativePath string, nativeBytes []byte) (bool, string)

	// LaunchApp launches a system app, manual executable (structured argv, zero shell), or shortcut (Spec APP-002/005).
	LaunchApp(ctx context.Context, entry model.AppEntry) error

	// OpenPath opens a file or folder with the user's default OS handler without shell interpolation (Spec ACT-001).
	OpenPath(ctx context.Context, nativePath string, nativeBytes []byte) error

	// RevealPath reveals a file/folder in the native file manager, falling back to opening parent dir with Note (Spec ACT-001).
	RevealPath(ctx context.Context, nativePath string, nativeBytes []byte) (RevealResult, error)

	// CopyText writes UTF-8 text to the system clipboard.
	CopyText(ctx context.Context, text string) error

	// GetIcon retrieves icon bytes via the bounded 16 MiB LRU cache keyed by target+size+DPI+theme.
	GetIcon(ctx context.Context, req IconRequest) (IconData, error)

	// IconCached performs a pure O(1) non-blocking icon cache lookup without invoking OS icon extraction (v0.1.2).
	IconCached(req IconRequest) (IconData, bool)

	// IconCacheStats returns current icon cache memory usage and hit/eviction counters.
	IconCacheStats() IconCacheStats

	// ReleaseHiddenCaches frees transient icon resources when the launcher panel hides (Spec §9.3, §15.2).
	ReleaseHiddenCaches()

	// RegisterHotkey registers the global toggle shortcut (legacy combo API, maps to SurfaceSearch).
	// IMPORTANT (AC-UX-06): onActivate is invoked directly inside the native activation callback scope so
	// the UI layer can Show/Focus synchronously while the Wayland activation token is valid.
	RegisterHotkey(ctx context.Context, accelerator string, onActivate func()) (HotkeyStatus, error)

	// UnregisterHotkey unregisters the current global shortcut.
	UnregisterHotkey(ctx context.Context) error

	// HotkeyStatus returns the latest global shortcut state for Search.
	HotkeyStatus() HotkeyStatus

	// RegisterSurfaceHotkey registers a Combo, Double-Tap, or Long-Press hotkey for a launcher action.
	RegisterSurfaceHotkey(ctx context.Context, surface model.SurfaceMode, binding model.HotkeyBinding, onActivate func()) (HotkeyStatus, error)

	// UnregisterSurfaceHotkey releases the hotkey registered for surface.
	UnregisterSurfaceHotkey(ctx context.Context, surface model.SurfaceMode) error

	// SurfaceHotkeyStatus returns the current hotkey status for Search or Launchpad.
	SurfaceHotkeyStatus(surface model.SurfaceMode) HotkeyStatus

	// CustomShortcutCommand returns the copyable CLI command for external shortcut configuration.
	CustomShortcutCommand() string

	// CustomShortcutCommandFor returns the copyable CLI command for Search ("deziromenu --search")
	// or Launchpad ("deziromenu --launchpad").
	CustomShortcutCommandFor(surface model.SurfaceMode) string

	// StartHotkeyCapture begins live global key/combo recording (v0.1.2).
	// Pressing Esc invokes onCancel; pressing a valid key (double_tap/long_press) or combo invokes onCaptured.
	StartHotkeyCapture(trigger model.HotkeyTrigger, thresholdMs int, onCaptured func(model.HotkeyBinding), onCancel func()) error

	// StopHotkeyCapture cancels any active live hotkey recording session.
	StopHotkeyCapture()

	// PickFile opens a native OS file picker dialog (e.g. for adding portable executables, v0.1.2).
	// Returns ("", nil) if the user cancels the dialog.
	PickFile(title string, filters []string) (string, error)

	// SaveFile opens a native OS save-file dialog (e.g. for exporting diagnostics JSON, v0.1.2).
	// Returns ("", nil) if the user cancels the dialog.
	SaveFile(title, defaultName string) (string, error)

	// LaunchNTFSHelperElevated launches the Windows NTFS metadata helper with UAC elevation ("runas", v0.1.2).
	LaunchNTFSHelperElevated(helperPath string) error

	// TrimWorkingSet requests the OS to trim the current process's working set (v0.1.2 low-memory mode).
	TrimWorkingSet() error

	// Close releases background OS resources (e.g., Windows WH_KEYBOARD_LL message-loop thread).
	Close() error

	// AutostartEnabled reports whether single-path user login autostart is enabled (Spec §17.2).
	AutostartEnabled(ctx context.Context) (bool, error)

	// SetAutostart enables or disables single-path user login autostart without creating duplicate entries.
	SetAutostart(ctx context.Context, enabled bool) error

	// DefaultSearchRoots returns accessible local folders suggested during first-run setup (Spec §3.2).
	DefaultSearchRoots(ctx context.Context) []SuggestedRoot

	// SystemTheme returns the current OS theme ("light" or "dark").
	SystemTheme(ctx context.Context) string

	// ListSystemFonts enumerates installed system UI font family names (deduped, sorted with crisp UI/CJK fonts first, v0.1.4).
	ListSystemFonts() []string

	// TaskbarBounds queries the OS taskbar edge, work area, screen size, and DPI scale (v0.1.4).
	TaskbarBounds() TaskbarInfo

	// BringWindowToFront reliably raises and focuses the native launcher window on top of other windows (v0.1.6).
	// On Windows this uses AllowSetForegroundWindow + AttachThreadInput + SetWindowPos(TOPMOST/NOTOPMOST) + SetForegroundWindow;
	// on Linux it is a safe no-op where compositor activation tokens govern focus.
	BringWindowToFront(nativeHandle uintptr, keepTopmost bool)

	// DispatchMain schedules fn to execute on the desktop main thread when applicable (non-blocking).
	DispatchMain(fn func())
}

// FileTransferPort is optional on headless and test ports. Paths have already
// been checked by AppCore. Native implementations never read file contents.
type FileTransferCapabilities struct{ Clipboard, Drag bool }
type FileTransferPort interface {
	CopyFiles(context.Context, []string) error
	FileTransferCapabilities() FileTransferCapabilities
}

// InteractiveAppLauncher is for an explicit launch from the local UI only.
// Extensions keep using LaunchApp and cannot initiate an elevation retry.
type InteractiveAppLauncher interface {
	LaunchAppInteractive(context.Context, model.AppEntry) error
}

// AppChangeSource is optional. Install native notifications before returning,
// call changed for catalog invalidations, and release watches when ctx ends.
// The core coalesces notifications and decides when to enumerate applications.
type AppChangeSource interface {
	WatchAppChanges(ctx context.Context, changed func())
}
