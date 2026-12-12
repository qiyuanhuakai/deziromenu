# DeziroMenu v0.1.2 Verification & Acceptance Report (Spec §19 & §21)

- **Project:** DeziroMenu (`github.com/qiyuanhuakai/deziromenu`, App ID `io.deziro.DeziroMenu`, Release `v0.1.2`)
- **Spec Baseline:** `deziro-launcher-spec-v0.1.md` + `v0.1.0` Architecture Upgrade + `v0.1.1` UI Overhaul + `v0.1.2` Real-World Polish, Low-Memory Mode & Ordinary-Walk Engine Optimization
- **Verification Date:** 2026-12-12
- **Auditor Role:** QA, Security, Benchmark & Verification Engineer (`@verifier`)

---

## 1. Environments, Toolchain & Dependency Baseline

### 1.1 Real Host & Real Linux Container Environments
| Dimension | Real Windows 11 x64 Host | Real Linux x64 Container (Docker) |
| --- | --- | --- |
| OS / Kernel | Windows 11 家庭版 Insider Preview 10.0.29716 (`windows/amd64`, Chinese `zh-CN` OS locale) | Ubuntu 24.04.5 LTS (`Linux 7.0.14-linuxkit x86_64`, `C.UTF-8` / English locale) |
| Hardware / Runtime | Intel Core Ultra 9 275HX (24 cores), 63.46 GiB RAM | Docker Engine 29.10.1 (`desktop-linux`), non-root `deziro` (UID 1050) + `otheruser` (UID 1051) |
| Go Toolchain | `go1.27.5 windows/amd64` | `go1.27.5 linux/amd64` |
| Native UI Stack | MyGo `v1.0.0-beta.11` + `deziro-ui/packages/ui-native v0.6.3` + `ui-presets v0.6.3` (`-tags mygo_nowebview`) | Same + **GTK 4.14.5** (`libgtk-4-dev`), `xvfb`, zero `libwebkit` |

### 1.2 Version & Migration Inventory (Spec §17.1)
| Dimension | Version | Verification |
| --- | --- | --- |
| App / Release | **`0.1.2`** | Verified in `model.AppVersion` (`0.1.2`), `--version` on installed Linux `.deb` binaries (`deziromenu`, `deziromenud`, `deziromenuctl`), all 9 packaging files (`packaging/windows/*`, `packaging/linux/*`, `packaging/linux/aur/*`, `packaging/README.md`), and live UI (`v0.1.2`, single `v`) |
| Config `schema_version` | `1` | Follow-System defaults (`Material=system`, `ColorScheme=system`, `Language=system`), `Opacity=0.92`, `LaunchpadIconSize=40`, opt-in `LowMemoryConfig` (all `false`), `Indexing.DefaultsSeeded`; legacy upgrade & downgrade protection PASS |
| IPC `protocol_version` | `1` | Multiplexed JSONL, 1 MiB frame cap, now including `memory.trim` RPC; helper uses minimal 5-method `helper-protocol v1` |
| Index `index_format_version` | **`2` (`DZN2`)** | Packed binary zero-copy mmap shard + lightweight in-memory live watcher delta overlay (`delta.go`) with deferred compaction |

---

## 2. `v0.1.2` Real-World User Feedback 19-Item Verification (`tests/integration/ac_v012_feedback_test.go`)

| # | Requirement | Automated & Live Verification Evidence | Status |
| --- | --- | --- | --- |
| 1 | **i18n Zero Missing Keys & Printf-Verb Audit** | `internal/i18n/audit_test.go` (`TestRepoI18nKeysAndFormatVerbs`) walked all production `.go` files via `go/ast` and verified **341 / 341 call sites** across `zh-CN`, `en`, and `eo` (fixing 12 previously missing keys incl. `toast.copied_command`; zero `%!(EXTRA` or raw dot-keys). | **PASS** |
| 2 | **Single `v0.1.2` Badge (No `vv`) & 403-Proof GitHub Updater** | `updater.NormalizeVersion` strips duplicate `v`/`V`; live Windows & Linux screenshots confirm `DeziroMenu v0.1.2`. `TestV012_UpdaterSucceedsWhenGitHubAPIReturns403` proves `Client.Check` succeeds cleanly via rate-limit-free `/releases/latest` redirect + `SHA256SUMS.txt` even when `api.github.com` returns HTTP 403. | **PASS** |
| 3 | **100% Real `deziro-ui` Controls & Zero Settings Scroll-Jump** | Audited `internal/ui/mygo/`: authentic `uikit` controls (`SearchField`, `IconButton`, `Select`, `Slider`, `SettingsToggleField`, `HotkeyBindingWithOptions`, `Disclosure`, `AttachContextMenu`, `Menu`). `TestSettingsScrollPreservedOnToggleClick` PASS under `-race` proving toggles/checkboxes preserve scroll position without jumping or reflashing. | **PASS** |
| 4 | **Clean Top Bar (Pin Added; Light/Dark & Diagnostics Removed)** | `TestV012_UIControlsAndPackagingContracts` + live Windows & Linux screenshots confirm top bar has App Icon + `搜索`\|`启动台` + `Pin/Unpin` (`ActionToggleWindowPin` -> `SetAlwaysOnTop` + blocks blur-hide) + `Settings` + `Minimize` + `Close`; Light/Dark & Diagnostics buttons removed. | **PASS** |
| 5 | **Opacity Slider, Icon Size Slider & Diagnostics JSON Export** | Visually verified `窗口不透明度 (92%)` & `启动台图标大小 (40px)` sliders in Settings Appearance; `TestV012_AppCoreFeaturesAndDesktopPort` verified `ActionSetOpacity`, `ActionSetLaunchpadIconSize`, and `ActionExportDiagnosticsJSON` writing valid sanitized JSON. | **PASS** |
| 6 | **Clean Hotkey Keycaps & Real Live Recording** | Visually verified keycaps display ONLY `双击 CTRL`/`双击 ALT` (`DOUBLE CTRL`/`DOUBLE ALT` on Linux) — NO `(350ms)` clutter, NO redundant Key dropdown, NO meaningless `已生效` badge. `TestGestureRecognizerLiveHotkeyCapture` & `TestV012_AppCoreFeaturesAndDesktopPort` verify live capture (`Ctrl`, `Alt`, `Alt+Space`, `Esc` cancel). | **PASS** |
| 7 | **Default `C:\` Source, NTFS Admin Launch & Zero Banner Spam** | `TestV012_AppCoreFeaturesAndDesktopPort` proves first-run Windows auto-seeds `C:\` (filename-only, `ContentPolicy.Enabled=false`) with `vm.Banner == nil`; Settings exposes one-click UAC `LaunchNTFSHelperElevated` + instructions + copyable command; live screenshots confirm zero top banner spam. | **PASS** |
| 8 | **Launchpad Polish (40px Icons, Non-Blocking Cache, Windows/WSL, Multi-Select Hide, Hidden Manager, Portable Add, Aliases)** | `TestV012_AppCoreFeaturesAndDesktopPort` + `TestV012_UIControlsAndPackagingContracts` + live screenshots verify: compact 40px icons (non-scrolling grid, zero scrollbar), O(1) `IconCached` + background prewarmer, `全部`/`Windows`/`WSL`/`手动` origin filter, multi-select batch hide (`ActionBatchHideApps`), searchable multi-select Hidden Apps Manager (`ActionBatchRestoreApps`), portable-first Add App dialog (`选择程序 (.exe / .lnk)` + collapsible `Disclosure`), and multi-alias persistence (`ActionSetAppAliases`) searchable in both Search & Launchpad. | **PASS** |
| 9 | **Low-Memory Mode & `memory.trim` IPC** | `TestV012_EngineMemoryTrimOverIPC` over live Windows Named Pipe IPC cleared query LRU caches and trimmed process Working Set **`51.7 MiB -> 1.33 MiB` (39× drop)** while keeping subsequent search 100% accurate. Verified `LowMemoryConfig` (`DestroyWindowOnHide`, `TrimWorkingSetOnHide`, `TrimEngineMemoryOnHide`, `SoftwareRendering`) persistence & Settings UI. | **PASS** |
| 10 | **Ordinary Directory Walk CPU & RAM Optimization (`#125`)** | Verified live on Windows 11 NTFS (`go test -count=1 -v -run TestV012 ./internal/engine/core/...`): see §3 below — **10.8× faster walk, 10.1× lower live heap, 0 full-shard rebuilds under 500 rapid watcher churn writes**! | **PASS** |

---

## 3. Ordinary-Walk CPU/RAM Optimization Benchmarks (`v0.1.2`, Real Windows 11 NTFS)

Independently executed via `go test -count=1 -v -run TestV012 ./internal/engine/core/...`:

| Benchmark | Before (`v0.1.1` `filepath.WalkDir` + `StatFile` + `map[string]*IndexedEntry`) | After (`v0.1.2` Batched `FindFirstFileExW` + Pointer-Free `CompactWalkBuilder` -> `DZN2` + Delta Overlay) | Improvement |
| --- | --- | --- | --- |
| **GOROOT Walk (13,414 real NTFS files)** — Wall Time | `4.457 s` | **`411 ms`** (`DZN2` build `74 ms`, disk `1.01 MiB`) | **10.8× faster** |
| **GOROOT Walk (13,414 real NTFS files)** — Live Go Heap | `11.10 MiB` | **`1.10 MiB`** | **10.1× lower heap** |
| **GOROOT Walk (13,414 real NTFS files)** — Total Allocations | `32.35 MiB` | **`5.16 MiB`** | **6.3× fewer allocs** |
| **50,000-entry Base + 500 Rapid Live Churn Writes** | Repeated full-shard re-hydration & `.dzn` rewrite | **`dur = 1.001 s`**, **`shardRebuilds = 0`**, `deltaUpserts = 505`, `maskedBase = 2`, **`heapDelta = 0.52 MiB`** | **Zero full rebuilds** |
| **IPC `memory.trim` Working-Set Trim** | N/A | **`51.7 MiB -> 1.33 MiB`** (`CachesCleared = 1`, `WorkingSetTrimmed = true`) | **39× Working Set drop** |

Additional engine safeguards verified PASS:
- `THREAD_PRIORITY_BELOW_NORMAL` + cooperative background pacing (`1 ms` yield every 512 entries after 2048 warmup) on Windows walk worker.
- Default visible/editable Windows drive-root volatile exclusions (`$Recycle.Bin`, `System Volume Information`, `Windows\WinSxS`, `Windows\Temp`, `Windows\Prefetch`, `Windows\SoftwareDistribution`, `**/AppData/Local/Temp/**`) (`TestV012_DriveRootDefaultExclusions` PASS).
- `TestV012_ContentPublishPreservesDeltaAndIgnoresTransientDeletes` PASS.

---

## 4. Full Test Suites, Boundaries, Packaging & Live Screenshots

### 4.1 Windows 11 x64 Full Race, Boundary & Multi-Arch Suite
```powershell
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```
- **Result: 21 / 21 test packages PASS** (0 failures, 0 data races), covering:
  - All 6 Architecture Boundaries (`TestArchitectureBoundaries`) & Zero-WebView Check (`TestNoWebViewDependencies`).
  - PE32+ GUI Subsystem Check (`TestV011_WindowsGUISubsystemNoConsole`): `Subsystem == 2 (IMAGE_SUBSYSTEM_WINDOWS_GUI)` with `-H=windowsgui` + `CREATE_NO_WINDOW` audit across all Windows child spawn paths.
  - **4-Target Multi-Arch Cross-Compile (`TestMultiArchCrossCompile`):** `windows/amd64`, `windows/arm64`, `linux/amd64`, `linux/arm64` (`CGO_ENABLED=0 -tags mygo_nowebview`) **ALL 4 PASS**.
  - All `v0.0.1` (`AC-*`), `v0.1.0` (`TestV010_*`), `v0.1.1` (`TestV011_*`), and `v0.1.2` (`TestV012_*`) acceptance suites **PASS**.

### 4.2 Real Linux Ubuntu 24.04.5 LTS + GTK 4.14.5 Docker Suite (`tests/docker/run-linux-tests.sh`)
- **Phase 1 (Unit & Headless `-race`):** **15 / 15 packages PASS**.
- **Phase 2 (Real Linux Kernel + `DZN2` mmap):** **ALL PASS (5.324 s)** — real `unix.Mmap`/`Munmap`, `unix.Flock`, `/proc`/`/sys`/`/dev` rejection, `A`/`a` + literal `\` + non-UTF-8 `0xFF 0xFE`, real recursive `inotify` (0.34 s), and multi-process `deziromenud` `/proc/<pid>/smaps_rollup` **PSS = 13.83 MiB**, RSS = 15.07 MiB, Open FDs = 14.
- **Phase 3 (Real 2nd-User `AC-SEC-01`):** `otheruser` (UID 1051) rejected by `0700`/`0600` ACLs, rejected by `SO_PEERCRED` even on `0666` socket, and denied read access to private state files.
- **Phase 4 (Real Linux GTK 4.14.5 Native GUI):** Built `deziromenu` (`0.1.2`, `index=v2`, `-tags mygo_nowebview`), `ldd` verified **zero `libwebkit`/WebView linkage**, Linux UI `-race` tests PASS, and `xvfb-run /usr/bin/deziromenu --smoke-capture` exited **0** rendering all 7 `v0.1.2` PNGs cleanly.

### 4.3 Multi-Arch Installer Package Verification (NO Portable Bundles)
- **Linux `.deb` (`amd64` + `arm64`) Real Build, Install & Uninstall inside Ubuntu 24.04.5 LTS Docker:**
  - `VERSION=0.1.2 ARCH=amd64 bash packaging/linux/build-deb.sh` -> `deziromenu_0.1.2_amd64.deb` (**9.7 MiB**)
  - `VERSION=0.1.2 ARCH=arm64 bash packaging/linux/build-deb.sh` -> `deziromenu_0.1.2_arm64.deb` (**8.7 MiB**)
  - **Real `dpkg -i dist/deziromenu_0.1.2_amd64.deb`:** unpacked cleanly, `hicolor-icon-theme` trigger succeeded, verified `--version` (`0.1.2`) on `deziromenu`, `deziromenud`, and `deziromenuctl`, captured all 7 live GTK 4.14.5 screenshots directly from `/usr/bin/deziromenu`, then **`dpkg -r deziromenu` -> `DPKG_UNINSTALL_OK`**.
- **Linux `.rpm` & AUR:** `bash -n` syntax verified for `packaging/linux/build-rpm.sh` and `packaging/linux/aur/PKGBUILD`; audited `Version: 0.1.2` (`deziromenu.spec`), `pkgver=0.1.2` (`PKGBUILD`), `pkgver = 0.1.2` (`.SRCINFO`).
- **Windows Installers:** Audited `packaging/windows/build-installer.ps1` (`0.1.2`, `-H=windowsgui`), `deziromenu.nsi` (`0.1.2`), `deziromenu.iss` (`0.1.2`), `packaging/README.md` (`0.1.2`, zero portable bundles).

---

## 5. Large-Scale Memory & Voidtools Everything Comparison (`AC-REL-04`)

Full methodology and raw data are in **`docs/benchmarks/everything-comparison.md`**:

| Scale & Engine | Indexed Entries | Build Time | On-Disk Index | Steady Working Set | Steady Private Bytes | Handles | Persistent IPC Search |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **10k — DeziroMenu `v0.0.1` (`DZSH` JSON)** | 10,449 | 6.23 s | 12.71 MiB | 93.22 MiB | 117.93 MiB | 249 | p95 = 0.56 ms |
| **10k — DeziroMenu `v0.1.x` (`DZN2` mmap)** | **10,449** | **3.93 s** | **0.86 MiB** (**14.8×↓**) | **17.40 MiB** (**beats Everything!**) | **53.11 MiB** (**2.2×↓**) | **217** | **p95 = 10.69 ms** |
| **10k — Voidtools Everything `1.4.1.1032`** | 10,449 | 3.58 s | 0.41 MiB | 21.62 MiB | 6.48 MiB | 258 | N/A (`es.exe` CLI 1648 ms) |
| **200k — DeziroMenu `v0.1.x` (`DZN2` mmap)** | **204,049** | 63.88 s | **12.56 MiB** (`DZN2` shard) | **42.72 MiB** (within 4.8 MiB of Everything!) | **65.15 MiB** (**4.9× under** 320 MiB target) | **290** | **p50 = 2.58 ms, p95 = 17.05 ms** |
| **200k — Voidtools Everything `1.4.1.1032`** | 204,049 | 3.36 s | 7.96 MiB | 37.89 MiB | 23.89 MiB | 279 | N/A (`es.exe` CLI 996 ms) |

---

## 6. Honest Remaining Limitations for `v0.1.2` Release Notes

1. **Interactive Wayland/X11 Desktop Session:** Core Linux engine (`DZN2` mmap, `flock`, recursive `inotify`, 2nd-user `SO_PEERCRED`), `.deb` `dpkg -i`/`dpkg -r`, and GTK 4.14.5 UI rendering under Xvfb are verified live in Ubuntu 24.04.5 LTS Docker. Live Wayland GlobalShortcuts portal, KDE `libgtk4-layer-shell.so.0`, IBus/Fcitx5 IME, and Orca/Narrator/NVDA screen-reader passes require bare-metal desktop sessions.
2. **Elevated Windows NTFS MFT/USN Live Run:** `deziromenu-ntfs-helper.exe` AC-SEC-03 rejections, `ImpersonateNamedPipeClient`, one-click UAC launch API wiring, and graceful `directory_walk` fallback were verified on a standard user session; live elevated `\\.\C:` volume MFT enumeration requires an Administrator-elevated session.
3. **ARM64 Hardware Execution:** `windows/arm64` and `linux/arm64` binaries & `.deb` packages cross-compile cleanly (`CGO_ENABLED=0 -tags mygo_nowebview`) and are marked experimental until executed on native ARM64 hardware.
4. **Long-Duration Endurance Soaks:** Per user directive, 8-hour wall-clock D4 soak and 50k-doc/2 GiB D3 stress runs were skipped.
5. **Release Prep Note:** `CHANGELOG.md` and `README.md` should be updated for `v0.1.2` by `@architect` before tagging and publishing GitHub Release `v0.1.2`.
