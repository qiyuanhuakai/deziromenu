# ADR-001: Shared Core Boundary & UI Isolation

> Historical record. For the current backend and process ownership see [ADR-007](007-platform-indexing.md).


- **Status:** Accepted (M0)
- **Date:** 2026-12-12
- **Spec References:** §0.1, §1.1–1.2, §11.2–11.3, PORT-001

## Context

Upstream `seekfs` v1.12.1 places core indexing, query, and Windows service logic together under `cmd/seekfs` (`package main`), with direct Windows API calls mixed into common files. Simultaneously, our GUI uses MyGo Native UI (`v1.0.0-beta.11`, `-tags mygo_nowebview`) and `deziro-ui/packages/ui-native` (`v0.8.2`), which require main-thread UI interaction and must remain replaceable and free of backend coupling.

## Decision

1. **Strict layered package boundaries** enforced by automated architecture tests:
   - `internal/model`, `internal/query`, `internal/protocol`, `internal/persistence`: pure Go shared contracts; zero GUI or OS-service dependencies.
   - `internal/engine/core`: cross-platform seekfs-derived filename/content indexing & search core; MUST NOT import Windows services/registry/Win32 APIs or GTK/MyGo packages.
   - `internal/engine/platform`: strictly build-tagged (`_windows.go`, `_linux.go`) OS abstractions for file enumeration, watchers, real `mmap`, real file locks, path/file identity, and process memory stats.
   - `internal/engine/server` & `internal/client`: versioned JSONL IPC server/client over user-private transports.
   - `internal/extractor`: bounded format extractors + killable worker pool (`cmd/deziromenu-extractor`).
   - `internal/appcore`: UI-agnostic single-writer business state machine (app catalog orchestration, query coordinator, ranking/fusion, actions, history, settings). MUST NOT import `github.com/egoist/mygo` or `github.com/qiyuanhuakai/deziro-ui`.
   - `internal/desktop`: platform port interfaces (`DesktopPort`, `TerminalLauncher`, hotkey, tray, icons) with build-tagged `windows/` and `linux/` implementations.
   - `internal/ui/mygo`: thin Native UI layer consuming immutable `ViewModel` snapshots and dispatching `Action`s to `appcore`. MUST NOT import `internal/engine/*` or `internal/protocol/*`.

2. **Verified Dependency Lock (M0):**
   - `go 1.27.5`
   - `github.com/egoist/mygo v1.0.0-beta.11` + `github.com/qiyuanhuakai/deziro-ui/packages/ui-native v0.8.2` verified to compile cleanly together with `-tags mygo_nowebview` (zero WebView2/WebKitGTK dependency).

## Consequences

- `internal/appcore` is 100% headlessly testable without a display server or GUI window.
- `deziromenud`, `deziromenuctl`, and `deziromenu-extractor` compile and run cleanly on headless Linux without GTK4 libraries.
- Platform fixes in `internal/engine/platform` remain cleanly auditable against upstream seekfs v1.12.1.
