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
internal/schedule      scheduled payments (Pix Agendado) and the occurrences other products schedule
internal/automatic     Pix Automático as the payer's and as the receiver's PSP (pain.009 to pain.014)
internal/pix           DICT and SPI clients, ISO 20022 messages, the location reader of dynamic QR codes
internal/cob           immediate charges (cob), charges with a due date (cobv) and their locations, as the receiver's PSP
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
| `AccountService` | `GetBalance`, `GetStatement`, `GetLimits`, `SetLimits` |
| `KeyService` | `RegisterKey`, `ListKeys`, `RemoveKey`, `ClaimKey`, `ListClaims`, `ConfirmClaim`, `CancelClaim`, `CompleteClaim` |
| `PaymentService` | `ResolveKey`, `ResolveQRCode`, `CreateStaticQRCode`, `CreatePayment`, `GetPayment`, `GetReceipt`, `ListPayments`, `ReturnPayment` |
| `ContactService` | `AddContact`, `ListContacts`, `RemoveContact` |
| `OpenFinanceService` | `CreateInitiation`, `SubmitInitiation`, `GetInitiation`, `ListInitiations` |
| `ContestService` | `ContestPayment`, `GetContest`, `ListContests`, `CancelContest` |
| `ScheduleService` | `SchedulePayment`, `ListScheduledPayments`, `GetScheduledPayment`, `CancelScheduledPayment` |
| `AutomaticService` | `ListAuthorizations`, `GetAuthorization`, `AcceptAuthorization`, `RejectAuthorization`, `CancelAuthorization` |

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
  and `tx_id`, so the receiver can reconcile them. A composite code (with a recurrence) is read as in
  [Pix Automático](#pix-automático). A static code with the
  facilitator (`fss`) is a Pix Saque, see [Pix Saque and Pix Troco](#pix-saque-and-pix-troco).
  Dynamic codes are read at their location, see [API Pix](#api-pix).
- **Returning.** `ReturnPayment` sends back all or part of a received payment (up to 90 days, up to what is left), with
  reason `MD06`, or `SL02` for a Pix Saque or Troco. A
  `pacs.004` from another bank credits the payer on `ACCC`.
- **Statement.** `GetStatement` is the money that moved; `ListPayments` is every payment with its status.
- **Keys.** `cmd/keys check` reconciles the wallet's keys with the DICT (CIDs, VSync per key type, the DICT's CID file
  where they differ) and lists `MISSING_IN_DICT`, `DATA_DIFFERS` and `ONLY_IN_DICT`; it exits with 1 if anything
  disagrees. The worker runs it every 6 hours into the gauge `wallet.keys.out_of_sync` (the DICT allows 40 CID files a
  day); the log carries only counts, since keys are personal data.

**Worker jobs**, every 5 s: resend what the SPI didn't take, finish interrupted book transfers, send reports, release
reservations no payment points to (after 10 min), and follow the MED.

## Key claims

`ClaimKey` asks for a key registered elsewhere (`PORTABILITY` of the customer's own key, or `OWNERSHIP` of a phone held
by another person) and `CompleteClaim` registers it once the other side let it go. For a claim on one of the wallet's
keys, the worker tells the DICT it was received and the customer answers with `ConfirmClaim` or `CancelClaim` (the DICT
does not let the holder cancel an ownership claim). After the resolution deadline the worker does the donor's default: it
confirms an ownership claim and cancels a portability. `ListClaims` reads the claims from the DICT.

## Payer limits

What an account sends is limited per transaction, per day and, to natural persons, at night; returns and refunds are
not. `SetLimits` (or `cmd/accounts send-limit <id> DAILY=<cents>`) lowers at once and raises after
`WALLET_LIMIT_INCREASE_DELAY`. Over a limit is `FAILED_PRECONDITION`. Rules and defaults: [docs/limits.md](docs/limits.md).

## Repeating a call

A client that did not get an answer can repeat any call that changes something; none makes a second effect.

| Call | A repeated call |
|------|-----------------|
| `CreatePayment` | same payment: one per resolution (`TestPayIdempotent`) |
| `ReturnPayment`, `SchedulePayment`, `ContestPayment`, `RegisterKey` | same result, by `request_id` (`TestReturnIdempotent`, `TestRegisterIdempotent`); other data is `ALREADY_EXISTS` |
| `RemoveKey`, `CancelScheduledPayment`, `CancelContest` | same result: already gone or cancelled |
| `ClaimKey` | same claim, found in the DICT when the wallet did not note it |
| `ConfirmClaim`, `CancelClaim`, `CompleteClaim` | same result (idempotent in the DICT) |
| `AcceptAuthorization`, `RejectAuthorization`, `CancelAuthorization`, `CancelCharge`, `AcceptRecurrenceOffer` | same result with the same data, the message to the receiver sent again; other data is `FAILED_PRECONDITION` |
| `SetLimits` | same limits; a waiting increase keeps its date |
| `CreateStaticQRCode` | stores nothing |

`go run ./cmd/reports balance-check` fails when an account is negative, money is held with no payment in progress or a
payment settled without a debit.

## Statement, receipts and export

`GetStatement` filters by period, direction and kind; a page token is only good with the same filters. `GetReceipt`
describes a payment, with CPFs shown as `***.123.456-**` (the payee of a transfer inside the wallet has a statement
entry but no receipt of its own). `go run ./cmd/reports statement <account> --from 2026-12-01 --to 2027-01-01` writes the
statement as CSV, in reais, with cells that a spreadsheet would run escaped.

## Payer risk

Resolving a key brings the DICT's anti-fraud counters: a payee with a fraud marker is refused, and other signs warn or ask
the payer to confirm ([rules and settings](docs/risk.md)).

## Audit trail and logs

Keys registered and removed, payments made, limits changed, contests opened and schedules created or cancelled are
written to `audit_log` in the same transaction as the change, with who acted: `go run ./cmd/reports audit <account>`.
Logs and spans are masked ([inventory](../docs/security/pii-inventory.md)).
Personal data is anonymized after the periods of the [retention policy](../docs/security/data-retention.md), by an
hourly job of the worker; `go run ./cmd/reports export-customer <customer>` writes a customer's own data as JSON.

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
| `GET /api/v2/cob/{txid}` | read it; `?revisao=N` reads it as revision N left it |
| `GET /api/v2/cob` | list charges: `inicio`, `fim`, `cpf` or `cnpj` (of the `devedor`), `locationPresente`, `status`, `paginacao` |
| `PATCH /api/v2/cob/{txid}` | revise an active charge not yet paid (`loc` included), or remove it (`status` `REMOVIDA_PELO_USUARIO_RECEBEDOR`) |
| `PUT /api/v2/cobv/{txid}`, `PATCH`, `GET` | a charge with a due date, see [Pix Cobrança](#pix-cobrança-cobv) |
| `GET /api/v2/cobv` | list charges with a due date, with the parameters of `GET /cob` |
| `POST /api/v2/loc`, `GET /api/v2/loc/{id}` | locations (`tipoCob` `cob` or `cobv`) |
| `GET /api/v2/loc` | list locations: `inicio`, `fim`, `txIdPresente`, `tipoCob`, `paginacao` |
| `DELETE /api/v2/loc/{id}/txid` | unbind the location from its charge |
| `GET /api/v2/pix`, `GET /api/v2/pix/{e2eid}` | Pix received; the list takes `inicio`, `fim`, `txid`, `txIdPresente`, `cpf` or `cnpj` (of the payer), `devolucaoPresente`, `paginacao` |
| `GET /qr/v2/cob/{token}` | the location: the charge's payload, signed |
| `GET /qr/v2/cobv/{token}` | the location of a cobv: its payload for the payment date `DPP`, signed |
| `GET /qr/v2/jwks` | the key that verifies the payload |

Every `/api/v2` route takes the account's ID in the `X-Account-Id` header: without it the
answer is `403` `AcessoNegado`. With `WALLET_SERVER_MTLS=on` the API Pix also requires a client certificate and the header only names the account the certificate must have access to and every route also requires a bearer token with the scope the OpenAPI gives it (see OAuth 2.0 below). The locations take no account and no token.

### OAuth 2.0 (with `WALLET_SERVER_MTLS=on`)

The API Pix follows the OpenAPI's `securitySchemes.OAuth2`: client credentials, `tokenUrl` `/oauth/token`. The client is the one the
certificate names (RFC 8705, `tls_client_auth`), so there is no client secret.

```sh
# a token for the charges only; without scope you get every scope of the API
curl --cert operator.pem --key operator.key --cacert root.pem \
  -d grant_type=client_credentials -d 'scope=cob.read cob.write' https://localhost:9091/oauth/token
# {"access_token":"...","token_type":"Bearer","expires_in":3600,"scope":"cob.read cob.write"}
curl --cert operator.pem --key operator.key --cacert root.pem -H "Authorization: Bearer $TOKEN" \
  -H 'X-Account-Id: 0a1b2c3d-0001-4000-8000-000000000001' https://localhost:9091/api/v2/cob/$TXID
```

- A token lasts one hour and works only over the certificate it was issued to (the `x5t#S256` of RFC 8705): it is useless to anyone without the key.
- No token, an expired one, an unknown one or one over another certificate is `401` (`WWW-Authenticate: Bearer error="invalid_token"`); a token without the scope of the route is `403` (`error="insufficient_scope"`).
- Errors of the token endpoint are RFC 6749's: `invalid_scope`, `unsupported_grant_type`, `invalid_request` (400) and `invalid_client` (401).
- Tokens live in the wallet's memory: a restart drops them and the clients ask again.
- The scopes are the ones of the spec (`cob.*`, `cobv.*`, `pix.*`, `payloadlocation.*`, `rec.*`, `solicrec.*`, `cobr.*`, and the webhook and lot ones the wallet does not serve yet). A unit test checks every route against the OpenAPI.
- `WALLET_SERVER_MTLS=off` (the default) has no tokens; `X-Account-Id` is the only identity, as before.

A charge's location is `{WALLET_PUBLIC_HOST}/qr/v2/cob/{token}`, without the protocol, as the BR Code carries it. Payers
read it over `WALLET_QR_LOCATION_SCHEME`. The payload is a compact JWS (RFC 7515) signed with RS256. Its header has `kid`
and `jku` (`{WALLET_QR_LOCATION_SCHEME}://{WALLET_PUBLIC_HOST}/qr/v2/jwks`) and no `x5t`. With `WALLET_PKI_MODE=on` the header also carries the signer's
certificate chain (`x5c`), checked against the trusted roots. The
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

Lists take `inicio` and `fim` (RFC 3339, `fim` excluded) and `paginacao.paginaAtual` (from 0) and
`paginacao.itensPorPagina` (1 to 1000, default 100), and answer oldest first with `parametros.paginacao` filled. Charges are
listed by `calendario.criacao`, locations by `criacao`, Pix by `horario`.

Every PUT, POST and PATCH of a charge keeps its revision in `charge_revisions`; charges made before that table have only
the revision they were at. A past revision is read as it was stored, without `pix`. `DELETE /api/v2/loc/{id}/txid` leaves
the charge without `loc`, `location` and `pixCopiaECola`, and the location free for another charge; payers who read it get
`404`. A `PATCH` with `loc.id` binds the charge to a free location of the account and counts a revision.

The `chave` of a Pix received is the key the payer sent it to (`payments.received_key`), absent when the payment was typed
by account number. `devolucaoPresente` counts every return asked for, whatever became of it.

Simplifications against the real API:

- No `lotecobv`, webhooks or devolução (`PUT /pix/{e2eid}/devolucao/{id}`); no `devolucoes` in the Pix object; and
  `componentesValor` only for a Pix Saque or Troco. The Pix Automático routes (`/rec`, `/solicrec`, `/cobr`) are in
  [Pix Automático as the receiver's PSP](#pix-automático-as-the-receivers-psp).
- `GET /cob` filters `status` as stored, with `CONCLUIDA` for a paid charge: a charge found `REMOVIDA_PELO_PSP` while it
  is listed appears under `status=ATIVA`, with its new status.
- With PKI off, plain HTTP locally (the default of `WALLET_QR_LOCATION_SCHEME`); with `WALLET_PKI_MODE=on` the locations are HTTPS. With `https` the location client also refuses to connect to a loopback, private, link-local, CGNAT or unspecified address; with `http` it reaches the mocks on the same machine.
- `X-Account-Id` names the account on the API Pix and, with `WALLET_SERVER_MTLS=on`, a client certificate proves who asks and a bearer token (OAuth 2.0 client credentials, bound to that certificate) carries the scopes.
- Customers and access (phase 27): the gRPC metadata `x-customer-id` says which customer a call acts as, and the module `customer` allows or refuses it by role (owner, delegate with a ceiling, read only). It proves nothing with mTLS off; with `WALLET_SERVER_MTLS=on` the actor is the client certificate's principal and the metadata is ignored. A call without an actor still works unless `WALLET_REQUIRE_ACTOR=true` (mTLS off). The eight RPCs that take no account (`CreatePayment`, `GetPayment`, `ReturnPayment`, `GetScheduledPayment`, `CancelScheduledPayment`, `ContestPayment`, `GetContest`, `CancelContest`) are checked through the account that owns the object.

| Variable | Default | |
|----------|---------|-|
| `WALLET_HTTP_ADDR` | `:9091` | where the API Pix and the locations listen (with mTLS on, only the API Pix, over TLS) |
| `WALLET_SERVER_MTLS` | `off` | `on` makes the gRPC API and the API Pix require a client certificate (purpose `cli`) of the simulated PKI and take the actor from it; needs the four settings below |
| `WALLET_SERVER_CERT`, `WALLET_SERVER_KEY` | empty | the server certificate chain (a `qrc` certificate for the host the clients name, such as `wallet-h`) and its key; `make pki-wallet` issues them |
| `WALLET_TLS_ROOTS` | empty | the root that signs the client certificates (and, for the DICT and SPI, their server certificates) |
| `WALLET_PIA_CERT`, `WALLET_PIA_KEY` | empty | the wallet's `CERTPIA`: with `WALLET_PKI_MODE=on` every SPI message it sends is signed with it (required in that mode) |
| `WALLET_PKI_ENV` | `t` | the environment letter the client certificates must carry (`t` test, `p` production) |
| `WALLET_QR_ADDR` | empty | with mTLS on, where the public QR locations listen in plain HTTP (payers have no certificate); required then, and `WALLET_PUBLIC_HOST` points at it |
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
- `UNAVAILABLE`: the location cannot be reached.

### Pix Cobrança (cobv)

A charge with a due date (Manual de Padrões para Iniciação do Pix 2.10.0, Anexo III; `CobVSolicitada` of the API Pix) has
`calendario.dataDeVencimento`, `calendario.validadeAposVencimento` (calendar days it can still be paid after it, default
30), a `devedor` with `nome` and a `cpf` or `cnpj` (required; `email`, `logradouro`, `cidade`, `uf`, `cep` optional), and
`valor.original` with optional `multa` (modalidade 1 fixed, 2 percent), `juros` (1 to 8: amount or percent a day, month
or year, in calendar or business days), `abatimento` (1, 2) and `desconto` (1, 2 up to fixed dates, `descontoDataFixa`
with up to 3; 3 to 6 per day paid early). It shares the txid with the immediate charges of the holder, is listed and read
only under `/cobv`, and takes only `cobv` locations: `{WALLET_PUBLIC_HOST}/qr/v2/cobv/{token}`. `PATCH` replaces each
term it brings (`multa`, `juros`...) and keeps the others.

```sh
curl -s -X PUT localhost:9091/api/v2/cobv/a1b2c3d4e5f6a7b8c9d0e1f2a4 \
  -H 'X-Account-Id: 0a1b2c3d-0001-4000-8000-000000000001' \
  -H 'Content-Type: application/json' \
  -d '{"calendario": {"dataDeVencimento": "2026-12-20", "validadeAposVencimento": 10},
       "devedor": {"cpf": "12345678909", "nome": "Carlos Mendes"},
       "valor": {"original": "100.00", "multa": {"modalidade": 2, "valorPerc": "2.00"},
                 "juros": {"modalidade": 2, "valorPerc": "0.03"}},
       "chave": "52998224725"}'
```

The location answers `GET ...?DPP=YYYY-MM-DD&codMun=NNNNNNN` with the payload (`CobVPayload`) computed for that payment
date: `valor.final = original - abatimento - desconto + juros + multa`, every component truncated to the cent and those
that are zero left out, `recebedor` with the holder's name, CPF or CNPJ and the wallet's city. Without `DPP` it is the due
date while it has not passed, and today after. A `DPP` that is not a date, is before today or after the last day the
charge can be paid, or a `codMun` that is not 7 digits starting with a state, is `400` `CobPayloadOperacaoInvalida`.

The calculation:

- **Business days are Monday to Friday, less the national bank holidays** (feriados nacionais bancários: 1/1, 21/4, 1/5,
  7/9, 12/10, 2/11, 15/11, 20/11 from 2024, 25/12, and Carnival Monday and Tuesday, Good Friday and Corpus Christi, computed
  from Easter). State and municipal holidays are not counted: the wallet keeps no calendar of them, so `codMun` only has
  its format checked. A due date, a validity end and a discount date on a weekend or holiday move to the next business day.
- **The last day** is the due date moved to a business day, plus `validadeAposVencimento`, moved again (the examples of
  the API Pix).
- **Late** means after the due date moved to a business day: `multa` once, `juros` per calendar day (modalidades 1 to
  4) or business day (5 to 8) since. Interest is simple: the factor `rate x days / n` (n = 1, 30, 360 or 1, 21, 252) is
  truncated to 6 decimals, then applied to `original - abatimento`. Percentages of `multa` and `desconto` apply to the
  same base.
- **Discounts** 1 and 2 take the first `descontoDataFixa` the payment date is on or before; 3 to 6 count the days paid
  early, calendar days to the due date as written, business days to the one moved. A discount never takes `final` under
  0.01.

On receiving a pacs.008 `QRDN` of a cobv, the wallet refuses it with `BE17` after the last day (in Brasília), `DUPL` when
paid already, and `INDT` when the amount is not `valor.final` of the day of receipt. A settled payment concludes it, as
with `cob`.

Paying one (`ResolveQRCode` of a `/cobv/` location) reads it for today in Brasília (`DPP`) and `codMun`
`WALLET_PAYER_MUNICIPALITY`, checks the signature, and refuses a charge past its last day (`FAILED_PRECONDITION`,
`CHARGE_EXPIRED`; also when the location answers `400`). The response carries `due_date` and `due_amount` (original,
rebate, discount, interest, fine, final) to show; `amount_cents` is `valor.final`, which the payment must have.

| Variable | Default | |
|----------|---------|-|
| `WALLET_PAYER_MUNICIPALITY` | `3550308` (São Paulo) | the IBGE code the wallet tells a receiver its payers are in (`codMun`); the wallet keeps no addresses |
| `WALLET_COBV_ALLOW_PAST_DUE` | `false` | for tests only: a cobv may be made with a due date already gone, which the API Pix refuses, to see the fine and the interest (`make e2e` does so) |

### Pix Saque and Pix Troco

Cash handed to the payer by an agent (a store, `AGTEC`; another company or a banking correspondent, `AGTOT`; or the
facilitator itself, `AGPSS`) of a withdrawal service facilitator, paid by a QR code: a static one (saque only, below) or
a dynamic one whose immediate charge has `valor.retirada` (Manual de Padrões para Iniciação do Pix 2.10.0, sections 2.6.1,
2.7.1.1 and 3.2.2). In the charge:

- **Saque**: `valor.original` `0.00` and the cash in `retirada.saque`.
- **Troco**: the purchase in `valor.original`, above zero, and the cash in `retirada.troco` (agent `AGTEC` or `AGTOT`).
- Never both. `valor.modalidadeAlteracao` is 0; the cash may be left to the payer with `retirada.(saque|troco).modalidadeAlteracao`
  1 (its `valor` then a suggestion, or `0.00`). `modalidadeAgente` and `prestadorDoServicoDeSaque` (an ISPB) are required.

**As the payer's PSP.** `ResolveQRCode` returns `withdrawal` (kind `SAQUE` or `TROCO`, `cash_cents`, `purchase_cents`,
`cash_editable`, `agent_mode`, `facilitator`); `amount_cents` is purchase plus cash, or, when the payer chooses the cash,
the suggestion with `amount_editable`. `CreatePayment` takes the total: the cash is what it leaves above the purchase, and
must be above zero. The `pacs.008` goes with `Purp` `OTHR` (saque) or `GSCB` (troco), and in `RmtInf/Strd` the agent's
modality (`AGPSS` written `AGFSS`, as the catalog asks), the facilitator in `Issr`, and the amounts by reason: `VLDN` the
cash, `VLCP` the purchase (troco only), adding up to `IntrBkSttlmAmt`. The cash is limited per transaction, by day and
from 20:00 to 06:00 in Brasília; above the limit both calls are `INVALID_ARGUMENT`. The payment keeps its `withdrawal`
(`payments.withdrawal`), sent or received.

**As the agent's PSP.** A customer of the wallet makes the charge in the API Pix (`PUT /cob/{txid}` with
`valor.retirada`); the facilitator must be the wallet (`WALLET_ISPB`), which pays the agent back. A `PATCH` may replace
`valor.retirada`. On receipt the wallet refuses with `INDT` a payment whose purpose, agent, facilitator, purchase or cash
differs from the charge (or a plain payment of it, or a saque or troco of a plain charge). `GET /pix` shows the received
ones' `componentesValor` (`original` the purchase, and `saque` or `troco`).

**Static code (saque only).** The facilitator's ISPB in the field `fss` (ID 03 of the Pix template) makes a static code a
Pix Saque; there is no static troco. The code's amount is the cash, typed by the payer when absent. `ResolveQRCode`
returns the same `withdrawal`, and the `pacs.008` goes as `QRES`, `Purp` `OTHR`, agent `AGTEC` (the manual sends other
modalities to dynamic codes), the `fss` in `Issr` and the cash in `VLDN`. `CreateStaticQRCode` with `withdrawal` makes
the code of a customer who is an agent of the wallet (`fss` = `WALLET_ISPB`). As nothing is stored, on receipt the wallet
can only refuse with `INDT` a `QRES` payment with cash that is not a saque, by `AGTEC`, with the wallet as the
facilitator; the amount is not checked.

**Returns (`SL02`).** The catalog gives `SL02` to a return the receiving user asks for over an error in a Pix Saque or
Troco, or a disagreement about it. `ReturnPayment` of a received saque or troco uses it (whole or in part, same rules as
any return); the MED still uses `BE08` and `FR01`. A `pacs.004` `SL02` for a payment the wallet made that was neither is
refused with `SL02`. A saque or troco paid by book transfer cannot be returned, as no book transfer can.

Not done: the operational cost reimbursement between the facilitator and the payer's PSP, outside the SPI.

| Variable | Default | |
|----------|---------|-|
| `WALLET_WITHDRAWAL_DAY_LIMIT_CENTS` | `50000` | the most cash of a Pix Saque or Troco from 06:00 to 20:00 in Brasília (R$ 500, the regulation's ceiling) |
| `WALLET_WITHDRAWAL_NIGHT_LIMIT_CENTS` | `10000` | from 20:00 to 06:00 (R$ 100) |

## Devolutions, webhooks and recurrences by QR code

- `PUT /api/v2/pix/{e2eid}/devolucao/{id}` returns money of a received Pix (`natureza` `ORIGINAL` or `RETIRADA`), with
  `GET` for its status; devolutions show in `/pix`.
- `PUT /api/v2/webhook/{chave}` registers where to be told of the Pix with a txid received by a key, and of their
  devolutions: the worker posts to `{webhookUrl}/pix`, retrying 8 times with a doubling wait from 10 s. Only `https` to a
  public address unless `WALLET_WEBHOOK_ALLOW_HTTP` or `WALLET_WEBHOOK_ALLOW_PRIVATE` is `true`; with
  `WALLET_PKI_MODE=on` the call presents the wallet's channel certificate.
- `POST /api/v2/locrec` makes a location; a recurrence with it (`loc` in `POST` or `PATCH /rec`) carries `dadosQR`, the
  composite code of journey 2, and `GET /rec/{idRec}?txid=` that of journey 3 (a charge) or 4 (a charge with a due date).
  The wallet does not take on the payer's side a composite code of its own customers.

## Pix Agendado

`SchedulePayment` schedules payments from an account to a Pix key: once, or weekly or monthly, with a number of payments
(up to 60) or an end date. Dates are civil dates (`YYYY-MM-DD`) in Brasília (`America/Sao_Paulo`), tomorrow at the
earliest; a monthly payment on a day the month lacks falls on its last day (31 January, 28 February, 31 March). Nothing
is reserved when scheduling.

- **The key is resolved on the day**, not when scheduling, as the banks do: the payment goes to whoever holds the key
  that day, through the same path as `CreatePayment` (resolve, then pay the resolution).
- **The worker** looks every `WALLET_SCHEDULE_EVERY` and executes the occurrences whose date is today or past, from
  `WALLET_SCHEDULE_RUN_AT`. One left behind (the worker was down) is executed at the next look.
- **One occurrence, one payment**, even with several workers: a run claims the occurrence for 2 minutes and records the
  resolution before paying; one resolution makes at most one payment, so a run cut short is finished by the next with
  the same payment.
- **Failures are final.** No balance (`INSUFFICIENT_FUNDS`), a key that no longer exists (`KEY_NOT_FOUND`), a blocked
  account (`ACCOUNT_NOT_ACTIVE`) or a key of the payer (`INVALID`) end the occurrence `FAILED`; it is not tried again
  the next day, and the next occurrences of the series go on. An unexpected error (the DICT unavailable) is retried a
  minute later, up to 20 tries, then `FAILED` with `ERROR`.
- **`EXECUTED` means the payment was made**: its outcome (settled, or rejected by the other bank) is the payment's, read
  with `GetPayment` and the occurrence's `payment_id`.
- **Cancelling.** `CancelScheduledPayment` cancels one occurrence, or every occurrence still scheduled. An occurrence
  whose execution has started (the key was resolved) can no longer be cancelled.

| Variable | Default | |
|----------|---------|-|
| `WALLET_SCHEDULE_EVERY` | `1m` | how often the worker looks for due payments |
| `WALLET_SCHEDULE_RUN_AT` | `06:00` | from what time of day (Brasília) the payments of the day are executed |
| `WALLET_SCHEDULE_ALLOW_TODAY` | `false` | for tests only: today's date is taken, and with `RUN_AT` `00:00` the worker executes it at its next look (`make e2e` does so) |

Other products schedule through the same module (`schedule.CreateSeries`, `AddOccurrence`): a series of their own kind
whose occurrences they add, executed by the `schedule.Executor` they register in the worker.

## Pix Automático

The wallet is the **payer's PSP** of the Pix Automático (Manual de Fluxos, section 5; catalog `spi.5.13.2`): a company's
PSP asks one of the wallet's customers to authorize a recurrence of charges, then sends each charge, and the wallet pays
it on its date. The other way round, see [Pix Automático as the receiver's PSP](#pix-automático-as-the-receivers-psp).
The request comes by message (Jornada 1) or from a QR code the customer reads (Jornadas 2 to 4).

- **The request** (`pain.009`) is checked against the account (`AC01` unknown, `AC04` closed, `AC06` blocked, `SA01`
  salary account, `AP02` another CPF/CNPJ, `AM05` a recurrence already requested) and stored `PENDING`; the wallet
  acknowledges it at once (`pain.012` `PDNG`). It expires at the `EXPR` the receiver set (`EXPIRED`).
- **The customer decides** with `AcceptAuthorization`, optionally with a maximum per charge (only when the amount varies,
  and at least the receiver's minimum), or `RejectAuthorization` (`AP14`, or `AP13` when the customer does not know the
  receiver). Accepting sends the confirmation (`pain.012` `CFDB` with `AUT1` and the municipality,
  `WALLET_PAYER_MUNICIPALITY`) and opens the scheduled series (kind `AUTOMATIC`) its charges go into; the receiver's
  confirmation of it is shown as `confirmed_at`. A refusal by the receiver (`AP07`) ends it `REJECTED`.
- **Each charge** (`pain.013`) is checked against the authorization and answered with a `pain.014`: scheduled (`ACSP`)
  for its date, or refused with `MIDI` (unknown), `MSUC` (not active), `DENC`/`CRNC` (another payer or receiver),
  `AC05`/`AC06` (account closed or blocked), `AM09` (not the fixed amount), `AM02` (over the customer's maximum),
  `DTED` (outside the recurrence's dates), `FCD1`/`FCD2` (more than 10, or less than 2, days ahead). A new try after the
  due date (`NTAG`) needs a recurrence that allows it (`IRNT`), a charge sent before (`NITX`) not paid (`NIPA`) nor still
  scheduled (`NIEC`), within 7 days of its due date (`DTNT`) and at most 3 of them (`QUNT`). The same `pain.013` again gets
  the same answer.
- **On the date** the worker pays it like a scheduled payment: a `pacs.008` with `NORM`, `PAGAGD`, initiation `AUTO`, the
  `EndToEndId` and `txid` of the charge and its message, to the account it names (a book transfer when the receiver is a
  customer of the wallet). With the balance short it tries again `WALLET_AUTOMATIC_RETRIES` times,
  `WALLET_AUTOMATIC_RETRY_EVERY` apart, while the date lasts; then the charge ends `FAILED` (`INSUFFICIENT_FUNDS`), and
  a day gone by is `PAST_DUE`: a new try is the receiver's to send. The charge reads `PAID` once its payment settles.
- **Cancelling.** `CancelAuthorization` sends a `pain.011` (`SLDB`) and drops the charges not yet paid; one already sent
  to the SPI is followed to its end. The receiver may cancel too (`pain.011`): the wallet does the same and answers
  `CCLD` (`MD01` when it has no such authorization, `AP09` for an unknown request). The receiver's PSP is also told of
  each charge dropped with its authorization (`camt.055` `CCLD`).
- **Cancelling one charge** (`camt.055`, answered with a `camt.029`), keeping the authorization:
  - `CancelCharge`, by the customer, up to the day before the due date and never a new try after it (`NTAG`): the
    payment is cancelled at once and the receiver's PSP informed (`SLBD`).
  - The receiver's PSP asks (`SLCR`...): taken up to 22:00 (Brasília) of the day before the due date (`FBRD` after
    that). Otherwise refused with `FF08` (unknown charge), `CRNC` (another receiver's PSP), `CH16` (another `txid`) or
    `PRJL` (paid or already sent). The same `camt.055` again gets the same answer.
  - A charge the customer cancelled takes no new try or resend: `NTAG` and `RIFL` are refused with `NITX` (the catalog has
    no code of its own for it).

**By QR code** (Manual de Padrões para Iniciação do Pix 2.10.0, section 2.8). A composite code carries the location of
a recurrence, alone or with a payment. `ResolveQRCode` reads the location (a JWS, checked like that of a charge; on the
same host as the charge's) and returns the terms as `recurrence`, an offer open for 30 minutes, which
`AcceptRecurrenceOffer` takes (optionally with a maximum per charge). There is no `pain.009`: the wallet sends the
`pain.012` `CFDB` with `AUT2`, `AUT3` or `AUT4`, and the receiver confirms it (`confirmed_at`) or refuses it.

| Journey | The code carries | Accepting |
|---------|------------------|-----------|
| 2 | the recurrence only | authorizes; no `resolution_id` |
| 3 | also an immediate charge | pays the charge (`amount_cents`, `message` as in `CreatePayment`); once it settles, the worker authorizes. A payment that fails authorizes nothing |
| 4 | also a due-date charge or a static key | only after the customer paid with `CreatePayment` (before, `FAILED_PRECONDITION`) |

A recurrence that cannot be read or is no longer open fails the whole reading in journeys 2 and 3; in journey 4 the
payment is offered without it. A recurrence of a receiver who is a customer of the wallet is not supported, and a
journey 4 payment cannot be scheduled with the offer.

| Variable | Default | |
|----------|---------|-|
| `WALLET_AUTOMATIC_RETRIES` | `3` | tries of a charge on its date while the balance is short |
| `WALLET_AUTOMATIC_RETRY_EVERY` | `2h` | how far apart |
| `WALLET_SCHEDULE_ALLOW_TODAY` | `false` | for tests only: also takes charges due today or tomorrow (`FCD2` asks for two days) |

Not built: a resend on the due date after a settlement
error (`RIFL` is checked but the wallet sends no `camt.055` `FAIL` first), one charge per cycle (a second charge of the same cycle
is taken), business days (the dates are taken as sent) and notifying the customer.

### Pix Automático as the receiver's PSP

A company that is a customer of the wallet (the holder must have a CNPJ) charges a payer of another PSP through the API
Pix (2.10.0), Jornada 1:

- `POST /api/v2/rec` creates the recurrence (`CRIADA`): `vinculo` (`contrato`, `devedor`, `objeto`), `calendario`
  (`dataInicial`, `dataFinal`, `periodicidade`), `valor` (`valorRec`, or `valorMinimoRecebedor` when it varies) and
  `politicaRetentativa`. `GET /rec/{idRec}`, `GET /rec` (`inicio`, `fim`, `cpf`/`cnpj`, `status`, `convenio`, paging) and
  `PATCH /rec/{idRec}` with `{"status":"CANCELADA"}` (a `pain.011` `SLCR` to the payer's PSP, or `ERSL` while a request
  is open) complete it. `loc`, `ativacao` and `?txid` (QR journeys) are refused.
- `POST /api/v2/solicrec` sends the request to the payer (`pain.009`): `idRec`, `calendario.dataExpiracaoSolicitacao`
  and `destinatario` (`conta`, `agencia`, `cpf`/`cnpj`, `ispbParticipante`). It goes `ENVIADA`, `RECEBIDA` when the payer's
  PSP acknowledges it (`PDNG`), then `ACEITA` or `REJEITADA`; `EXPIRADA` once its date goes by. `GET /solicrec/{id}`.
- When the payer confirms (`pain.012` `CFDB`), the wallet confirms back (`pain.012` `CFDB` referring to it) and the
  recurrence is `APROVADA`. A confirmation without an open request is refused `AP07`. A refusal (`AP13`, `AP14`, `AP15`)
  makes it `REJEITADA`. The payer's PSP may cancel it (`pain.011`): the wallet answers `CCLD` (`MD01` when it cannot).
- `PUT /api/v2/cobr/{txid}` (or `POST /cobr`) charges an approved recurrence (`pain.013`): `idRec`,
  `calendario.dataDeVencimento`, `valor.original` (the fixed amount, if any), `ajusteDiaUtil` and `recebedor` (the
  holder's account). The date must be 2 to 10 days ahead (`WALLET_SCHEDULE_ALLOW_TODAY` takes today too) and within the
  recurrence; one charge per cycle. `ATIVA` when the payer's PSP schedules it (`pain.014` `ACSP`), `REJEITADA` with its
  code otherwise, `CONCLUIDA` once its `pacs.008` settles. `GET /cobr/{txid}` and `GET /cobr` list it with its
  `tentativas`.
- `PATCH /api/v2/cobr/{txid}` with `{"status":"CANCELADA"}` asks the payer's PSP to cancel a charge not yet paid
  (`camt.055` `SLCR`), up to 22:00 (Brasília) of the day before its date (`400` after that). The answer is the charge as it
  is: it goes `CANCELADA` only when the payer's PSP accepts (`camt.029`); a rejection leaves it. A charge the payer's PSP
  cancels (`camt.055`) goes `CANCELADA` too.
- A `pacs.008` `AUTO` is checked against the charge before the account: `UPAY` (no try with that `EndToEndId`, the
  recurrence not approved, the charge refused or cancelled) or `INDT` (`txid`, amount or payer differ).

The payer must be at another PSP: the SPI does not route Pix Automático messages from a participant to itself, so a
`destinatario` at the wallet is refused (`SolicRecOperacaoInvalida`). Not built: generating the composite QR
code (`/locrec`), so the QR journeys 2 to 4 work only on the payer's side, with a receiver at another PSP; retries
(`PERMITE_3R_7D` is kept but no new try is sent), resending a `pain.013`, `EXPIRADA` of a
recurrence, and webhooks.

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

## Notifications (phase 17)

With `WALLET_NOTIFICATION_URL` set, the worker tells the [notification mock](../mock/notification/README.md) of the
users' Pix, contests and blocked money. Empty sends nothing, and the outbox still fills.

## Open Finance payment initiation (phase 16)

With `WALLET_OPENFINANCE_URL` set (the base of the holder's Payments API, up to `/open-banking/payments/v4`), a customer
pays a Pix key from an account held at another institution, and the wallet is the initiator (PISP). The holder here is
the [Open Finance mock](../mock/openfinance/README.md), which also lists how the security profile is simplified.

1. `CreateInitiation`: the wallet resolves the key (its own accounts, the customer's included, or the DICT) and asks the
   holder for a consent.
2. The customer authorises it at the holder (the mock's control API).
3. `SubmitInitiation`, confirming the amount: the wallet asks for the payment, with the `endToEndId` it used in the DICT.
4. `GetInitiation` reads the status at the holder, until `ACSC` or `RJCT`. Nothing polls in the background.

The wallet's ledger, limits and risk checks take no part: the money is the holder's. Repeating a call with the same
`request_id` sends the holder the same request and idempotency key, which finishes an answer that was lost. Only
accounts held with a CPF can initiate, only single immediate payments to a DICT key, and there is no cancelling.
`WALLET_OPENFINANCE_TOKEN` and `WALLET_OPENFINANCE_CNPJ` are the initiator's identity.

## Dynamic QR codes with `WALLET_PKI_MODE=on` (phase 32.10)

Locations are read and served over HTTPS only. As a payer, the wallet requires the site's certificate to be of the
simulated chain, without a wildcard and listed in the STA's `certqrc-h.zip` (`certqrc.zip` with `WALLET_STA_ENV=p`,
read again every `WALLET_SITES_REFRESH`, 24h), and the JWS to carry an `x5c` of that chain whose key is the one at the
`jku`. As a receiver it needs `WALLET_QR_ADDR`, its site certificate (`WALLET_QR_CERT`, `WALLET_QR_KEY`) and the pair
that signs the payloads (`WALLET_QR_SIGN_CERT`, a chain file, and `WALLET_QR_SIGN_KEY`).

`WALLET_QR_HOSTS` (`spi-h=127.0.0.1,...`) is for development only: it says where a host name is, and lets that host
be on a local address.
