# DeziroMenu v0.1.3 Verification & Acceptance Report (Spec §19 & §21)

- **Project:** DeziroMenu (`github.com/qiyuanhuakai/deziromenu`, App ID `io.deziro.DeziroMenu`, Release `v0.1.3`)
- **Spec Baseline:** `deziro-launcher-spec-v0.1.md` + `v0.1.0`–`v0.1.2` Releases + `v0.1.3` Real-World Polish, Launchpad Folders, Windows PE Icons & Authenticode Signing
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
| App / Release | **`0.1.3`** | Verified in `model.AppVersion` (`0.1.3`), `--version` on installed Linux `.deb` binaries (`deziromenu`, `deziromenud`, `deziromenuctl`), all 10 Windows PE `.syso` `VERSIONINFO` (`0.1.3.0`), and all 9 packaging files |
| Config `schema_version` | `1` | Full `[0.00, 1.00]` Opacity clamp preserving explicit `0.00`, `AppsState.Folders` (`LaunchpadFolder`), Follow-System defaults, opt-in `LowMemoryConfig` |
| IPC `protocol_version` | `1` | Multiplexed JSONL, 1 MiB frame cap, `memory.trim` & reopened-pool `content.configure` RPCs |
| Index `index_format_version` | **`2` (`DZN2`)** | Packed binary zero-copy mmap shard + lightweight live watcher delta overlay + live NTFS helper probing (`2s` TTL) |

---

## 2. `v0.1.3` 17-Item Real-World QA Verification (`tests/integration/ac_v013_feedback_test.go`)

| # | Requirement | Automated & Live Verification Evidence | Status |
| --- | --- | --- | --- |
| 1 | **Auto-Dismiss Toast (`ToastSeq`)** | `TestV013_AppCoreAutoToastFoldersWSLFiltersNTFSAutoSwitchAndContent` PASS: toast sets `ToastSeq > 0`, auto-dismisses after ~2.8 s, and stale timers never clear a newer toast; positioned bottom-center (`PassThrough`) never overlapping top buttons. | **PASS** |
| 2 | **Search Scroll Stability & Removal of Load-More / Show-All** | `TestSearchSelectLowerItemPreservesScroll` PASS under `-race` (clicking lower items preserves scroll offset); `TestV013_UIOverhaulAndPackagingContracts` + live screenshots verify `search.load_more` and `search.show_all_apps` are completely removed (`AppsExpanded=true` default, auto-load on scroll near bottom). | **PASS** |
| 3 | **Top Bar Minimize Removed & Close Never Quits** | `TestZeroPercentOpacityAlphaAndNoMinimizeButton` & `TestV013_UIOverhaulAndPackagingContracts` + live Windows & Linux screenshots confirm Minimize button is removed (top bar = Pin + Settings + Close); Close/Hide hides to tray and Low-Memory `DestroyWindowOnHide` never exits the process. | **PASS** |
| 4 | **Unified Hover Action Icons & Conflict-Free Filters** | Visually verified in `02-search-v013-hover-filters.png`: uniform `28×28` borderless theme icon buttons with distinct custom 24×24 SVG per action shown on `OnHover` + keyboard focus. `TestV013_AppCoreAutoToastFoldersWSLFiltersNTFSAutoSwitchAndContent` verifies conflict-free filters (`ScopeApps` hides file chips, `ScopeContent` strips folders/media, `kind:file`/`kind:folder` & time presets mutually exclusive). | **PASS** |
| 5 | **Empty Search Hero Bar Removed & Single-Row Launchpad** | Visually verified in `01-empty-search-v013-clean.png` (both Windows & Linux): useless empty hero bar is 100% gone. Verified in `03-launchpad-v013-single-row-folder.png`: wide Launchpad search box + ONE clean single-row filter dropdown + action icon buttons. | **PASS** |
| 6 | **100% `deziro-ui` Modals & Interactive `"启用正文内容索引"`** | Visually verified in `06-settings-v013-content-indexing.png`, `07-modal-v013-portable-add-uikit.png`, `08-modal-v013-categories-uikit.png`: authentic `uikit` controls in all modals. `TestSettingsContentIndexingAllControlsInteractive` PASS + `TestV013_EngineContentConfigureToggleLifecycleOverIPC` PASS (root cause fixed: `NewExtractorPoolAdapterWithConfig` transparently reopens worker pool on re-enable after disable). | **PASS** |
| 7 | **Continuous Non-Freezing Sliders & True `0%–100%` Opacity** | `TestV013_ContractsZeroOpacityAndFoldersPersistence` verifies explicit `0.00` persists across Save/Load; `TestZeroPercentOpacityAlphaAndNoMinimizeButton` verifies `CanvasBgForOpacity(0)` alpha `0`; sliders use step `1` with `150 ms` debounced async dispatch (zero drag freeze). | **PASS** |
| 8 | **NTFS Auto-Switch on Existing Sources** | `TestV013_AppCoreAutoToastFoldersWSLFiltersNTFSAutoSwitchAndContent`, `TestV013_UpdateSourceLiveSwitchToNTFSAcceleration`, and `TestV013_NTFSHelperComingOnlineAutoUpgradesExistingSources` PASS: live helper probe (`2s` TTL, forced on `UpdateSource`) automatically upgrades existing configured sources (`C:\`) onto `ntfs_accelerated` without daemon restart. | **PASS** |
| 9 | **Real Windows vs WSL Detection (`Lxss`) & Auto-Categorization** | Verified live on Windows 11 in `03-launchpad-v013-single-row-folder.png`: Ubuntu WSLg apps automatically carry `WSL` badges while native Windows apps do not; `TestV013_AppCoreAutoToastFoldersWSLFiltersNTFSAutoSwitchAndContent` verifies `SystemCategories` (`Windows` vs `WSL`). | **PASS** |
| 10 | **Launchpad Drag-and-Drop Folders (`1×1`/`2×1`/`2×2`)** | `TestV013_AppCoreAutoToastFoldersWSLFiltersNTFSAutoSwitchAndContent` & `TestLaunchpadFoldersAndSingleRowToolbar` PASS: merge 2 apps, add 3rd, rename, resize `1×1 -> 2×1 -> 2×2`, persist & reload, auto-dissolve at `<=1` app; visually verified in `03-launchpad-v013-single-row-folder.png` & `04-launchpad-v013-folder-overlay.png`. | **PASS** |
| 11 | **Live Search & Indexing Progress** | Visually verified in `02-search-v013-hover-filters.png`: live elapsed counter (`找到 179 项 · 0 ms` / `Found 1 items · 0 ms`) + `SearchInProgress` / `IndexingActive` state wired cleanly. | **PASS** |
| 12 | **PE Icons on ALL 5 Windows Binaries (`amd64`+`arm64`) + NSIS Icon + Authenticode Signing** | `TestV013_WindowsPEIconsAll5BinariesBothArches` PASS across all **10 / 10 compiled Windows binaries**: `.rsrc` independently parsed via `debug/pe` confirming `RT_ICON(3)`, `RT_GROUP_ICON(14)`, `RT_VERSION(16)` on all 5 binaries × `amd64`/`arm64`, plus `Subsystem == 2 (WINDOWS_GUI)` on both `deziromenu.exe` builds. `deziromenu.nsi` embeds `MUI_ICON`/`MUI_UNICON`/`Icon`/`UninstallIcon`. Live `scripts/sign-windows.ps1` verified `signtool` SHA-256 Authenticode signature (`CN=DeziroMenu Code Signing, O=Deziro Project`) + live DigiCert RFC 3161 timestamp + exported DER `.cer` (`CER_EXISTS=True`, zero private keys in git). | **PASS** |

---

## 3. Full Test Suites, Boundaries, Benchmarks & Multi-Arch Packaging

### 3.1 Windows 11 x64 Full Race, i18n AST & Multi-Arch Suite
```powershell
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```
- **Result: 21 / 21 test packages PASS** (0 failures, 0 data races):
  - `internal/i18n` AST Audit (`TestRepoI18nKeysAndFormatVerbs`): **372 / 372 call sites** verified across `zh-CN`, `en`, `eo`.
  - All 6 Architecture Boundaries (`TestArchitectureBoundaries`), Zero-WebView (`TestNoWebViewDependencies`), and 4-arch cross-compile (`windows/amd64`, `windows/arm64`, `linux/amd64`, `linux/arm64`) **ALL PASS**.
  - All `v0.0.1` (`AC-*`), `v0.1.0` (`TestV010_*`), `v0.1.1` (`TestV011_*`), `v0.1.2` (`TestV012_*`), and `v0.1.3` (`TestV013_*`) integration suites **PASS**.

### 3.2 Real Linux Ubuntu 24.04.5 LTS + GTK 4.14.5 Docker Suite (`tests/docker/run-linux-tests.sh`)
- **Phase 1 (Unit & Headless `-race`):** **15 / 15 packages PASS**.
- **Phase 2 (Real Linux Kernel + `DZN2` mmap):** **ALL PASS (3.452 s)** — real `unix.Mmap`/`Munmap`, `unix.Flock`, `/proc`/`/sys`/`/dev` rejection, `A`/`a` + literal `\` + non-UTF-8 `0xFF 0xFE`, real recursive `inotify` (0.34 s), and multi-process `deziromenud` `/proc/<pid>/smaps_rollup` **PSS = 11.85 MiB**, RSS = 13.19 MiB, Open FDs = 14.
- **Phase 3 (Real 2nd-User `AC-SEC-01`):** `otheruser` (UID 1051) rejected by `0700`/`0600` ACLs, rejected by `SO_PEERCRED` even on `0666` socket, and denied read access to private state files.
- **Phase 4 (Real Linux GTK 4.14.5 Native GUI):** Built `deziromenu` (`0.1.3`, `index=v2`, `-tags mygo_nowebview`), `ldd` verified **zero `libwebkit`/WebView linkage**, Linux UI `-race` tests PASS, and `xvfb-run /usr/bin/deziromenu --smoke-capture` exited **0**.

### 3.3 Multi-Arch Installer Package Verification (NO Portable Bundles)
- **Linux `.deb` (`amd64` + `arm64`) Real Build, Install & Uninstall inside Ubuntu 24.04.5 LTS Docker:**
  - `deziromenu_0.1.3_amd64.deb` (**9.8 MiB**) & `deziromenu_0.1.3_arm64.deb` (**8.8 MiB**) built cleanly.
  - **Real `dpkg -i dist/deziromenu_0.1.3_amd64.deb`:** unpacked cleanly, verified `--version` (`0.1.3`, `native-ui/no-webview`) on `deziromenu`, `deziromenud`, `deziromenuctl`, captured 7 live GTK 4.14.5 screenshots directly from `/usr/bin/deziromenu`, then **`dpkg -r deziromenu` -> `DPKG_UNINSTALL_OK`**.
- **Linux `.rpm` & AUR:** `bash -n` syntax verified for `build-rpm.sh` and `PKGBUILD`; audited `0.1.3` across `deziromenu.spec`, `PKGBUILD`, `.SRCINFO`.
- **Windows Installers:** Audited `build-installer.ps1` (`0.1.3`, `-H=windowsgui`), `deziromenu.nsi` (`0.1.3`, `MUI_ICON`/`MUI_UNICON`/`Icon`/`UninstallIcon`), `deziromenu.iss` (`0.1.3`), `packaging/README.md` (`0.1.3`, zero portable bundles).

---

## 4. Performance Benchmarks Summary (`DZN2` + `v0.1.2/v0.1.3` Ordinary-Walk Optimization)

- **Ordinary Directory Walk (13,414 real Windows NTFS files):** `4.457 s -> 411 ms` (**10.8× faster**), `liveHeap 11.10 -> 1.10 MiB` (**10.1× lower**), `totalAlloc 32.35 -> 5.16 MiB` (**6.3× fewer**), `DZN2 build = 74 ms`, `disk = 1.01 MiB`.
- **50k Base + 500 Rapid Watcher Churn Writes:** `dur = 1.001 s`, **`shardRebuilds = 0`**, **`heapDelta = 0.52 MiB`**.
- **IPC `memory.trim` Working-Set Trim:** **`51.7 MiB -> 1.33 MiB` (39× drop)**.
- **Voidtools Everything Comparison (`docs/benchmarks/everything-comparison.md`):** 10k entries Working Set **`17.40 MiB`** (beats Everything's `21.62 MiB`); 200k entries Working Set **`42.72 MiB`**, Private Bytes **`65.15 MiB`**, persistent IPC search `p50 = 2.58 ms`, `p95 = 17.05 ms`.

---

## 5. Honest Remaining Limitations for `v0.1.3` Release Notes

1. **Self-Signed vs Commercial CA Authenticode Certificate:** `scripts/sign-windows.ps1` signs all Windows binaries and NSIS installers with a real SHA-256 Authenticode signature + DigiCert RFC 3161 timestamp (`CN=DeziroMenu Code Signing, O=Deziro Project`) and publishes the public `DeziroMenu-CodeSigning.cer` for optional trust import; Windows SmartScreen will still show an unknown-publisher warning until signed with a paid commercial EV/OV CA certificate (`DEZIRO_SIGN_PFX` / `DEZIRO_SIGN_THUMBPRINT`).
2. **Interactive Wayland/X11 Desktop Session:** Core Linux engine (`DZN2` mmap, `flock`, recursive `inotify`, 2nd-user `SO_PEERCRED`), `.deb` `dpkg -i`/`dpkg -r`, and GTK 4.14.5 UI rendering under Xvfb are verified live in Ubuntu 24.04.5 LTS Docker. Live Wayland GlobalShortcuts portal, KDE `libgtk4-layer-shell.so.0`, IBus/Fcitx5 IME, and Orca/Narrator/NVDA screen-reader passes require bare-metal desktop sessions.
3. **Elevated Windows NTFS MFT/USN Live Run:** `deziromenu-ntfs-helper.exe` AC-SEC-03 rejections, live helper probing + auto-upgrade logic, one-click UAC launch API wiring, and graceful `directory_walk` fallback were verified on a standard user session; live elevated `\\.\C:` volume MFT enumeration requires an Administrator-elevated session.
4. **ARM64 Hardware Execution:** `windows/arm64` and `linux/arm64` binaries (with PE icons) & `.deb` packages cross-compile cleanly (`CGO_ENABLED=0 -tags mygo_nowebview`) and are marked experimental until executed on native ARM64 hardware.
5. **Long-Duration Endurance Soaks:** Per user directive, 8-hour wall-clock D4 soak and 50k-doc/2 GiB D3 stress runs were skipped.
