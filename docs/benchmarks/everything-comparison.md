# Same-Condition Filename Search Comparison: DeziroMenu vs Voidtools Everything (Spec §15.4 & AC-REL-04)

- **Date:** 2026-12-12
- **Host:** Windows 11 x64 (`Build 29716`), Intel Core Ultra 9 275HX (24 cores), 63.46 GiB RAM, `go1.27.5`
- **Test Harness:** `tests/benchmarks/everything_cmp_test.go` (`TestComparisonEverythingAC_REL_04`)
- **Compared Builds:**
  - **DeziroMenu `v0.0.1`:** `deziromenud.exe` + `deziromenuctl.exe` + persistent `internal/client` Named Pipe IPC (`-tags mygo_nowebview`), ordinary user, **Directory Walk mode, filename-only (content disabled)**.
  - **Voidtools Everything `1.4.1.1032` (x64 Portable) + `ES 1.1.1.40` (x64 CLI):** Ordinary user, **Folder Indexing mode** (`auto_include_fixed_volumes=0`, `auto_include_removable_volumes=0`, `folders="<shared_corpus>"`, `folder_monitor_changes=1`, `index_size=1`, `index_date_modified=1`).

---

## 1. Apples-to-Apples Scope & Methodology

Per Spec §15.4 & AC-REL-04, both search engines were pointed at the **exact same real NTFS directory tree** with **no other volumes or exclusions differing**:

- **Shared Corpus:** Deterministic `GenerateRealFS(seed=20261212, fileCount=10000)` -> **10,000 files + 400 directories** (+ root/anchor entries), average path length **152.8 bytes**, 20% CJK/mixed filenames, nested 3–4 levels deep.
- **Exact Indexed Entry Count Verified Identical:**
  - Voidtools Everything (`es.exe -get-result-count`): **10,449 entries**
  - DeziroMenu (`IndexStatus.Counts.Indexed`): **10,449 entries**
- **Query Workload:** 10 mixed English/CJK/phrase queries (`report`, `报告`, `spec`, `annual report`, `backup`, `config`, `设计`, `summary`, `budget`, `notes`), 5 iterations each (**50 queries total**, `limit=50`).
- **Execution Order:** Everything ran first and exited cleanly before DeziroMenu started so neither competed for disk/CPU/cache.
- **Note on EverythingToolbar:** Voidtools `EverythingToolbar` is a Windows taskbar shell extension UI frontend layered on top of `Everything.exe`; this benchmark compares the indexing/search engine daemons (`Everything.exe` vs `deziromenud.exe`) and their CLI/IPC query paths directly on identical scope.

### Exact Reproducible Command
```powershell
$env:DEZIRO_EVERYTHING_DIR = "<dir containing everything.exe and es.exe>"
go test -v -count=1 -timeout 3m -run "^TestComparisonEverythingAC_REL_04$" ./tests/benchmarks/...
```

---

## 2. Measured Results (10,449 Identical Real NTFS Entries)

| Metric | Voidtools Everything 1.4.1.1032 (Folder Mode) | DeziroMenu `v0.0.1` (`deziromenud.exe`, Walk Mode) | Ratio / Comparison |
| --- | --- | --- | --- |
| Indexed Entries | **10,449** | **10,449** | Exact 1:1 match |
| Initial Build Time (real NTFS walk) | **1.57 s** | **6.23 s** | Everything 4.0× faster |
| On-Disk Index Footprint | **0.41 MiB** (`Everything.db`) | **12.71 MiB** (`gen_*_names.dzn` + manifest) | DeziroMenu 31× larger on disk |
| Idle Private Bytes | **6.71 MiB** | **147.23 MiB** | Everything 21.9× lower |
| Idle Working Set | **22.41 MiB** | **122.93 MiB** | Everything 5.5× lower |
| Active Private Bytes (after 50 queries) | **6.71 MiB** | **117.93 MiB** | Everything 17.6× lower |
| Active Working Set | **22.01 MiB** | **93.22 MiB** | Everything 4.2× lower |
| Peak Working Set | **23.02 MiB** | **123.44 MiB** | Everything 5.4× lower |
| OS Handle Count | 262 | **249** | Similar (~5% fewer on DeziroMenu) |
| Query Latency — Persistent IPC (`internal/client`) | N/A (GUI in-process is sub-ms) | **p50 < 1 ms, p95 = 0.56 ms, p99 = 0.94 ms** | Meets Spec §15.4 (≤ 150 ms) by 268× |
| Query Latency — Cold CLI Spawn (`es.exe` vs `deziromenuctl.exe`) | p50 = 1130.39 ms, p95 = 1569.71 ms* | **p50 = 116.13 ms, p95 = 157.38 ms** | DeziroMenu CLI 10× faster per spawn |

\* *Honest Note on `es.exe` latency:* `es.exe` uses Win32 `WM_COPYDATA` IPC and allocates a fresh process + console buffer per query; Everything's native GUI queries its in-process table directly in sub-millisecond time. Conversely, DeziroMenu's GUI uses the persistent Named Pipe IPC path measured above (**0.56 ms p95**).

---

## 3. Honest Conclusions & Root-Cause Analysis (Spec §15.4)

1. **Memory & Disk Conclusion (No Inflated Claims):**
   - Under identical 10,449-entry folder-indexing conditions on Windows 11, **DeziroMenu does NOT use less memory or disk space than Voidtools Everything**. Everything 1.4 uses **6.71 MiB Private / 22.01 MiB Working Set / 0.41 MiB disk**, whereas DeziroMenu `deziromenud.exe` uses **117.93 MiB active Private / 93.22 MiB Working Set / 12.71 MiB disk**.
   - DeziroMenu **does** comfortably satisfy its own Spec §15.4 low-memory targets (filename-only idle ≤ 192 MiB / active ≤ 320 MiB Private Bytes; query p95 ≤ 150 ms).

2. **Root Causes of the Difference:**
   - **Runtime & GC overhead:** Everything is a hand-tuned native C/Win32 binary with manual memory pools and zero garbage collector; `deziromenud.exe` is a cross-platform Go 1.27 daemon whose Go runtime, GC headroom, and JSON/reflection metadata incur a higher baseline (~45–120 MiB Private Bytes).
   - **Index data model & serialization:** Everything stores a compact flat sorted filename array in memory and serializes a compressed binary `Everything.db` (0.41 MiB). DeziroMenu's `v1` `.dzn` shard currently serializes full per-entry JSON metadata (`IndexedEntry` carrying `FileRef`, `OpaqueEntryID`, `OpaqueObjectID`, `SourceMemberships`, `NameFold`, `PathFold`, `TypeGroup`) alongside its delta-varint `DZTG` trigram inverted index, and deserializes the entry metadata slice on snapshot load.
   - **First-build I/O:** DeziroMenu's directory walk calls `platform.StatFile` (opening file handles for NTFS `VolumeSerialNumber` + `FileIndex` + cloud placeholder attributes) and computes SHA-256 shard checksums + atomic fsync manifest commits (6.23 s vs Everything's 1.57 s). M6 Windows NTFS MFT/USN helper (`deziromenu-ntfs-helper.exe`) addresses first-build speed when installed/elevated.
   - **Feature scope difference:** DeziroMenu provides cross-platform Windows + Linux support, multi-source overlapping membership deduplication, structured Query AST filters (`type:`, `ext:`, `size:`, `modified:`, `in:`), explicit content indexing/extraction, and a multiplexed versioned JSONL IPC daemon rather than Windows-only filename indexing.

3. **Actionable Optimization Opportunities for Future Releases (`v0.1+`):**
   - Replace JSON entry metadata inside `.dzn` shards with a packed binary string-arena + fixed-width record table mapped directly via `MapViewOfFile` / `mmap` (would cut both `.dzn` disk size from 12.7 MiB to ~1–2 MiB and Go heap/Private Bytes by >60%).
   - Tune `GOMEMLIMIT` / `GOGC` on `deziromenud` after snapshot publish to return unused build arenas promptly to the OS.
