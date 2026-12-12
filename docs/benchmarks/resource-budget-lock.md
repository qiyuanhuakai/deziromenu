# DeziroMenu Initial Resource & Performance Budget Lock (M0)

- **Document Version:** 1.0 (M0 Initial Lock)
- **Date:** 2026-12-12
- **Spec References:** §15.1–15.5, §18 M0

> **Note:** These figures are locked **initial engineering targets** per Spec §15.4, NOT measured results of upstream seekfs/MyGo. M3 populates full D2 filename baselines, M4 populates full D3 content baselines, and M5 verifies final release binaries. Any target revision requires a dedicated ADR preserving the original target, measured gap, and rationale.

## 1. Enforced Runtime Resource Caps (`model.DefaultResourceLimits()`)

| Resource | Locked P0 Budget | Enforcement Point |
| --- | --- | --- |
| UI retained result descriptors | Max `500` items (`50` per page, IPC batch cap `200`) | `internal/appcore`, `internal/protocol` |
| Icon decoded cache | `16 MiB` LRU (keyed by target + DPI + theme) | `internal/desktop` |
| GPU icon/list texture budget | `32 MiB` (released on panel hide) | `internal/ui/mygo` |
| Filename query cache | `32 MiB` | `internal/engine/core` |
| Content posting & snippet cache | `32 MiB` combined (released on content disable) | `internal/engine/core` |
| Content extraction concurrency | Default `1` worker, max `2` (shared across build & interactive query) | `internal/extractor` |
| Extractor worker idle exit | `30 s` idle timeout; immediate kill on `ctx.Done()` | `cmd/deziromenu-extractor` |
| Plain text extraction bounds | `8 MiB` raw read cap, `8 MiB` extracted text cap (prefix + `truncated=true`) | `internal/extractor` |
| PDF/OOXML container bounds | `32 MiB` raw file cap (skip if exceeded), `8 MiB` extracted text cap | `internal/extractor` |
| Single-document extraction timeout | Soft `5 s`, hard `10 s` (interactive query cancel overrides immediately) | `internal/extractor` |
| Content query verification budget | Max `1000` candidates, `128 MiB` raw bytes, `32 MiB` extracted text, `3000 ms` deadline | `internal/engine/core` |
| Filename query deadline | `1500 ms` default | `internal/protocol`, `internal/engine/core` |
| Pagination cursor TTL | `60 s` (never holds open mmap lease) | `internal/engine/core` |
| Content index disk budget | `2 GiB` default (deletions/revocations prioritized when near cap) | `internal/engine/core` |
| Pending task journal cap | `64 MiB` (folds to dirty subtree/source on saturation) | `internal/engine/core` |
| Query history & recent items | `200` queries / `30` days; `100` recent items | `internal/persistence` |

## 2. Latency & CPU Targets

| Scenario | Initial Target |
| --- | --- |
| Warm panel show to ready-for-input | p95 ≤ `120 ms` |
| App catalog match (`D0`) | p95 ≤ `20 ms` |
| Filename first page (`D2`, warm, excl. debounce) | p95 ≤ `150 ms` |
| Content first page (`D3`, warm, excl. debounce) | p95 ≤ `300 ms` |
| Single file change reflected in filename results | p95 ≤ `2 s` |
| Small text file change reflected in content results | p95 ≤ `5 s` |
| Interactive query cancellation | Primary work stopped ≤ `250 ms` |
| Idle hidden CPU (no indexing) | 10-min mean < `0.5%` of 1 logical core |

## 3. Full Process-Set Memory Budgets (Private/Anon + PSS/Working Set + GPU)

| Scenario | Private Bytes (Win) / Private Anon (Linux) | Total Working Set (Win) / PSS (Linux) | GPU Texture Budget |
| --- | --- | --- | --- |
| **D2 Filename-Only — Idle** | ≤ `192 MiB` | ≤ `256 MiB` (incl. mapped index pages) | ≤ `8 MiB` (hidden) / ≤ `32 MiB` (visible) |
| **D2 Filename-Only — Active Query** | ≤ `320 MiB` | ≤ `448 MiB` | ≤ `32 MiB` |
| **D2 Filename Build Peak** | ≤ `768 MiB` | ≤ `1,024 MiB` | ≤ `32 MiB` |
| **D3 With Content — Idle (Post-Build)** | ≤ `256 MiB` | ≤ `384 MiB` | ≤ `8 MiB` (hidden) / ≤ `32 MiB` (visible) |
| **D3 With Content — Active Query** | ≤ `448 MiB` | ≤ `640 MiB` | ≤ `32 MiB` |
| **D3 Content Build Peak (incl. worker)** | ≤ `1,024 MiB` | ≤ `1,408 MiB` | ≤ `32 MiB` |
| **D4 8-Hour Stability** | Retained growth ≤ `10%` and ≤ `32 MiB` over steady baseline, zero monotonic leak trend | Same | Zero texture leak across 1,000 show/hide cycles |
