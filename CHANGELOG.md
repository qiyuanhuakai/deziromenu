# Changelog

All notable changes to DeziroMenu are documented in this file.

## [0.1.2] - 2026-12-12

Real-world UX polish overhaul, **10.8× faster / 10.1× lower-heap** ordinary-walk indexing with zero-rebuild live delta overlay, rate-limit-free GitHub auto-updater, Low-Memory Mode, and repo-wide AST i18n enforcement.

### Performance & Memory Breakthrough (Ordinary Directory Walk & Low-Memory Mode)
- **Zero-Syscall Windows Batched Walk (`internal/engine/platform/walk_windows.go`):** Switched Windows directory traversal to Win32 `FindFirstFileExW` (`FindExInfoBasic` + `FIND_FIRST_EX_LARGE_FETCH`), eliminating per-file `CreateFileW`/`GetFileInformationByHandle`/`CloseHandle` syscalls.
- **Pointer-Free Compact Walk & Cooperative Pacing (`internal/engine/core/compact_walk.go`):** Streams 48-byte zero-pointer `CompactWalkRecord` + flat name arena directly into zero-copy `DZN2` shards without hydrating giant Go maps; runs background scan threads at `THREAD_PRIORITY_BELOW_NORMAL` with cooperative pacing and sensible editable drive-root volatile exclusions (`$Recycle.Bin`, `Windows\WinSxS`, `Windows\Temp`, `AppData\Local\Temp`, etc.).
  - **Measured on 13,414-file GOROOT NTFS walk:** `4.457 s → 411 ms` (**10.8× faster**), live heap `11.10 MiB → 1.10 MiB` (**10.1× lower**), total allocs `32.35 MiB → 5.16 MiB` (**6.3× fewer**), `DZN2` disk `1.01 MiB`.
- **In-Memory Delta Overlay + Deferred Compaction (`internal/engine/core/delta.go`, `delta_engine.go`):** Live watcher churn updates a tiny in-memory delta overlay (`maskedDocIDs` + `upserts`) queried alongside the mmap'd `DZN2` base shard — **zero full-shard re-hydration and zero full `.dzn` rewrites per file event** (`50k` base + `500` rapid churn writes: `shardRebuilds = 0`, `heapDelta = 0.52 MiB`). Compaction defers until `>= 4096` changes, 5 min idle, or clean shutdown.
- **Low-Memory Mode & `memory.trim` IPC (`internal/protocol`, `internal/engine`, `internal/appcore`, `internal/ui/mygo`, `cmd/deziromenu`):**
  - Added opt-in **Low-Memory Mode** in Settings with 4 granular toggles: **Destroy Render Window on Hide**, **Trim Process Working Set on Hide**, **Trim Search Engine Memory on Hide** (`memory.trim` IPC trimmed live `deziromenud` Working Set `51.7 MiB → 1.33 MiB`, **39× drop**), and **Software Rendering** (restart required).

### Added & Improved
- **Real Live Hotkey Recording & Clean Keycaps (`internal/desktop/windows/keyboard_hook_windows.go`, `settings_view.go`):**
  - Removed the redundant Key dropdown and noisy `已生效` (`Active`) badge; keycaps show clean **`双击 Ctrl`** / **`长按 Alt`** / **`Alt+Space`** (`Double Ctrl` / `Hold Alt` / `Duobla Ctrl` / `Tenu Alt`) with **no `(350ms)` suffix**.
  - Clicking a hotkey keycap starts REAL live global capture via Windows `WH_KEYBOARD_LL` (captures standalone modifiers for `double_tap`/`long_press` or key combos for `combo`; `Esc` cancels).
- **100% Real `deziro-ui` Controls, Top Bar Cleanup & Zero Settings Scroll-Jump:**
  - Every search input (`k.ClipboardSearch` / `k.SearchField`), icon button (`uikit.IconButton`), dropdown (`k.Select`), slider (`uikit.Slider`), toggle (`uikit.SettingsToggleField`), disclosure (`controls.Disclosure`), and context menu (`uikit.AttachContextMenu`) uses authentic `deziro-ui` themed widgets.
  - Persistent signals & stable `ScrollView` eliminate scroll jumps/reflashes when clicking Settings switches or checkboxes (`TestSettingsScrollPreservedOnToggleClick` PASS).
  - Cleaned top bar: removed Light/Dark toggle & Diagnostics button; added **Pin / Unpin Window** (`win.SetAlwaysOnTop` + prevents blur-hide while pinned).
  - Added **Opacity slider (20%–100%)** for translucent materials, **Launchpad Icon Size slider (28–64 px, default 40 px)**, **Export Diagnostics Report (JSON)** inside Settings, and **one-click UAC Admin Launch** + clear instructions for Windows NTFS Privileged Helper.
- **Launchpad & App Management Polish (`internal/appcore`, `internal/ui/mygo/launchpad_view.go`, `modals.go`):**
  - Auto-seeds default filename-only search source (`C:\` on Windows, `$HOME` on Linux) on first startup without noisy startup banners.
  - **Windows vs WSL Origin Detection:** Filter Launchpad & Hidden Apps by `All` / `Windows` / `WSL` / `Manual` with subtle `WSL` badges.
  - **Zero-Lag First-Visit Icons:** Non-blocking `IconCached` render path backed by background `PrewarmAppIcons`.
  - **Multi-Select Batch Hide**, **Searchable Multi-Select Hidden Apps Manager**, **Set Aliases** right-click action (indexed across both Search and Launchpad), and **Portable-First Add App Dialog** (native file picker `.exe`/`.lnk` + collapsible Advanced Options disclosure).

### Fixed
- **GitHub Updater HTTP 403 Rate-Limit Immunity & Double-`v` Bug (`internal/updater`):**
  - Switched primary update check to rate-limit-free `https://github.com/qiyuanhuakai/deziromenu/releases/latest` HTTP redirect + `SHA256SUMS.txt` download; `api.github.com` is now best-effort enrichment only and HTTP 403/429 is silently ignored.
  - Normalized version strings (`NormalizeVersion`) and removed duplicate `"v"` prefix so Settings renders **`v0.1.2`** (never `vv0.1.2`).
- **All Missing i18n Keys & Repo-Wide AST Audit (`internal/i18n/audit_test.go`):**
  - Fixed all 12 missing translation keys (including `toast.copied_command` that produced `%!(EXTRA ...)`) and added `TestRepoI18nKeysAndFormatVerbs` verifying all **341 call sites** across `internal/` and `cmd/` for key existence and exact printf verb parity across `zh-CN`, `en`, and `eo`.

## [0.1.1] - 2026-12-12

Custom `dezirclip`-style frameless top bar, single unified Search | Launchpad window, authentic `uikit` Settings controls, non-scrolling 6×4 Launchpad with true O(1) `21.2 µs` paging, Follow-System defaults with Win32 `GetUserDefaultLocaleName` + dynamic localized tray menu, and `-H=windowsgui` + `CREATE_NO_WINDOW` fixing console window startup.

## [0.1.0] - 2026-12-12

Deziro-series icon redesign, 4 Surface Materials × Light/Dark (`ui-presets v0.6.3` + `mygo/plugins/glass`), `zh-CN`/`en`/`eo` i18n, Dual Gesture Hotkeys (`Double Ctrl` / `Double Alt` / `Long-Press`), GitHub Releases Auto-Updater, compact binary zero-copy `.dzn` v2 index (`14.8×` smaller disk & lower Working Set than Voidtools Everything at 10k entries), and multi-arch installer-only distribution.

## [0.0.1] - 2026-12-12

Initial public release of **DeziroMenu** with Native UI (`-tags mygo_nowebview`), user-owned `seekfs v1.12.1`-derived search engine, killable `deziromenu-extractor` worker, optional Windows NTFS privileged metadata helper (`IDX-005` / `AC-SEC-03`), Ubuntu 24.04.5 LTS + GTK 4.14.5 Docker verification, and initial Voidtools Everything comparison (`AC-REL-04`).
