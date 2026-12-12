# DeziroMenu v0.1.4 Verification & Acceptance Report (Spec §19 & §21)

- **Project:** DeziroMenu (`github.com/qiyuanhuakai/deziromenu`, App ID `io.deziro.DeziroMenu`, Release `v0.1.4`)
- **Spec Baseline:** `deziro-launcher-spec-v0.1.md` + `v0.1.0`–`v0.1.3` Releases + `v0.1.4` Real-World Polish, NTFS Low-IO/Medium-SDDL, Taskbar Resident Mode, `DestroyWindowOnHide` Survival, & Permanent CI Regression Suite (`REG-001..REG-025`)
- **Verification Date:** 2026-12-13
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

### 1.2 Version & CI Inventory (Spec §17.1)
| Dimension | Version / Artifact | Verification |
| --- | --- | --- |
| App / Release | **`0.1.4`** | Verified in `model.AppVersion`, `--version` on installed Linux `.deb` binaries (`deziromenu`, `deziromenud`, `deziromenuctl`), all 10 Windows PE `.syso` `VERSIONINFO` (`0.1.4.0`), and all 9 packaging files |
| Permanent CI Workflow | `.github/workflows/ci.yml` + `docs/ci-regression-policy.md` | Validated `windows-ci` (`windows-latest`, `-race`, 10-binary PE `verify_winres.go`, zero-private-key guard) and `linux-ci` (`ubuntu-24.04`, GTK4 + Xvfb `-race`, multi-arch `.deb`, zero-WebKitGTK `ldd`) |
| Historical Regression Suite | `tests/integration/regression_history_test.go` (`REG-001`..`REG-025`) | **25 / 25 PASS** under `-race` on BOTH Windows 11 AND Ubuntu 24.04.5 LTS (`xvfb-run`). Caught & drove fix for a real fatal concurrent `Client.Connect()` double-unlock crash (`internal/client/client.go:123`, fixed by `@engine-2` #180 -> 10/10 `-race` PASS). |

---

## 2. `v0.1.4` 12-Item + 2-Addendum Real-World QA Verification (`tests/integration/ac_v014_feedback_test.go`)

| # | Requirement | Automated & Live Verification Evidence | Status |
| --- | --- | --- | --- |
| 1 | **NTFS Helper Medium-Integrity SDDL, Low-IO MFT & Live Scan Progress** | Audited `internal/engine/ntfshelper/auth_windows.go`: `HelperPipeSDDL` includes `S:(ML;;NW;;;ME)` + `PIPE_REJECT_REMOTE_CLIENTS` + `ImpersonateNamedPipeClient`; `ntfs_accel.go` streams MFT batches directly into pointer-free `CompactWalkBuilder` (zero `map[string]*IndexedEntry` heap explosion); `BoundedFRNCache` memoizes per-dir auth; per-source `scanCancel` prevents concurrent duplicate scans; `TestV014_EngineNTFSSDDLAndLiveScanProgress` verified live `EventIndexStatus(SourceStateScanning, Scanned>0)` ticks before `SourceStateReady`. | **PASS** |
| 2 | **Image 1 Light-Mode Checkbox Contrast** | Visually verified in `09-modal-v014-light-checkboxes-contrast.png` (Windows & Linux): `renderThemedCheckbox` renders solid accent blue fill with pure white `✓` in Light & Dark modes (high contrast, single `×` close button). | **PASS** |
| 3 | **Images 3/4/5 Uniform Buttons** | Visually verified: NTFS buttons uniform `34px` (`08-settings-v014-sources-uniform-ntfs.png`), batch-hide bar buttons uniform `32px` (`04-launchpad-v014-batch-uniform.png`), all 4 Launchpad toolbar icon buttons uniform `32×32` bordered (`03-launchpad-v014-uniform-alias-folder.png`). | **PASS** |
| 4 | **Image 6 Launchpad Dropdown Zero Ping-Pong** | `TestLaunchpadDropdownNoPingPong`, `TestV014_AppCoreUnifiedFilterAliasAlphaFoldersFontsAndTaskbar`, & `TestREG_021_LaunchpadUnifiedFilterNoPingPong` PASS: atomic `ActionLaunchpadSetUnifiedFilter` + `syncingLPFilter` guard transitions cleanly across `all -> origin:windows -> origin:wsl -> pinned -> all` with zero bounce. | **PASS** |
| 5 | **Sliders Zero Freeze (`LaunchpadIconSize`, `FontScale`, `LabelMaxChars`, `Opacity`)** | `TestSlidersRapidDragNoFreeze` (100 rapid drag ticks) & `TestREG_023_RapidSliderUpdatesNonBlocking` PASS: mid-drag updates lightweight numeric label only and commits via `220ms`/`150ms` trailing debounce. | **PASS** |
| 6 | **Distinct Liquid Glass vs Matte Acrylic** | Visually verified side-by-side (`01-search-v014-liquid-glass.png` vs `02-search-v014-acrylic.png`): Liquid Glass uses `VibrancyGlassClear` + optical clarity + bright specular top rim vs matte frosted Acrylic (`glass.Blur{Radius: 18}`). | **PASS** |
| 7 | **Launchpad Label Length + Alias Display + Alphabetical Folder Sort + Tablet Folder Overlay** | `TestV014_ContractsConfigDefaultsAndI18n` & `TestV014_AppCoreUnifiedFilterAliasAlphaFoldersFontsAndTaskbar` PASS: default `LaunchpadLabelMaxChars=12` (clamped `[6, 28]`), primary Alias displayed as `LaunchpadLabel`, folders sorted alphabetically alongside apps (`03` shows `常用工具` between `Camera` & `潮汐灯`), and `05-launchpad-v014-tablet-folder-overlay.png` renders iPadOS-style app icon grid + inline click-to-rename title + top-right Dissolve & single Close icon. | **PASS** |
| 8 | **UI Font Family Selector & Taskbar Resident Mode** | `TestV014_AppCoreUnifiedFilterAliasAlphaFoldersFontsAndTaskbar` verified live Windows `ListSystemFonts()` = **288 installed fonts** (`Microsoft YaHei UI`, `Segoe UI`, `MiSans`, etc.) & live `TaskbarBounds()` (`Edge:bottom WorkW:1707 WorkH:1035 ScreenW:1707 ScreenH:1067`); `TestComputeTaskbarAnchorAllEdges` PASS; visually verified in `06` & `07`. | **PASS** |
| 9 | **Addendum #168: `DestroyWindowOnHide` Process Survival** | **`TestV014_DestroyWindowOnHideKeepsProcessAlive` PASS live on Windows 11:** launched real `-H=windowsgui` `deziromenu.exe` (`PID=11624`) with `DestroyWindowOnHide=true`, sent `--toggle` to hide/destroy the render window, verified main process stayed ALIVE `>2.2s`, sent `--show` to cleanly re-create the window, and verified survival! | **PASS** |
| 10 | **Addendum #169: Launchpad Auto-Focus Search Bar** | `TestLaunchpadFocusesSearchInputOnOpen` PASS + visually verified blinking text cursor inside `筛选应用...` immediately upon opening Launchpad (`03-launchpad-v014-uniform-alias-folder.png`). | **PASS** |

---

## 3. Full Test Suites, PE Icons, Authenticode Signing & Multi-Arch Packaging

### 3.1 Windows 11 x64 Full Race, i18n AST, PE Icons & Authenticode Signing
```powershell
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```
- **Result: 21 / 21 test packages PASS** (0 failures, 0 data races):
  - `internal/i18n` AST Audit (`TestRepoI18nKeysAndFormatVerbs`): **390 / 390 call sites** verified across `zh-CN`, `en`, `eo`.
  - **All 25 / 25 Historical Regressions (`TestREG_001..TestREG_025`) PASS** under `-race`.
  - **10 / 10 Windows PE Icons (`TestV013_WindowsPEIconsAll5BinariesBothArches`):** all 5 binaries × `amd64`/`arm64` verified `.rsrc` contains `RT_ICON(3)`, `RT_GROUP_ICON(14)`, `RT_VERSION(16)` (`0.1.4.0`) + `Subsystem=2 (WINDOWS_GUI)` on both `deziromenu.exe` builds.
  - **Live Authenticode Signing (`scripts/sign-windows.ps1`):** signed `0.1.4` `deziromenu.exe` via Windows Kits `signtool.exe` (`CN=DeziroMenu Code Signing, O=Deziro Project`, Thumbprint `7143BE4A61643FE5C0E871CEE632E2D74CA7F846`) + live DigiCert RFC 3161 timestamp, verified post-sign `verify_winres.go` (`subsys=2 .rsrc=54272B [RT_ICON,RT_GROUP_ICON,RT_VERSION]`) PASS.

### 3.2 Real Linux Ubuntu 24.04.5 LTS + GTK 4.14.5 Docker Suite & Multi-Arch `.deb`/`.rpm`/AUR
- **`tests/docker/run-linux-tests.sh`:** **ALL 4 PHASES PASS** (15/15 Linux `-race` packages, real kernel `DZN2` mmap/`flock`/recursive `inotify`/PSS `11.87 MiB`, 2nd-user `SO_PEERCRED`, zero-WebKitGTK `ldd`, Xvfb GTK 4.14.5).
- **Linux Historical Regression Suite:** `xvfb-run -a go test -race -count=1 -tags mygo_nowebview -run "TestREG_|TestV014_" ./tests/integration/...` + `go test -race ./internal/i18n/...` **ALL PASS** on Ubuntu 24.04.5 LTS.
- **Real `0.1.4` `.deb` (`amd64` 9.8 MiB & `arm64` 8.8 MiB):** built cleanly, `dpkg -i dist/deziromenu_0.1.4_amd64.deb` installed cleanly, verified `--version` (`0.1.4`, `native-ui/no-webview`) on `deziromenu`/`deziromenud`/`deziromenuctl`, captured 8 live Linux GTK 4.14.5 screenshots from `/usr/bin/deziromenu`, and **`dpkg -r deziromenu` -> `DPKG_UNINSTALL_OK`**.
- **RPM & AUR:** `bash -n` verified `build-rpm.sh` & `PKGBUILD`; audited `0.1.4` across `deziromenu.spec`, `PKGBUILD`, `.SRCINFO`, `packaging/windows/*`, `packaging/README.md` (zero portable bundles).

---

## 4. Honest Remaining Limitations for `v0.1.4` Release Notes

1. **Self-Signed vs Commercial CA Authenticode Certificate:** `scripts/sign-windows.ps1` signs all Windows binaries and NSIS installers with a real SHA-256 Authenticode signature + DigiCert RFC 3161 timestamp (`CN=DeziroMenu Code Signing, O=Deziro Project`) and publishes public `DeziroMenu-CodeSigning.cer` for optional trust import; Windows SmartScreen will still warn until signed with a paid commercial EV/OV CA certificate (`DEZIRO_SIGN_PFX` / `DEZIRO_SIGN_THUMBPRINT`).
2. **Interactive Wayland/X11 Desktop Session:** Core Linux engine (`DZN2` mmap, `flock`, recursive `inotify`, 2nd-user `SO_PEERCRED`), `.deb` `dpkg -i`/`dpkg -r`, `REG-001..025`, and GTK 4.14.5 UI rendering under Xvfb are verified live in Ubuntu 24.04.5 LTS Docker. Live Wayland GlobalShortcuts portal, KDE `libgtk4-layer-shell.so.0`, IBus/Fcitx5 IME, and Orca/Narrator/NVDA screen-reader passes require bare-metal desktop sessions.
3. **Elevated Windows NTFS MFT/USN Live Run:** Medium-integrity SDDL `S:(ML;;NW;;;ME)`, `CompactWalkBuilder` MFT streaming, `BoundedFRNCache` auth memoization, live helper probing, and AC-SEC-03 rejections were verified; live elevated `\\.\C:` volume MFT enumeration requires an Administrator-elevated session.
4. **ARM64 Hardware Execution:** `windows/arm64` (with `0.1.4.0` PE icons) and `linux/arm64` binaries & `.deb` packages cross-compile cleanly (`CGO_ENABLED=0 -tags mygo_nowebview`) and remain marked experimental until executed on native ARM64 hardware.
5. **Long-Duration Endurance Soaks:** Per user directive, 8-hour wall-clock D4 soak and 50k-doc/2 GiB D3 stress runs were skipped.
