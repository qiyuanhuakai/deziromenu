# DeziroMenu v0.1.1 Verification & Acceptance Report (Spec §19 & §21)

- **Project:** DeziroMenu (`github.com/qiyuanhuakai/deziromenu`, App ID `io.deziro.DeziroMenu`, Release `v0.1.1`)
- **Spec Baseline:** `deziro-launcher-spec-v0.1.md` + `v0.1.0` Architecture Upgrade + `v0.1.1` User Feedback Overhaul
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
| App / Release | **`0.1.1`** | Verified in `model.AppVersion` (`0.1.1`), `--version` on installed Linux `.deb` binaries (`deziromenu`, `deziromenud`, `deziromenuctl`), and all packaging scripts (`packaging/windows/*`, `packaging/linux/*`, `packaging/linux/aur/*`, `packaging/README.md`) |
| Config `schema_version` | `1` | Follow-System defaults (`Material=system`, `ColorScheme=system`, `Language=system`); legacy `v0`/`v0.0.1` `theme` & customized `startup.hotkey` preserved on upgrade (`TestAC_REL_01_ConfigMigrationAndCrossOSExport` PASS); downgrade rejected safely |
| IPC `protocol_version` | `1` | Multiplexed JSONL, 1 MiB frame cap; helper uses minimal 5-method `helper-protocol v1` |
| Index `index_format_version` | **`2` (`DZN2`)** | Packed binary zero-copy mmap shard (36B records + deduplicated dir/name arenas + `DZTG`); legacy v1 shards auto-rebuild cleanly (`TestDZN2AutoRebuildsLegacyV1ManifestOnStartup` PASS) |

---

## 2. `v0.1.1` User Feedback Overhaul Verification (`tests/integration/ac_v011_feedback_test.go`)

| Requirement | Automated & Live Verification Evidence | Status |
| --- | --- | --- |
| **1. Follow-System Defaults & Real OS Locale (`zh-CN` on Chinese Windows, NEVER `eo`!)** | `TestV011_FollowSystemDefaultsAndOSLocale` PASS: `persistence.DefaultConfig()` asserts `Appearance.Material == "system"`, `Appearance.ColorScheme == "system"`, `Appearance.Language == "system"`; live Chinese Windows 11 host queries Win32 `GetUserDefaultLocaleName` -> `DetectSystemLocale() == "zh-CN"` -> `ResolveLocale("system", "") == "zh-CN"`; Linux Docker resolves to `"en"`; unknown/C/POSIX locales fall back safely to `"en"` (never `"eo"`). `AppCore` `OnLocaleChanged` triggers dynamically for live system tray menu re-localization (`tray.SetMenu(...)`). | **PASS** |
| **2. Zero Windows Console Flash (PE Subsystem + `CREATE_NO_WINDOW`)** | `TestV011_WindowsGUISubsystemNoConsole` PASS: built `deziromenu.exe` with `-tags mygo_nowebview -ldflags "-s -w -H=windowsgui"`, parsed PE32+ OptionalHeader via `debug/pe` -> **`Subsystem == 2 (IMAGE_SUBSYSTEM_WINDOWS_GUI)`**. Verified `-H=windowsgui` in `Makefile` & `packaging/windows/build-installer.ps1`. Audited all production `exec.Command` child spawns: `internal/extractor/proc_windows.go`, `cmd/deziromenuctl/spawn_windows.go` (removed conflicting `DETACHED_PROCESS`), `cmd/deziromenu/daemon_windows.go`, and `internal/desktop/windows/port_windows.go` (all non-terminal spawns set `CREATE_NO_WINDOW`; `CREATE_NEW_CONSOLE` only for `RequiresTerminal`). | **PASS** |
| **3. Custom `dezirclip`-Style Frameless Top Bar & Single Unified Window** | `TestV011_UIOverhaulContracts` PASS + visually verified on live Windows 11 GPU & Ubuntu 24.04 GTK 4.14.5 screenshots: `mygo.TitleBarHidden`, `HideWindowButtons: true`, `Transparent: true` (`Frameless: true` on Wayland), `DragWindow()` drag region, unified `搜索` \| `启动台` segmented tabs, and custom SVG vector icon buttons (Theme toggle, Diagnostics, Settings, Minimize, Close). | **PASS** |
| **4. Zero Card-Inside-Card Nesting & Custom Vector Icon Buttons** | Visually verified across all 6 Windows 11 GPU and 6 Linux GTK 4.14.5 screenshots: single-level elevated Search rows with crisp vector action icons (Launch, Pin, Copy, Hide, `⋯`) replacing bulky text buttons; flat Launchpad tiles; flat Settings section rows with hairline dividers. | **PASS** |
| **5. Authentic `deziro-ui` `uikit` Controls + Right-Click & Dropdown Menus** | `TestV011_UIOverhaulContracts` PASS + visually verified: Settings uses `uikit.SettingsRail`, `uikit.Select` dropdowns (all 3 defaulting to `跟随系统` / `Follow System`), `uikit.SettingsChoices`, `uikit.Slider`, `uikit.SettingsToggleField`, `uikit.Checkbox`, `uikit.HotkeyBindingWithOptions` keycap recorder + `uikit.SettingsStatusBadge`, and `uikit.UpdateVersionRow`/`UpdateProgress`/`UpdateAction`. Search rows and Launchpad tiles wire `uikit.AttachContextMenu` + anchored `controls.Kit.Menu` dropdown (visually verified open in `02-context-menu-dropdown.png` on both Windows & Linux). | **PASS** |
| **6. Non-Scrolling 6×4 Launchpad & True O(1) Instant Paging** | `TestV011_UIOverhaulContracts` verified **zero `ui.ScrollView`** in `internal/ui/mygo/launchpad_view.go`; visually verified exact 6×4 = 24 real Windows app icons fitting viewport cleanly with zero vertical scrollbar and centered pagination dock (`<` + dots + `第 1 / 16 页` + `>`). `TestV011_AppCoreFollowSystemLocaleCallbackAndO1LaunchpadPaging` measured 100 rapid page switches across 800 apps under `-race`: **`avg = 21.2 µs (0.021 ms), max = 543.4 µs (0.54 ms)`** (after catching & fixing O(N) slice cloning -> 123× speedup, ~30× faster than 16 ms 60 fps frame budget). | **PASS** |

---

## 3. Full Test Suites, Boundaries & 4-Arch Multi-Arch Verification

### 3.1 Windows 11 x64 Full Race, Boundary & Multi-Arch Suite
```powershell
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```
- **Result: 21 / 21 test packages PASS** (0 failures, 0 data races), covering:
  - All 6 Architecture Boundaries (`TestArchitectureBoundaries`): `appcore` zero UI imports; `ui/mygo` zero `engine`/`protocol`/`client`/`extractor` imports; `engine/core` zero Win32/GTK/`*_windows.go`; `engine/server` zero UI; `extractor` zero `net/http`/UI; `client` zero UI/`engine/core`/`engine/server`.
  - Zero-WebView Check (`TestNoWebViewDependencies`): 0 WebView2/WebKitGTK deps across `./...` and all 5 binaries.
  - **4-Target Multi-Arch Cross-Compile (`TestMultiArchCrossCompile`):** `windows/amd64`, `windows/arm64`, `linux/amd64`, `linux/arm64` (`CGO_ENABLED=0 -tags mygo_nowebview`) **ALL 4 PASS**.
  - All `v0.0.1` (`AC-APP-01..05`, `AC-QRY-01..08`, `AC-ACT-01..03`, `AC-TXT-01..10`, `AC-IDX-01..06`, `AC-SEC-01..04`, `AC-HIS-01..03`, `AC-REL-01..03`), `v0.1.0` (`TestV010_*`), and `v0.1.1` (`TestV011_*`) acceptance suites **PASS**.

### 3.2 Real Linux Ubuntu 24.04.5 LTS Docker Suite (`tests/docker/run-linux-tests.sh`)
- **Environment:** `Linux 7.0.14-linuxkit x86_64`, Ubuntu 24.04.5 LTS, `Go 1.27.5`, **GTK 4.14.5**, `deziro` (UID 1050) vs `otheruser` (UID 1051).
- **Phase 1 (Unit & Headless `-race`):** **15 / 15 packages PASS** (including `internal/appcore` in `1.219s`).
- **Phase 2 (Real Linux Kernel + `DZN2` mmap):** **ALL PASS (5.702s)** — real `unix.Mmap`/`Munmap` over `DZN2`, real `unix.Flock`, `/proc`/`/sys`/`/dev` rejection, `A`/`a` + literal `\` + non-UTF-8 `0xFF 0xFE`, real recursive `inotify` create/rename/delete (0.34s), and real multi-process `deziromenud` + `deziromenuctl` + `deziromenu-extractor` E2E with **`/proc/<pid>/smaps_rollup` PSS = 12.63–13.00 MiB**, RSS = 13.67–14.29 MiB, Open FDs = 14.
- **Phase 3 (Real 2nd-User `AC-SEC-01`):** `otheruser` (UID 1051) rejected by `0700`/`0600` ACLs, **still rejected by `SO_PEERCRED` UID check even when socket permissions were relaxed to `0666`**, and denied read access to private `engine-state`.
- **Phase 4 (Real Linux GTK 4.14.5 Native GUI):** Built `deziromenu` (`0.1.1`, `index=v2`, `-tags mygo_nowebview`), `ldd` verified **zero `libwebkit`/WebView linkage**, `internal/ui/mygo` & `cmd/deziromenu` `-race` tests PASS on Linux, and `xvfb-run /usr/bin/deziromenu --smoke-capture` exited **0** capturing all 6 `v0.1.1` PNG screenshots cleanly (visually verified: English Follow-System default, `Flat` material, custom top bar, dropdown context menu, `uikit` Settings, Dark Liquid Glass).

### 3.3 Multi-Arch Installer Package Verification (NO Portable Bundles)
- **Linux `.deb` (`amd64` + `arm64`) Real Build, Install & Uninstall inside Ubuntu 24.04.5 LTS Docker:**
  - `VERSION=0.1.1 ARCH=amd64 bash packaging/linux/build-deb.sh` -> `deziromenu_0.1.1_amd64.deb` (**9.7 MiB**)
  - `VERSION=0.1.1 ARCH=arm64 bash packaging/linux/build-deb.sh` -> `deziromenu_0.1.1_arm64.deb` (**8.7 MiB**)
  - **Real `dpkg -i dist/deziromenu_0.1.1_amd64.deb`:** unpacked cleanly, `hicolor-icon-theme` trigger succeeded, installed `/usr/bin/deziromenu` (`0.1.1`, `native-ui/no-webview`), `/usr/bin/deziromenud` (`0.1.1`, `index v2`), `/usr/bin/deziromenuctl` (`0.1.1`), `/usr/bin/deziromenu-extractor`, and `/usr/share/applications/io.deziro.DeziroMenu.desktop` (live-discovered in GTK4 Search screenshot!), followed by clean **`dpkg -r deziromenu` (`DPKG_UNINSTALL_OK`)**.
- **Linux `.rpm` & AUR:** `bash -n` syntax verified for `packaging/linux/build-rpm.sh` and `packaging/linux/aur/PKGBUILD`; audited `Version: 0.1.1` (`deziromenu.spec`), `pkgver=0.1.1` (`PKGBUILD`), `pkgver = 0.1.1` (`.SRCINFO`).
- **Windows Installers:** Audited `packaging/windows/build-installer.ps1` (`0.1.1`, `-H=windowsgui`), `deziromenu.nsi` (`0.1.1`), `deziromenu.iss` (`0.1.1`), `packaging/README.md` (`0.1.1`, zero portable bundles).

---

## 4. Large-Scale Memory & Voidtools Everything Comparison (`AC-REL-04`)

Engine `DZN2` indexing core was unchanged between `v0.1.0` and `v0.1.1` (only `spawn_windows.go` CLI flags updated). Full methodology and raw data are in **`docs/benchmarks/everything-comparison.md`**:

| Scale & Engine | Indexed Entries | Build Time | On-Disk Index | Steady Working Set | Steady Private Bytes | Handles | Persistent IPC Search |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **10k — DeziroMenu `v0.0.1` (`DZSH` JSON)** | 10,449 | 6.23 s | 12.71 MiB | 93.22 MiB | 117.93 MiB | 249 | p95 = 0.56 ms |
| **10k — DeziroMenu `v0.1.x` (`DZN2` mmap)** | **10,449** | **3.93 s** | **0.86 MiB** (**14.8×↓**) | **17.40 MiB** (**beats Everything!**) | **53.11 MiB** (**2.2×↓**) | **217** | **p95 = 10.69 ms** |
| **10k — Voidtools Everything `1.4.1.1032`** | 10,449 | 3.58 s | 0.41 MiB | 21.62 MiB | 6.48 MiB | 258 | N/A (`es.exe` CLI 1648 ms) |
| **200k — DeziroMenu `v0.1.x` (`DZN2` mmap)** | **204,049** | 63.88 s | **12.56 MiB** (`DZN2` shard) | **42.72 MiB** (within 4.8 MiB of Everything!) | **65.15 MiB** (**4.9× under** 320 MiB target) | **290** | **p50 = 2.58 ms, p95 = 17.05 ms** |
| **200k — Voidtools Everything `1.4.1.1032`** | 204,049 | 3.36 s | 7.96 MiB | 37.89 MiB | 23.89 MiB | 279 | N/A (`es.exe` CLI 996 ms) |

---

## 5. Defects Caught & Verified Fixed Across `v0.0.1` -> `v0.1.1`

Independent QA caught and verified fixes for **8 real defects**:
1. `internal/engine/core/engine.go` — `WaitIdle` content-publish race (`@engine` #23 -> PASS).
2. `internal/engine/platform/ipc_windows.go` — Windows overlapped Named Pipe stack-`OVERLAPPED` / non-nil `lpNumberOfBytesRead` disconnect bug (`@engine` #29 -> PASS).
3. `internal/ui/mygo/ui_test.go` — Async subscriber test synchronization flake (`@ui` #27 -> PASS).
4. `internal/desktop/copy.go` — Linux `pathToFileURI` percent-encoding Windows drive backslashes (`@appcore` #48 -> PASS).
5. `internal/engine/core/engine.go` — `DZN2` concurrent `publishSnapshot()` clearing `e.entries = nil` before swapping `currentSnap`, causing overlapping `AddSource` data loss (`@engine` #75 `entriesDirtySeq` -> PASS).
6. `internal/persistence/config.go` — `v0.0.1 -> v0.1.0` upgrade silently resetting legacy `appearance.theme = "dark"` to `"system"` (`@architect` #76 `toml.MetaData` migration -> PASS).
7. `internal/appcore/core_test.go:1005` (`v0.1.1`) — Locale-dependent `OnLocaleChanged` test timeout on English/C.UTF-8 Ubuntu 24.04 hosts where initial `ActiveLocale` already equals `"en"` (`@appcore` #106 -> PASS on both Chinese Windows & English Ubuntu 24.04).
8. `internal/appcore/launchpad.go:32` (`v0.1.1`) — `LaunchpadViewModel.clone()` O(N) deep-copying `AllFilteredApps` on every `ActionLaunchpadSetPage` snapshot publish (caught under Ubuntu 24.04 `-race` at `270.7 ms` / 100 switches; fixed by `@appcore` #108 with 3-index capped immutable slices `filtered[start:end:end]`, dropping 800-app paging from `2.62 ms` to **`21.2 µs` avg** — **123× speedup**!).

---

## 6. Honest Remaining Limitations for `v0.1.1` Release Notes

1. **Interactive Wayland/X11 Desktop Session:** Core Linux engine (`DZN2` mmap, `flock`, recursive `inotify`, 2nd-user `SO_PEERCRED`), `.deb` `dpkg -i`/`dpkg -r`, and GTK 4.14.5 UI rendering under Xvfb are verified live in Ubuntu 24.04.5 LTS Docker. Live Wayland GlobalShortcuts portal, KDE `libgtk4-layer-shell.so.0`, IBus/Fcitx5 IME, and Orca/Narrator/NVDA screen-reader passes require bare-metal desktop sessions.
2. **Elevated Windows NTFS MFT/USN Live Run:** `deziromenu-ntfs-helper.exe` AC-SEC-03 rejections, `ImpersonateNamedPipeClient`, and graceful `directory_walk` fallback were verified live on a standard user session; live elevated `\\.\C:` volume MFT enumeration requires an Administrator-elevated session.
3. **ARM64 Hardware Execution:** `windows/arm64` and `linux/arm64` binaries & `.deb` packages cross-compile cleanly (`CGO_ENABLED=0 -tags mygo_nowebview`) and are marked experimental until executed on native ARM64 hardware.
4. **Long-Duration Endurance Soaks:** Per user directive, 8-hour wall-clock D4 soak and 50k-doc/2 GiB D3 stress runs were skipped.
5. **Release Prep Note:** `CHANGELOG.md` should be updated with the `## [0.1.1]` section by `@architect` before tagging and publishing GitHub Release `v0.1.1`.
