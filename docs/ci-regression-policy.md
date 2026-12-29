# CI & Permanent Regression Testing Policy

DeziroMenu enforces a strict **"fix once, lock forever"** engineering discipline: every real bug discovered in production, user feedback, or QA MUST be accompanied by an automated regression test that runs on every push and pull request in GitHub Actions CI.

## Continuous Integration Pipeline

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs automatically on every `push` to `main`, every version tag (`v*`), and every `pull_request`:

1. **`windows-ci` (`windows-latest`):**
   - Verifies zero private signing keys (`*.pfx`, `*.p12`, `*.key`, `*.pvk`, `*.pem`) are present in the repository.
   - Runs `go vet -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...`.
   - Runs the full `-race` test suite (`go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...`), including:
     - Repo-wide Go AST i18n audit (`TestRepoI18nKeysAndFormatVerbs`) verifying every translation key and printf verb across `zh-CN`, `en`, and `eo`.
     - All acceptance tests (`AC-*`) and historical bug regression tests (`REG-001`..`REG-066`+).
   - Cross-compiles eight Windows binaries (the launcher, bridge, CLI and seekfs for each of `windows/amd64` and `windows/arm64`) with `-tags mygo_nowebview` and `-H=windowsgui` on `deziromenu.exe`.
   - Runs `go run ./scripts/verify_winres.go` asserting every Windows executable contains `.rsrc` with `RT_ICON(3)`, `RT_GROUP_ICON(14)`, and `RT_VERSION(16)`, and both `deziromenu.exe` builds use `IMAGE_SUBSYSTEM_WINDOWS_GUI (Subsystem == 2)`.

2. **`linux-ci` (`ubuntu-24.04` with GTK 4 & Xvfb):**
   - Runs `go vet -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...`.
   - Runs the full `-race` test suite under `xvfb-run -a`.
   - Builds `linux/amd64` and `linux/arm64` `.deb` packages via `packaging/linux/build-deb.sh` (`CGO_ENABLED=0 -tags mygo_nowebview`).
   - Asserts ZERO WebKitGTK (`libwebkit`) linkage via `ldd` and validates package metadata via `dpkg-deb --info` and `dpkg-deb --contents`.

3. **`installers`** packages the staged binaries on manual runs and version tags. GitHub Actions signs a Sigstore provenance bundle covering installers, Arch packaging files and the checksum list. Manual runs can additionally request Microsoft Artifact Signing via the `windows-signing` environment. See [packaging and verification](../packaging/README.md).

## Permanent Rule for Future Bug Fixes

Whenever a bug is fixed in any DeziroMenu release or PR:

1. **Assign the next sequential `REG-NNN` ID** in [`tests/integration/regression_history_test.go`](../tests/integration/regression_history_test.go) (or in the owning package's `*_test.go` cross-referenced from `regression_history_test.go` when testing unexported internals).
2. **Test the true root cause**, not a shallow mock:
   - The test MUST fail if the bug is reintroduced and pass with the fix applied.
   - Keep tests deterministic, fast, and clean under `-race` on both Windows and Linux (use build tags or `runtime.GOOS` guards only when asserting OS-specific APIs like Win32 Named Pipe SDDL or PE headers).
3. **Never skip, weaken, or delete an existing `REG-NNN` test** unless the feature itself is intentionally removed by design decision (documented in an ADR).
4. **Verify locally before pushing:**
   ```bash
   go test -race -count=1 -tags mygo_nowebview ./internal/... ./cmd/... ./tests/integration/...
   ```
5. **Confirm GitHub Actions CI passes** on the PR / release commit (`gh run list --limit 3`).

## Historical Regression Index (`REG-001` – `REG-066`)

All regressions from `v0.0.1` through this development version are indexed in `tests/integration/regression_history_test.go` and implemented there or in the owning package. [ADR-007](adr/007-platform-indexing.md) records the retirement of the custom Windows NTFS helper and its tests. The Windows coverage now exercises the seekfs service. [ADR-009](adr/009-window-transparency.md) explains the change in REG-043 from continuous blur to clear Liquid Glass.

| ID | Originating Bug | Area |
| --- | --- | --- |
| `REG-001` | `WaitIdle` content-publish race | Engine / Content |
| `REG-002` | Windows overlapped Named Pipe disconnect & large-frame reliability | IPC / Transport |
| `REG-003` | Linux `pathToFileURI` Windows-drive backslash encoding | Desktop / URI |
| `REG-004` | `DZN2` concurrent `publishSnapshot` `e.entries` data-loss race | Engine / DZN2 |
| `REG-005` | Legacy `theme="dark"` config migration overwrite | Persistence |
| `REG-006` | Default language resolving to Esperanto (`eo`) & non-localized tray | i18n / Tray |
| `REG-007` | Windows GUI console flash (`Subsystem == 2` + `CREATE_NO_WINDOW`) | Windows / PE |
| `REG-008` | O(N) Launchpad slice deep-copy lag on page flip | AppCore / Launchpad |
| `REG-009` | Missing i18n keys & `%!(EXTRA ...)` format-verb mismatch (AST audit) | i18n |
| `REG-010` | Double-`v` version rendering (`vv0.1.1`) | Updater / UI |
| `REG-011` | GitHub Updater HTTP 403 unauthenticated rate-limit failure | Updater |
| `REG-012` | Settings toggle/checkbox scroll jump | UI / Settings |
| `REG-013` | Ordinary-walk per-file `CreateFileW` & watcher full-shard rewrite storm | Engine / Walk + Delta |
| `REG-014` | Toast never auto-dismissing | AppCore / Toast |
| `REG-015` | Clicking lower search item jumping scroll to top | UI / Search |
| `REG-016` | Disabling content indexing permanently closing `extractor.Pool` | Engine / Extractor |
| `REG-017` | `0%` opacity floor / opaque background veil | Persistence / UI |
| `REG-018` | Minimize button on floating window & `DestroyWindowOnHide` exiting process | UI / Lifecycle |
| `REG-019` | Elevated NTFS helper pipe missing `S:(ML;;NW;;;ME)` Medium integrity label | Engine / NTFS Helper |
| `REG-020` | NTFS MFT enum heap map explosion & concurrent duplicate source scan | Engine / NTFS |
| `REG-021` | Launchpad dropdown ping-pong bounce between selected option and `"all"` | AppCore / UI |
| `REG-022` | Light-mode checked Checkbox contrast & sibling button height/border mismatch | UI / Theme |
| `REG-023` | Rapid slider dragging freezing UI (`LaunchpadIconSize` / `FontScale` / `Opacity`) | UI / Settings |
| `REG-024` | Launchpad alias not shown as primary label & folders not sorted alphabetically | AppCore / Launchpad |
| `REG-056` | Launchpad summon not focusing search bar | UI / Launchpad |
| `REG-026` | Non-themed opaque `#ffffff` buttons in Liquid Glass | UI / Theme |
| `REG-027` | Dropdown mid-word wrapping & unscrollable Font picker | UI / Settings |
| `REG-028` | Changing `LaunchpadLabelMaxChars` not resizing tile box/columns | UI / Launchpad |
| `REG-029` | Separate `"手动"` tab instead of classifying manual apps into Windows/WSL | AppCore / UI |
| `REG-030` | Scan progress stuck at 0 during MFT & high MFT/DZN2 build RAM | Engine / NTFS |
| `REG-031` | `memory.trim` not measurably reducing live `deziromenud` RAM | Engine / Low-Mem |
| `REG-032` | Auto-updater not terminating sibling processes / quitting self before NSIS overwrite | Updater / NSIS |
| `REG-033` | In-app shortcuts not configurable or resettable | Model / AppCore / UI |
| `REG-034` | Search `...` menu not anchored to pointer & arrow keys not scrolling `VirtualList` | UI / Search |
| `REG-035` | Tray Quit leaving orphaned `deziromenud.exe` scanning process | Windows / Job Object |
| `REG-036` | Alias out of sync between Search and Launchpad | AppCore / Search |
| `REG-037` | Numeric scan updates triggering full UI rebuilds / closing menus | AppCore / UI |
| `REG-038` | Scan completion stuck at final number & missing live content extraction progress | Engine / AppCore / UI |
| `REG-039` | Launchpad stuck at 4 rows on tall resize & misaligned partial last page | UI / Launchpad |
| `REG-040` | Non-themed hand-drawn gray Select boxes instead of `deziro-ui` `uk.Select` | UI / Theme |
| `REG-041` | Fake floating taskbar pill instead of native Windows Taskbar Residency | UI / Taskbar |
| `REG-042` | High idle background RAM in `deziromenud` & GUI icon/texture caches | Engine / Desktop / UI |
| `REG-043` | Native blur leaking from Cove into Liquid Glass after a theme change | Windows + Linux / Theme |
| `REG-044` | Flat per-folder right-click menu overload instead of `Move to Folder` submenu | UI / Launchpad |
| `REG-045` | Full drive rescan on every restart instead of serving cached `DZN2` + USN delta | Engine / Persistence |
| `REG-046` | Summoned Search/Launchpad window failing to rise to foreground Z-order | Desktop / Windows |
| `REG-047` | Opaque Windows Liquid Glass and a discontinuous last opacity step | Windows / Theme |
| `REG-048` | Excess resident rank data after a volume build and stale or corrupt walk caches | Windows / seekfs |
| `REG-049` | Duplicate startup elevation and unintended termination of a privileged session | Windows / Lifecycle |
| `REG-050` | Login startup retaining idle pages and taskbar icon colliding with existing controls | Desktop / Taskbar |
| `REG-051` | Resizing lost launchpad icons and misplaced 2×2 folders | AppCore / Launchpad |
| `REG-052` | Missing or private recent files on the search home page | AppCore / Desktop |
| `REG-053` | Missing offline edits, deep paths and lost membership past 32 roots | Linux / DZN2 |
| `REG-054` | Content-only scope leaks, paused extraction, blocked queues and partial settings updates | Linux / Content |
| `REG-055` | A matching download hash allowed an untrusted installer to stop the application | Windows / Updater |
| `REG-056` | Reused authorization state, stale blocked queries and unbounded temporary sort results | Windows / Search |
| `REG-057` | Completed extraction advertised as searchable before publishing its content snapshot | Linux / Search |
| `REG-058` | GTK tab-list warnings on custom controls and slider theme binding losing live state | Linux / Desktop |
| `REG-059` | Excess space under the last launchpad row | UI / Launchpad |
| `REG-060` | Compact layout commands left the panel in command mode | AppCore / Search |
| `REG-061` | Favorites and plugin examples lacked discoverable creation paths | UI / Library |
| `REG-062` | Misaligned settings actions and unthemed glass controls | UI / Theme |
| `REG-063` | Collapsed search hid the window close action along with its title bar | UI / Search |
| `REG-064` | Black status backgrounds on light glass and duplicate indexing progress | UI / Theme |
| `REG-065` | Extra layers and desktop blur at low Liquid Glass opacity | UI / Theme |
| `REG-066` | Invisible text in hover previews on Cove and Folio | UI / Theme |
