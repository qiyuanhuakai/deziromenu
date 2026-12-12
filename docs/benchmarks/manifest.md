# DeziroMenu Benchmark Dataset Manifest (M0 Lock)

- **Document Version:** 1.0 (M0 Baseline)
- **Date:** 2026-12-12
- **Spec References:** §15.1–15.4, §18 M0/M3/M4/M5

## 1. Purpose

This manifest defines the reproducible benchmark datasets (`D0`–`D4`), deterministic random seeds, generation rules, and measurement methodology used to evaluate DeziroMenu across Windows 11 x64 and Linux x64 (Cinnamon/X11, GNOME/Wayland, KDE/Wayland).

Synthetic index micro-benchmarks and real-filesystem end-to-end benchmarks MUST always be reported separately.

## 2. Locked Datasets

| Dataset | Scope | Deterministic Seed | Scale & Composition |
| --- | --- | --- | --- |
| **D0** | App Catalog | `deziromenu-d0-v1` (seed `2026121200`) | 500–1,000 application entries including duplicate display names, CJK names (for Pinyin full/initials matching), aliases, system entries, and same-executable / distinct-args manual entries. |
| **D1** | Real-FS Basic | `deziromenu-d1-v1` (seed `2026121201`) | 100,000 real filesystem entries (files + nested folders) for interactive smoke & real-watcher validation. |
| **D2** | Filename Scale | `deziromenu-d2-v1` (seed `2026121202`) | 1,000,000 filename/directory entries; mean path length 120–160 bytes; 20% CJK / mixed Unicode / emoji names; deep nesting (up to 12 levels); overlapping roots; hardlinks; symlinks/junctions; case-collision pairs (`Report.txt` / `report.txt`) on Linux; compound extensions (`.tar.gz`, `.d.ts`). |
| **D3** | Content Corpus | `deziromenu-d3-v1` (seed `2026121203`) | D2 baseline plus 50,000 extractable documents (~2 GiB raw): 60% plain text/code/markdown (UTF-8, BOM UTF-16, GB18030), 15% HTML, 15% OOXML (`.docx`/`.xlsx`/`.pptx`/`.docm`), 10% text-layer PDF; plus dedicated adversarial fault set (encrypted PDF, scanned image-only PDF, corrupt PDF, >8 MiB plain text, >32 MiB container, ZIP expansion bomb, deeply nested XML). |
| **D4** | 8h Soak & Churn | `deziromenu-d4-v1` (seed `2026121204`) | Continuous 8-hour mixed workload: 10,000 batched create/delete/rename operations, 1,000 panel show/hide cycles, periodic filename & content queries, source pause/resume, and content toggle cycles. |

## 3. Baseline Mode Disclosure

- **P0 Indexing Mode:** Ordinary-user directory walk (`directory_walk`) + OS watchers (`ReadDirectoryChangesW` on Windows, recursive `inotify` on Linux).
- **P1 Acceleration (M6, out of M0–M5 baseline):** Optional Windows NTFS MFT/USN privileged helper (`ntfs_accelerated`), benchmarked separately alongside identical-scope Everything + EverythingToolbar comparisons.

## 4. Required Telemetry per Run

Every benchmark report MUST record:
1. Host hardware (CPU model/cores, RAM, SSD type, GPU), OS build, desktop environment/compositor, GTK version (Linux), Go toolchain patch version (`go1.27.5`), DeziroMenu version & seekfs fork revision.
2. **Full Process Set:** `deziromenu` + `deziromenud` + active `deziromenu-extractor` (and optional P1 `ntfs-helper`).
3. **Windows Memory Metrics:** Process-set Private Bytes, Working Set, Go HeapInuse/HeapAlloc, GPU texture budget usage, open handle count.
4. **Linux Memory Metrics:** Process-set PSS (primary comparison metric), RSS, Private Anonymous memory, file-backed mmap pages, GPU/driver usage, open FD count, `inotify` watch count vs `max_user_watches`.
5. **Latency Distribution:** Warm p50/p95/p99 and cold first-query latency (excluding input debounce unless explicitly noted), plus disk I/O bytes read/written.
