# Changelog

All notable changes to DeziroMenu are documented in this file.

## [0.3.0-rc.4] - 2026-12-29

[Fourth v0.3.0 release candidate](docs/releases/v0.3.0-rc.4.md). The stable channel remains on v0.2.0.

- Upgrade Deziro UI Native to v0.10.5 and MyGo to v1.0.0-beta.17. All five Native themes use the MITNC-1.0 option. Sci-Fi joins FlatWhite, Liquid Glass, Cove and Folio. Saved themes and opacity levels carry over.
- Liquid Glass leaves the desktop sharp at every opacity. Settings sections and unselected result rows share the window tint. Only Cove requests system blur.
- Restore legible text in hover previews on light and dark backgrounds, including Cove and Folio.

## [0.3.0-rc.3] - 2026-12-28

[Third v0.3.0 release candidate](docs/releases/v0.3.0-rc.3.md) · [Idle memory and resume measurements](docs/benchmarks/v0.3-idle.md). The stable channel remains on v0.2.0.

- Release folded text buffers in the private Windows SeekFS worker, avoid periodic idle collections near the memory budget and shrink in-memory posting and term tables. Existing indexes keep their on-disk format.
- Share sorted application lists between search and Launchpad. Read Pinyin directly from a generated table and allocate event buffers on demand. Start opaque Windows themes without a transparent composition device. Coalesce transient Windows taskbar notifications and release pages used by late layout scans after the configured idle delay. The optional window teardown also waits for this delay so rapid reopenings can reuse the renderer.
- Reduce the built-in catalog to eight tools. The text toolbox now handles list comparison, regex extraction, JSON compaction and Markdown. Select files or paste paths to generate Markdown links, export CSV or convert Windows and WSL paths. Earlier installations and the individual SDK examples remain available.

## [0.3.0-rc.2] - 2026-12-26

[Second v0.3.0 release candidate](docs/releases/v0.3.0-rc.2.md). The stable channel remains on v0.2.0.

- Update DeziroUI Native to v0.8.4. Choose Cove for a teal, softly blurred window with floating cards, or Folio for an opaque paper surface, ruled rows and underlined tabs. Both include light, dark and system-following appearances.
- Apply the selected theme to search, Favorites, Launchpad, settings and dialogs. Keep FlatWhite as the default and preserve existing theme, color mode and window opacity on upgrade.
- Match Cove's blur region to the window on Windows and supported X11 desktops. Show a solid background when blur is unavailable, transparency is reduced or low performance mode is on. Use the active theme's corner radius when switching on Linux.

## [0.3.0-rc.1] - 2026-12-26

[First v0.3.0 release candidate](docs/releases/v0.3.0-rc.1.md). The stable channel remains on v0.2.0.

- Discover compatible single and multi-selection plugin actions in the context menu and Ctrl+K. Keep the selection scoped to the invocation. Review a rename plan, skip changed or conflicting files and undo the last batch in this session. Refresh the visible results after renames and undo while the directory watcher catches up.
- Ship [12 offline tools](docs/plugin-sdk/tools.md), including JSON and text comparisons, dates and time zones, paths, lists, Markdown, colors, images and project launchers. Show source, make isolated editable copies, try templates and inspect permission requests.
- Extend SDK v1 with linked forms, virtualized tables and grids, button groups, a public calculator keypad and contextual editor suggestions. Release removed hotkeys immediately and discard cancelled or revoked results.
- Reduce idle maintenance and unchanged state writes. Merge duplicate directory events, reconcile watch overflow, distinguish partial search availability and reuse standby acknowledgements.
- Keep scroll, selection and focus through view changes, limit speculative icon work, and keep dialog actions reachable on narrow windows. Preserve the final edits to opacity and idle time on close.
- See the [validation report](docs/preview/v0.3.0-validation.md) for the short idle comparison, regression coverage and untested configurations.

## [0.2.0] - 2026-12-20

[Stable release notes and upgrade guide](docs/releases/v0.2.0.md).

- Give compact and floating search an explicit window close button next to Expand. Hide through the same host action as the full window, including when pinned. Preserve the previous search when a temporary floating session ends.
- Upgrade DeziroUI Native to v0.8.2. Use the form's themed status badges for NTFS, indexing and onboarding, avoid a duplicate progress label and include the upstream dynamic backdrop fix.
- Bring directory search, multi-file actions, Space previews, Favorites, saved searches, snippets, quicklinks, commands, Lua plugins, CLI, MCP and the standalone picker to the stable channel.
- Upgrade from v0.1.10 or a v0.2.0 preview. Keep the two MIT theme recipes, GitHub Actions build provenance and the MITNC-1.0 application license.

## [0.2.0-rc.8] - 2026-12-20

[Eighth release candidate](docs/preview/rc.8.md). The stable channel remains on v0.1.10.

- Migrate to DeziroUI Native v0.8.1 with the two original MIT recipes from v0.8.0, FlatWhite and Liquid Glass. Use the matching desktop controls and remove the extra window and compositor tints. Set the initial glass opacity to the recipe default of 65%. Preserve the system color scheme and saved opacity when migrating old material settings.
- Adopt MITNC-1.0 (MIT + NO CLAUDE) for DeziroMenu and select the MITNC-1.0 option for DeziroUI Native. Distribute separate notices for the library and MIT recipes.
- Use native themed confirmation dialogs and fit search hints and index status to the available footer width.
- Refresh the launchpad when installed applications change and handle a Windows elevation request on explicit launch.
- Reduce temporary allocations in Windows SeekFS and Linux file indexing, filtering and ranking.

## [0.2.0-rc.7] - 2026-12-16

[Seventh release candidate](docs/preview/rc.7.md). The stable channel remains on v0.1.10.

- Cover native taskbar minimization on Windows. Stop cloning hidden UI state and reduce work in keyboard and taskbar callbacks. Switch the hidden menu, idle daemon and privileged controller to pressure-driven Go collection with a bounded memory allowance.
- Transfer a cancellable standby deadline to the connected daemon. Avoid waking the menu for a second cleanup request, reconnecting solely for maintenance or repeatedly trimming idle workers. Defer retries after a lost connection until the next reveal. Keep the configured delay, unload preference and compatibility with older daemons.
- Keep floating search detached when switching to the launchpad. Preserve Tab navigation on Commands and Favorites. Add query hints, completion and a clear button, and fix quick-access contrast.
- Keep focus in the calculator editor and add an interactive keypad. Support numbered snippet fields, defaults, choices, mirrors, transformations, previews and an optional insertion point.
- Improve WSL identification, allow persistent source overrides and start Windows console applications with interactive input and output.
- Recheck online on every manual update request. Use the official release feed for previews when the API is rate limited. Preserve checksum and GitHub build provenance verification.

## [0.2.0-rc.6] - 2026-12-16

[Sixth release candidate](docs/preview/rc.6.md). The stable channel remains on v0.1.10.

- Prioritize exact names, stems and prefixes ahead of substring matches. Fix filtering, sort direction and result order while scrolling in SeekFS and the Linux engine. Limit memory used by common Windows queries.
- Pick a directory from the search box. Customize the filter bar in Settings or declare filters in plugins and Lua commands.
- Open temporary floating search with Ctrl+Alt+Space in taskbar mode. Preserve ordinary search state, isolate portable window preferences and avoid spurious activation on X11.
- Scroll long previews continuously with a virtual list. Switch between source and rendered Markdown, static SVG, a Typst subset and formatted JSON.
- Add removable quicklink, snippet and command examples. Move plugin management into Settings, localize preview labels and replace four bundled teaching entries with an offline scientific calculator. Existing installations are preserved.

## [0.2.0-rc.5] - 2026-12-16

[Fifth release candidate](docs/preview/rc.5.md). The stable channel remains on v0.1.10.

- Track standby for each private Windows SeekFS worker independently. Retry only unconfirmed workers with increasing delays. Recheck the worker identity before unloading it.
- Keep the idle heap responsive to memory pressure without periodically faulting cold pages back in. Restore the previous runtime settings before queries or index maintenance.
- Return a sleeping engine to its previous standby policy after a one-shot CLI or MCP search. Interactive searches cancel that return.
- Give each Windows portable data directory its own NTFS consent, controller and protected index directory. Preserve the installed profile and existing index format.

## [0.2.0-rc.4] - 2026-12-16

[Fourth release candidate](docs/preview/rc.4.md). The stable channel remains on v0.1.10.

- Browse the launchpad, folders, search results and Favorites with the arrow keys. Space opens the DeziroUI viewer and closes it again. Text input preserves multi-word queries and IME composition.
- Favorites uses the settings sidebar and search list. Dialogs inherit the selected theme and editors respect the configured type size. Keep settings controls mounted and reuse the save timer during a slider drag.
- Preview application details, folder entries, document text, source files, image thumbnails and ZIP names. The bundled Full Preview example delegates to the host viewer without requesting file access.
- Keep usable NTFS snapshots searchable while recovering from a gap in the USN journal. Show progress and surface real failures, including a blocked index replacement. Avoid concurrent access to mutable recovery counters during searches.
- Clear keyboard focus on hidden Windows panels so a caret timer stops waking the UI. Preserve the existing memory and search service policies.

## [0.2.0-rc.3] - 2026-12-15

[Third release candidate](docs/preview/rc.3.md). The stable channel remains on v0.1.10.

- On Windows, an idle garbage collection could bring thousands of pages back into the launcher's working set about two minutes after hiding it. A hidden panel now collects in response to memory use after its normal cleanup. Opening the panel restores the previous settings.
- The change follows the existing working-set setting. It leaves the search service, index format, Linux memory policy and user configuration unchanged.
- Added a read-only Windows sampler and tests for quick reopen, repeated requests, memory pressure and restoration of custom runtime settings.

## [0.2.0-rc.2] - 2026-12-15

[Second release candidate](docs/preview/rc.2.md). The stable channel remains on v0.1.10.

- Favorites and Commands now have separate top-level tabs. Add a favorite without leaving the current results or restarting a file query. Filter favorites by type or pin them to the launchpad. Returning from the command tab restores the previous search.
- The compact command collapses the window immediately. The arrow beside the search field expands it. Typing keeps the first character when the panel expands.
- Launchpad rows share the actual space above the pager. Folder grids center small groups. Settings actions and dialogs use the current theme and font size.
- An offline creation guide includes quicklink, snippet and Lua examples and a starter plugin project. Five bundled plugins can be reviewed and installed individually. Each starts disabled with no grants.

## [0.2.0-rc.1] - 2026-12-15

[First release candidate](docs/preview/rc.1.md). Stable installations stay on v0.1.10. This build keeps Beta.4 data formats and permissions. Tests cover native multi-file drag between separate processes on Windows, X11 and nested Weston.

- Switch between compact search and the full launcher, find commands with `>`, and open actions with Ctrl+K. Save searches, favorite stable targets and repair broken paths.
- Search inside a folder, copy native file references, drag multiple results and preview documents or images in a temporary worker. Open unindexed folders one level at a time.
- Create Quicklinks and snippets, review HTML bookmarks before import and opt into local usage order per link. Template expansion and clipboard access require user actions.
- Run on-demand MoeLua commands and local plugins with host-rendered forms, scoped grants and cancellation. Include the SDK, example plugins and a separate worker in each installer.
- Add a user-scoped menu API, CLI command discovery, a one-shot selector and local MCP over stdio. Data access and command invocation start disabled.
- Pause idle Windows SeekFS replay independently of cache cleanup, bound journal processing and preserve the ordinary service across searches. Improve Linux index recovery, X11 gestures and panel placement.
- Check preview channels, package order and GitHub Actions provenance before updating. Stable users must opt into previews, with a manual first install from v0.1.10. See [verification and platform limitations](docs/preview/verification.md).

## [0.1.10] - 2026-12-14

- Keep private Windows search workers open when the panel is hidden. Pause USN replay, directory refresh and document extraction, then catch up on changes when searching again.
- Honor the search memory cleanup setting independently of low memory and low performance modes. Background status checks leave paused workers asleep.
- Fold NTFS changes directly into packed records. Use WAL size, overlay and deletion thresholds to schedule full rewrites instead of rewriting a dirty volume every 30 minutes.
- Retire the previous private NTFS controller after a Windows upgrade. The next launch requests a fresh UAC grant and reuses the disk index.

## [0.1.9] - 2026-12-14

- Reduce Windows indexing memory by packing NTFS records in batches, sharing directory prefixes and reusing name ranks. Existing disk indexes remain compatible.
- Speed up document searches by grouping common directory exclusions, validating mapped dictionaries in temporary views and checking large sections in chunks. Windows content search shows the first 12 relevance results early and allows up to 30 seconds for a cold start.
- Add an autosaved background release delay in Performance settings. On Windows, pause NTFS replay and unload idle document and directory workers. Low memory mode also unloads the NTFS worker while keeping the elevated session available.
- Refresh NTFS status after elevation and distinguish a usable content delta from a failed file index. Avoid replaying the last journal record repeatedly.
- Verify official Windows updates against the GitHub Actions Sigstore bundle before shutting down. Users on v0.1.8 should install this release manually once.

## [0.1.8] - 2026-12-13

- On Windows, release idle seekfs working sets while keeping incremental updates active. Avoid repeatedly subscribing to index events on both platforms.
- Keep index status pending during startup and content reconciliation. Allow 10 seconds for file searches and 20 seconds for document content.
- Disable Windows backdrop blur at zero Liquid Glass opacity and keep the taskbar button in place during Explorer activation.
- Decode icons off the UI thread and prefetch the next launchpad page. Tab switches between search and launchpad by default, with an opt-out in startup settings.
- Choose a font size in pixels, use a more compact layout or enable low performance mode in performance settings. Existing font scaling and reduced motion preferences migrate automatically.

## [0.1.7] - 2026-12-13

- Windows uses seekfs for ordinary directories, NTFS volumes and selected document roots. The primary launcher requests UAC once if necessary. Its elevated service survives app exit by default.
- Linux keeps DZN2 and inotify. Cached startup reconciles offline edits, and content readiness follows publication of a searchable snapshot.
- Reduced idle work, added per-process diagnostics and corrected Liquid Glass opacity, taskbar placement, launcher reflow and 2×2 folders.
- Empty searches show recent files subject to history and privacy settings.
- GitHub Actions signs release provenance and the checksum list. Windows installers have no Authenticode signature. Verify the download and install manually.

## [0.1.6] - 2026-12-13

Zero full-rescan restarts (instant `DZN2` disk cache + incremental USN journal replay), zero UI rebuilds on live scan/content progress updates, authentic unfocused-blur Liquid Glass & `deziro-ui` themed `uikit.Select` dropdowns, dynamic multi-row Launchpad resize, native Windows Taskbar Residency, guaranteed foreground Z-order on summon, and leaner background memory.

### Fixed (Architecture, Engine & Performance)
- **Instant Disk Cache Startup — Zero Full Rescan on Restart (`internal/engine/core`):**
  - Persists `NTFSCheckpoint` (`JournalID`, `NextUSN`, `VolumeSerial`), `LastMode`, and `LastIndexedCount` in `engine_state.json`; on restart, immediately serves valid mmap'd `DZN2` shards in `SourceStateReady` (0 ms startup!) and catches up NTFS deltas incrementally via `FSCTL_READ_USN_JOURNAL` instead of re-scanning the entire drive.
- **Smooth Scan & Content Extraction Progress (`scanning → committing → ready`, `extracting → ready`):**
  - Added `IndexStatus.Stage`, single-pass streaming SHA-256 while writing `.dzn` v2 shards, immediate `SourceStateReady` broadcast BEFORE async GC/trim, and live throttled content extraction progress (`正在构建正文索引 · 已提取 X / 待提取 Y` → `正文索引就绪 · 已提取 N 篇文档`) across both the Content search tab and Settings.
- **Zero Full-Tree Rebuilds on Numeric Progress Updates (`internal/appcore`, `internal/ui/mygo`):**
  - Split `ViewModel.StructuralRevision` from telemetry `Revision` and bound live scan/content/search/toast counts to dedicated leaf `ui.Signal`s so ticking numbers NEVER rebuild the UI shell or close/shift open dropdowns and context menus (`TestNumericScanUpdatesNeverCloseDropdownOrRebuildShell`).
- **Lean Background Memory Across Engine & GUI (`internal/engine/core`, `cmd/deziromenud`, `internal/desktop`, `internal/ui/mygo`):**
  - Added automatic 15 s idle memory trim + leaner `GOGC` / `nameQueryCache` (4 MiB) in `deziromenud`, compact `48 px` / `6 MiB` icon cache (lazy 2-page prewarm) + `12 MiB` texture cache, and automatic hidden resource release on GUI hide even outside Low-Memory Mode.

### Fixed & Added (Visuals, Launchpad, Taskbar & Window Activation)
- **Authentic Liquid Glass (Blur Stays Active When Unfocused) & Themed `uikit.Select` (`theme.go`, `cmd/deziromenu`, `settings_view.go`, `launchpad_view.go`):**
  - Switched Windows 11 Liquid Glass from DWM `DWMSBT_TRANSIENTWINDOW` (which drops blur on unfocus) to `SetWindowCompositionAttribute` translucent blur + `glass.Glass` specular optics so Liquid Glass stays blurred even when unfocused.
  - Replaced flat hand-drawn gray select triggers with authentic themed `deziro-ui` `uk.Select` / `uk.SearchSelect` widgets across all materials.
- **Dynamic Launchpad Rows on Window Resize & Clean Partial Last Page (`launchpad_view.go`, `cmd/deziromenu`):**
  - Dynamically recalculates both `cols` AND `rows` on window resize (`640 → 960` height grows rows smoothly) and pads partial last pages to exact `cols`-column top-left alignment.
- **Native Windows Taskbar Residency & Compact Folder Submenu (`cmd/deziromenu`, `launchpad_view.go`):**
  - Removed the fake floating taskbar pill (`dockPillWin`) in favor of genuine native Windows Taskbar Residency (`SkipTaskbar: false`, `AppUserModelID = "Deziro.DeziroMenu"`, `Left`/`Center` taskbar anchoring, minimize-to-taskbar on hide).
  - Collapsed per-folder Launchpad right-click items into a single compact `移入文件夹 ▸` (`Move to Folder`) submenu.
- **Guaranteed Foreground Z-Order on Summon (`internal/desktop/windows/foreground_windows.go`, `cmd/deziromenu`):**
  - Added Win32 `BringWindowToFront` (`AllowSetForegroundWindow` + `AttachThreadInput` + topmost toggle + `SetForegroundWindow`/`SetFocus`) so hotkey, tray, second-instance `--show`, and taskbar clicks always bring DeziroMenu cleanly to the very front.
- **Permanent CI Regressions (`tests/integration/regression_history_test.go`):** Expanded GitHub Actions CI suite to `REG-001`–`REG-046`.

## [0.1.5] - 2026-12-13

Authentic `deziro-ui` Liquid Glass controls, zero-lag MFT/walk live scan progress & counting-sort `DZN2` low-RAM builds, real `memory.trim` RAM reduction, guaranteed Tray Quit & Auto-Updater process cleanup, synced Search+Launchpad aliases, fully configurable in-app shortcuts, and docked Taskbar Resident Left/Center mode.

### Fixed (Critical Engine, Lifecycle & Auto-Updater)
- **Live Scan Progress Never Stuck at 0 (`internal/engine/ntfshelper/volume_windows.go`, `internal/engine/core`, `internal/appcore`):**
  - `ntfshelper` now streams `ProgressScanned` updates during Phase 1 MFT `FSCTL_ENUM_USN_DATA` (every 4,000 records / 250 ms) and `walkDirCompact` emits immediate start & 200 ms progress ticks; `AppCore` pairs persistent IPC subscription with a `500 ms` active-scan poller so scan progress always displays live.
- **Low-CPU / Low-RAM NTFS Privileged Mode & Counting-Sort `DZN2` (`internal/engine/ntfshelper`, `internal/engine/core/dzn2.go`):**
  - Checks `excludePaths` BEFORE directory ACL verification and inherits verified parent directory permissions (cutting hundreds of thousands of redundant Win32 handles/Defender hooks on `C:\`).
  - Replaced `map[uint32][]uint32` trigram slice growth in `WriteDZN2ShardFromCompact` with a 2-pass flat counting-sort slab, slashing peak build RAM and GC CPU.
- **Effective Engine Memory Trim (`internal/engine/core/engine.go`, `settings_view.go`):**
  - `Engine.TrimMemoryWithParams` now purges query & snippet caches, drops idle snapshots/entries and idle extractor workers, runs two `runtime.GC()` passes + `debug.FreeOSMemory()` (decommitting heap pages back to Windows) + `TrimProcessWorkingSet()`, plus adds **"立即清理引擎内存" (`Trim Engine Memory Now`)** in Settings.
- **Tray Quit & Auto-Updater Process Termination (`cmd/deziromenu`, `internal/updater/upgrade_windows.go`, `packaging/windows/deziromenu.nsi`):**
  - Windows `deziromenu.exe` now binds GUI-spawned `deziromenud.exe` to a Win32 Job Object (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) and force-terminates after graceful shutdown timeout so Tray -> Quit leaves ZERO orphaned scanner processes.
  - Auto-updater `PrepareAndLaunchUpgrade` now runs `StopWrites -> CommitCheckpoint -> StopEngine -> StopAllHelpers` (Toolhelp `TerminateProcess` for sibling binaries with zero console flash) `-> ShellExecuteW` detached NSIS launch `-> QuitSelf`, and `deziromenu.nsi` cleanly closes lingering processes before overwriting files.

### Fixed & Added (UI, Launchpad, Search & Taskbar)
- **Authentic `deziro-ui` Liquid Glass & Zero Flat White Boxes (`theme.go`, `settings_view.go`, `launchpad_view.go`, `modals.go`):**
  - Replaced opaque `#ffffff` secondary button surface fills with translucent Liquid Glass surface tokens and authentic `uikit` controls across Settings, Launchpad toolbar, Folder Overlay, Hidden Apps, and Modals.
  - Fixed mid-word wrapping in `Select` dropdowns (`MinWidth` + `SingleLine(true)`) and switched the UI Font Family picker to scrollable, searchable `uikit.SearchSelect`.
- **Launchpad & Search Polish (`internal/appcore`, `internal/ui/mygo`):**
  - **Alias Sync:** Search results and Launchpad tiles now display the exact same primary user Alias (`LaunchpadLabel`) synchronously upon edit.
  - **No Separate "Manual" Tab:** Manually added apps are classified naturally under **Windows** or **WSL** based on target/origin while preserving Edit/Delete actions.
  - **Dynamic Tile Width & Layout:** Changing `LaunchpadLabelMaxChars` dynamically recalculates tile width, columns, and `PageSize`.
  - **Pointer-Anchored Search `...` Menu & Arrow-Key Auto-Scroll:** Search `...` More Actions menu opens anchored to the clicked button/pointer, and `Up`/`Down`/`PageUp`/`PageDown`/`Home`/`End` automatically scroll `VirtualList` to keep the selected item visible.
- **All In-App Shortcuts Configurable (`internal/model`, `internal/persistence`, `settings_view.go`, `controller.go`):**
  - Added configurable bindings + live keycap recording + Reset Defaults for all 10 in-app shortcuts (`focus_search`, `scope_all/apps/files/content`, `reveal_item`, `copy_path`, `open_settings`, `toggle_pin`, `next_scope`).
- **Taskbar Resident Dock Pill & Left/Center Alignment (`cmd/deziromenu`, `settings_view.go`):**
  - Added `TaskbarPosition` (`left` / `center` / `auto`) and a frameless docked Taskbar Trigger Pill anchored to the selected taskbar position that slides DeziroMenu cleanly out from that exact edge.
- **CI Regression Coverage (`tests/integration/regression_history_test.go`):** Expanded permanent GitHub Actions CI regression suite to `REG-001`–`REG-036`.

## [0.1.4] - 2026-12-12

Critical NTFS helper connectivity & low-IO MFT fix, live directory/NTFS scan progress streaming, `DestroyWindowOnHide` process keep-alive fix, Taskbar Resident slide-out panel, UI Font Family selector, Tablet-style Launchpad Folder Overlay, and 12 real-world visual & UX polish fixes.

### Fixed (Critical Engine, Lifecycle & UX)
- **Elevated NTFS Helper Connection & Low-IO MFT (`internal/engine/ntfshelper`, `internal/engine/core`):**
  - Added Medium Mandatory Integrity Label (`S:(ML;;NW;;;ME)`) to the elevated `deziromenu-ntfs-helper.exe` Named Pipe SDDL alongside caller-SID DACL + `PIPE_REJECT_REMOTE_CLIENTS` + `ImpersonateNamedPipeClient`, fixing `ERROR_ACCESS_DENIED` from standard-user `deziromenud.exe` so NTFS helper status now flips to Ready automatically after UAC launch!
  - Memoized per-directory caller access checks in `BoundedFRNCache` (eliminating per-entry `CreateFileW` disk I/O storms during `FSCTL_ENUM_USN_DATA`), added `256 KiB` MFT batching with cooperative pacing, per-source concurrent-scan guards, drive-root volatile directory pruning, and overflow cooldowns.
- **Live Directory Walk & NTFS Scan Progress Streaming (`internal/engine/core`, `internal/appcore`, `internal/ui/mygo`):**
  - Streams live `Counts.Scanned` + active mode (`directory_walk` vs `ntfs_accelerated`) via throttled `250 ms` `EventIndexStatus` updates during both ordinary walk and NTFS MFT scans, displayed live in Search footer and Settings -> Search Locations & Index.
- **Low-Memory `DestroyWindowOnHide` Never Exits Process (`cmd/deziromenu/main.go`):**
  - Fixed root cause where destroying the render window terminated the main `deziromenu.exe` process; hiding now releases GPU/window resources while keeping the main process, system tray, and global hotkeys alive (`TestV014_DestroyWindowOnHideKeepsProcessAlive`).
- **Light-Mode Checkbox Contrast, Uniform Buttons & Zero Dropdown Bounce (`internal/ui/mygo`, `internal/appcore`):**
  - Fixed Light-mode checked checkbox fill (solid accent blue behind white checkmark in both Light & Dark modes).
  - Standardized identical button heights and borders across NTFS action cards, Launchpad batch-hide bar, and Launchpad toolbar icon buttons.
  - Replaced split Launchpad category/origin actions with atomic `ActionLaunchpadSetUnifiedFilter` + `inSync` signal guard eliminating dropdown ping-pong bounce (`TestLaunchpadDropdownNoPingPong`).
- **Lag-Free Icon Size / Font Scale / Label Length Sliders (`internal/ui/mygo`):**
  - Dragging `LaunchpadIconSize`, `FontScale`, or `LaunchpadLabelMaxChars` updates only lightweight numeric previews mid-drag and commits via `220 ms` trailing debounce — zero UI freezes or mid-drag grid/font-atlas rebuilds (`TestSlidersRapidDragNoFreeze`).
- **Distinct True Liquid Glass vs Frosted Acrylic (`internal/ui/mygo/theme.go`, `cmd/deziromenu/main.go`):**
  - Tuned `liquid_glass` with high optical clarity, bright specular refraction highlights, and `mygo.VibrancyGlass` / `glass.Glass` so it is unmistakably distinct from matte frosted `acrylic`.

### Added
- **Taskbar Resident Mode & Taskbar Slide-Out (`internal/desktop`, `internal/appcore`, `cmd/deziromenu`, `settings_view.go`):**
  - Opt-in **"常驻任务栏" (`TaskbarResident`)** in Settings -> Startup keeps DeziroMenu on the taskbar and anchors/slides the panel directly from the real Windows taskbar edge (`SHAppBarMessage(ABM_GETTASKBARPOS)` + `SPI_GETWORKAREA`).
- **UI Font Family Selector & Adjustable Launchpad Label Length (`internal/desktop`, `internal/persistence`, `settings_view.go`, `launchpad_view.go`):**
  - Enumerates installed system fonts (`HKLM`/`HKCU` Fonts on Windows, system font dirs on Linux) in Settings -> Appearance (`Follow System` + installed families).
  - Compact default Launchpad icon label max length (`12` chars, adjustable `6–28`), displaying user **Alias** directly under the Launchpad icon and sorting folders alphabetically alongside apps.
- **Tablet-Style Launchpad Folder Overlay & Auto-Focused Search (`launchpad_view.go`, `modals.go`):**
  - Centered glass/themed folder card with icon grid (click to launch, right-click to remove), direct click-to-rename title, `1×1`/`2×1`/`2×2` size switcher, and top-right Ungroup icon + single Close button.
  - Summoning Launchpad (`--launchpad`, `Double Alt`, Tray, or switching tabs) automatically focuses the Launchpad search input for instant type-to-filter.
- **GitHub Actions CI & Permanent Historical Regression Suite (`.github/workflows/ci.yml`, `docs/ci-regression-policy.md`, `tests/integration/regression_history_test.go`):**
  - Automated `windows-latest` & `ubuntu-24.04` (GTK4 + Xvfb) CI running `-race` tests, AST i18n audit, `REG-001`–`REG-025` historical bug regressions, 10-binary PE `.rsrc` icon & `WINDOWS_GUI` verification, zero-WebKitGTK `ldd` check, and multi-arch `.deb` builds on every push and PR.

## [0.1.3] - 2026-12-12

Real-world UX polish, drag-and-drop Launchpad folders, unified hover actions & conflict-free search filters, true `0%–100%` transparency with lag-free continuous sliders, automatic Windows vs WSL categorization, live NTFS auto-switch, embedded Windows PE icons on every executable & installer, and SHA-256 Authenticode code signing.

### Added
- **Launchpad Drag-and-Drop Folders (`internal/model`, `internal/persistence`, `internal/appcore`, `internal/ui/mygo`):**
  - Drag one app onto another to create a folder, or drop apps onto existing folders; folders persist in `AppsState.Folders` (`1×1`, `2×1`, and `2×2` grid sizes).
  - Click any folder to open the themed **Folder Overlay** with inline rename, `1×1` / `2×1` / `2×2` size switcher, app launch & remove (auto-dissolves when `<= 1` app remains), and ungroup.
- **Windows PE Icons & VersionInfo on ALL 5 Executables + Installers (`scripts/gen_winres.go`, `scripts/verify_winres.go`):**
  - Pure-Go COFF `.syso` generator embeds `packaging/icons/deziromenu.ico` (`RT_ICON` + `RT_GROUP_ICON`) and Win32 `VS_VERSIONINFO` (`ProductName`, per-binary `FileDescription`, `FileVersion=0.1.3.0`) into both `amd64` and `arm64` builds of `deziromenu.exe`, `deziromenud.exe`, `deziromenuctl.exe`, `deziromenu-extractor.exe`, and `deziromenu-ntfs-helper.exe`, plus NSIS installer/uninstaller icons — every DeziroMenu process displays its icon in Windows Explorer and Task Manager.
- **Windows Authenticode Code Signing (`scripts/sign-windows.ps1`):**
  - Signs all 5 Windows executables (`amd64` & `arm64`) and both NSIS installers with SHA-256 Authenticode + RFC 3161 SHA-256 timestamping (`signtool.exe` with `Set-AuthenticodeSignature` fallback).
  - Supports commercial CA/EV certificates via `DEZIRO_SIGN_PFX` / `DEZIRO_SIGN_PASSWORD` or `DEZIRO_SIGN_THUMBPRINT`, and generates/reuses a dedicated RSA-3072 SHA-256 certificate (`CN=DeziroMenu Code Signing, O=Deziro Project`) stored outside git when no commercial cert is supplied, exporting public `DeziroMenu-CodeSigning.cer`.
- **Live Search & Indexing Progress Indicator:** Displays inline search progress (`正在搜索…` → `找到 N 项 · X ms`) and active indexing status (`正在索引 <root> (N 项)…`).
- **Real Windows vs WSL App Detection & Auto-Categorization:** Reads `HKCU\Software\Microsoft\Windows\CurrentVersion\Lxss\*` (`DistributionName`, zero subprocesses) and parses Start Menu `.lnk` targets (`wslg.exe` / `wsl.exe` / `\\wsl$` / `(Distro)` suffix), automatically categorizing Windows and WSL apps out of the box.

### Fixed & Improved
- **Auto-Dismissing Toasts (`ToastSeq`):** Toasts now sit at bottom-center (never overlapping top toolbar buttons) and auto-dismiss cleanly after `2.8 s` (new toasts supersede older timers).
- **Clean Empty Search & Single-Row Launchpad Bar:** Removed the redundant empty-search hero banner; widened the Launchpad search input and unified controls into a single clean horizontal row.
- **Unified Hover Row Actions & Conflict-Free Search Filters:** Replaced mixed row buttons with a single uniform `deziro-ui` icon button style, distinct custom 24×24 SVG icons for every action, and hover reveal (`OnHover`). Context-aware search filters hide file-only chips in `Apps` scope, hide folders/media in `Content` scope, and enforce mutual exclusivity (`kind:file` vs `kind:folder`, time presets).
- **Search Scroll Stability & Seamless Pagination:** Clicking lower search results no longer resets scroll to the top (`TestSearchSelectLowerItemPreservesScroll`); removed `加载更多结果` and `显示所有应用` buttons in favor of showing all matching apps directly and automatic bottom-proximity pagination.
- **Top Bar & Tray Lifecycle:** Removed the Minimize button from the floating window; closing or hiding the window never quits DeziroMenu (only Tray → Quit exits).
- **100% Real `deziro-ui` Modals & Interactive Content Indexing:** Rebuilt all secondary modals (Manage Categories, Add/Edit Portable App, Hidden Apps Manager, Set Alias, Content Indexing Setup, Folder Editor) with authentic `uikit` controls and fixed every toggle/checkbox/button in "启用正文内容索引" so changes persist and invoke `content.configure` immediately.
- **Lag-Free Continuous Sliders & True `0%–100%` Opacity:** Made Opacity (`0–100`, step `1`), Icon Size (`28–64`, step `1`), and Threshold (`150–1000`, step `10`) smooth continuous sliders with debounced async persistence (`150 ms`, zero UI-thread `SaveConfig` stalls) and true `0%` transparent backdrop support (`[0.00, 1.00]`).
- **NTFS Acceleration Auto-Switch:** Changing default index mode to `ntfs_accelerated` or launching `deziromenu-ntfs-helper.exe` via UAC now live-probes the helper and automatically switches existing configured sources (e.g. `C:\`) onto NTFS acceleration with an auto-dismissing toast.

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
