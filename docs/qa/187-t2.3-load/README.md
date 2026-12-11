# T2.3 load gate — GOSO

Command:

~~~bash
./scripts/loadtest/run.sh -runs 100 -lane-main 30 -delay 25ms \
  -baseline-p95-ms 2000 -json docs/qa/187-t2.3-load/load-100-gate.json
~~~

The harness runs every turn through the real `runservice` + 4-lane scheduler + SQLite store
with a fixed 25 ms provider. It records p50/p95/p99/max, errors, Go heap/Sys and DB pool stats.
`-lane-main` is the main-lane cap; queued runs wait behind it.

## Measured (30/11/2026, local Apple Silicon, SQLite file)

| Scenario | Runs | Success | p50 | p95 | p99 | Max | Heap after | Sys after | Pass |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---|
| 50 concurrent, cold DB | 50 | 50 | 96.7 ms | **124.7 ms** | 167.6 ms | 193.2 ms | 2.17 MB | 22.3 MB | ✅ |
| 100 concurrent, cold DB | 100 | 100 | 549.4 ms | **734.5 ms** | 846.3 ms | 938.1 ms | 2.20 MB | 18.3 MB | ✅ |
| 100 concurrent, warm DB + 2 s gate | 100 | 100 | 155.3 ms | **222.6 ms** | 260.1 ms | 275.0 ms | 2.20 MB | 18.5 MB | ✅ |

Raw JSON: [load-50.json](load-50.json), [load-100.json](load-100.json),
[load-100-gate.json](load-100-gate.json).

## Verdict

- 50/50 and 100/100 turns completed with **0 errors**; lane cap held (30 active, rest queued).
- Heap stays ~2.2 MB and Go Sys 18–22 MB in this in-process harness, far below the 400 MB gateway ceiling.
- DB pool had no waiters on SQLite; Postgres pool/connection evidence belongs to T9.1.
- The 2,000 ms gate is a conservative turn budget until the GoClaw side-by-side is run. GoClaw’s
  binary in this workspace requires Postgres and is not configured, so its p95 is **not measured here**;
  the side-by-side comparison remains part of T9.2 rollout evidence.

## Files

- `gateway/cmd/goso-loadtest/main.go` — harness.
- `scripts/loadtest/run.sh` — wrapper with a Go-path fallback.
