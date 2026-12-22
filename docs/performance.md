# Performance baseline (phase 30)

A small, repeatable measurement to tell whether a change made things slower. It is not a capacity test: that is phase 15.

## How to repeat it

```bash
PKI_MODE=off make up   # the mocks and the wallet's database
make load              # starts the wallet's API and worker on a throwaway schema and runs load/*.js with k6
```

Each script runs 10 virtual users for 60 s (`LOAD_VUS`, `LOAD_DURATION`), one after the other, so the later ones find
the history the earlier ones left. Results go to `load/out/`, and `load/compare.sh <baseline> <run>` fails when a p95 is
more than `LOAD_TOLERANCE` percent above. The mocks keep what they are sent: `make reset` before comparing runs.

k6 was chosen because it speaks both gRPC, from the `.proto` files, and HTTP, and reports percentiles by itself.

| Script | What is measured |
|--------|------------------|
| `resolve` | `ResolveKey` |
| `pay-book` | `CreatePayment` to an account of the same wallet (each preceded by an unmeasured resolve) |
| `pay-spi` | `CreatePayment` to another participant, until the call answers; settlement comes later |
| `statement` | `GetStatement`, a page of 50 |
| `cob` | `POST /api/v2/cob` |

## Reference run

2026-12-22, Apple M1 (8 cores, 8 GB), macOS 27.3, k6 2.4.0, mocks and PostgreSQL on the same machine, no telemetry
collector, PKI off. The machine was busy with other work (load average 9 to 12), so read the numbers as an order of
magnitude.

| Script | requests/s | p50 ms | p95 ms | p99 ms | errors |
|--------|-----------|--------|--------|--------|--------|
| `resolve` | 97.2 | 103 | 245.2 | 322 | 0 |
| `pay-book` | 127.6 | 52 | 161 | 277.1 | 0 |
| `pay-spi` | 30.8 | 184 | 361 | 504 | 0 |
| `statement` | 948.3 | 9 | 18 | 30 | 0 |
| `cob` | 391.5 | 24 | 43 | 59 | 0 |

## First bottleneck: the statement

The first run showed the statement getting slower as the history grew. The lookup of the payments of a page compared
`request_id::text`, which no index serves, inside an `OR`, so it read the whole table. It now compares uuids.

| | `statement` requests/s | p50 ms | p95 ms | p99 ms |
|--|--|--|--|--|
| before | 108.7 | 85 | 150.6 | 240.2 |
| after | 948.3 | 9 | 18 | 30 |

With 100 000 payments in one account, `EXPLAIN ANALYZE` of that lookup went from a parallel sequential scan of 69 ms
to a bitmap index scan of 0.6 ms.

## Noise

In the two runs above, scripts the change does not touch varied up to twofold (`resolve` p95 132 ms, then
245.2 ms) on a busy machine. That is why the workflow (`.github/workflows/load.yml`) is not run on pull requests,
measures its own baseline on the same runner and tolerates 50% by default. A failure asks for a second run before
being believed.
