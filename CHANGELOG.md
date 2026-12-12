# Changelog

All notable changes to DeziroMenu are documented in this file.

## [0.1.0] - 2026-12-12

Major UI/UX, internationalization, memory efficiency, auto-update, and multi-arch installer release.

### Added
- **Separated Launchpad & Card-List Search Surfaces (`internal/appcore`, `internal/ui/mygo`):**
  - **macOS / Tablet-Style Launchpad (`--launchpad`, default `Double Alt`):** Paged app grid (`Page`, `PageSize`, `TotalPages`, page dots, Prev/Next), large native OS icons, category tabs, inline Pinyin-capable filtering, pinning, hiding, and manual app management.
  - **Card-List Search (`--search` / `--show`, default `Double Ctrl`):** Dedicated floating search window with elevated rounded result cards inside `VirtualList` (keyed by stable `result_id`), 4 scope tabs (`All · Apps & Filenames`, `Apps`, `Files`, `Content`), wrapped filter chips, and IME composition guard.
- **100% `deziro-ui` Themed Controls + 4 Surface Materials × Light/Dark:**
  - Adopted `github.com/qiyuanhuakai/deziro-ui/packages/ui-presets v0.6.3` compiled recipes (`macos`=Flat, `liquid-glass`, `mica`, `acrylic`) + `github.com/egoist/mygo/plugins/glass` (`glass.Glass` / `glass.Blur`) + live `win.SetVibrancy(...)`.
  - Full **System / Light / Dark** switching across all 4 materials (`flat` 平白, `liquid_glass` 液态玻璃, `mica` 云母, `acrylic` 亚克力).
- **Deziro-Series Icon Redesign (`packaging/icons/`):** Squircle 256×256 (`rx=59`), deep indigo-violet gradient (`#453b98 -> #262966 -> #181b45`), inner luminous glass rim, lavender app-tile motif + mint-teal spotlight lens (`#bff7ea -> #5ed0c5`), exported to master SVG, multi-res Windows `.ico`, Linux hicolor PNGs (64/128/256/512), and embedded 4× SDF app/tray icons.
- **Internationalization (`internal/i18n`):** Complete, 100%-parity translations for **Simplified Chinese (`zh-CN`)**, **English (`en`)**, and **Esperanto (`eo`)** across all views, settings, modals, diagnostics, and tray menus.
- **Dual Gesture Hotkeys (`internal/desktop/gesture.go`, `windows/keyboard_hook_windows.go`):**
  - Default Search hotkey changed to **Double-Tap `Ctrl`** (350 ms); default Launchpad hotkey set to **Double-Tap `Alt`** (350 ms).
  - Supports **Double-Tap**, **Long-Press**, and **Key Combo** with configurable timing thresholds; real non-blocking Win32 `WH_KEYBOARD_LL` hook on Windows (`amd64` + `arm64`) with zero false triggers on `Ctrl+C`/`Ctrl+V`/`Ctrl+Shift+C`/`Ctrl+Click`.
- **GitHub Releases Auto-Updater (`internal/updater`):** Checks `releases/latest` with semver comparison, selects the matching non-portable installer for `windows`/`linux` × `amd64`/`arm64` (or AUR hint on Arch Linux), strictly enforces `SHA256SUMS.txt` (deleting tampered downloads), and runs Spec §17.1 checkpoint → stop-engine → install hooks.
- **Multi-Arch Installer Packaging Only (`packaging/`):**
  - Windows `amd64` & `arm64` per-user NSIS `.exe` installers (`deziromenu-0.1.0-windows-{amd64,arm64}-setup.exe`) + Inno Setup scripts.
  - Linux `amd64` & `arm64` `.deb`, `x86_64` & `aarch64` `.rpm`, and Arch Linux AUR `PKGBUILD` + `.SRCINFO`.
  - Removed deprecated portable ZIP / tarball release packaging (`不再发布便携版`).

### Improved
- **Compact Binary Zero-Copy `.dzn` v2 Index (`index_format_version = 2`, `internal/engine/core/dzn2.go`):**
  - Replaced JSON shard payloads with a 36-byte fixed-width packed binary record table, deduplicated directory/basename UTF-8 arenas, overflow `LargeSizeTable`, and zero-copy `DZTG` trigram postings directly mmap'd (`MapViewOfFile` / `unix.Mmap`).
  - Drops transient working maps after atomic `publishSnapshot()`, runs `runtime.GC()` + `debug.FreeOSMemory()`, defaults `GOGC=50` / `GOMEMLIMIT=256MiB`, and automatically rebuilds legacy v1 shards cleanly on startup (`AC-REL-01`).
  - **10,449 real NTFS entries vs Voidtools Everything 1.4.1.1032:** `.dzn` disk dropped **12.71 → 0.86 MiB (14.8× smaller)**; active Working Set dropped **93.22 → 17.40 MiB** (lower than Everything's `21.62 MiB`); active Private Bytes dropped **117.93 → 53.11 MiB (2.2× lower)**; warm IPC p95 = `10.69 ms`.
  - **204,049 real NTFS entries:** `.dzn` shard = `12.56 MiB`; steady active Working Set = `42.72 MiB` (within `4.8 MiB` of Everything's `37.89 MiB`); steady active Private Bytes = `65.15 MiB`; persistent IPC search `p50 = 2.58 ms`, `p95 = 17.05 ms`.

### Fixed
- Preserved legacy `v0.0.1` `appearance.theme` and customized `startup.hotkey` during `v0.0.1 -> v0.1.0` TOML config migration (`AC-REL-01`).
- Fixed concurrent `publishSnapshot()` working-map clearing race via monotonic `entriesDirtySeq` fencing.
- Transitioned `IndexStatus` to `SourceStateReady` strictly after `publishSnapshot()` atomically commits the new generation.

## [0.0.1] - 2026-12-12

Initial public release of **DeziroMenu** with Native UI (`-tags mygo_nowebview`), user-owned `seekfs v1.12.1`-derived search engine, killable `deziromenu-extractor` worker, optional Windows NTFS privileged metadata helper (`IDX-005` / `AC-SEC-03`), Ubuntu 24.04.5 LTS + GTK 4.14.5 Docker verification, and initial Voidtools Everything comparison (`AC-REL-04`).
