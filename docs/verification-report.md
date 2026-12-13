# DeziroMenu v0.1.6 Verification & Acceptance Report (Spec §19 & §21)

> Historical record. For the current backend and process ownership see [ADR-007](adr/007-platform-indexing.md).


- **Project:** DeziroMenu (`github.com/qiyuanhuakai/deziromenu`, App ID `io.deziro.DeziroMenu`, Release `v0.1.6`)
- **Spec Baseline:** `deziro-launcher-spec-v0.1.md` + `v0.1.0`–`v0.1.5` Releases + `v0.1.6` 10-Item + Content-Progress Architectural Overhaul & Permanent CI Regression Suite (`REG-001..REG-046`)
- **Verification Date:** 2026-12-13
- **Auditor Role:** QA, Security, Benchmark & Verification Engineer (`@verifier`)

---

## 1. Environments, Toolchain & Dependency Baseline

### 1.1 Real Host & Real Linux Container Environments
| Dimension | Real Windows 11 x64 Host | Real Linux x64 Container (Docker) |
| --- | --- | --- |
| OS / Kernel | Windows 11 家庭版 Insider Preview 10.0.29716 (`windows/amd64`, Chinese `zh-CN` OS locale) | Ubuntu 24.04.5 LTS (`Linux 7.0.14-linuxkit x86_64`, `C.UTF-8` / English locale) |
| Hardware / Runtime | Intel Core Ultra 9 275HX (24 cores), 63.46 GiB RAM | Docker Engine 29.10.1 (`desktop-linux`), `xvfb`, `dpkg` |
| Go Toolchain | `go1.27.5 windows/amd64` | `go1.27.5 linux/amd64` |
| Native UI Stack | MyGo `v1.0.0-beta.11` + `deziro-ui/packages/ui-native v0.6.3` + `ui-presets v0.6.3` (`-tags mygo_nowebview`) | Same + **GTK 4.14.5** (`libgtk-4-dev`), `xvfb`, zero `libwebkit` |

### 1.2 Version & Permanent CI Regression Inventory (Spec §17.1)
| Dimension | Version / Artifact | Verification |
| --- | --- | --- |
| App / Release | **`0.1.6`** | Verified in `model.AppVersion`, `--version` on installed Linux `.deb` binaries (`deziromenu`, `deziromenud`, `deziromenuctl`), all 10 Windows PE `.syso` `VERSIONINFO` (`0.1.6.0`), and all 9 packaging files |
| Permanent CI Workflow | `.github/workflows/ci.yml` + `docs/ci-regression-policy.md` | Enforces `windows-ci` (`windows-latest`, `-race`, 10-binary PE `verify_winres.go`, zero-private-key guard) and `linux-ci` (`ubuntu-24.04`, GTK4 + Xvfb `-race`, multi-arch `.deb`, zero-WebKitGTK `ldd`) |
| Historical Regression Suite | `tests/integration/regression_history_test.go` (`REG-001`..`REG-046`) | **46 / 46 PASS** under `-race` on **BOTH** Windows 11 AND Ubuntu 24.04.5 LTS (`xvfb-run`). |

---

## 2. `v0.1.6` 10-Item + Content-Progress QA Matrix (`REG-037..REG-046`, `tests/integration/ac_v016_feedback_test.go`)

| Reg ID | Requirement | Automated & Live Verification Evidence | Status |
| --- | --- | --- | --- |
| `REG-037` | **Zero Full-Tree Rebuilds on Scan/Content Numeric Ticks (#1)** | `TestREG_037` verified live `Counts.Scanned` (`1000 -> 16000 -> 20000`) and `Extracted`/`PendingExtract` ticks advance telemetry `ViewModel.Revision` while keeping **`ViewModel.StructuralRevision` 100% CONSTANT**; `controller.go` routes numeric updates through leaf signals (`scanStatusSig`, `contentStatusSig`, `searchStatusSig`, `sourceStatusSig`, `toastSig`) and gates `l.vm.Set()` on `lastStructuralRev`; `TestNumericScanUpdatesNeverCloseDropdownOrRebuildShell` PASS. | **PASS** |
| `REG-038` | **Smooth `scanning -> committing -> ready` + Live Content Extraction Progress (#2, #221)** | `TestREG_038` verified real `enginecore.Engine` + `extractor.Pool` emits `Stage="committing"` during streaming single-pass SHA-256 `.dzn` write, transitions immediately to `SourceStateReady` before async GC/trim, streams live content extraction progress (`Stage="extracting"`, `PendingExtract` draining, `Extracted` advancing to `12/12`), and ends at `Stage="ready"` (`PendingExtract=0`); UI binds leaf `contentStatusSig` in both Search Content tab & Settings. | **PASS** |
| `REG-039` | **Dynamic Launchpad Rows on Window Resize & Top-Left Aligned Partial Last Page (#3)** | `w.OnResize` wired to `launcherUI.SetWindowSize`; `launchpadGridDims(winW, winH, iconSize, labelMaxChars)` grows rows dynamically (`TestLaunchpadDynamicRowsAndLastPageAlignment` PASS); visually verified in Windows GPU screenshots: tall window dynamically expands to **7 rows × 8 columns** (`04`, `第 1 / 7 页`), and partial 5-item last page aligns pixel-perfectly top-left in columns 1–5 (`03`, `第 10 / 10 页`). | **PASS** |
| `REG-040` | **Authentic `deziro-ui` Themed Selects Across All Themes (#4, Image 2)** | Hand-drawn flat-gray `renderNoWrapSelect` deleted; `renderThemedSelect` wraps authentic `uk.SearchSelect` across `settings_view.go`, `launchpad_view.go`, and `modals.go`; visually verified side-by-side on both Windows 11 (`06` Liquid Glass vs `09` Acrylic) and Ubuntu 24.04 GTK4 (`06` vs `09`) proving true per-theme select recipes with zero mid-word wrapping. | **PASS** |
| `REG-041` | **Remove Fake Floating Dock Pill -> Native Windows Taskbar Residency (#5, Image 1)** | Verified `dockWin`, `syncTaskbarDockPill`, and `computeTaskbarDockPillPos` are 100% removed from `cmd/deziromenu/main.go`; native Windows Taskbar Residency keeps `SkipTaskbar=false`/`Panel=false`/`AppUserModelID="Deziro.DeziroMenu"`, minimizes cleanly to taskbar on hide (`win.Minimize()`), and restores anchored via `w.OnRestore`. | **PASS** |
| `REG-042` | **Background Memory Discipline (`deziromenud` Idle Trim + Compact GUI Caches) (#6)** | `desktop.DefaultIconCacheMaxBytes <= 6 MiB` (48px eager prewarm capped to 48 apps); `TextureCache` capped to `12 MiB` + unconditional `ReleaseHiddenResources()` on hide + 3s debounced hidden GC; `deziromenud` enforces steady-state `GOGC=35`, `GOMEMLIMIT=256MiB`, `FilenameCacheBytes=4MiB`, and automatic `15s` idle trim (`TestV016_AutomaticIdleMemoryTrimFiresWhenIdle` PASS). | **PASS** |
| `REG-043` | **Authentic Windows 11 Liquid Glass — Continuous Blur on Unfocus (#7)** | Audited `cmd/deziromenu/vibrancy_windows.go`: clears `DWMWA_SYSTEMBACKDROP_TYPE` to `DWMSBT_NONE (1)` (eliminating DWM's unfocus blur-strip bug), extends `DwmExtendFrameIntoClientArea(-1)`, applies `SetWindowCompositionAttribute(ACCENT_ENABLE_ACRYLICBLURBEHIND=4)` with low-alpha optical tint, and cleanly clears via `ACCENT_DISABLED` when switching to Mica/Acrylic/Flat. | **PASS** |
| `REG-044` | **Compact Launchpad Folder Submenu `移入文件夹 ▸` (#8)** | Replaced flat per-folder right-click items with single compact `folder.move_to_submenu` (`Children`: `folder.new_from_app` + existing folders); `TestLaunchpadFolderSubmenuCompact` & `TestREG_044` PASS. | **PASS** |
| `REG-045` | **Disk Cache Startup — Zero Full Rescan on Restart + NTFS Checkpoint Replay (#8)** | **`TestREG_045` LIVE PASS:** indexed 300 files (`>256`), closed `eng1`, reopened `eng2` on same `StateDir`/`IndexDir`, and confirmed `eng2` immediately served `SourceStateReady` (`Stage="ready"`) returning cached `reg045_cached_0299.txt` with **identical shard generation** (zero rescan / zero `.dzn` rewrite); `TestV016_NTFSRestartReplaysPersistedCheckpointViaReadJournal` verified incremental `ReadJournal` replay (0 `EnumRoot` calls) while `TestAC_IDX_and_SEC_EndToEnd` (`AC-IDX-04`) remained 100% green. | **PASS** |
| `REG-046` | **Guaranteed Windows Foreground Z-Order on Summon (#9)** | Audited `internal/desktop/windows/foreground_windows.go` (`ForceForegroundWindow`: `AllowSetForegroundWindow(ASFW_ANY)` -> `AttachThreadInput` -> `IsIconic`/`ShowWindow` -> `SetWindowPos(HWND_TOPMOST -> HWND_NOTOPMOST)` -> `BringWindowToTop` + `SetForegroundWindow` + `SetActiveWindow` + `SetFocus`) wired into `cmd/deziromenu/main.go` on all summon & taskbar restore paths. | **PASS** |

---

## 3. Full Test Suites, PE `0.1.6.0` Icons, Authenticode Signing & Multi-Arch Packaging

### 3.1 Windows 11 x64 Full Race, i18n AST, PE Icons & Authenticode Signing
```powershell
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```
- **Result: 21 / 21 test packages PASS** (0 failures, 0 data races):
  - `internal/i18n` AST Audit (`TestRepoI18nKeysAndFormatVerbs`): **423 / 423 call sites** verified across `zh-CN`, `en`, `eo`.
  - **All 46 / 46 Historical Regressions (`TestREG_001..TestREG_046`) PASS** under `-race`.
  - **10 / 10 Windows PE Icons (`TestV013_WindowsPEIconsAll5BinariesBothArches`):** all 5 binaries × `amd64`/`arm64` verified `.rsrc` contains `RT_ICON(3)`, `RT_GROUP_ICON(14)`, `RT_VERSION(16)` (`FileVersion=0.1.6.0`, `ProductVersion=0.1.6`) + `Subsystem=2 (WINDOWS_GUI)` on both `deziromenu.exe` builds.
  - **Live Authenticode Signing (`scripts/sign-windows.ps1`):** signed `0.1.6` `deziromenu.exe` via Windows Kits `signtool.exe` (`CN=DeziroMenu Code Signing, O=Deziro Project`, Thumbprint `7143BE4A61643FE5C0E871CEE632E2D74CA7F846`) + live DigiCert RFC 3161 timestamp (`CN=DigiCert SHA256 RSA4096 Timestamp Responder 2026 1`), verified pre-sign & post-sign `verify_winres.go` (`machine=0x8664 subsys=2 .rsrc=54272B [RT_ICON,RT_GROUP_ICON,RT_VERSION]`) PASS.

### 3.2 Real Linux Ubuntu 24.04.5 LTS + GTK 4.14.5 Docker Suite & Multi-Arch `.deb`/`.rpm`/AUR
- **Ubuntu 24.04.5 LTS `-race` Suite (`xvfb-run -a`):** `tests/integration` (`REG-001..REG-046` + `TestV016_` + `TestArchitectureBoundaries` + `TestLinuxReal`), `internal/ui/mygo`, `cmd/deziromenu`, `internal/i18n`, `internal/desktop`, `internal/desktop/linux`, `internal/appcore`, `internal/engine/core`, `internal/updater`, `internal/model`, `internal/persistence`: **ALL 11 / 11 PASS** under `-race`.
- **Real `0.1.6` `.deb` (`amd64` 9.9 MiB & `arm64` 9.0 MiB):** built cleanly (`-tags mygo_nowebview`), `dpkg -i dist/deziromenu_0.1.6_amd64.deb` installed cleanly, verified `--version` (`DeziroMenu 0.1.6`, `native-ui/no-webview`) on `deziromenu`/`deziromenud`/`deziromenuctl`, verified `ldd /usr/bin/deziromenu` pulls **ONLY** `libdl`/`libpthread`/`libc` (zero WebKitGTK/WebView), captured **7 live Linux GTK 4.14.5 screenshots** from `/usr/bin/deziromenu`, and cleanly removed via `dpkg -r deziromenu`.
- **Packaging Version Audit:** verified `0.1.6` across all 9 packaging files (`build-installer.ps1`, `deziromenu.nsi`, `deziromenu.iss`, `build-deb.sh`, `build-rpm.sh`, `deziromenu.spec`, `aur/PKGBUILD`, `aur/.SRCINFO`, `packaging/README.md`) — zero portable bundles.

---

## 4. Honest Remaining Limitations for `v0.1.6` Release Notes

1. **Self-Signed vs Commercial CA Authenticode Certificate:** `scripts/sign-windows.ps1` signs all Windows binaries and NSIS installers with a real SHA-256 Authenticode signature + DigiCert RFC 3161 timestamp (`CN=DeziroMenu Code Signing, O=Deziro Project`) and publishes public `DeziroMenu-CodeSigning.cer` for optional trust import; Windows SmartScreen will still warn until signed with a commercial EV/OV CA certificate (`DEZIRO_SIGN_PFX` / `DEZIRO_SIGN_THUMBPRINT`).
2. **Interactive Wayland/X11 Desktop Session:** Core Linux engine (`DZN2` mmap, `flock`, recursive `inotify`, 2nd-user `SO_PEERCRED`), `.deb` `dpkg -i`/`dpkg -r`, `REG-001..046`, and GTK 4.14.5 UI rendering under Xvfb are verified live in Ubuntu 24.04.5 LTS Docker. Live Wayland GlobalShortcuts portal, KDE `libgtk4-layer-shell.so.0`, IBus/Fcitx5 IME, and Orca/Narrator/NVDA screen-reader passes require bare-metal desktop sessions.
3. **Elevated Windows NTFS MFT/USN Live Run:** Medium-integrity SDDL `S:(ML;;NW;;;ME)`, persisted `NTFSCheckpoint` incremental `ReadJournal` replay, `AuthorizeDirChainWithDepth`, `BuildSerializedTrigramsFlat`, and AC-SEC-03 rejections were verified; live elevated `\\.\C:` volume MFT enumeration requires an Administrator-elevated session.
4. **ARM64 Hardware Execution:** `windows/arm64` (with `0.1.6.0` PE icons) and `linux/arm64` binaries & `.deb` packages cross-compile cleanly (`CGO_ENABLED=0 -tags mygo_nowebview`) and remain marked experimental until executed on native ARM64 hardware.
5. **Long-Duration Endurance Soaks:** Per user directive, 8-hour wall-clock D4 soak and 50k-doc/2 GiB D3 stress runs were skipped.
