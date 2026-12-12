# DeziroMenu v0.0.1 Verification & Acceptance Report (Spec §19 & §21)

- **Project:** DeziroMenu (`github.com/qiyuanhuakai/deziromenu`, App ID `io.deziro.DeziroMenu`, Release `v0.0.1`)
- **Spec Baseline:** `deziro-launcher-spec-v0.1.md` (v0.1, 2026-12-12)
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
| Native UI Stack | MyGo `v1.0.0-beta.11` + `deziro-ui` `v0.6.3` (`-tags mygo_nowebview`) | Same + **GTK 4.14.5** (`libgtk-4-dev`), `xvfb`, zero `libwebkit` |

### 1.2 Locked Dependencies (`go.mod` / `go.sum`)
- `github.com/egoist/mygo v1.0.0-beta.11` + `github.com/qiyuanhuakai/deziro-ui/packages/ui-native v0.6.3` — **verified compatible** on BOTH Windows 11 and Ubuntu 24.04 (GTK 4.14.5) under `-tags mygo_nowebview`.
- `seekfs` upstream baseline: `v1.12.1` (`05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef`, MIT + `NOTICE.md` attributed in `THIRD_PARTY_NOTICES.md`).
- `golang.org/x/sys v0.51.0`, `golang.org/x/text v0.45.0`, `golang.org/x/net v0.65.0`, `github.com/BurntSushi/toml v1.6.0`, `github.com/google/uuid v1.6.0`, `github.com/mozillazg/go-pinyin v0.21.0`.

### 1.3 Version & Migration Inventory (Spec §17.1)
| Dimension | Version | Migration & Compatibility Verification |
| --- | --- | --- |
| App / Release | `0.0.1` | Reported by all 5 binaries (`deziromenu`, `deziromenud`, `deziromenuctl`, `deziromenu-extractor`, `deziromenu-ntfs-helper`) |
| Config `schema_version` | `1` | Legacy `v0` backed up (`config.toml.bak-v0`) before atomic replace; future versions (`> 1`) rejected without modifying file |
| IPC `protocol_version` | `1` | Multiplexed JSONL, 1 MiB frame cap, 50/200 batch caps; helper uses separate minimal `helper-protocol v1` |
| Index `index_format_version` | `1` | Atomic `deziromenu-tmp-*` + fsync + rename + SHA-256 checksums; incompatible format rebuilds without touching apps/config/history |

---

## 2. Architecture Boundaries, Zero-WebView & Cross-Platform Suites

### 2.1 Windows 11 x64 Full Race & Boundary Suite
```powershell
go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
```
- **Result: 19 / 19 test packages PASS** (0 failures, 0 data races).
- **All 6 Architecture Boundaries (`TestArchitectureBoundaries`):** PASS (`appcore` zero UI imports; `ui/mygo` zero engine/protocol/client/extractor imports; `engine/core` zero Win32/GTK/`*_windows.go`; `engine/server` zero UI; `extractor` zero `net/http`/UI; `client` zero UI/`engine/core`/`engine/server`).
- **Zero-WebView Check (`TestNoWebViewDependencies`):** `go list -tags mygo_nowebview -deps ./...` has **0 WebView2/WebKitGTK dependencies**; all **5 binaries** (`deziromenu`, `deziromenud`, `deziromenuctl`, `deziromenu-extractor`, `deziromenu-ntfs-helper`) build cleanly with `-tags mygo_nowebview`.
- **Cross-Compile (`TestLinuxCrossCompile`):** `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` `go vet` & `go build` **PASS** across all headless binaries (incl. `deziromenu-ntfs-helper`) and internal packages; zero `mygo`/`deziro-ui`/`x/sys/windows` imports in headless binaries; real `unix.Mmap`/`unix.Flock` verified.

### 2.2 Real Linux Ubuntu 24.04.5 LTS Docker Suite (`tests/docker/run-linux-tests.sh`)
```powershell
pwsh -File tests/docker/run-linux-tests.ps1
# Executes inside Ubuntu 24.04.5 LTS (Linux 7.0.14-linuxkit x86_64, Go 1.27.5, GTK 4.14.5)
```
- **Phase 1 — Full Linux `-race` unit & headless tests:** **15 / 15 packages PASS** (`model`, `protocol`, `query`, `persistence`, `extractor`, `engine/core`, `engine/ntfshelper`, `engine/platform`, `engine/server`, `client`, `appcore`, `desktop`, `desktop/linux`, `cmd/deziromenuctl`, `cmd/deziromenu-extractor`).
- **Phase 2 — Real Linux kernel integration tests (`tests/integration/linux_real_test.go`):** **ALL PASS (6.33s)**
  - `PORT-004_real_mmap_and_flock`: Real `unix.Mmap`/`Munmap` and real exclusive `unix.Flock` contention verified.
  - `PORT-003_reject_virtual_mounts`: `/proc`, `/sys`, `/dev` rejected cleanly.
  - `AC-QRY-02_case_backslash_nonutf8`: Case-sensitive `CaseProbe_Alpha.txt` vs `caseprobe_alpha.txt`, literal backslash `back\slash_name.txt`, and non-UTF-8 raw bytes `raw_nonutf8_\xff\xfe.txt` (`CurrentNativePathBytes`) all preserved with distinct `ResultID`s.
  - `PORT-003_real_recursive_inotify`: Live nested-dir create -> rename -> delete reflected in **0.34 s**.
  - `TestLinuxMultiProcessPSS`: Real `deziromenud` + `deziromenuctl` + `deziromenu-extractor` E2E CJK content search (`索引验证`) with real `/proc/<pid>/smaps_rollup` telemetry: **`Pss = 12,277 kB (~11.99 MiB)`**, **`Rss = 13,420 kB (~13.11 MiB)`**, **`Private_Dirty = 11,840 kB (~11.56 MiB)`**, **`Open FDs = 14`**.
- **Phase 3 — Real 2nd-user `AC-SEC-01` Isolation (`deziro` UID 1050 vs `otheruser` UID 1051):** **ALL PASS**
  - Runtime dir `0700 deziro:deziro`, UDS socket `0600 deziro:deziro`.
  - `otheruser` rejected by `0700`/`0600` filesystem ACLs.
  - Even after temporarily relaxing permissions to `0755`/`0666`, **`SO_PEERCRED` UID verification inside `deziromenud` STILL REJECTED `otheruser`**.
  - `otheruser` denied read access to `deziro`'s private `engine_state.json`.
  - Live daemon PSS during test: **`Pss = 12,184 kB (~11.90 MiB)`**, **`Open FDs = 14`**.
- **Phase 4 — Real Linux GTK 4.14.5 Native GUI Build, `ldd` & Xvfb Smoke:** **ALL PASS**
  - `go build -tags mygo_nowebview ./cmd/deziromenu` produced 23 MiB native binary (`DeziroMenu 0.0.1 ... linux/amd64, native-ui/no-webview`).
  - `ldd deziromenu` confirmed **ZERO `libwebkit` / `webview` shared library linkage** (`AC-REL-03`).
  - `go test -race -tags mygo_nowebview ./internal/ui/mygo/... ./cmd/deziromenu/...` on Linux -> **PASS**.
  - Live `GDK_BACKEND=x11 xvfb-run deziromenu --no-daemon --smoke-capture` exited **0** and rendered all 4 PNG screenshots on real Ubuntu 24.04 + GTK 4.14.5 (visually verified: crisp Noto CJK rendering, light/dark themes, exact 4 settings groups, Linux-appropriate IDX-005 directory-scan card).

---

## 3. M6 Windows NTFS Privileged Helper Audit (`IDX-005` / `AC-SEC-03`)

- **Test Suite:** `go test -race -v -run TestAC_SEC_03_NTFSHelperAndGracefulFallback ./tests/integration/...` + `internal/engine/ntfshelper` unit tests -> **PASS**.
- **Live Binary Verification (`deziromenu-ntfs-helper.exe` on Windows 11, standard non-elevated user):**
  - `--version` reports `0.0.1`; `--self-test` confirms `metadata_only=true`.
  - Over a real Windows Named Pipe (`ImpersonateNamedPipeClient` + `PIPE_REJECT_REMOTE_CLIENTS` + protected DACL), helper reported `installed=true running=true available=false elevated=false reason="helper is running without elevation; raw NTFS volume access requires Administrator/SYSTEM privilege"`.
  - **All 8 forbidden methods** (`exec`, `run_command`, `read_content`, `extract_text`, `snippet`, `launch_app`, `enum_all_volumes`, `shell`) were **explicitly rejected**.
  - **All 5 dangerous/out-of-scope roots** (`\\server\share\docs`, `\\.\C:`, `C:\Users\..\Windows\System32`, `relative\path`, empty) were **explicitly rejected**.
  - `core.Engine` requesting `SourceModeNTFSAccelerated` when helper is absent/unprivileged **gracefully fell back** to `IndexStatus.Mode = directory_walk` with a clear non-empty `FallbackReason` and populated `EngineCapabilities.NTFSHelper`.
  - Linux builds compile clean stubs (`stub_linux.go`) with zero Windows API leakage and pass Linux `-race` tests.

---

## 4. Defects Found & Verified Fixed During QA Audit

Independent QA caught and verified fixes for **4 real defects** before `v0.0.1` sign-off:

1. **Engine `WaitIdle` / Content Publish Race (`internal/engine/core/engine.go`)** — `WaitIdle` returned after `popContentTask` emptied `taskOrder` before `processContentTask`/`publishSnapshot` committed. Fixed by `@engine` (#23); re-verified 3/3 `-race` PASS.
2. **Windows Overlapped Named Pipe Disconnect Bug (`internal/engine/platform/ipc_windows.go`)** — Stack-allocated `windows.Overlapped` + non-nil `&n` in overlapped `ReadFile`/`WriteFile` caused spurious `io.EOF` disconnects under rapid RPCs. Fixed by `@engine` (#29: heap-resident `Overlapped` structs/events + raw `kernel32` NULL byte-count + `GetOverlappedResult(..., true)` + full write loop); re-verified 3/3 D1 PASS.
3. **UI Async Subscriber Flake (`internal/ui/mygo/ui_test.go`)** — Single-frame assertion raced with async `core.Subscribe` delivery under `-race`. Fixed by `@ui` (#27); re-verified 5/5 PASS.
4. **Linux `pathToFileURI` Bug (`internal/desktop/copy.go:86-93`)** — Caught in Ubuntu 24.04 Docker (`TestFormatCopyPayloadACT002`): on Linux `filepath.ToSlash` is a no-op so Windows drive paths produced `file:///C:%5CWork%5C...`. Fixed by `@appcore` (#48: normalize `\`->`/` only in Windows drive/UNC branches while preserving POSIX literal-backslash filenames); re-verified PASS on both Ubuntu 24.04 Docker and Windows 11.

---

## 5. Benchmarks & Voidtools Everything Comparison (`AC-REL-04`)

### 5.1 Core Benchmarks (Isolated Processes, Seed `20261212`, Windows 11 x64 + Real Linux PSS)
| Dataset / Scenario | Kind | Measured Latency | Measured Memory & Handles | Spec §15.4 Target | Status |
| --- | --- | --- | --- | --- | --- |
| **D0** App Catalog (800 apps) | Headless `AppCore` | p50 = 0.50 ms, **p95 = 1.52 ms** | Win Private 65.95 MiB, GoHeap 6.01 MiB | p95 ≤ 20 ms | **PASS** |
| **D1** Real NTFS + IPC + Watcher (5,200 entries, 3 runs) | **Real NTFS + Named Pipe + ReadDirectoryChangesW** | **Warm IPC p95 = 10.10–11.51 ms**; **Watcher p50 = 203–225 ms, p95 = 1168–1744 ms** | Win Private 125–141 MiB, WS 96–112 MiB, Handles 227–240 | Warm ≤ 150 ms; Watch ≤ 2,000 ms | **PASS** |
| **D2** 1M Filename Entries + OS `MapViewOfFile` | **Synthetic 1M + real OS mmap** | Shard **26.85 MiB**, Build 2.59 s, **Warm p95 = 28.73 ms** | **Peak Private 697.07 MiB**, GoHeap **3.77 MiB** | Warm ≤ 150 ms; Peak ≤ 768 MiB | **PASS** |
| **D3** Multi-Format Content Corpus (257 docs + 5 faults incl. 100 MiB zip bomb) | **Real NTFS + `deziromenu-extractor` worker** | **Warm p95 = 64.54 ms** | Win Private **60.23 MiB**, WS 24.90 MiB, Handles 170 | Warm ≤ 300 ms; ≤ 256/448 MiB | **PASS** |
| **D4** Scaled Stability (600 queries + 10 content toggles) | Real `core.Engine` + `extractor.Pool` | 9.04 s total | Private Δ **+0.73 MiB**, Goroutines Δ **0**, `SnapReaders=(0,0)` | Δ ≤ 32 MiB, 0 leaks | **PASS** |
| **Live Daemon (Windows 11)** | `deziromenud.exe` | File + CJK content verified | **Private 48.84 MiB, WS 12.90 MiB, Handles 154, WebView DLLs 0** | Low memory, 0 WebView | **PASS** |
| **Live Daemon (Ubuntu 24.04 Linux)** | `deziromenud` | File + CJK content verified | **`Pss = 11.90–11.99 MiB`, `Rss = 13.0–13.1 MiB`, `Open FDs = 14`** | Low memory (Linux PSS) | **PASS** |

### 5.2 Same-Condition Everything Comparison (`AC-REL-04`)
Full methodology, raw numbers, and root-cause analysis are recorded in **`docs/benchmarks/everything-comparison.md`** (`tests/benchmarks/everything_cmp_test.go`, 10,449 exact identical real NTFS entries):
- **Voidtools Everything 1.4.1.1032 (Portable Folder Mode, ordinary user):** build = **1.57 s**, disk = **0.41 MiB**, Active Private = **6.71 MiB**, Active WS = **22.01 MiB**, Handles = 262.
- **DeziroMenu `v0.0.1` (`deziromenud.exe`, Walk Mode, filename-only, ordinary user):** build = **6.23 s**, disk = **12.71 MiB**, Active Private = **117.93 MiB**, Active WS = **93.22 MiB**, Handles = 249, Persistent IPC **p95 = 0.56 ms** (`deziromenuctl` cold CLI spawn p95 = 157.38 ms vs `es.exe` p95 = 1569.71 ms).
- **Honest Conclusion:** DeziroMenu meets all Spec §15.4 targets with sub-millisecond IPC search, but **does NOT use less memory or disk than Voidtools Everything** on filename-only indexing due to Go runtime/GC baseline and JSON entry metadata in `.dzn` shards (actionable packed-binary shard optimization identified for `v0.1+`).

---

## 6. Spec §19 Acceptance Matrix Summary

| ID Group | Status | Evidence |
| --- | --- | --- |
| **AC-APP-01..05** | **PASS** | `TestAC_APP_01_to_05`, live Windows AppsFolder + icons, Linux XDG `.desktop` unit tests |
| **AC-UX-01..06** | **PASS (automated) / PARTIAL (interactive desktop)** | `ui.Tester` IME/ARIA/ViewModel tests + live Windows 11 & Ubuntu 24.04 GTK 4.14.5 Xvfb GPU smoke captures PASS; manual Wayland compositor/portal/IBus/Fcitx5/Orca/Narrator/NVDA passes remain pending real desktop hardware |
| **AC-QRY-01..08** | **PASS** | `TestAC_QRY_01_ASTAndFiltersContract`, `TestAC_QRY_01_03_05_08_EngineEndToEnd`, `TestAC_ACT_01_02_03_and_QRY_04_06_07`, `TestLinuxRealPlatformAndSecurity` (`A`/`a`, `\`, non-UTF-8) |
| **AC-ACT-01..03** | **PASS** | `TestAC_ACT_01_02_03_and_QRY_04_06_07`, `internal/desktop/copy.go` verified on Windows & Linux |
| **AC-TXT-01..10** | **PASS** | `TestAC_TXT_ExtractorEndToEnd`, `TestAC_TXT_04_06_07_10_EngineEndToEnd` (Windows & Linux Docker) |
| **AC-IDX-01..06** | **PASS** | `TestAC_IDX_and_SEC_EndToEnd`, `TestLinuxRealPlatformAndSecurity` (real recursive `inotify`), `internal/engine/core` tests |
| **AC-SEC-01..04** | **PASS** | **AC-SEC-01** verified live with real 2nd Linux user (`otheruser` UID 1051 rejected by `0700`/`0600` AND `SO_PEERCRED` on `0666` socket) + Windows DACL; **AC-SEC-02/04** verified live; **AC-SEC-03** verified live against `deziromenu-ntfs-helper.exe` Named Pipe |
| **AC-HIS-01..03** | **PASS** | `TestAC_HIS_01_02_03`, `TestAC_ACT_01_02_03_and_QRY_04_06_07` |
| **AC-MEM-01..04** | **PASS** (scaled stress) | D0–D4 isolated Windows benchmarks + real Linux daemon `Pss = 11.9 MiB` (long 8h/50k stress skipped per user directive) |
| **AC-REL-01..04** | **PASS** | **AC-REL-01** migration/downgrade/cross-OS PASS; **AC-REL-02** packaging scripts & README ready; **AC-REL-03** zero WebView2/WebKitGTK (`ldd` + `go list` + live `WebViewDLLs=0`) + headless CLI PASS; **AC-REL-04** real Everything comparison recorded in `docs/benchmarks/everything-comparison.md` |

---

## 7. Honest Remaining Limitations for `v0.0.1` Release Notes

1. **Linux Interactive Desktop Session (Wayland / X11 WM / IME / Screen Readers):** Core Linux engine, `mmap`, `flock`, recursive `inotify`, 2nd-user `SO_PEERCRED`, PSS telemetry, and native GTK 4.14.5 GUI rendering under Xvfb are **verified live in Ubuntu 24.04.5 LTS Docker**. Interactive compositor behaviors (GNOME/Wayland GlobalShortcuts portal, KDE/Wayland `libgtk4-layer-shell.so.0`, Cinnamon/X11 global hotkey, live IBus/Fcitx5 IME, and Orca/Narrator/NVDA screen readers) require live desktop testing on bare-metal/VM sessions.
2. **Elevated Administrator NTFS MFT/USN Live Run:** `deziromenu-ntfs-helper.exe` was verified live as a standard non-elevated user (confirming AC-SEC-03 rejections, real `ImpersonateNamedPipeClient`, and graceful fallback to `directory_walk`), and MFT/USN parsing/replay/gap/rename/ACL-revocation logic was verified via unit tests; live elevated `\\.\C:` volume enumeration requires an Administrator-elevated session.
3. **Long-Duration Stress Benchmarks:** Per explicit user directive, 8-hour wall-clock D4 soak and 50,000-doc / 2 GiB D3 corpus stress runs were skipped for `v0.0.1`.
