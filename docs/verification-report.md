# DeziroMenu v0.1.5 Verification & Acceptance Report (Spec §19 & §21)

- **Project:** DeziroMenu (`github.com/qiyuanhuakai/deziromenu`, App ID `io.deziro.DeziroMenu`, Release `v0.1.5`)
- **Spec Baseline:** `deziro-launcher-spec-v0.1.md` + `v0.1.0`–`v0.1.4` Releases + `v0.1.5` 15-Item Visual/Performance/Lifecycle Overhaul & Permanent CI Regression Suite (`REG-001..REG-036`)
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
| App / Release | **`0.1.5`** | Verified in `model.AppVersion`, `--version` on installed Linux `.deb` binaries (`deziromenu`, `deziromenud`, `deziromenuctl`), all 10 Windows PE `.syso` `VERSIONINFO` (`0.1.5.0`), and all 9 packaging files |
| Permanent CI Workflow | `.github/workflows/ci.yml` + `docs/ci-regression-policy.md` | Enforces `windows-ci` (`windows-latest`, `-race`, 10-binary PE `verify_winres.go`, zero-private-key guard) and `linux-ci` (`ubuntu-24.04`, GTK4 + Xvfb `-race`, multi-arch `.deb`, zero-WebKitGTK `ldd`) |
| Historical Regression Suite | `tests/integration/regression_history_test.go` (`REG-001`..`REG-036`) | **36 / 36 PASS** under `-race` on **BOTH** Windows 11 AND Ubuntu 24.04.5 LTS (`xvfb-run`). |

### 1.3 Production & CI Defects Caught During `v0.1.5` QA (All Fixed & Re-Verified)
1. **`cmd/deziromenu/main.go:663-678` (Auto-Upgrade double-`DaemonStop` & offline abort):** `CommitCheckpoint` and `StopEngine` both invoked `engineClient.DaemonStop` and returned raw IPC errors, which could abort `PrepareAndLaunchUpgrade` before launching the installer or trigger `AutoStart` respawn. Fixed by `@ui` (#203) via `buildUpgradeHooks` (single tolerant `DaemonStop` + `TestUpgradeHooksSingleStopAndOfflineTolerance`) and enforced in `REG-032`.
2. **`cmd/deziromenu/main.go:330-338` (Post-quit/upgrade daemon respawn race):** `AutoStart` did not check `quitting.Load()`, allowing concurrent reconnects to spawn a new `deziromenud.exe` after `daemonSup.TerminateAndClose`. Fixed by `@ui` (#203) with double-checked `quitting.Load()` guard returning `context.Canceled`.
3. **`internal/ui/mygo/ui_test.go:858-862` (`TestConfigurableActionShortcutsDynamicDispatch` race):** Test checked `core.Snapshot()` before the async UI subscriber synced `lui.vm`. Fixed by `@ui` (#206) -> **10/10 `-race` PASS**.
4. **`internal/appcore/core_test.go:1328-1339` (`TestCoreV013AutoToast` async `SourcesList` race on Ubuntu 24.04):** Async `SourcesList` refresh from step 5 raced with optimistic `ActionConfigureContent` in step 6. Fixed by `@appcore` (#207) -> **10/10 `-race` PASS**.

---

## 2. `v0.1.5` 15-Item QA & Permanent Regression Matrix (`REG-026..REG-036`, `tests/integration/ac_v015_feedback_test.go`)

| Reg ID | Requirement | Automated & Live Verification Evidence | Status |
| --- | --- | --- | --- |
| `REG-026` | **Authentic `deziro-ui` Liquid Glass & Zero Hardcoded Flat White Buttons** | `ApplyMaterialPalette` (`theme.go`) overrides opaque `Surface` after `uk.Apply(c)` to translucent Liquid Glass/Acrylic/Mica tints; `renderSecondaryButton` routes through `uk.SettingsDataAction`; static scan proves **0** hardcoded `#ffffff` backgrounds across all `internal/ui/mygo/*.go` views/modals; visually verified across all 9 Windows GPU & 8 Linux GTK4 screenshots (`01`–`09`). | **PASS** |
| `REG-027` | **Single-Line No-Wrap Dropdowns & Scrollable Searchable Font Picker** | `renderNoWrapSelect` enforces `style.MinWidth` (`180..250`), `style.SingleLine(true)`, and bounded `ui.ScrollView()`; Font Family picker uses `uk.SearchSelect` over all installed system fonts; visually verified single-line `NTFS 特权加速模式` (`08`), `Liquid Glass` / `Follow System` (`06`), and `Directory Walk Mode` (Linux `08`). | **PASS** |
| `REG-028` | **Dynamic Launchpad Tile Box Width & Grid Column Recalculation** | `launchpadGridDims(iconSize, labelMaxChars)` + `TestLaunchpadLabelLengthResizesTileAndGridLayout` + `TestREG_028`: live Windows GPU screenshots confirm 8-char labels render **9 columns × 4 rows** (`02`, `第 1 / 11 页`) and 22-char labels dynamically widen to **4 columns × 4 rows** (`03`, `第 1 / 23 页`). | **PASS** |
| `REG-029` | **Manual Apps Classified Into Windows or WSL (No `"手动"` Tab)** | `desktop.ClassifyAppOrigin` classifies manual `.exe` -> `AppOriginWindows` and manual `wslg.exe`/`\\wsl$` -> `AppOriginWSL` while preserving `SourceKind == AppSourceManual`; legacy `"origin:manual"` normalizes to `"all"`; zero `model.AppOriginManual` UI filter options in `launchpad_view.go`. | **PASS** |
| `REG-030` | **Live Scan Progress (Never Stuck at 0) + Low-RAM Counting-Sort `DZN2` + Exclude-Before-ACL** | `EnumRootBatch.ProgressScanned` streams Pass-1a MFT ticks (`TestV015_NTFSMFTPass1ProgressScannedNeverStuckAtZero`); `AuthorizeDirChainWithDepth` checks `excludePaths` before `CanEnumerateDir`; `BuildSerializedTrigramsFlat` is byte-for-byte identical to `"DZTG"` with **703× fewer allocs** (`30,220 -> 44`) and **5.7× less total alloc** (`6.83 MiB -> 1.20 MiB`); `appcore` 500ms poller surfaces live `IndexingScannedCount >= 4000` -> `Ready`. | **PASS** |
| `REG-031` | **Effective `memory.trim` Shrinking Live RAM & Settings "立即清理引擎内存"** | Live multi-process `deziromenud.exe` `Client.TrimMemory`: `CachesCleared=30`, `WorkingSetTrimmed=true`, **Working Set `17.32 MiB -> 0.92 MiB` (18.8× drop)**, **Private `52.99 MiB -> 50.38 MiB`**, **GoHeap `2.52 MiB -> 1.58 MiB` (-37%)**; `TestREG_031` verified real IPC `TrimMemory`, `ActionTrimEngineMemoryNow` (`toast.memory_trimmed`), and `ActionPanelHidden` trimming even when master `LowMemory.Enabled=false`; visually verified button in `09`. | **PASS** |
| `REG-032` | **Auto-Updater Safe Shutdown Ordering & NSIS Process Termination** | `TestREG_032` verified SHA-256 abort guard + strict `StopWrites -> CommitCheckpoint -> StopEngine -> StopAllHelpers -> LaunchInstaller -> QuitSelf` order; audited `upgrade_windows.go` (`StopSiblingProcesses`, `ShellExecuteW`), `cmd/deziromenu/main.go` (`buildUpgradeHooks`, `quitting.Load()` guard), and `deziromenu.nsi` (`.onInit` & `un.onInit` `taskkill /F /IM` for all 5 `.exe`s). | **PASS** |
| `REG-033` | **All 10 In-App Shortcuts Configurable + Live Capture + Reset Defaults** | Verified all 10 `model.ActionShortcutOrder()` shortcuts default, persist through `config.toml`, update via `ActionSetActionShortcut` & live `ActionStartHotkeyCapture`, reset via `ActionResetActionShortcuts`, and dynamically dispatch (`TestConfigurableActionShortcutsDynamicDispatch` 10/10 PASS). | **PASS** |
| `REG-034` | **Anchored Search `...` Menu & Arrow-Key `VirtualList` Scroll** | `renderAnchoredMoreMenu` (`ui.MenuBase`) anchors directly beside clicked `...` button; `controller.go` `keyboardScrollPending` + `ScrollTo` keeps Up/Down selection visible (`TestSearchKeyboardArrowScrollsIntoView` PASS) while preserving manual scroll on mouse click (`TestSearchSelectLowerItemPreservesScroll` PASS). | **PASS** |
| `REG-035` | **Live Windows Multi-Process Test: Tray Quit / Win32 Job Object Kills Daemon** | **`TestREG_035` LIVE PASS on Windows 11:** built real `deziromenud.exe`, bound to Win32 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, confirmed live IPC `Hello`, closed Job Object without `Process.Kill()`, and confirmed `deziromenud.exe` (`PID=10824`) exited cleanly within `< 2s` with zero orphan process! Audited `daemon_windows.go` & `main.go` `shutdownAll`. | **PASS** |
| `REG-036` | **Alias Synchronized Across BOTH Search & Launchpad Immediately** | `TestREG_036` verified `ActionSetAppAliases` immediately updates BOTH `SearchItem.DisplayName` (with original name preserved in `DisplayPath`) AND `AppItemView.LaunchpadLabel` without re-typing, and clearing alias reverts both immediately. | **PASS** |
| Extra | **Taskbar Resident Left/Center Anchoring & Docked Taskbar Pill** | Verified `StartupConfig.TaskbarPosition` (`left`/`center`/`auto`, default `center`) TOML persistence, `TestComputeTaskbarAnchorAllEdges` (bottom/top/left/right + `left`/`center` dock pill coords), `SetCurrentProcessExplicitAppUserModelID("Deziro.DeziroMenu")`, and Settings UI (`07`). | **PASS** |

---

## 3. Full Test Suites, PE `0.1.5.0` Icons, Authenticode Signing & Multi-Arch Packaging

### 3.1 Windows 11 x64 Full Race, i18n AST, PE Icons & Authenticode Signing
```powershell
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```
- **Result: 21 / 21 test packages PASS** (`2m46s`, 0 failures, 0 data races):
  - `internal/i18n` AST Audit (`TestRepoI18nKeysAndFormatVerbs`): **411 / 411 call sites** verified across `zh-CN`, `en`, `eo`.
  - **All 36 / 36 Historical Regressions (`TestREG_001..TestREG_036`) PASS** under `-race`.
  - **10 / 10 Windows PE Icons (`TestV013_WindowsPEIconsAll5BinariesBothArches`):** all 5 binaries × `amd64`/`arm64` verified `.rsrc` contains `RT_ICON(3)`, `RT_GROUP_ICON(14)`, `RT_VERSION(16)` (`FileVersion=0.1.5.0`, `ProductVersion=0.1.5`) + `Subsystem=2 (WINDOWS_GUI)` on both `deziromenu.exe` builds.
  - **Live Authenticode Signing (`scripts/sign-windows.ps1`):** signed `0.1.5` `deziromenu.exe` via Windows Kits `signtool.exe` (`CN=DeziroMenu Code Signing, O=Deziro Project`, Thumbprint `7143BE4A61643FE5C0E871CEE632E2D74CA7F846`) + live DigiCert RFC 3161 timestamp (`CN=DigiCert SHA256 RSA4096 Timestamp Responder 2026 1`), verified pre-sign & post-sign `verify_winres.go` (`machine=0x8664 subsys=2 .rsrc=54272B [RT_ICON,RT_GROUP_ICON,RT_VERSION]`) PASS.

### 3.2 Real Linux Ubuntu 24.04.5 LTS + GTK 4.14.5 Docker Suite & Multi-Arch `.deb`/`.rpm`/AUR
- **Ubuntu 24.04.5 LTS `-race` Suite (`xvfb-run -a`):** `tests/integration` (`REG-001..REG-036` + `TestV015_` + `TestArchitectureBoundaries` + `TestLinuxReal`), `internal/ui/mygo`, `cmd/deziromenu`, `internal/i18n`, `internal/desktop`, `internal/desktop/linux`, `internal/appcore`, `internal/engine/core`, `internal/updater`, `internal/model`, `internal/persistence`: **ALL 11 / 11 PASS** under `-race`.
- **Real `0.1.5` `.deb` (`amd64` 9.9 MiB & `arm64` 8.9 MiB):** built cleanly (`-tags mygo_nowebview`), `dpkg -i dist/deziromenu_0.1.5_amd64.deb` installed cleanly, verified `--version` (`DeziroMenu 0.1.5`, `native-ui/no-webview`) on `deziromenu`/`deziromenud`/`deziromenuctl`, verified `ldd /usr/bin/deziromenu` pulls **ONLY** `libdl`/`libpthread`/`libc` (zero WebKitGTK/WebView), captured **8 live Linux GTK 4.14.5 screenshots** from `/usr/bin/deziromenu`, and cleanly removed via `dpkg -r deziromenu`.
- **Packaging Version Audit:** verified `0.1.5` across all 9 packaging files (`build-installer.ps1`, `deziromenu.nsi`, `deziromenu.iss`, `build-deb.sh`, `build-rpm.sh`, `deziromenu.spec`, `aur/PKGBUILD`, `aur/.SRCINFO`, `packaging/README.md`) — zero portable bundles.

---

## 4. Honest Remaining Limitations for `v0.1.5` Release Notes

1. **Self-Signed vs Commercial CA Authenticode Certificate:** `scripts/sign-windows.ps1` signs all Windows binaries and NSIS installers with a real SHA-256 Authenticode signature + DigiCert RFC 3161 timestamp (`CN=DeziroMenu Code Signing, O=Deziro Project`) and publishes public `DeziroMenu-CodeSigning.cer` for optional trust import; Windows SmartScreen will still warn until signed with a commercial EV/OV CA certificate (`DEZIRO_SIGN_PFX` / `DEZIRO_SIGN_THUMBPRINT`).
2. **Interactive Wayland/X11 Desktop Session:** Core Linux engine (`DZN2` mmap, `flock`, recursive `inotify`, 2nd-user `SO_PEERCRED`), `.deb` `dpkg -i`/`dpkg -r`, `REG-001..036`, and GTK 4.14.5 UI rendering under Xvfb are verified live in Ubuntu 24.04.5 LTS Docker. Live Wayland GlobalShortcuts portal, KDE `libgtk4-layer-shell.so.0`, IBus/Fcitx5 IME, and Orca/Narrator/NVDA screen-reader passes require bare-metal desktop sessions.
3. **Elevated Windows NTFS MFT/USN Live Run:** Medium-integrity SDDL `S:(ML;;NW;;;ME)`, Pass-1a `ProgressScanned` streaming, `AuthorizeDirChainWithDepth`, `BuildSerializedTrigramsFlat`, and AC-SEC-03 rejections were verified; live elevated `\\.\C:` volume MFT enumeration requires an Administrator-elevated session.
4. **ARM64 Hardware Execution:** `windows/arm64` (with `0.1.5.0` PE icons) and `linux/arm64` binaries & `.deb` packages cross-compile cleanly (`CGO_ENABLED=0 -tags mygo_nowebview`) and remain marked experimental until executed on native ARM64 hardware.
5. **Long-Duration Endurance Soaks:** Per user directive, 8-hour wall-clock D4 soak and 50k-doc/2 GiB D3 stress runs were skipped.
