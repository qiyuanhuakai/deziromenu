# ADR-006: Optional Windows NTFS Privileged Metadata Helper (IDX-005 / AC-SEC-03)

- **Status:** Superseded by [ADR-007](007-platform-indexing.md). Retained as history.
- **Date:** 2026-12-12
- **Spec References:** §0.1, §7 IDX-005, §11.1, §18 M6, §19.4 AC-SEC-03

## Context

Directory-walk indexing (`SourceModeDirectoryWalk`) provides portable, ordinary-user indexing across Windows and Linux, but initial full-volume scans on large NTFS drives are inherently slower than reading the NTFS Master File Table (MFT) and USN change journal. However, running `deziromenu` (GUI) or `deziromenud` (content indexer & query engine) with administrative privileges violates ADR-002's least-privilege model and introduces severe content-disclosure and privilege-escalation risks.

## Decision

1. **Isolated Minimal Metadata-Only Helper (`cmd/deziromenu-ntfs-helper` + `internal/engine/ntfshelper/`):**
   - `deziromenud` remains an ordinary-user process and remains the **sole owner of the searchable index**.
   - An optional privileged Windows helper (`deziromenu-ntfs-helper`) handles NTFS volume metadata enumeration (`FSCTL_ENUM_USN_DATA`), journal queries (`FSCTL_QUERY_USN_JOURNAL`), and incremental USN journal replay (`FSCTL_READ_USN_JOURNAL`).
   - The helper maintains ONLY a bounded FRN/parent-ancestor resolution cache; it MUST NEVER persist or serve a second full search database.

2. **Strict Capability Surface & Explicit Refusals (`AC-SEC-03`):**
   - Dedicated Windows Named Pipe JSONL protocol limited strictly to: `hello`, `enum_root`, `read_journal`, `cancel`, `status`.
   - The helper MUST explicitly reject any request for arbitrary command execution, file content reads, snippet extraction, application launching, or paths outside an authorized requested root.

3. **Caller-Token Impersonation & Pre-Delivery Authorization:**
   - Every root enumeration and directory traversal authorizes against the real connecting client's Windows security token (`ImpersonateNamedPipeClient` + real access/enumerability verification) **before** emitting metadata batches.
   - The helper NEVER streams raw full-volume NTFS names for client-side filtering.
   - Reparse points/junctions are validated without unauthorized recursion, and ACL revocation, journal reset/truncation/gaps, and volume disconnect/reconnect emit explicit `resync_required` signals with batch backpressure and `ctx` cancellation.

4. **Transparent Mode Reporting & Graceful Fallback:**
   - Sources support `SourceModeDirectoryWalk`, `SourceModeNTFSAccelerated`, and `SourceModeAuto`.
   - `model.EngineCapabilities.NTFSHelper` (`model.NTFSHelperInfo`) and `model.IndexStatus` (`Mode`, `RequestedMode`, `FallbackReason`) surface exact helper state (`Installed`, `Running`, `Available`, `Elevated`, `ActiveMode`, `FallbackReason`).
   - Whenever the helper is absent, elevation is declined, the volume is non-NTFS, or the USN journal is unavailable/gapped, `deziromenud` falls back transparently to `SourceModeDirectoryWalk` and surfaces the exact active mode and first-build performance difference in Settings and Diagnostics without claiming parity.

5. **Cross-Platform Build Hygiene:**
   - All Win32/NTFS IOCTL code is isolated in `_windows.go` files with clean `_linux.go` stubs so `GOOS=linux GOARCH=amd64` continues to vet and compile cleanly with zero Windows dependencies.

## Consequences

- Ordinary users remain safe by default and never need to elevate the GUI or content extractors.
- Users who opt into the privileged helper on Windows NTFS volumes gain MFT/USN acceleration without weakening per-user ACL boundaries.
