# ADR-007 · Platform indexing and ownership

Accepted for the current working tree. Supersedes [ADR-006](006-windows-ntfs-privileged-helper.md) and the platform-neutral engine assumption in [ADR-001](001-shared-core-boundary.md) and [ADR-002](002-user-engine-ownership.md).

## Why the old implementation was retired

The previous Windows build owned the directory walker, DZN2 index, document extraction, MFT/USN helper and their checkpoint protocols. Referencing a seekfs baseline in the manifest did not connect the app to the seekfs service. Maintaining those parallel implementations made lifecycle, idle memory and replay failures difficult to isolate.

## Decision

Keep the existing GUI, CLI, IPC and search models. The daemon constructs the platform implementation of `server.Engine`. `TestAC_SEC_03_PlatformBackendIsolation` inspects both build graphs.

- Windows uses the real [seekfs service](https://github.com/holdfast-labs/seekfs/tree/v1.12.1). `internal/engine/seekfs` translates requests, merges results, applies source policies and manages processes. The upstream module is an executable. `scripts/build_seekfs.go` verifies the module and go.mod hashes and checks that each integration point matches once in a disposable source tree.
- Linux keeps `internal/engine/core`, the DZN2 filename index, mmap postings, inotify, and the separate extraction worker. The optional extended source table supports more than 32 locations. Existing small tables keep their original bitmask representation.
- Windows no longer ships `deziromenu-ntfs-helper` or the standalone Linux extractor. Old helper protocol, FRN cache and raw volume parsing tests were retired with that code. Real seekfs service tests now cover startup, queries, restart, policy changes, cancellation and recovery. Synthetic volume tests exercise the upstream writer and mapped reader. Real elevated journal catch-up remains a separate host test.

## Windows lifecycle

At startup the primary GUI checks its own profile for a privileged session. When one is missing, it offers NTFS acceleration in the app. Only accepting the offer invokes UAC. Declining the offer or cancelling UAC leaves the normal user process usable. A settings action can request elevation again. Developer captures, no-daemon launches and explicit test IPC endpoints do not initiate automatic elevation.

The interactive user owns configuration, ordinary walk databases, document access and the IPC bridge. The elevated `deziromenud.exe seekfs-session` controller owns a separate private seekfs process and its job. Only local fixed NTFS drive letters can be selected on its control channel. Its database directory is protected by an administrator and SYSTEM ACL. It cannot enable document discovery. The regular bridge checks directory access before displaying elevated matches. Results are scoped to configured locations. The physical NTFS index covers the selected volume.

Quitting the app closes the GUI-owned ordinary job. A private elevated session is stopped on quit only if `indexing.stop_privileged_service_on_exit` is enabled. It is a per-login process, with no SCM registration or scheduled task. A separately managed service on `\\.\pipe\seekfs-service` is discovered via its status. An explicit `deziromenud serve --seekfs-pipe <local-pipe>` connects to a user-managed service for development. External services keep their own policies and lifecycle.

Installed profiles retain the existing per-user controller name and protected storage. A Windows portable profile adds its existing 20-hex-digit directory identifier to both names. The identifier derives from the normalized data directory and is independent of the ordinary IPC address. A portable profile never falls back to the installed or default service on discovery failure. Elevating, pausing or stopping a portable session affects only that profile. A privileged index stays in protected storage even for a portable launch.

The bridge tracks a separate acknowledgement for each worker on hide. It retries a missing acknowledgement after 30 seconds, doubling up to five minutes. Only the owner controller can report a replacement worker. An unload request includes the acknowledged worker PID. Search and configuration changes invalidate outstanding requests. A CLI or MCP search that borrows a sleeping engine returns it to its previous policy 15 seconds after the last such query finishes. Interactive use cancels the return.

For an explicit standby with cleanup, the private worker releases idle caches and verifies that no query or maintenance started during collection. After that, it retains a finite Go memory limit and suppresses timed collections while asleep. Search, resumed replay and late maintenance restore the previous settings. Pause-only requests leave memory management to the running service.

The private service permits read-only seekfs commands. Search terms are omitted from its service log. Changes to the selected volumes restart just the managed volume job, retaining valid databases and using the seekfs startup replay path. Ordinary content selection is restricted to explicit roots. Per-directory rules feed seekfs's fast selection, ordinary checks, extraction and verification. Git worktree discovery is disabled.

## Migration and recovery

The Windows bridge imports logical sources, exclusions, content settings and paused status from `engine_state.json` once. It persists `seekfs_state.json` separately and leaves old DZN2 and checkpoint files untouched. Drive-wide document selections with no explicit folder need a new selection. Corruption recovery on ordinary databases checks each database with seekfs before rebuilding affected roots. A failed NTFS volume does not prevent other volumes from serving.

On Linux a valid mmap is available immediately at startup. Reconciliation and registration of directory watches share a background traversal. Unchanged trees retain the same shard. A paused location stays paused across restart. Clearing a content-only source removes its private candidate records. See [measurements and limitations](../backend-verification.md).
