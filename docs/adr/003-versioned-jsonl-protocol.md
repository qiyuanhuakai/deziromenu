# ADR-003: Versioned Multiplexed JSONL IPC Protocol (v1)

- **Status:** Accepted (M0)
- **Date:** 2026-12-12
- **Spec References:** §1.2, §13.1–13.4, §17.1

## Context

Upstream `seekfs` uses an unfrozen single-request-per-connection pipe protocol tailored to its internal CLI/native client. Binding DeziroMenu's UI, AppCore, and CLI directly to upstream wire fields would prevent multiplexing, real cancellation, bounded subscriptions, and independent schema evolution.

## Decision

1. **Product-Owned Wire Protocol (`internal/protocol`, `v: 1`):**
   - Transport: user-private Named Pipe (Windows) / Unix Domain Socket (Linux). No public TCP listener.
   - Framing: newline-delimited UTF-8 JSON (`JSONL`) with a strict **1 MiB (`MaxFrameBytes`)** per-frame limit on both encode and decode, rejecting invalid UTF-8 and version mismatches (`PROTOCOL_MISMATCH`).
   - Multiplexing: single persistent connection supports concurrent ID-correlated requests (`v`, `id`, `method`, `params`), responses (`v`, `id`, `result`/`error`), and sequenced push events (`v`, `event`, `seq`, `payload`).
   - Pagination & Batching: default `limit = 50`, hard cap `MaxBatchLimit = 200`; `next_cursor` is bound to query + sort + snapshot generation + policy revision with a 60s TTL, never holds an open mmap lease, and is omitted whenever `completion == "partial"`.

2. **Independent Versioning (§17.1):**
   - `protocol_version`, `config_schema_version`, and `index_format_version` are tracked and negotiated independently via `hello`.
   - Event subscriptions carry monotonic `seq`; if a client misses events or reconnects, `subscribe` signals `resync_required: true` so the client fetches a full status snapshot.

3. **Cancellation & Deadlines:**
   - Default interactive deadlines: `1500 ms` (files), `3000 ms` (content).
   - `cancel` propagates end-to-end through Go `context.Context` into index scanning, candidate verification, and killable extractor worker processes.

## Consequences

- Slow or cancelled queries stop consuming CPU/RAM/workers instead of leaking goroutines.
- Future protocol revisions can be negotiated cleanly without breaking `deziromenuctl` or `deziromenu`.
