# Changelog

All notable changes to DeziroMenu are documented in this file.

## [0.1.1] - 2026-12-12

UI/UX overhaul, Follow-System defaults, zero Windows console flash, true O(1) Launchpad paging, and multi-arch installer release.

### Added & Improved
- **Custom `dezirclip`-Style Frameless Top Bar & Single Unified Window (`internal/ui/mygo/topbar.go`, `cmd/deziromenu/main.go`):**
  - Replaced the OS native titlebar (`TitleBarStyle: mygo.TitleBarHidden`, `HideWindowButtons: true`, `Transparent: true`, `Frameless: true` on Wayland) with a custom top bar featuring the DeziroMenu icon, **`搜索` | `启动台`** segmented tabs, draggable window region (`DragWindow()`), and custom vector icon buttons (Theme quick-toggle, Diagnostics, Settings, Minimize, Close).
  - Unified Search and Launchpad into ONE single window (`Double Ctrl` / `--search` focuses Search tab; `Double Alt` / `--launchpad` focuses Launchpad tab).
- **Zero Card-Inside-Card Nesting & Custom Vector Icon Set (`internal/ui/mygo/custom_icons.go`):**
  - Added 25+ crisp 24×24 SVG stroke icons replacing verbose text buttons across Search, Launchpad, Settings, Diagnostics, and window chrome, with accessible tooltips.
  - Flattened visual hierarchy to eliminate all nested card-inside-card layouts.
- **100% Authentic `deziro-ui` `uikit` Controls & Right-Click Context Menus (`internal/ui/mygo/settings_view.go`, `search_view.go`, `launchpad_view.go`):**
  - Rewrote Settings with `uikit.SettingsRail`, flat `uikit.SettingsSectionCard` / `uikit.SettingsField` hairline rows, `uikit.Select` dropdowns, `uikit.SettingsChoices`, `uikit.Slider`, `uikit.SettingsToggleField`, `uikit.Checkbox`, `uikit.HotkeyRowWithOptions` / `uikit.HotkeyBindingWithOptions` keycap recorders, `uikit.SettingsStatusBadge`, and `uikit.UpdateVersionRow` / `UpdateProgress` / `UpdateAction`.
  - Wired `uikit.AttachContextMenu` right-click menus on every Search result row and Launchpad app tile plus anchored `controls.Kit.Menu` dropdowns.
- **Non-Scrolling Fixed 6×4 Launchpad with True O(1) Instant Paging (`internal/appcore/launchpad.go`, `internal/ui/mygo/launchpad_view.go`):**
  - Removed vertical `ScrollView` from Launchpad completely (fixed 6×4 = 24 tiles per page, zero scroll-vs-pagination conflict) with async icon pre-warming.
  - Shared 3-index-capped immutable slices in `AppCore` so `ActionLaunchpadSetPage` runs in true **O(1)** time (`21.2 µs` avg across 800 apps under `-race` — **123× faster**).

### Fixed
- **Follow-System Defaults & Real OS Locale Detection (`internal/i18n/locale_windows.go`, `locale_unix.go`, `internal/persistence/config.go`, `internal/appcore/`):**
  - Set ALL appearance defaults in `DefaultConfig()` to **Follow System** (`Material = system`, `ColorScheme = system`, `Language = system`).
  - Implemented real Win32 `GetUserDefaultLocaleName` (+ `GetUserDefaultUILanguage` fallback) on Windows and `LC_ALL`/`LC_MESSAGES`/`LANG` on Unix, eliminating accidental Esperanto (`eo`) fallback on Windows.
  - Resolved `MaterialSystem` to `mica` on Windows 11 and `flat` on Linux, and added `OnLocaleChanged` callback so the system tray menu initializes in the real OS locale and rebuilds dynamically on language switches.
- **Zero Windows Terminal Flash on Startup & Child Spawns (`Makefile`, `packaging/windows/`, `cmd/`, `internal/extractor/`, `internal/desktop/windows/`):**
  - Built Windows `deziromenu.exe` with `-ldflags "-s -w -H=windowsgui"` (verified PE32+ `Subsystem == 2 IMAGE_SUBSYSTEM_WINDOWS_GUI`).
  - Set `HideWindow: true` and `CreationFlags: windows.CREATE_NO_WINDOW` (removing conflicting `DETACHED_PROCESS`) across all background child spawns (`deziromenud.exe`, `deziromenu-extractor.exe`, non-terminal app launches).

## [0.1.0] - 2026-12-12

Major UI/UX, internationalization, memory efficiency, auto-update, and multi-arch installer release:
- Deziro-series icon redesign, 4 Surface Materials × Light/Dark (`deziro-ui/packages/ui-presets v0.6.3` + `mygo/plugins/glass`), `zh-CN`/`en`/`eo` i18n, Dual Gesture Hotkeys (`Double Ctrl` / `Double Alt` / `Long-Press` via Win32 `WH_KEYBOARD_LL`), GitHub Releases Auto-Updater (`SHA256SUMS.txt`), compact binary zero-copy `.dzn` v2 index (`index_format_version = 2`, 14.8× smaller disk & lower Working Set than Voidtools Everything at 10k entries), and multi-arch installer-only distribution.

## [0.0.1] - 2026-12-12

Initial public release of **DeziroMenu** with Native UI (`-tags mygo_nowebview`), user-owned `seekfs v1.12.1`-derived search engine, killable `deziromenu-extractor` worker, optional Windows NTFS privileged metadata helper (`IDX-005` / `AC-SEC-03`), Ubuntu 24.04.5 LTS + GTK 4.14.5 Docker verification, and initial Voidtools Everything comparison (`AC-REL-04`).
