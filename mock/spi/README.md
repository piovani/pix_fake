# SPI mock

The Bacen **SPI**, which settles Pix between participants: the ICOM interface (Interfaces manual 1.12) and the ISO 20022
messages of catalog package `spi.5.13.2`. Go, `net/http`, PostgreSQL. Exercised with the DICT mock by the closing tests
in [`e2e/`](../../e2e) (`make e2e` at the repo root).

## Running

```sh
make run               # Postgres on :5433 + the mock on :8081
make seed              # test accounts (idempotent)
make test              # unit and HTTP, no database
make test-integration  # everything, on Postgres
```

| Variable | Default | |
|----------|---------|-|
| `SPI_ADDR` | `:8081` | |
| `SPI_DATABASE_URL` | | |
| `SPI_POLL_WAIT` | `5s` | long-poll wait |
| `SPI_TIMEOUT` | `40s` | how long a payment waits for the receiver; shorten it to test `AB03` |
| `SPI_RETENTION` | `168h` | read messages are deleted after this; unread ones stay |
| `SPI_CONTROL` | on | `off` removes `/mock` |
| `SPI_DICT_URL` | | the DICT mock told of every settled payment and asked for the key of every charge (`http://localhost:8080`); empty does neither |
| `SPI_PUBLIC_URL` | `http://localhost:8081` | where payers reach the simulated banks' QR code locations |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | | telemetry; empty sends nothing |

Metrics of its own: `spi.payments.finalized`, `spi.orders.refused`, `spi.dict.notifications`.

## Messages

| Message | Status |
|---------|--------|
| `pacs.008` credit transfer | `IPAY`, `MANU` and `DICT`, `HIGH` priority |
| `pacs.002` status | `ACSP`, `ACSC`, `ACCC`, `RJCT` |
| `pacs.004` return | `MD06`, and `BE08`/`FR01` of the MED; partial returns |
| `trck.002` report / `camt.025` receipt | yes |
| `admi.002` error notification | invalid XML, unsupported message, bad identifier |
| `pibr.*`, `camt.0xx` queries, `reda.*`, cancellation, Pix Automático | not built (`admi.002`) |

Pix Saque/Troco (`SL02`), Split Payment, scheduled payments, QR/NFC initiation and `PAGFRD` get `CH16`. Rules per
field: [`docs/catalog/data-contract.md`](docs/catalog/data-contract.md).

## Endpoints

| Endpoint | |
|----------|-|
| `POST /api/v1/in/{ispb}/msgs` | one message, or up to 10 as `multipart/mixed`; gzip ok. `201` + `PI-ResourceId` |
| `GET /api/v1/out/{ispb}/stream/start` | opens a stream; `multipart/mixed` gives up to 10 per answer |
| `GET /api/v1/out/{ispb}/stream/{token}` | `200` with messages, or `204` after the long poll; `PI-Pull-Next` has the next path |
| `DELETE /api/v1/out/{ispb}/stream/{token}` | marks what was read (`410` for a bad or stale token) |
| `GET /api/v1/in/catalog`, `/out/catalog` | message versions |

An unknown `{ispb}` is `403`. What isn't closed with `DELETE` comes again with the same `ResourceId`; closing twice is
fine. Errors are `problem+xml`.

## Payment cycle

```mermaid
sequenceDiagram
    participant P as Payer's participant
    participant S as SPI mock
    participant R as Receiving participant
    P->>S: pacs.008
    S->>R: pacs.008
    R->>S: pacs.002 ACSP or RJCT
    S->>P: pacs.002 ACSC or RJCT
    S->>R: pacs.002 ACCC
```

- **Simulated banks.** Banco Alfa and Banco Beta answer inside the payer's `POST` ([accounts](#seed-data)). The wallet
  is real and answers through its stream; no answer within `SPI_TIMEOUT` is `AB03`.
- **The SPI rejects** `AM01` zero amount, `AM18` wrong `NbOfTxs`, `FF08` an `EndToEndId` date off by more than 12 h,
  `AG12` same participant on both sides, `RC10` unknown receiver, `AGNT` sender is not the payer's participant, `AG03`
  salary account, `CH16` anything else unsupported.
- **Idempotent** by `EndToEndId` for 24 h: a repeat gets the existing outcome and isn't forwarded again.
- **Returns (`pacs.004`)** go through the same cycle the other way; the `pacs.002` carries the `RtrId` as
  `OrgnlInstrId`. The SPI rejects `DT05` (over 90 days), `AG13` (return of a return) and `CH16` (original missing, not
  settled, or not received by the sender); the receiver can reject `AM09` (returns above the original). The MED
  reasons follow the same rules.
- **Reports (`trck.002`)** record transactions settled outside the SPI (book transfers), one `camt.025` per transaction:
  `ACPT`, or `RJCT` with `FF08` (over 30 days or in the future), `AM01`, `RC09`/`RC10`, `AG01` (`BOK2`), `AM18`, `DT02`,
  `ED05`. Reporting twice is accepted.
- A message the SPI can't process gets an `admi.002` naming its `PI-ResourceId`.

## The DICT learns what settles

With `SPI_DICT_URL` set, every `pacs.008` that settles is sent to the DICT mock's `POST /mock/transactions`
(participants, tax ids, the key paid, amount, settlement time), so the MED can take a report or refund on it.

- The settled payments not sent yet are an outbox in the `payments` table: settling and queueing are the same update.
- A worker sends them every second, oldest first, waiting longer while the DICT is down (up to a minute). One the DICT
  refuses as invalid is logged and dropped.
- Payments settled more than 90 days ago, returns and `trck.002` reports are not sent.

## Dynamic QR codes of the simulated banks

Not part of the SPI: in the real world each bank serves its own charges. Here the simulated banks do it on the SPI
mock's port, so a wallet can pay a dynamic QR code (Manual de Padrões para Iniciação do Pix 2.10.0, section 2.7).

- `POST /mock/charges` makes an immediate charge (`cob` of the API Pix 2.10.0) for an account of the seed:
  `{"participant":"99000002","account":"00456789","key":"+5521999990003","amount":"12.00"}`, optionally `tx_id` (26 to 35
  letters and digits; made up when left out), `editable` (the payer may change the amount; then `amount` may be left
  out), `expiration` (seconds, default 86400) and `payer_request`. The answer has the `tx_id`, the `location` and the
  `payload`: the BR Code to draw or paste.
- With `due_date` (`YYYY-MM-DD`) it makes a charge with a due date (`cobv`, Anexo III of the manual) instead:
  `debtor_name` and `debtor_tax_id` (CPF or CNPJ) are required, `validity_after_due` (calendar days, default 30) and the
  terms `multa`, `juros`, `abatimento` and `desconto`, written as the API Pix's `CobVValor`
  (`"multa":{"modalidade":2,"valorPerc":"2.00"}`), are optional; `editable` and `expiration` do not apply. Any due date
  is taken, past ones included, so a late payment can be tried. The answer adds `due_date`, `terms` and `final_today`
  (`valor.final` if paid today). The calculation is the wallet's (see the wallet's README, Pix Cobrança): business days
  Monday to Friday, no holidays.
- With `SPI_DICT_URL` set, the key must be registered in the DICT mock for that participant and account (read from its
  `GET /mock/entries`), or the charge is refused with `422`: a payer resolves the key and would pay whoever holds it,
  leaving the charge active. The DICT not answering is `503`. Without `SPI_DICT_URL` any key is taken.
- `GET /qr/v2/{ispb}/cob/{token}` is the location: the charge's payload as a JWS (`application/jose`), `RS256` with `kid`
  and `jku` in the header; `GET /qr/v2/{ispb}/jwks` has the bank's public key. Each bank gets a new key when the mock
  starts. Unknown token: `404` `CobPayloadNaoEncontrado`.
- `GET /qr/v2/{ispb}/cobv/{token}?DPP=YYYY-MM-DD&codMun=NNNNNNN` is the location of a cobv: its `CobVPayload`, with
  `valor.final` (and the non-zero `multa`, `juros`, `abatimento`, `desconto`) for the payment date `DPP` (without it, the
  due date while it has not passed, today after). A `DPP` before today or after the last day it can be paid, or a
  `codMun` that is not 7 digits, is `400` `CobPayloadOperacaoInvalida`.
- A `pacs.008` with `QRDN` and the charge's `TxId` that settles concludes it (`CONCLUIDA`, with the EndToEndId).
  `GET /mock/charges/{ispb}/{txid}` reads it; `DELETE` removes an active one (`REMOVIDA_PELO_USUARIO_RECEBEDOR`):
  `404` when it is unknown or no longer active, `409` while a payment of it is in flight.
- The simulated bank checks the charge of a `QRDN` payment before the account, and rejects it with:
  - `BE17`: no charge with that `TxId`, removed, expired (`expiration` seconds after it was made; a cobv, after its last
    day in Brasília), or the payment's key or creditor account is not the charge's;
  - `DUPL`: the charge was already concluded, or another payment of it is in flight (the bank holds the charge once it
    passes these checks, until the payment settles, and releases it when the payment is rejected or times out);
  - `INDT`: the amount differs from the charge's and the charge is not `editable`; for a cobv, the amount is not
    `valor.final` of the day.

  Otherwise it answers by account, as in [Seed data](#seed-data).

## Seed data

Same accounts as the [DICT seed](../dict/README.md#seed-data) ([`internal/seed/data.go`](internal/seed/data.go)); a test
fails if the two differ, or if an account is missing here. A simulated bank answers by creditor account: no such
account (or another branch) is `AC03`, a holder document that differs from the account's is `BE01`.

| Participant | Account | Holder | Answers |
|-------------|---------|--------|---------|
| Wallet `99000001` | `00123456` `CACC`, `00234567` `SVGS`, `00345678` `CACC` | Ana Souza, Bruno Lima, Padaria Pão Quente | the wallet decides |
| Banco Alfa `99000002` | `00456789` `CACC` | Carlos Mendes | accepts |
| Banco Beta `99000003` | `00567890` `TRAN`, `00678901` `CACC` | Daniela Rocha, Mercadinho do Zé | accepts |
| Banco Alfa | `00900001` `CACC` | Eduardo Teixeira | `AC07` (closed) |
| Banco Alfa | `00900002` `SVGS` | Fernanda Alves | `AC06` (blocked) |
| Banco Beta | `00900003` `TRAN` | Gustavo Pires | never answers: `AB03` after the timeout |
| Banco Alfa | `00900004` `CACC` | Helena Moraes | `DS04` |
| Banco Beta | `00900005` `SVGS` | Igor Batista | `FRAD` |
| Banco Alfa | `00900006` `TRAN` | Julia Nogueira | `AM02` |
| Banco Beta | `00900007` `SVGS` | Kleber Duarte | `AG03` |
| Banco Alfa | `00900008` `CACC` | Larissa Prado | `ED05` |
| Banco Beta | `00900009` `TRAN` | Marcos Vieira | `AB09` |
| Banco Alfa | `00900010` `CACC` | Natalia Freitas | `AC14` |
| Banco Beta | `00900011` `SVGS` | Otavio Ramos | `CH11` |

All branches are `0001`.

## Control API

JSON under `/mock`, not part of Bacen's contract. Examples in the [integration guide](../../docs/integration-guide.md#the-control-api).

| | |
|-|-|
| `GET /mock/accounts` | test accounts and how each answers |
| `GET /mock/payments[?status=&kind=&participant=&limit=]`, `/mock/payments/{id}` | payments and returns |
| `GET /mock/reports/{id}` | a reported transaction |
| `GET /mock/messages[?participant=&direction=in\|out&limit=]` | messages with their XML |
| `POST /mock/inbound/payments` | a simulated bank pays someone (the wallet, usually); `initiation` `QRES` or `QRDN` with `key` and `tx_id` pays a QR code |
| `POST /mock/inbound/returns` | a simulated bank returns a payment it received (`reason` `MD06`, `BE08` or `FR01`) |
| `POST /mock/charges`, `GET`, `DELETE /mock/charges/{ispb}/{txid}` | charges of a dynamic QR code of a simulated bank (see above) |
| `POST /mock/reset` | clears messages, payments, reports, charges and faults |
| `POST /mock/faults`, `GET`, `DELETE /mock/faults[/{id}]` | `429`/`503` with `Retry-After`, or slow answers |

The inbound endpoints build the message a real bank would send and push it through the normal path.

## Simplifications

- No mTLS or signatures; the `{ispb}` in the path is the only identification.
- The QR code locations are served over plain HTTP, with no certificate: their JWS has no `x5t`, and the key comes from
  the `jku` alone.
- One port and one queue per participant (no primary/secondary split); parallel streams may see the same messages, so
  dedupe by `ResourceId`.
- Orders are processed inside the sender's `POST`. No Conta PI balances (no `AM04`), no 6-stream limit, no rate limit
  of its own, no `Host` check. `MsgId` repeats aren't checked.

## Specification source

The SPI has no OpenAPI file: it's PDF manuals plus the message catalog (XSD), downloaded from bcb.gov.br on 2026-11-14
and kept in [`docs/`](docs/): Interfaces 1.12, Fluxos 2.1, Tempos 7.0, and the catalog in
[`docs/catalog/`](docs/catalog/README.md). The Manual de Padrões para Iniciação do Pix 2.10.0 (QR codes; Instrução
Normativa BCB nº 769, of 2026-08-19) was downloaded on 2026-12-04. SHA-256, to notice when Bacen replaces a file:

```
913d7f0a8274c1e86aa7b3990021a83fb5a20fb003c85414af71b42ecb779fa9  Manual-das-Interfaces-de-Comunicacao-1.12.pdf
0c312291c48ab12d973f5ef62bdd83a6ade75b178daa7852650877740fe7ebca  Manual-de-Fluxos-Efetivacao-do-Pix.pdf
edf73b0a457a18053496426a96673ad64ed6b97ef58e12c0366e097dd70f48b4  Manual-de-Tempos-do-Pix.pdf
fd4422bac3bb3237d26decedc8725c08449aeb7729c243165fbe5832cb236b3d  Manual-de-Padroes-para-Iniciacao-do-Pix-2.10.0.pdf
```
