# ADR-004: File, Directory Entry, and Application Identity

- **Status:** Accepted (M0)
- **Date:** 2026-12-12
- **Spec References:** §4 APP-002..004, §5 QRY-001..002, §7 IDX-001, §12.1–12.2, PORT-002

## Context

Upstream `seekfs` normalizes paths to lowercase with fixed Windows backslashes in several identity helpers (`directStablePathID`, `contentNormPath`), which breaks Linux case-sensitive filesystems (`A` vs `a`), Linux filenames containing `\`, and non-UTF-8 Linux paths. Similarly, launcher UIs often key items by basename or mutable display name, causing collisions for duplicate filenames or apps with different launch arguments.

## Decision

1. **Separated Physical Object vs. Directory Entry Identity (`model.FileRef`):**
   - `OpaqueObjectID`: physical file identity (Windows NTFS Volume GUID + FileID; Linux device ID + inode + version validation; explicitly marked `IdentityStable: false` when degraded to source + native path + version).
   - `OpaqueEntryID`: directory entry identity so multiple hardlinks to the same physical file remain distinct navigable entries, while overlapping logical `Source`s share one physical entry via `SourceMemberships []string`.
   - Deleting one overlapping source only removes its membership; entries still covered by another active source retain their `OpaqueEntryID` / `ResultID` and valid history references.

2. **Lossless Native Paths & Case Folding Separation:**
   - Case folding and NFC normalization are restricted exclusively to search match keys; real native paths (`CurrentNativePath` / `CurrentNativePathBytes`) are NEVER lowercased, separator-rewritten, or lossily altered.
   - Linux non-UTF-8 paths preserve raw OS bytes in `CurrentNativePathBytes` and execute via `OpaqueTargetID` rather than JSON display text.
   - `FileVersion` tracks `SizeBytes` (with explicit `SizeKnown`), `ModTimeUnixNano`, `ChangeTimeUnixNano`, and a covered-bytes content `Fingerprint` to detect same-size + preserved-mtime edits and inode reuse.

3. **Application Identity & User Overrides (`model.AppEntry`, `model.AppOverride`):**
   - System apps use stable platform IDs (Windows AUMID / Linux `.desktop` ID); manual apps use UUIDs. Display name, icon, and category never form identity.
   - `LaunchTarget` is a strict typed union (`SystemAppRef`, `ExecutableRef` with structured `Args []string` and `CWD`, `ShortcutRef`) — user arguments are never passed through a shell.
   - Adding an already-discovered system app with default launch parameters reuses its system `AppID` (pinning/unhiding it) rather than duplicating a UUID; only distinct platform-supported custom configurations fork a manual entry referencing `OriginSystemAppID`.
   - User overrides (`hidden`, `pinned`, `order`, `alias`, `category`, `custom_icon`) are persisted separately from the discovered catalog so refreshes, upgrades, and index rebuilds never erase user organization.

## Consequences

- `VirtualList` keys by stable `result_id`, eliminating collisions for identical basenames or same-executable/different-args manual apps.
- Linux `A`/`a`, embedded `\`, and non-UTF-8 filenames coexist without data loss.
