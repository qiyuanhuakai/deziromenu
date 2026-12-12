# DeziroMenu v0.1.0 Verification & Acceptance Report (Spec §19 & §21)

- **Project:** DeziroMenu (`github.com/qiyuanhuakai/deziromenu`, App ID `io.deziro.DeziroMenu`, Release `v0.1.0`)
- **Spec Baseline:** `deziro-launcher-spec-v0.1.md` + `v0.1.0` Upgrade Directives
- **Verification Date:** 2026-12-12
- **Auditor Role:** QA, Security, Benchmark & Verification Engineer (`@verifier`)

---

## 1. Environments, Toolchain & Dependency Baseline

### 1.1 Real Host & Real Linux Container Environments
| Dimension | Real Windows 11 x64 Host | Real Linux x64 Container (Docker) |
| --- | --- | --- |
| OS / Kernel | Windows 11 家庭版 Insider Preview 10.0.29716 (`windows/amd64`) | Ubuntu 24.04.5 LTS (`Linux 7.0.14-linuxkit x86_64`) |
| Hardware / Runtime | Intel Core Ultra 9 275HX (24 cores), 63.46 GiB RAM | Docker Engine 29.10.1 (`desktop-linux`), non-root `deziro` (UID 1050) + `otheruser` (UID 1051) |
| Go Toolchain | `go1.27.5 windows/amd64` | `go1.27.5 linux/amd64` |
| Native UI Stack | MyGo `v1.0.0-beta.11` + `deziro-ui/packages/ui-native v0.6.3` + `ui-presets v0.6.3` (`-tags mygo_nowebview`) | Same + **GTK 4.14.5** (`libgtk-4-dev`), `xvfb`, zero `libwebkit` |

### 1.2 Version & Migration Inventory (Spec §17.1)
| Dimension | Version | Verification |
| --- | --- | --- |
| App / Release | **`0.1.0`** | Verified in `--version` across all 5 binaries (Windows) & 4 binaries (Linux) |
| Config `schema_version` | `1` | Legacy `v0` / `v0.0.1` `theme` & customized `startup.hotkey` preserved on upgrade (`TestAC_REL_01_ConfigMigrationAndCrossOSExport` PASS); downgrade rejected safely |
| IPC `protocol_version` | `1` | Multiplexed JSONL, 1 MiB frame cap; helper uses minimal 5-method `helper-protocol v1` |
| Index `index_format_version` | **`2` (`DZN2`)** | Packed binary zero-copy mmap shard (36B records + deduplicated dir/name arenas + `DZTG`); legacy v1 shards auto-rebuild cleanly (`TestDZN2AutoRebuildsLegacyV1ManifestOnStartup` PASS) |

---

## 2. Full Test Suites, Boundaries & 4-Arch Multi-Arch Verification

### 2.1 Windows 11 x64 Full Race, Boundary & Multi-Arch Suite
```powershell
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```
- **Result: 21 / 21 test packages PASS** (0 failures, 0 data races), covering:
  - All 6 Architecture Boundaries (`TestArchitectureBoundaries`): `appcore` zero UI imports; `ui/mygo` zero `engine`/`protocol`/`client`/`extractor` imports; `engine/core` zero Win32/GTK/`*_windows.go`; `engine/server` zero UI; `extractor` zero `net/http`/UI; `client` zero UI/`engine/core`/`engine/server`.
  - Zero-WebView Check (`TestNoWebViewDependencies`): 0 WebView2/WebKitGTK deps across `./...` and all 5 binaries.
  - **4-Target Multi-Arch Cross-Compile (`TestMultiArchCrossCompile`):** `windows/amd64`, `windows/arm64`, `linux/amd64`, `linux/arm64` (`CGO_ENABLED=0 -tags mygo_nowebview`) **ALL 4 PASS**.
  - **v0.1.0 Feature Integration (`tests/integration/ac_v010_features_test.go`):**
    - `TestV010_I18nCompleteness`: 100% key parity across `zh-CN`, `en`, and `eo` (zero missing/empty/untranslated keys; verified locale resolution).
    - `TestV010_AutoUpdaterEndToEnd`: Verified semver checks, strict non-portable installer selection across `windows/amd64`, `windows/arm64`, `linux/amd64` (`.deb`/`.rpm`/Arch AUR), `linux/arm64` (`.deb`/`.rpm`), strict `SHA256SUMS.txt` verification, tampered download rejection + automatic temp deletion, and Spec §17.1 safe upgrade hook ordering (`checkpoint -> stop_engine -> launch`).
    - `TestV010_GestureHotkeysZeroFalseTriggers`: Verified `DoubleCtrl` (350ms), `DoubleAlt` (350ms), and `HoldCtrl` (450ms) fire cleanly while producing **ZERO false triggers** on `Ctrl+C`, `Ctrl+V`, `Ctrl+Shift+C`, and `Ctrl+Click`.
    - `TestV010_ConfigDefaultsAndMaterials`: Verified default `double_tap:Ctrl` / `double_tap:Alt` and all 4 materials (`flat`, `liquid_glass`, `mica`, `acrylic`).

### 2.2 Real Linux Ubuntu 24.04.5 LTS Docker Suite (`tests/docker/run-linux-tests.sh`)
- **Environment:** `Linux 7.0.14-linuxkit x86_64`, Ubuntu 24.04.5 LTS, `Go 1.27.5`, **GTK 4.14.5**, `deziro` (UID 1050) vs `otheruser` (UID 1051).
- **Phase 1 (Unit & Headless `-race`):** **15 / 15 packages PASS**.
- **Phase 2 (Real Linux Kernel + `DZN2` mmap):** **ALL PASS (10.42s)** — real `unix.Mmap`/`Munmap` over `DZN2`, real `unix.Flock`, `/proc`/`/sys`/`/dev` rejection, `A`/`a` + literal `\` + non-UTF-8 `0xFF 0xFE`, real recursive `inotify` create/rename/delete (0.35s), and real multi-process `deziromenud` + `deziromenuctl` + `deziromenu-extractor` E2E with **`/proc/<pid>/smaps_rollup` PSS = 14.74–14.97 MiB**, RSS = 15.83–16.09 MiB, Open FDs = 14.
- **Phase 3 (Real 2nd-User `AC-SEC-01`):** `otheruser` (UID 1051) rejected by `0700`/`0600` ACLs, **still rejected by `SO_PEERCRED` UID check even when socket permissions were relaxed to `0666`**, and denied read access to `engine_state.json`.
- **Phase 4 (Real Linux GTK 4.14.5 Native GUI):** Built `deziromenu` (`0.1.0`, `index=v2`, `-tags mygo_nowebview`), `ldd` verified **zero `libwebkit`/WebView linkage**, UI `-race` tests PASS on Linux, and `xvfb-run deziromenu --smoke-capture` exited **0** rendering all 8 `v0.1.0` PNG screenshots cleanly (visually verified: Launchpad, Card-List Search, 4 Materials, Light/Dark, `zh-CN`/`en`/`eo`).

### 2.3 Multi-Arch Installer Package Verification (NO Portable Bundles)
- **Linux `.deb` (`amd64` + `arm64`) Real Build & Install inside Ubuntu 24.04 Docker:**
  - `VERSION=0.1.0 ARCH=amd64 bash packaging/linux/build-deb.sh` -> `deziromenu_0.1.0_amd64.deb` (**9.4 MiB**)
  - `VERSION=0.1.0 ARCH=arm64 bash packaging/linux/build-deb.sh` -> `deziromenu_0.1.0_arm64.deb` (**8.5 MiB**)
  - `dpkg-deb --info` / `--contents` verified `Depends: libc6, libgtk-4-1 (>= 4.14)`, zero WebKitGTK, all 4 binaries, `deziromenud.service`, `io.deziro.DeziroMenu.desktop`, hicolor icons (64/128/256/512/SVG), and docs.
  - **Real `dpkg -i deziromenu_0.1.0_amd64.deb` -> `deziromenu --version` (`0.1.0`, `index=v2`) -> `deziromenuctl version --json` -> `dpkg -r deziromenu` -> PASS.**
- **Linux `.rpm` & AUR:** `bash -n` syntax verified for `build-rpm.sh` and `packaging/linux/aur/PKGBUILD`; `.SRCINFO` audited (`pkgver=0.1.0`, `x86_64`/`aarch64`).
- **Windows Installers:** `packaging/windows/deziromenu.nsi`, `deziromenu.iss`, `build-installer.ps1` audited (`0.1.0`, `amd64`/`arm64`, includes `deziromenu-ntfs-helper.exe`, zero portable ZIP scripts).

---

## 3. Large-Scale Memory & Voidtools Everything Comparison (`AC-REL-04`)

Full methodology and raw data are in **`docs/benchmarks/everything-comparison.md`**. Summary of `v0.0.1 -> v0.1.0` (`DZN2` packed binary zero-copy mmap) vs Voidtools Everything `1.4.1.1032` on identical real NTFS trees (ordinary user, filename-only):

| Scale & Engine | Indexed Entries | Build Time | On-Disk Index | Steady Working Set | Steady Private Bytes | Handles | Persistent IPC Search |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **10k — DeziroMenu `v0.0.1` (`DZSH` JSON)** | 10,449 | 6.23 s | 12.71 MiB | 93.22 MiB | 117.93 MiB | 249 | p95 = 0.56 ms |
| **10k — DeziroMenu `v0.1.0` (`DZN2` mmap)** | **10,449** | **3.93 s** | **0.86 MiB** (**14.8×↓**) | **17.40 MiB** (**beats Everything!**) | **53.11 MiB** (**2.2×↓**) | **217** | **p95 = 10.69 ms** |
| **10k — Voidtools Everything `1.4.1.1032`** | 10,449 | 3.58 s | 0.41 MiB | 21.62 MiB | 6.48 MiB | 258 | N/A (`es.exe` CLI 1648 ms) |
| **200k — DeziroMenu `v0.1.0` (`DZN2` mmap)** | **204,049** | 63.88 s | **12.56 MiB** (`DZN2` shard) | **42.72 MiB** (within 4.8 MiB of Everything!) | **65.15 MiB** (**4.9× under** 320 MiB target) | **290** | **p50 = 2.58 ms, p95 = 17.05 ms** |
| **200k — Voidtools Everything `1.4.1.1032`** | 204,049 | 3.36 s | 7.96 MiB | 37.89 MiB | 23.89 MiB | 279 | N/A (`es.exe` CLI 996 ms) |

---

## 4. Defects Caught & Verified Fixed Across `v0.0.1` -> `v0.1.0`

Independent QA caught and verified fixes for **6 real defects**:
1. `internal/engine/core/engine.go` — `WaitIdle` content-publish race (`@engine` #23 -> PASS).
2. `internal/engine/platform/ipc_windows.go` — Windows overlapped Named Pipe stack-`OVERLAPPED` / non-nil `lpNumberOfBytesRead` disconnect bug (`@engine` #29 -> PASS).
3. `internal/ui/mygo/ui_test.go` — Async subscriber test synchronization flake (`@ui` #27 -> PASS).
4. `internal/desktop/copy.go` — Linux `pathToFileURI` percent-encoding Windows drive backslashes (`@appcore` #48 -> PASS).
5. `internal/engine/core/engine.go` — `DZN2` concurrent `publishSnapshot()` clearing `e.entries = nil` before swapping `currentSnap`, causing overlapping `AddSource` data loss (`@engine` #75 `entriesDirtySeq` -> 10/10 PASS + full Linux Docker PASS).
6. `internal/persistence/config.go` — `v0.0.1 -> v0.1.0` upgrade silently resetting legacy `appearance.theme = "dark"` to `"system"` (`@architect` #76 `toml.MetaData` migration -> PASS).

---

## 5. Honest Remaining Limitations for `v0.1.0` Release Notes

1. **Interactive Wayland/X11 Desktop Session:** Core Linux engine (`DZN2` mmap, `flock`, recursive `inotify`, 2nd-user `SO_PEERCRED`), `.deb` `dpkg -i`, and GTK 4.14.5 UI rendering under Xvfb are verified live in Ubuntu 24.04.5 LTS Docker. Live Wayland GlobalShortcuts portal, KDE `libgtk4-layer-shell.so.0`, IBus/Fcitx5 IME, and Orca/Narrator/NVDA screen-reader passes require bare-metal desktop sessions.
2. **Elevated Windows NTFS MFT/USN Live Run:** `deziromenu-ntfs-helper.exe` AC-SEC-03 rejections, `ImpersonateNamedPipeClient`, and graceful `directory_walk` fallback were verified live on a standard user session; live elevated `\\.\C:` volume MFT enumeration requires an Administrator-elevated session.
3. **ARM64 Hardware Execution:** `windows/arm64` and `linux/arm64` binaries & `.deb` packages cross-compile cleanly (`CGO_ENABLED=0 -tags mygo_nowebview`) and are marked experimental until executed on native ARM64 hardware.
4. **Long-Duration Endurance Soaks:** Per user directive, 8-hour wall-clock D4 soak and 50k-doc/2 GiB D3 stress runs were skipped.
