# pix_fake

[Português (Brasil)](README.pt-BR.md)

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

A Pix wallet built against mocks of the Bacen infrastructure. Only regulated participants can reach the real Pix, so
this repo mocks the **DICT** (key directory and MED) and the **SPI** (settlement) with the contracts Bacen documents.
The wallet talks to them as it would to the real thing: going live is a config change.

| Part | What | Docs |
|------|------|------|
| `mock/dict` | DICT API v2.13.0: keys, reconciliation, MED (reports, refunds, funds recovery), HTTP + XML | [README](mock/dict/README.md) |
| `mock/spi` | SPI: ISO 20022 payments, returns, reports; tells the DICT what settled | [README](mock/spi/README.md) |
| `mock/notification` | Stands in for a push, SMS and e-mail provider: keeps what it is asked to send | [README](mock/notification/README.md) |
| `mock/openfinance` | The institution that holds a payer's account, in Open Finance: consents and payments, with the wallet as initiator | [README](mock/openfinance/README.md) |
| `wallet` | The wallet: Go + gRPC, its own database, independent of the mocks; keys, MED, QR codes, Pix Agendado, Cobrança, Saque/Troco and Automático (as payer's and receiver's PSP) | [README](wallet/README.md) |
| `mcp` | MCP server: an AI agent works on one account, with the person confirming payments | [README](mcp/README.md) |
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

Needs Go 1.27.3+ and Docker.

```sh
make up                # mocks, the wallet's database and Grafana
cd wallet
go run ./cmd/api       # gRPC on :9090
go run ./cmd/worker    # in another terminal
make down
```

| Target | |
|--------|-|
| `make up-wallet` | mocks and wallet, all in containers (the Compose profile `wallet`; `PKI_MODE=off` for no certificates). The whole stack needs more than 3 GB for Docker |
| `make sim` | wallet API + worker + simulator on :8090 (after `make up`) |
| `make scenario NAME=...` | runs a scenario on the running `make sim` (without NAME, lists them) |
| `make setup` / `make reset` | only the mocks, seeded / back to the seed |
| `make check` | closing test against `make setup` |
| `make test` / `make test-integration` | unit tests / everything on PostgreSQL |
| `make e2e` | mocks + wallet end to end, on throwaway databases (stop `make up` first) |
| `make coverage` | e2e + unit coverage of the wallet |
| `make lint`, `make staticcheck`, `make vuln` | gofmt + go vet, staticcheck, govulncheck |
| `make tidy`, `make proto-check` | go.mod and the generated gRPC code are up to date |

Ports: 8080 DICT (9080 admin) · 8081 SPI (9081 admin) · 5432/5433 mocks' PostgreSQL · 5434 wallet's PostgreSQL · 9090 wallet API · 8090
simulator · 3000 Grafana · 4318 OTLP.

Versions are tagged per component and listed in the [changelog](CHANGELOG.md); another project can run only the mocks
from the published images ([guide](docs/integration-guide.md#running-only-the-mocks-in-your-project)).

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

The security of the RSFN is simulated, not real: certificates of a local authority marked `SIMULATED - NOT ICP-BRASIL`,
mTLS on the DICT and SPI mocks and XML signatures on what changes data. `make setup` and `make e2e` run with it;
`PKI_MODE=off make setup` turns it off, and then the caller is just `X-Participant-ISPB` (DICT) or the `{ispb}` in the
path (SPI), which is what plain `curl` and the examples of the integration guide expect. The wallet's own API takes the actor from a client certificate when `WALLET_SERVER_MTLS=on` (`make e2e` and `make sim` do; see `make pki-wallet`) and from a header otherwise. No real settlement or liquidity. Each mock lists its own simplifications.

## Layout

```
mock/dict, mock/spi     the mocks, each with its own module, database and README
mock/notification       the notification mock
mock/openfinance        the Open Finance account holder mock
wallet/                 the wallet; shares nothing with mock/
simulator/              web page to drive and watch every situation (make sim)
mcp/                    MCP server over the wallet's gRPC API
e2e/                    closing tests of the two mocks together
scripts/                e2e.sh, coverage.sh
deploy/                 Kubernetes manifests, kind deployment and disaster recovery drill
monitoring/             Grafana dashboards
docs/                   architecture, integration guide, roadmap
```

## References

- Pix at Bacen: https://www.bcb.gov.br/estabilidadefinanceira/pix (technical docs and the SPI manuals)
- DICT API: https://www.bcb.gov.br/content/estabilidadefinanceira/pix/API-DICT.html
- Bacen Pix API (OpenAPI): https://github.com/bacen/pix-api
- ISO 20022 messages: https://www.iso20022.org/iso-20022-message-definitions

The versions followed and when each was read are in [`docs/specs.md`](docs/specs.md).

## License

[Apache License 2.0](LICENSE). See [NOTICE](NOTICE).
