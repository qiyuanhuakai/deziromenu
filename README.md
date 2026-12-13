# DeziroMenu

**DeziroMenu** is a cross-platform native application launchpad and local filename/content search tool for Windows 11 (`amd64` / `arm64`) and Linux (`amd64` / `arm64`), built with **Go 1.27**, **MyGo Native UI** (`-tags mygo_nowebview`, zero WebView2 / WebKitGTK), **deziro-ui Native** (`ui-native` + `ui-presets`), and a zero-copy packed-binary indexing core (`DZN2`) derived from **seekfs v1.12.1**.

## Highlights (v0.1.5)

- **Authentic `deziro-ui` Liquid Glass, Scrollable Font SearchSelect & Zero-Wrap Dropdowns:**
  - Fixed opaque `#ffffff` secondary button surface fills so every button, toolbar icon, folder pill, and modal control uses genuine translucent `deziro-ui` Liquid Glass styling; added single-line `MinWidth` dropdowns and a searchable, scrollable `uikit.SearchSelect` font picker for all installed system fonts.
- **Live MFT/Walk Scan Progress, Counting-Sort `DZN2` & Real Engine Memory Trim:**
  - Streams live `ProgressScanned` updates right from Phase 1 NTFS MFT enumeration and ordinary directory walks (paired with a `500 ms` active-scan poller so progress never sticks at `0`).
  - Checks `excludePaths` before directory ACLs, inherits verified parent directory permissions, and builds `DZN2` trigrams with a 2-pass flat counting-sort slab (cutting peak build RAM & GC CPU).
  - `memory.trim` purges caches/idle snapshots/idle extractors and runs double `GC` + `debug.FreeOSMemory()` + `TrimProcessWorkingSet()`, plus an instant **"Trim Engine Memory Now"** button in Settings.
- **Rock-Solid Process Lifecycle (Tray Quit Job Object + Working Windows Auto-Updater):**
  - Windows `deziromenu.exe` binds GUI-spawned `deziromenud.exe` to a Win32 Job Object (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) so Tray -> Quit guarantees zero orphaned scanner processes.
  - Auto-updater runs `VerifySHA256 -> StopWrites -> Checkpoint -> StopEngine -> StopAllHelpers` (zero-flash Toolhelp cleanup) `-> ShellExecuteW` detached NSIS launch `-> QuitSelf`, and `deziromenu.nsi` terminates lingering processes cleanly before overwriting files.
- **Synced Aliases, Dynamic Launchpad Tile Sizing, Keyboard Auto-Scroll & All Shortcuts Configurable:**
  - User Aliases synchronize instantly across BOTH Search and Launchpad; manually added apps classify naturally into **Windows** or **WSL** (no separate Manual tab); changing `LaunchpadLabelMaxChars` dynamically resizes tile width and column count.
  - Search `...` menu anchors directly to the pointer/button; `Up`/`Down` arrow keys automatically scroll `VirtualList` into view; all 10 in-app shortcuts are configurable with live keycap recording and Reset Defaults.
- **Taskbar Resident Dock Pill (Left / Center / Auto) & Permanent GitHub Actions CI (`REG-001`–`REG-036`):**
  - Opt-in **Keep in Taskbar (`TaskbarResident`)** with **Left / Center / Auto** alignment docks a frameless trigger pill on the taskbar and slides DeziroMenu cleanly out from that exact position.
  - Pure-Go COFF `.syso` PE icons (`0.1.5.0`) on all 5 Windows executables (`amd64` & `arm64`) + NSIS installers, signed with SHA-256 Authenticode + DigiCert RFC 3161 timestamps, verified by permanent Windows 11 + Ubuntu 24.04 GTK4 GitHub Actions CI.
- **Zero Windows Console Flash:** Windows GUI `deziromenu.exe` compiles with `-H=windowsgui` (`IMAGE_SUBSYSTEM_WINDOWS_GUI`) and all background child spawns (`deziromenud`, `deziromenu-extractor`, non-terminal launches) set `CREATE_NO_WINDOW`.
- **Full Internationalization (`internal/i18n`):** Simplified Chinese (`zh-CN`), English (`en`), and Esperanto (`eo`), with 100% key parity across every screen, modal, and tray menu.
- **Dual Gesture Hotkeys:** Supports **Double-Tap**, **Long-Press**, and **Key Combo** triggers with configurable thresholds (default: `Double Ctrl` 350 ms for Search, `Double Alt` 350 ms for Launchpad), powered by a non-blocking Win32 `WH_KEYBOARD_LL` hook on Windows (zero false triggers on `Ctrl+C`/`Ctrl+V`/`Ctrl+Shift+C`) and honest Wayland/X11 capability reporting + copyable commands on Linux.
- **Compact Binary Zero-Copy Index (`DZN2`, `index_format_version = 2`):**
  - 36-byte fixed-width packed binary record table + deduplicated directory/basename UTF-8 arenas + delta-varint trigram postings mapped directly via OS `MapViewOfFile` / `unix.Mmap`.
  - **10,449 real NTFS entries:** `0.86 MiB` on disk (**14.8× smaller** than v0.0.1), `17.40 MiB` active Working Set (**lower than Voidtools Everything's `21.62 MiB`**), `10.69 ms` warm IPC p95.
  - **204,049 real NTFS entries:** `12.56 MiB` `.dzn` shard, `42.72 MiB` active Working Set (within `4.8 MiB` of Everything), `65.15 MiB` active Private Bytes, `2.58 ms` p50 / `17.05 ms` p95 persistent IPC search.
- **Bounded Content Search (`deziromenu-extractor`):** Explicit user-selected folders (zero automatic Git worktree expansion) supporting plain text/code (UTF-8, BOM UTF-16, explicit directory encodings like GB18030/Shift-JIS), script/network-free HTML, text-layer PDF, and OOXML (`docx`/`xlsx`/`pptx`/`docm`/`xlsm`/`pptm`) inside a killable child process with ZIP/XML bomb guards and handle-bound SHA-256 fingerprinting.
- **Optional Windows NTFS Privileged Helper (`deziromenu-ntfs-helper`, IDX-005 / AC-SEC-03):** Metadata-only NTFS MFT/USN helper with caller-token impersonation (`ImpersonateNamedPipeClient`), bounded FRN cache, explicit refusal of arbitrary commands / content reads / out-of-scope roots, and transparent fallback to ordinary directory walk mode.
- **Built-In Auto-Updater (`internal/updater`):** Checks GitHub Releases, selects the matching non-portable platform/arch installer (or AUR guidance on Arch Linux), strictly verifies `SHA256SUMS.txt`, and executes Spec §17.1 checkpoint → stop-engine → install upgrades.

## Binaries & Installers

DeziroMenu `v0.1.5` ships **installers only** (no portable ZIP):
- **Windows (`amd64` & `arm64`):** `deziromenu-0.1.5-windows-amd64-setup.exe`, `deziromenu-0.1.5-windows-arm64-setup.exe` (per-user NSIS installer, zero elevation required, embedded PE icons on all 5 binaries + installer, SHA-256 Authenticode signed + RFC 3161 timestamped, `-H=windowsgui` zero console flash, preserves `%LOCALAPPDATA%\DeziroMenu` on uninstall)
- **Debian / Ubuntu / Linux Mint (`amd64` & `arm64`):** `deziromenu_0.1.5_amd64.deb`, `deziromenu_0.1.5_arm64.deb` (requires `libgtk-4-1 >= 4.14`, zero WebKitGTK)
- **Fedora / RHEL / openSUSE (`x86_64` & `aarch64`):** `deziromenu-0.1.5-1.x86_64.rpm`, `deziromenu-0.1.5-1.aarch64.rpm`
- **Arch Linux (`x86_64` & `aarch64`):** AUR `PKGBUILD` & `.SRCINFO` in [`packaging/linux/aur/`](packaging/linux/aur/)
- **Windows Code-Signing Public Certificate:** `DeziroMenu-CodeSigning.cer` (public DER certificate — zero private key — attached to releases signed with the project certificate; optional trust via `certutil -user -addstore Root DeziroMenu-CodeSigning.cer` & `certutil -user -addstore TrustedPublisher DeziroMenu-CodeSigning.cer`, or supply a commercial CA/EV cert via `DEZIRO_SIGN_PFX` / `DEZIRO_SIGN_THUMBPRINT` when building with `scripts/sign-windows.ps1`)

| Binary | Role |
| --- | --- |
| `deziromenu` | Native GUI launchpad & search (`--search`, `--launchpad`, `--show`, `--toggle`, `--query <text>`, `--version`) |
| `deziromenud` | Ordinary-user indexing & search daemon (`serve --foreground`, `--owner gui\|daemon`) |
| `deziromenuctl` | Headless CLI (`search`, `sources`, `index`, `content`, `daemon`, `diagnostics`, `--json`, `--no-start`) |
| `deziromenu-extractor` | Isolated, killable worker process for PDF/OOXML content extraction |
| `deziromenu-ntfs-helper` | Optional Windows NTFS MFT/USN metadata helper (Windows only) |

## Building & Testing from Source

Requires **Go 1.27+**. On Linux GUI runtime, **GTK 4.14+** (`libgtk-4-1 >= 4.14`) is required (no WebKitGTK).

```bash
# Regenerate Windows PE icons & VERSIONINFO (.syso) for all 5 cmds x amd64/arm64
make winres

# Build all host binaries
make build

# Cross-compile multi-arch targets
make build-windows-amd64
make build-windows-arm64
make build-linux-amd64-headless
make build-linux-arm64-headless

# Sign Windows binaries with Authenticode + RFC 3161 timestamp
# (Optional: set DEZIRO_SIGN_PFX + DEZIRO_SIGN_PASSWORD, or DEZIRO_SIGN_THUMBPRINT)
make sign-windows

# Full race test suite on host
go test -race -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...

# Real Ubuntu 24.04.5 LTS + GTK 4.14.5 + 2nd-user SO_PEERCRED test suite in Docker
./tests/docker/run-linux-tests.ps1   # Windows PowerShell
bash ./tests/docker/run-linux-tests.sh
```

## Documentation & Evidence

- [CHANGELOG.md](CHANGELOG.md) — Release notes for `v0.1.5`, `v0.1.4`, `v0.1.3`, `v0.1.2`, `v0.1.1`, `v0.1.0` & `v0.0.1`
- [docs/ci-regression-policy.md](docs/ci-regression-policy.md) — GitHub Actions CI ([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) & permanent `REG-NNN` regression testing policy
- [docs/verification-report.md](docs/verification-report.md) — Full Windows 11 + Ubuntu 24.04.5 LTS Docker + 4-arch acceptance evidence
- [docs/benchmarks/everything-comparison.md](docs/benchmarks/everything-comparison.md) — 10k & 204k real NTFS comparison vs Voidtools Everything 1.4.1.1032 (`AC-REL-04`)
- [docs/benchmarks/manifest.md](docs/benchmarks/manifest.md) & [docs/benchmarks/resource-budget-lock.md](docs/benchmarks/resource-budget-lock.md) — Datasets & locked budgets
- [docs/adr/](docs/adr/) — Architecture Decision Records (`001`–`006`)
- [packaging/README.md](packaging/README.md) — Packaging, shortcuts, and user guide
- [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) — Attribution and licenses (`seekfs v1.12.1` MIT + `NOTICE.md`, MyGo, deziro-ui)

## Known Limitations (v0.1.5)

- **Linux Physical Desktop Sessions:** Real Linux kernel (`unix.Mmap`, `unix.Flock`, recursive `inotify`, `SO_PEERCRED` 2nd-user rejection, `smaps_rollup` PSS `14.7–15.0 MiB`), GTK 4.14.5 native rendering in Xvfb, and `.deb` `dpkg -i` install are verified in Ubuntu 24.04.5 LTS Docker; interactive multi-compositor Linux desktop sessions (Cinnamon/X11, GNOME/Wayland, KDE/Wayland, GlobalShortcuts portal, `libgtk4-layer-shell.so.0`, IBus/Fcitx5, Orca) remain to be tested on physical hosts.
- **Linux Global Modifier Hooks:** On Wayland, compositor security restricts raw global modifier tap/hold hooks; DeziroMenu reports honest hotkey status and provides copyable desktop commands (`deziromenu --search`, `deziromenu --launchpad`).
- **Windows NTFS Privileged Helper:** Optional acceleration requires explicit elevation/service setup; standard-user sessions automatically use ordinary directory walk mode and display active mode + fallback reason in Settings and Diagnostics.
- **Screen Readers & Multi-Account Windows Pipe:** Live Narrator/NVDA/Orca passes and multi-account Windows Named Pipe tests remain tracked for follow-up releases.

## License

MIT License — see [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
