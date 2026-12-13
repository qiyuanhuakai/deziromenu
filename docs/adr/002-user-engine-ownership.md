# ADR-002: Ordinary-User Engine Ownership & Lifecycle

> Historical record. For the current backend and process ownership see [ADR-007](007-platform-indexing.md).


- **Status:** Accepted (M0)
- **Date:** 2026-12-12
- **Spec References:** §0.1, §11.1, §13.3–13.4, §14.1–14.2, IDX-005, PORT-005

## Context

Upstream `seekfs` often runs as a privileged Windows LocalSystem service whose management commands require elevation and whose pipe impersonation does not automatically enforce per-query user ACLs during content reads. Running DeziroMenu's GUI or content indexer with elevated privileges creates severe privilege-escalation risks and breaks ordinary-user source management on both Windows and Linux.

## Decision

1. **Ordinary-User Engine (`deziromenud`):**
   - All P0 filename indexing, content extraction, query verification, and application launching run under the **current ordinary user's identity**.
   - Users manage their own sources, rebuilds, and content policies without UAC elevation or `sudo`.
   - P0 uses portable directory-walk + OS watchers (`ReadDirectoryChangesW` on Windows, recursive `inotify` on Linux). Initial scan time differences vs. NTFS MFT are surfaced transparently in UI.
   - Windows NTFS MFT/USN acceleration is deferred to P1 (`M6`) as an isolated minimal privileged `ntfs-helper` that returns only ACL-checked metadata batches and NEVER reads content or launches apps.

2. **User-Private IPC & Storage:**
   - Windows: named pipe `\\.\pipe\DeziroMenu-v1-<user>` protected by an explicit current-user-owner-only DACL.
   - Linux: Unix domain socket in `$XDG_RUNTIME_DIR/deziro-menu` (`0700` dir, `0600` socket) with `SO_PEERCRED` UID verification. When `XDG_RUNTIME_DIR` is unset, falls back to a verified `0700` directory under `$XDG_STATE_HOME/deziro-menu/run` — NEVER a world-writable `/tmp` socket.

3. **Explicit Instance Ownership (`gui` vs `daemon`):**
   - Each running `deziromenud` records its immutable launch ownership (`OwnerModeGUI` or `OwnerModeDaemon`) plus an `InstanceID` and single-instance lock.
   - Connecting additional clients (`deziromenuctl` or `deziromenu`) NEVER implicitly mutates ownership.
   - Exiting the GUI stops a GUI-owned engine after committing checkpoints (in-flight CLI jobs receive `OWNER_EXIT`); an independently started daemon (`deziromenuctl daemon start`) continues running unless explicitly stopped via `daemon.stop`.

## Consequences

- Second system users cannot connect to IPC or read another user's private history, config, or extracted content.
- Ordinary users have full control over indexing without administrative privileges.
