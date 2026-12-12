# DeziroMenu

**DeziroMenu** is a cross-platform native application launcher and local filename/content search tool for Windows 11 (x64) and Linux (x64), built with **Go 1.27**, **MyGo Native UI** (`-tags mygo_nowebview`, zero WebView2 / WebKitGTK), **deziro-ui Native**, and a cross-platform indexing core derived from **seekfs v1.12.1**.

## Key Features

- **Native UI (Zero WebView):** Built with `github.com/egoist/mygo v1.0.0-beta.11` and `github.com/qiyuanhuakai/deziro-ui/packages/ui-native v0.6.3` under `-tags mygo_nowebview`. Supports Light/Dark/System theme tokens, IME composition handling, stable-ID `VirtualList`, first-run setup wizard, 4-group Settings, Manual App editor, and Diagnostics view.
- **Application Launcher:** System discovery (Windows `AppsFolder` / Start Menu, Linux `.desktop` / GIO), manual entries with structured `LaunchTarget` (never shell-interpolated), hide/restore overrides, flat user categories, pinning, precomputed Pinyin (full + initials) and bounded fuzzy ranking, 16 MiB LRU icon cache, and 6-state global hotkey management (`Alt+Space` default).
- **4 Search Scopes:**
  - **All (综合 — 应用与文件名):** Applications + indexed filenames grouped by source.
  - **Apps (应用):** Visible installed and manual applications.
  - **Files (文件):** Indexed filenames/paths with `type:`, `ext:`, `kind:`, `in:`, `size:`, `modified:`, quoted phrases, and `AND`/`OR` filters applied before top-K.
  - **Content (内容):** Explicit user-configured content directories (no silent out-of-scope Git worktree expansion) supporting plain text/code (UTF-8, BOM UTF-16, explicit per-directory encodings like GB18030/Shift-JIS), HTML (script/network-free streaming tokenizer), text-layer PDF, and OOXML (`docx`/`xlsx`/`pptx`/`docm`/`xlsm`/`pptm`).
- **Ordinary-User Engine & User-Private IPC:** Runs as the current ordinary user with Windows Named Pipe DACLs (`D:P(A;;GA;;;<USER_SID>)`) and Linux `0700`/`0600` Unix Domain Sockets verified by `SO_PEERCRED`. Uses real OS read-only `mmap` (`MapViewOfFile` / `unix.Mmap`), real file locks (`LockFileEx` / `unix.Flock`), and real OS watchers (`ReadDirectoryChangesW` / recursive `inotify`).
- **Killable Content Extractor (`deziromenu-extractor`):** Isolated child process with soft/hard timeouts, 30 s idle auto-exit, ZIP/XML bomb limits, cloud placeholder detection, and handle-bound SHA-256 version fingerprinting.
- **Optional Windows NTFS Privileged Metadata Helper (`deziromenu-ntfs-helper`, IDX-005 / AC-SEC-03):** Strictly metadata-only NTFS MFT/USN helper with caller-token impersonation, bounded FRN cache, explicit refusal of command execution/content reads/out-of-scope roots, and transparent fallback to ordinary directory walk mode.

## Binaries

| Binary | Role |
| --- | --- |
| `deziromenu` | Native GUI launcher (`--show`, `--toggle`, `--query <text>`, `--portable`, `--version`) |
| `deziromenud` | Ordinary-user indexing & search daemon (`serve --foreground`, `--owner gui\|daemon`) |
| `deziromenuctl` | Headless CLI (`search`, `sources`, `index`, `content`, `daemon`, `diagnostics`, `--json`, `--no-start`) |
| `deziromenu-extractor` | Isolated, killable worker process for PDF/OOXML content extraction |
| `deziromenu-ntfs-helper` | Optional Windows NTFS MFT/USN metadata helper (Windows only) |

## Architecture Boundaries

- `internal/model`, `internal/query`, `internal/protocol`, `internal/persistence`: Shared contracts, Query AST parser, v1 multiplexed JSONL IPC (1 MiB frame cap), atomic TOML/JSON persistence with `history_epoch` fencing.
- `internal/engine/core`, `internal/engine/platform`, `internal/engine/server`, `internal/engine/ntfshelper`, `internal/client`: Seekfs-derived trigram index, build-tagged OS platform layer, private IPC server/client, optional NTFS helper. (`internal/engine/core` has zero Windows API/`syscall`/GUI imports.)
- `internal/extractor`: Format registry, handle-bound fingerprinting, snippet builder, killable worker pool.
- `internal/appcore`, `internal/desktop`: Single-writer UI-agnostic business reducer (zero MyGo/deziro-ui imports) and OS desktop ports.
- `internal/ui/mygo`: Thin MyGo Native UI layer (zero `internal/engine` or `internal/protocol` imports).

## Building from Source

Requires **Go 1.27+**. On Linux GUI builds, **GTK 4.14+** (`libgtk-4-dev`) is required (no WebKitGTK).

```bash
# Build all binaries (Windows or Linux with GTK 4.14+)
make build

# Or build individual binaries
go build -tags mygo_nowebview -o bin/deziromenu ./cmd/deziromenu
go build -o bin/deziromenud ./cmd/deziromenud
go build -o bin/deziromenuctl ./cmd/deziromenuctl
go build -o bin/deziromenu-extractor ./cmd/deziromenu-extractor
go build -o bin/deziromenu-ntfs-helper ./cmd/deziromenu-ntfs-helper

# Cross-compile headless Linux binaries from Windows
make build-linux-headless
```

## Running Tests

```bash
# Full race test suite on host
go test -race -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...

# Real Linux Ubuntu 24.04.5 LTS + GTK 4.14.5 + 2nd-user SO_PEERCRED test suite in Docker
./tests/docker/run-linux-tests.ps1   # Windows PowerShell
# or:
bash ./tests/docker/run-linux-tests.sh
```

## Documentation & Evidence

- [CHANGELOG.md](CHANGELOG.md) — Release notes for `v0.0.1`
- [docs/verification-report.md](docs/verification-report.md) — Full Windows 11 + Ubuntu 24.04.5 LTS Docker acceptance matrix & evidence
- [docs/benchmarks/everything-comparison.md](docs/benchmarks/everything-comparison.md) — Same-condition Voidtools Everything 1.4.1.1032 comparison (`AC-REL-04`)
- [docs/benchmarks/manifest.md](docs/benchmarks/manifest.md) & [docs/benchmarks/resource-budget-lock.md](docs/benchmarks/resource-budget-lock.md) — Benchmark datasets and locked resource budgets
- [docs/adr/](docs/adr/) — Architecture Decision Records (`001`–`006`)
- [packaging/README.md](packaging/README.md) — Packaging, shortcuts, and user guide
- [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) — Attribution and licenses (including `seekfs v1.12.1` MIT + `NOTICE.md`)

## Known Limitations (v0.0.1)

- **Linux Desktop Sessions:** Real Linux kernel (`unix.Mmap`, `unix.Flock`, recursive `inotify`, `SO_PEERCRED` 2nd-user rejection, `/proc/<pid>/smaps_rollup` PSS) and GTK 4.14.5 native GUI compilation/Xvfb rendering are verified in Ubuntu 24.04.5 LTS Docker; interactive live desktop verification on physical Cinnamon/X11, GNOME/Wayland, and KDE/Wayland sessions (GlobalShortcuts portal, layer-shell, IBus/Fcitx5, Orca) remains pending.
- **Everything Comparison (`AC-REL-04`):** On identical 10,449-entry filename-only folders, DeziroMenu meets all Spec §15.4 targets with sub-millisecond persistent IPC (`p95 = 0.56 ms`), while Voidtools Everything uses less memory/disk for filename-only indexing (`6.71 MiB` vs `117.93 MiB` Private Bytes). Full methodology and root-cause analysis are documented honestly in [docs/benchmarks/everything-comparison.md](docs/benchmarks/everything-comparison.md).
- **Windows NTFS Privileged Helper:** Optional acceleration requires an elevated/service helper instance; without elevation or on non-NTFS volumes, DeziroMenu transparently falls back to ordinary directory walk mode and surfaces the active mode and reason in Settings and Diagnostics.
- **Screen Readers & Multi-Account Windows Pipe:** Live Narrator/NVDA/Orca passes and multi-account Windows Named Pipe tests are tracked for follow-up releases.

## License

MIT License — see [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
