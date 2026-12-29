# pix_fake

[![CI](https://github.com/piovani/pix_fake/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/piovani/pix_fake/actions/workflows/ci.yml)
[![License: Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)](wallet/go.mod)
[![Coverage](https://img.shields.io/badge/coverage-86%25-brightgreen)](scripts/coverage.sh)
[![Dependabot](https://img.shields.io/badge/dependabot-enabled-025E8C?logo=dependabot&logoColor=white)](.github/dependabot.yml)
[![Last commit](https://img.shields.io/github/last-commit/piovani/pix_fake)](https://github.com/piovani/pix_fake/commits/main)

[![gRPC](https://img.shields.io/badge/gRPC-API-244c5a?logo=grpc&logoColor=white)](wallet/api/proto/wallet/v1)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-17-4169E1?logo=postgresql&logoColor=white)](docker-compose.yml)
[![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-traces%20%C2%B7%20metrics%20%C2%B7%20logs-425CC7?logo=opentelemetry&logoColor=white)](README.md#monitoring)
[![Grafana](https://img.shields.io/badge/Grafana-dashboards-F46800?logo=grafana&logoColor=white)](monitoring/dashboards)
[![Docker](https://img.shields.io/badge/Docker-compose-2496ED?logo=docker&logoColor=white)](docker-compose.yml)
[![ISO 20022](https://img.shields.io/badge/ISO%2020022-pacs%20%C2%B7%20camt%20%C2%B7%20trck-6a737d)](mock/spi/README.md#messages)

A Pix sandbox in Go: local mocks of Bacen's **DICT** (key directory and MED) and **SPI** (settlement), built from the
same ISO 20022 and DICT API contracts the real infrastructure uses, plus a reference wallet that talks to them like any
other participant would. Only regulated institutions can reach the real Pix, so this is how you build and test a Pix
participant without being one. The wallet's client code points at these mocks today; pointing it at the real Bacen
endpoints would still mean dealing with ICP-Brasil certificates, real settlement and the simplifications listed below
— see [What is simplified](#what-is-simplified).

### Why / who this is for

If you are building something that talks to Pix — a wallet, a PSP's core, a reconciliation job, a client library —
you cannot reach Bacen's real DICT and SPI without being a registered participant. This repo gives you a local,
scriptable stand-in for both, with the same request/response shapes, so you can develop and test against realistic
behavior (including faults, timeouts and the SPI's test-account outcomes) before ever touching production access.

| Part | What | Docs |
|------|------|------|
| `mock/dict` | DICT API v2.13.0: keys, reconciliation, MED (reports, refunds, funds recovery), HTTP + XML | [README](mock/dict/README.md) |
| `mock/spi` | SPI: ISO 20022 payments, returns, reports; tells the DICT what settled | [README](mock/spi/README.md) |
| `wallet` | The wallet: Go + gRPC, its own database, independent of the mocks; keys, MED, QR codes, Pix Agendado, Cobrança, Saque/Troco and Automático (as payer's and receiver's PSP) | [README](wallet/README.md) |
| `simulator` | A web page to drive every situation and watch it happen | [below](#simulator) |

```mermaid
flowchart LR
    User([Wallet user]) -- gRPC --> Wallet
    Wallet -- "keys, MED" --> DICT["DICT mock"]
    Wallet -- "pacs.008, pacs.004, trck.002" --> SPI["SPI mock"]
    SPI -- "pacs.002, pacs.008, pacs.004, camt.025" --> Wallet
    SPI -- "settled payments" --> DICT
```

More: [architecture](docs/architecture.md) (flows) · [integration guide](docs/integration-guide.md) (building a
participant against the mocks) · [roadmap](docs/roadmap.md) (plan and decisions).

## Running

Needs Go 1.27+ and Docker.

```sh
make demo               # mocks, the wallet's database, Grafana, the wallet and the simulator — one command
```

Open http://localhost:8090. The first run takes a few minutes (Docker has to pull and build images, and Grafana's own
startup check waits up to 3 minutes). `Ctrl-C` stops the wallet and the simulator; `make down` stops the rest.

`make demo` is `make up` (mocks, wallet database, Grafana) followed by `make sim` (wallet API, worker and simulator);
run them separately if you want the mocks up without the wallet, or to restart only the wallet side:

```sh
make up                 # mocks, the wallet's database and Grafana
make sim                # wallet API + worker + simulator on :8090
```

| Target | |
|--------|-|
| `make demo` | everything in one command (see above) |
| `make sim` | wallet API + worker + simulator on :8090 (after `make up`) |
| `make setup` / `make reset` | only the mocks, seeded / back to the seed |
| `make check` | closing test against `make setup` |
| `make test` / `make test-integration` | unit tests / everything on PostgreSQL |
| `make e2e` | mocks + wallet end to end, on throwaway databases (stop `make up` first) |
| `make coverage` | e2e + unit coverage of the wallet |
| `make lint`, `make staticcheck`, `make vuln` | gofmt + go vet, staticcheck, govulncheck |
| `make tidy`, `make proto-check` | go.mod and the generated gRPC code are up to date |

Ports: 8080 DICT (9080 admin) · 8081 SPI (9081 admin) · 5432/5433 mocks' PostgreSQL · 5434 wallet's PostgreSQL · 9090 wallet API · 8090
simulator · 3000 Grafana · 4318 OTLP.

## Simulator

`make sim` (after `make up`), then http://localhost:8090. Each action is followed until it is final on both sides, with
links to its trace and logs in Grafana:

- a wallet customer pays a key, with presets for every answer of the SPI's test accounts (settled, `AC07`, `AC06`,
  timeout, `FRAD`...) and book transfers;
- a simulated bank pays a wallet account (`BE01`, `AC14`, blocked, above the limit);
- QR codes: a static one (`CreateStaticQRCode`), a charge through the wallet's API Pix (`/api/v2/cob`), and paying any
  "Pix Copia e Cola" (`ResolveQRCode`, then `CreatePayment`);
- returns both ways, keys, account status and limits, refused reports, faults (`429`, `503`, slow answers), and the ISO
  20022 messages the SPI exchanged.

It is its own module (`simulator/`) and uses the wallet only through gRPC and its API Pix (`SIM_WALLET_PIX_URL`, default
`http://localhost:9091`), and the mocks only through HTTP.

## Monitoring

`make up` starts Grafana at http://localhost:3000 (no login), with Prometheus, Loki and Tempo behind an OpenTelemetry
collector. The mocks and the wallet send traces, metrics and logs over OTLP; the **Pix overview** dashboard
([`monitoring/dashboards`](monitoring/dashboards)) shows payments by status and reason, gRPC and HTTP rates and latency,
the SPI's outcomes and the warnings and errors with their traces.

- A trace follows a call from the wallet's API into the DICT or the SPI; logs carry its `trace_id`.
- The SPI stream carries no trace context, so every service puts `pix.end_to_end_id` on its spans:
  `{ span.pix.end_to_end_id = "E..." }` in Tempo finds every trace of a payment.
- The mocks export only when `OTEL_EXPORTER_OTLP_ENDPOINT` is set (the compose file does it). The wallet exports to
  `localhost:4318` by default; `OTEL_SDK_DISABLED=true` turns it off.

## What is simplified

No ICP-Brasil certificates or XML signatures, and no mTLS unless `PKI_MODE=on make setup` (the DICT and SPI mocks then
require a simulated client certificate, see their READMEs; the default stays `off` until the wallet also speaks mTLS
as a client): the caller is `X-Participant-ISPB` (DICT) or the `{ispb}` in the path (SPI). The wallet's own API takes
the actor from a client certificate when `WALLET_SERVER_MTLS=on` (`make e2e` and `make sim` do; see `make pki-wallet`)
and from a header otherwise. No real settlement or liquidity. Each mock lists its own simplifications.

## Layout

```
mock/dict, mock/spi     the mocks, each with its own module, database and README
wallet/                 the wallet; shares nothing with mock/
simulator/              web page to drive and watch every situation (make sim)
e2e/                    closing tests of the two mocks together
scripts/                e2e.sh, coverage.sh
monitoring/             Grafana dashboards
docs/                   architecture, integration guide, roadmap
```

## References

- Pix at Bacen: https://www.bcb.gov.br/estabilidadefinanceira/pix (technical docs and the SPI manuals)
- DICT API: https://www.bcb.gov.br/content/estabilidadefinanceira/pix/API-DICT.html
- Bacen Pix API (OpenAPI): https://github.com/bacen/pix-api
- ISO 20022 messages: https://www.iso20022.org/iso-20022-message-definitions

Each mock keeps the spec it was built from in its `docs/`, with version and date.

## License

[Apache License 2.0](LICENSE). See [NOTICE](NOTICE).
