# Changelog

All notable changes to DeziroMenu are documented in this file.

## [0.0.1] - 2026-12-12

Initial public release of **DeziroMenu**, a cross-platform native application launcher and local file/content search engine built with Go 1.27, MyGo Native UI (`-tags mygo_nowebview`), `deziro-ui/packages/ui-native`, and a cross-platform indexing core derived from `seekfs v1.12.1`.

### Highlights
- **Native UI (`deziromenu`, zero WebView):** Built with MyGo `v1.0.0-beta.11` + `deziro-ui/packages/ui-native v0.6.3` using `-tags mygo_nowebview` (zero WebView2 / WebKitGTK linkage verified on both Windows and Linux GTK 4.14.5). Includes 4 scopes (`All` = Apps + Filenames, `Apps`, `Files`, `Content`), full IME composition handling, `VirtualList` keyed by stable `result_id`, light/dark/system themes, first-run onboarding wizard, 4-group Settings, Manual App editor, and Diagnostics view.
- **Application Launcher & Catalog (`internal/appcore`, `internal/desktop`):** System app discovery (Windows `AppsFolder`/Start Menu, Linux `.desktop`/GIO), manual entries with structured `LaunchTarget` (zero shell interpolation), hide/restore overrides, flat categories, pinning, precomputed Pinyin (full + initials) and bounded fuzzy ranking, 16 MiB LRU icon cache, 6-state global hotkey management (`Alt+Space` default), and single-instance activation.
- **Cross-Platform Search Engine (`deziromenud`, `deziromenuctl`):**
  - Ordinary-user engine with user-private IPC (Windows Named Pipe with current-user DACL; Linux `0700`/`0600` UDS with `SO_PEERCRED` UID verification).
  - Multiplexed versioned JSONL IPC protocol v1 (1 MiB frame cap, 17 RPC methods, sequenced event subscriptions, end-to-end `context.Context` cancellation).
  - `seekfs v1.12.1`-derived trigram filename & content index backed by real OS read-only `mmap` (`MapViewOfFile` / `unix.Mmap`) and exclusive file locks (`LockFileEx` / `unix.Flock`), atomic generation manifests, overlapping source membership deduplication, and all 11 `IDX-002` source lifecycle states.
  - Real OS watchers (`ReadDirectoryChangesW` on Windows, recursive `inotify` on Linux) with overflow degradation and startup metadata reconciliation.
  - Headless CLI (`deziromenuctl`) for `search`, `sources`, `index`, `content`, `daemon`, and `diagnostics` with `--json` and `--no-start`.
- **Bounded Content Search (`deziromenu-extractor`, `internal/extractor`):**
  - Explicit user-configured content scope (no silent Git worktree expansion), supporting Plain Text/Code (UTF-8, BOM UTF-16, explicit directory encodings like GB18030/Shift-JIS), HTML (streaming tokenizer, no scripts/network), text-layer PDF, and OOXML (`docx`/`xlsx`/`pptx`/`docm`/`xlsm`/`pptm`).
  - Killable isolated child worker process (`deziromenu-extractor`) with soft/hard timeouts, 30 s idle auto-exit, zip/XML bomb caps, cloud placeholder detection, handle-bound SHA-256 version fingerprinting, and verifiable snippets.
- **Optional Windows NTFS Privileged Helper (`deziromenu-ntfs-helper`, IDX-005 / AC-SEC-03):**
  - Minimal metadata-only Windows NTFS MFT/USN helper with caller-token impersonation, bounded FRN cache, explicit refusal of arbitrary commands / content reads / out-of-scope roots, and transparent fallback to ordinary directory walk mode.
- **Persistence & Privacy (`internal/persistence`):**
  - Atomic temp + fsync + rename writes, TOML configuration (`schema_version = 1`) with migration backup and downgrade protection, bounded history (200 queries / 30 days, 100 recent items) with `history_epoch` fencing and incognito mode, cross-OS export/import marking foreign paths `PendingRepair`, and sanitized diagnostics.

### Verification Summary (`docs/verification-report.md`)
- **Windows 11 x64 (Go 1.27.5, `-tags mygo_nowebview`):** 19/19 `-race` test packages PASS; all 6 architecture boundaries PASS; all 5 binaries build with zero WebView dependencies; live multi-process smoke check & native GPU capture PASS; live `deziromenu-ntfs-helper.exe` `AC-SEC-03` refusal & graceful `directory_walk` fallback PASS.
- **Real Linux Ubuntu 24.04.5 LTS Docker (Go 1.27.5, GTK 4.14.5):** 17/17 `-race` test packages PASS; real `unix.Mmap`/`unix.Flock`/recursive `inotify` + case-sensitive/backslash/non-UTF-8 filenames + multi-process E2E (`smaps_rollup` PSS `11.99 MiB`) PASS; real 2nd-user `otheruser` (`AC-SEC-01`) rejected by both `0700`/`0600` ACLs and `SO_PEERCRED` UID check PASS; native GTK 4.14.5 GUI binary verified zero `libwebkit` linkage and rendered cleanly in `xvfb-run`.
- **Voidtools Everything Comparison (`AC-REL-04`, `docs/benchmarks/everything-comparison.md`):** Same-condition 10,449-entry NTFS comparison against portable Everything 1.4.1.1032 (Folder Mode): DeziroMenu achieves `0.56 ms` warm persistent IPC p95 (CLI `157.4 ms` vs `es.exe` `1569.7 ms`), while Everything uses less RAM/disk for filename-only indexing (`6.71 MiB` vs `117.93 MiB` Active Private Bytes).

### Known Limitations
- **Live Linux Desktop Compositors:** Interactive Cinnamon/X11, GNOME/Wayland, and KDE/Wayland desktop host tests (GlobalShortcuts portal, `libgtk4-layer-shell.so.0`, IBus/Fcitx5, Orca) remain to be run on physical desktop sessions beyond the Ubuntu 24.04.5 LTS Xvfb container.
- **Screen Readers & Multi-Account Windows Pipe:** Live Narrator/NVDA/Orca passes and multi-account Windows Named Pipe isolation tests are tracked for subsequent releases.
- **NTFS Privileged Helper:** Requires explicit elevation/service setup to open `\\.\X:` for MFT/USN reads; standard-user sessions automatically use ordinary directory walk mode and display the exact active mode and fallback reason in Settings and Diagnostics.
