# Wallet

A digital wallet that is a Pix participant: accounts, a ledger, Pix keys, payments in and out, and the MED. The mocks in
`../mock` stand in for Bacen; the wallet talks to them over HTTP/XML only and never imports their code, so pointing it
at the real endpoints is a config change (`DICT_BASE_URL`, `SPI_BASE_URL`, `WALLET_ISPB`, and the contact the DICT asks of
a funds recovery: `WALLET_MED_CONTACT_EMAIL`, `WALLET_MED_CONTACT_PHONE`). `WALLET_QR_CITY` is the city written in the
QR codes it makes (default `SAO PAULO`).

Go, gRPC, pgx, golang-migrate, OpenTelemetry. One module, two processes: the API (`cmd/api`) and the worker
(`cmd/worker`), which reads the SPI stream and runs the periodic jobs. Its own PostgreSQL on `:5434`.

## Layout

```
api/proto/wallet/v1/   gRPC contract
gen/                   generated code (make proto), committed
migrations/            SQL, embedded in the binary
cmd/api, cmd/worker    the two processes
cmd/seed               migrations + test accounts and keys
cmd/accounts           ops: block/close an account, set its receive limit
cmd/reports            ops: list and resend refused book-transfer reports
cmd/keys               ops: reconcile the keys with the DICT and list the ones that disagree
cmd/med                ops: analyse the MED reports against the wallet's customers
internal/ledger        accounts, balance with reservations and blocks, movement log
internal/pixkey        the wallet's keys, registered in the DICT
internal/payment       payment flows and their status
internal/brcode        the BR Code of Pix QR codes (EMV, CRC16)
internal/med           the MED, as the payer's and as the payee's participant
internal/pix           DICT and SPI clients, ISO 20022 messages, the location reader of dynamic QR codes
internal/cob           immediate charges (cob) and their locations, as the receiver's PSP
internal/pixapi        HTTP: the API Pix (/api/v2) and the locations (/qr/v2)
internal/jws           the signed payload of a dynamic QR code (JWS, RS256)
internal/grpcapi       gRPC adapter, no business rules
internal/platform      config, db, telemetry
```

Modules only use each other's exported API, never each other's tables.

## Running

```sh
make up                  # repo root: both mocks + the wallet's database, migrated and seeded
go run ./cmd/api         # gRPC on :9090, the API Pix and the QR code locations on :9091
go run ./cmd/worker      # without it, payments stay PENDING
make proto               # after changing a .proto
```

`docker compose down -v` in `wallet/` starts the database from scratch. Telemetry goes to
`OTEL_EXPORTER_OTLP_ENDPOINT` (default `http://localhost:4318`, the Grafana of `make up`); `OTEL_SDK_DISABLED=true`
turns it off.

## API

| Service | Calls |
|---------|-------|
| `AccountService` | `GetBalance`, `GetStatement` |
| `KeyService` | `RegisterKey`, `ListKeys`, `RemoveKey` |
| `PaymentService` | `ResolveKey`, `ResolveQRCode`, `CreateStaticQRCode`, `CreatePayment`, `GetPayment`, `ListPayments`, `ReturnPayment` |
| `ContestService` | `ContestPayment`, `GetContest`, `ListContests`, `CancelContest` |

Paying is two calls: `ResolveKey` (or `ResolveQRCode`) shows who owns the key, `CreatePayment` pays the
`resolution_id`. Money is in centavos. Idempotency keys come from the client (`resolution_id`, `request_id`).

## Flows

- **Paying another bank.** `CreatePayment` reserves the amount and sends a `pacs.008`; the payment is `PENDING` until
  the worker reads `ACSC` (settled) or `RJCT` (released). One resolution makes at most one payment, so a call can be
  repeated after any failure. If the SPI is down the worker resends it. The 40 s timeout is the SPI's (`AB03`): the
  wallet never rejects a payment the SPI might have taken.
- **Book transfer** (both customers are the wallet's). The key is found in the wallet's records, never in the DICT; the
  money moves in one transaction and the call returns `SETTLED`. The worker reports it to the SPI afterwards
  (`trck.002`); a refused report shows up in `cmd/reports list` and can be resent.
- **Receiving.** The worker answers each `pacs.008`: `AC03` unknown account, `BE01` wrong tax id, `AC14` wrong account
  type, `AC06`/`AC07` blocked/closed, `AM02` above the receive limit. It credits only on `ACCC`.
- **QR codes** (static, [Manual de Padrões para Iniciação do Pix 2.10.0](../mock/spi/docs/Manual-de-Padroes-para-Iniciacao-do-Pix-2.10.0.pdf),
  section 2.6). `CreateStaticQRCode` writes the BR Code for a key of the account, with an optional amount, `tx_id` and
  free text; nothing is stored. `ResolveQRCode` reads one (the "Pix Copia e Cola" text) and resolves its key: the
  payment must have the code's amount, if it sets one, and goes as `QRES` with the `tx_id` in the `pacs.008`. A code of
  another customer of the wallet makes a book transfer, reported as `QRES`. Received payments keep their `initiation`
  and `tx_id`, so the receiver can reconcile them. Composite codes and Pix Saque are refused (`UNIMPLEMENTED`).
  Dynamic codes are read at their location, see [API Pix](#api-pix).
- **Returning.** `ReturnPayment` sends back all or part of a received payment (up to 90 days, up to what is left). A
  `pacs.004` from another bank credits the payer on `ACCC`.
- **Statement.** `GetStatement` is the money that moved; `ListPayments` is every payment with its status.
- **Keys.** `cmd/keys check` reconciles the wallet's keys with the DICT (CIDs, VSync per key type, the DICT's CID file
  where they differ) and lists `MISSING_IN_DICT`, `DATA_DIFFERS` and `ONLY_IN_DICT`; it exits with 1 if anything
  disagrees. The worker runs it every 6 hours into the gauge `wallet.keys.out_of_sync` (the DICT allows 40 CID files a
  day); the log carries only counts, since keys are personal data.

**Worker jobs**, every 5 s: resend what the SPI didn't take, finish interrupted book transfers, send reports, release
reservations no payment points to (after 10 min), and follow the MED.

## API Pix

The wallet is the receiver's PSP of dynamic QR codes: `cmd/api` serves a subset of the API Pix 2.10.0 on `WALLET_HTTP_ADDR`,
and the locations payers read the charges at. The spec is Bacen's OpenAPI of the API Pix 2.10.0, kept unchanged in
[`docs/api-pix/`](docs/api-pix/). SHA-256, to notice when Bacen replaces it:

```
5c39d711674551c2ce2ced9263724d58237ea84cf9594950a5c479a96e354310  openapi-2.10.0.yaml
```

| Route | |
|-------|-|
| `PUT /api/v2/cob/{txid}`, `POST /api/v2/cob` | create an immediate charge |
| `GET /api/v2/cob/{txid}` | read it |
| `PATCH /api/v2/cob/{txid}` | revise an active charge not yet paid, or remove it (`status` `REMOVIDA_PELO_USUARIO_RECEBEDOR`) |
| `POST /api/v2/loc`, `GET /api/v2/loc/{id}` | locations (`tipoCob` `cob` only) |
| `GET /api/v2/pix`, `GET /api/v2/pix/{e2eid}` | Pix received |
| `GET /qr/v2/cob/{token}` | the location: the charge's payload, signed |
| `GET /qr/v2/jwks` | the key that verifies the payload |

Every `/api/v2` route takes the account's ID in the `X-Account-Id` header, a stand-in for OAuth 2.0 over mTLS: without it the
answer is `403` `AcessoNegado`. The locations take no account.

A charge's location is `{WALLET_PUBLIC_HOST}/qr/v2/cob/{token}`, without the protocol, as the BR Code carries it. Payers
read it over `WALLET_QR_LOCATION_SCHEME`. The payload is a compact JWS (RFC 7515) signed with RS256. Its header has `kid`
and `jku` (`{WALLET_QR_LOCATION_SCHEME}://{WALLET_PUBLIC_HOST}/qr/v2/jwks`) and no `x5t`, as there are no certificates; the
verifier requires the `jku` on the location's host. The RSA key comes from `WALLET_QR_SIGNING_KEY_FILE`, and its `kid` is
the key's RFC 7638 thumbprint, so every instance that loads the same file publishes the same `kid`. Without the file the
API makes a 2048-bit key when it starts: a restart changes the key and its `kid`, and two instances behind one host would
each sign with a key the other's JWKS does not have.

A charge is `ATIVA` until a settled payment received with its txid arrives: it then reads `CONCLUIDA`. The wallet keeps no
status of its own; it reads the payments. Expiry is `calendario.criacao` plus `calendario.expiracao` (default 86400 s).
An active charge not yet paid becomes `REMOVIDA_PELO_PSP`, without a new `revisao`, when it is read after its `chave` left
the account (deleted or claimed by another) or the account stopped being active (blocked or closed).

```sh
curl -s -X PUT localhost:9091/api/v2/cob/a1b2c3d4e5f6a7b8c9d0e1f2a3 \
  -H 'X-Account-Id: 0a1b2c3d-0001-4000-8000-000000000001' \
  -H 'Content-Type: application/json' \
  -d '{"calendario": {"expiracao": 3600}, "valor": {"original": "12.00"},
       "chave": "52998224725", "solicitacaoPagador": "Pedido 42"}'
```

The answer is `201` with the charge, its `location` and the `pixCopiaECola` to show. The `chave` must be a key of the
account.

Simplifications against the real API:

- No `cobv`, `lotecobv`, `rec`, webhooks or devolução.
- Plain HTTP locally, which is the default of `WALLET_QR_LOCATION_SCHEME`: the mocks serve plain HTTP. No certificates and no `x5t`.
- `X-Account-Id` instead of OAuth 2.0 and mTLS.

| Variable | Default | |
|----------|---------|-|
| `WALLET_HTTP_ADDR` | `:9091` | where the API Pix and the locations listen |
| `WALLET_PUBLIC_HOST` | `localhost:9091` | the host payers reach the locations at; the BR Codes carry it |
| `WALLET_QR_LOCATION_SCHEME` | `http` | how the locations are read and the `jku` is written: `http` for the local mocks, `https` in production |
| `WALLET_QR_SIGNING_KEY_FILE` | empty | PEM file (PKCS#1 or PKCS#8) with the RSA key, at least 2048 bits, that signs the payloads; empty makes an ephemeral key, fine for a single instance |

### Paying dynamic QR codes

`ResolveQRCode` reads a dynamic BR Code's URL and fetches the location (5 s timeout), then checks the signature: RS256, the
key of the header's `kid` in the JWKS at its `jku`, which must be on the location's host. The payload's `chave`,
`valor.original` and `txid` prevail over the code's. With `modalidadeAlteracao` 1 the payer may change the amount, and the
payload's amount is then a suggestion. The payment goes as `QRDN` with the charge's txid. The response's
`charge_expires_at` says when the charge stops taking payments, for the confirmation screen; it is unset for a static code.

Errors:

- `FAILED_PRECONDITION`: the charge is paid (`CONCLUIDA`) or removed, or expired, or the location does not know it. A
  `google.rpc.ErrorInfo` detail of domain `pixfake.wallet` tells which, so the app can say, for one, that the charge was
  removed (manual, §6.5.2): reason `CHARGE_CONCLUDED`, `CHARGE_REMOVED` (`REMOVIDA_PELO_USUARIO_RECEBEDOR` or
  `REMOVIDA_PELO_PSP`), `CHARGE_EXPIRED` or `CHARGE_NOT_FOUND`.
- `INVALID_ARGUMENT`: a bad signature or payload, a txid that is not 26 to 35 letters and digits, or a zero charge the
  payer cannot change.
- `UNIMPLEMENTED`: Pix Saque and Pix Troco (`retirada`), and charges with a due date (a `/cobv/` location).
- `UNAVAILABLE`: the location cannot be reached.

## MED

The DICT calls no one: every 5 s the worker reads its lists, from watermarks it keeps, and its event notifications,
from the last one it acted on.

**As the payer's participant** (a customer contests a Pix they sent):

- `ContestPayment` takes a Pix sent to another bank and settled up to 80 days ago, with the situation (scam, account
  takeover, coercion, fraudulent access, other) and details. One contest per payment can be in progress.
- The wallet reports it in the DICT at once; if the DICT can't be reached the contest stays `OPENING` and the worker
  reports it. `CancelContest` withdraws it while the other bank has not analysed it.
- The other bank agrees: the wallet asks for the refund and the contest is `REFUND_REQUESTED`. It disagrees: `REJECTED`.
- The money comes back as a `pacs.004` `FR01`, credited like any return. When the refund is closed the contest is
  `REFUNDED` (with `refunded_cents` and the return's `RtrId`), or `REJECTED` with a reason for the user.
- With `track_funds` the wallet opens a **funds recovery** instead: the DICT follows the money from the payment through
  the accounts it went on to and opens a report on each transfer, against the bank that received it. The contest is
  `REPORTED` while they are analysed. On the event `FUNDS_RECOVERY_ANALYSED` the wallet asks for the refunds
  (`REFUND_REQUESTED`); on `FUNDS_RECOVERY_COMPLETED` it records how the refund of the payment itself ended, which is
  what comes back to the customer (the DICT asks for each later refund on behalf of the bank that made that transfer).
  If an event is missed, a funds recovery that has not moved for an hour is read again. A payment can have only one
  funds recovery, even a cancelled one: tracking it again ends `REJECTED`.

**As the payee's participant** (another bank reports a payment the wallet received):

- The worker acknowledges the report and blocks the money: what the report asks, or what is available when less. A
  block holds even on a blocked account and shows as reserved in `GetBalance`.
- An operator analyses it:

  ```sh
  go run ./cmd/med list                                         # id, transaction, situation, asked, blocked, details
  go run ./cmd/med agree <report-id> SCAMMER_ACCOUNT "detalhes"   # or APPLICATION_FRAUD, MULE_ACCOUNT, OTHER
  go run ./cmd/med disagree <report-id> "pagamento legítimo"      # gives the block back
  ```

- A report the other bank cancels gives the block back too.
- A report opened by another bank's funds recovery is handled the same way. The events `FUNDS_RECOVERY_INFORMATION_UPDATED`
  and `FUNDS_RECOVERY_CANCELLED` make the worker read its reports again: what the other bank changed (situation,
  details) shows in `cmd/med list`, and a cancellation gives the block back.
- A refund asked of the wallet is answered with a `pacs.004` (`FR01`, or `BE08` for an operational flaw) from the block
  and, if it asks for more, from what else is available. Once the return settles the refund is closed with its `RtrId`:
  `TOTALLY_ACCEPTED`, `PARTIALLY_ACCEPTED`, or `REJECTED` (`NO_BALANCE`) when there is nothing to return.

## Metrics

`wallet.payments.finished` (by direction, type, status, reason), `wallet.payments.amount`, `wallet.keys.out_of_sync`,
`wallet.med.blocked`, `wallet.med.refunds`, `wallet.med.contests`.

## Test accounts

| ID | Holder | Branch / account | Balance |
|----|--------|------------------|---------|
| `0a1b2c3d-0001-4000-8000-000000000001` | Ana Souza | `0001` / `00123456` | R$ 1.000,00 |
| `0a1b2c3d-0002-4000-8000-000000000002` | Bruno Lima | `0001` / `00234567` (savings) | R$ 500,00 |
| `0a1b2c3d-0003-4000-8000-000000000003` | Padaria Pão Quente Ltda | `0001` / `00345678` | R$ 0,00 |

Same people and keys as the wallet's entries in the DICT seed.

## Tests

```sh
go test ./...            # unit; PostgreSQL tests are skipped without WALLET_TEST_DATABASE_URL
make test-integration    # everything on PostgreSQL
make e2e                 # repo root: API + worker + mocks, over gRPC (stop make up first)
make coverage            # repo root: e2e and unit coverage, merged
```

`WALLET_TEST_DICT_URL` and `WALLET_TEST_SPI_URL` also run the clients against the mocks of `make setup`.
