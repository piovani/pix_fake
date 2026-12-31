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
| `SPI_ADMIN_ADDR`, `PKI_MODE`, `PKI_*`, `STA_*` | | see mTLS below |
| `SPI_DICT_URL` | | the DICT mock told of every settled payment and asked for the key of every charge (`http://localhost:8080`); empty does neither |
| `SPI_PUBLIC_URL` | `http://localhost:8081` | where payers reach the simulated banks' QR code locations |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | | telemetry; empty sends nothing |

Metrics of its own: `spi.payments.finalized`, `spi.orders.refused`, `spi.dict.notifications`.

## mTLS (`PKI_MODE=on`, phase 32.4)

With `PKI_MODE=off` (the default of the program; `make setup` turns it on) there is no TLS. With `on` the API listener (`SPI_ADDR`) serves HTTPS, TLS 1.2 or
later, and **requires a client certificate**; `/healthz`, `/mock` (the control API), the sites move to a plain HTTP listener on
`SPI_ADMIN_ADDR` (default `:9081`; in compose `8081` for the API and `9081` for the admin, both published).
`SPI_ADMIN_ADDR` also works with `off`: it adds that listener without removing anything from the API one.

A client certificate is accepted when all of these hold (the profile is
[`docs/security/pki-profile.md`](../../docs/security/pki-profile.md)):

- it chains to `PKI_ROOT` / `PKI_INTERMEDIATE` and is inside its validity;
- it is a `CERTPIC`: client authentication, digital signature and key encipherment (a `CERTPIA` is refused);
- exactly one `OU=ISPB-nnnnnnnn`, and the letter of `CN=... T001` is `STA_ENV` (`t` by default);
- it is **active** in the list this service reads from the STA mock at `STA_URL`
  (`/api/v1/download/pub/cert/ativados.zip?code=CPIC`), cached for `PKI_REFRESH` (1m) and read again when a presented
  certificate is not in it, but never more often than `PKI_MIN_REFRESH` (5s); if the STA cannot be read the last list is kept,
  and without any list nothing is accepted;
- the source address of the connection is in the participant's list of the STA mock
  (`GET /spbweb/api/v1/participants/{ispb}/ips`, read with `STA_TOKEN`, same caching). **A participant with no list is refused.**
  `make setup` allows loopback and the private Docker ranges for the project's participants (`scripts/pki-seed.sh`).

The caller's ISPB comes **only** from the certificate. A different `{ispb}` in the path is `403` in the usual problem format, also for a malformed one; the endpoints without it (the catalogs) need only a valid certificate. The sites of the simulated banks (`/qr/`, public on the internet) are served by the plain admin listener in this mode: point `SPI_PUBLIC_URL` at it (phase 32.10 puts them behind HTTPS). `SPI_DICT_URL` should name the DICT's admin listener (`http://dict:9080` in compose), since it uses only the control API.

| Variable | Default | |
|---|---|---|
| `PKI_MODE` | `off` | `on` turns mTLS on (in compose it is `on` unless `PKI_MODE=off make setup`) |
| `SPI_ADMIN_ADDR` | empty; `:9081` with `PKI_MODE=on` | the plain listener |
| `PKI_ROOT`, `PKI_INTERMEDIATE` | `.pki/root.pem`, `.pki/intermediate.pem` | the simulated chain (a bundle in `PKI_ROOT` also works) |
| `PKI_SERVER_CERT`, `PKI_SERVER_KEY` | `.pki/spi-server-chain.pem`, `.pki/keys/spi-server.key` | this service's certificate followed by the intermediate, and its key |
| `STA_URL`, `STA_TOKEN`, `STA_ENV` | `http://localhost:8082`, `dev-proponent`, `t` | the STA mock, an operator token, the environment letter |
| `PKI_REFRESH`, `PKI_MIN_REFRESH` | `1m`, `5s` | cache time and the floor between two reads |

The server certificate is a `bc-channel` one made by `scripts/pki-seed.sh` for the host `spi-h` (homologation hosts end
in `-h`); in compose that name is an alias of the service. From the host:
`curl --cacert .pki/root.pem --resolve spi-h:8081:127.0.0.1 --cert .pki/certs/wallet-pic.pem --key .pki/keys/wallet-pic.key https://spi-h:8081/...`.

## Messages

| Message | Status |
|---------|--------|
| `pacs.008` credit transfer | `IPAY`, `OTHR` (Pix Saque) and `GSCB` (Pix Troco), `HIGH` priority |
| `pacs.002` status | `ACSP`, `ACSC`, `ACCC`, `RJCT` |
| `pacs.004` return | `MD06`, `SL02` (Pix Saque and Troco), and `BE08`/`FR01` of the MED; partial returns |
| `trck.002` report / `camt.025` receipt | yes |
| `admi.002` error notification | invalid XML, unsupported message, bad identifier |
| `pain.009`, `pain.011`, `pain.012`, `pain.013`, `pain.014`, `camt.055`, `camt.029` (Pix Automático) | routed between the two participants; the simulated banks act as receivers and as payers (see below) |
| `pibr.*`, `camt.0xx` queries, `reda.*`, other cancellations | not built (`admi.002`) |

A return `SL02` of a payment that is not a Pix Saque or Troco is refused with `SL02` by the original payer's participant.
Split Payment, scheduled payments, QR/NFC initiation and `PAGFRD` get `CH16`. Rules per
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
  salary account, `CH16` anything else unsupported. A Pix Saque or Troco (`OTHR`, `GSCB`) is checked against
  `RmtInf/Strd`: `FF07` when it is missing, present with `IPAY`, or has the wrong reasons (`OTHR` only `VLDN`; `GSCB`
  `VLCP` and `VLDN`), `CH16` a bad agent modality (`AGTEC`, `AGTOT`, `AGFSS`; not `AGFSS` for a troco) or `Issr`, `AM12`
  amounts not adding up to `IntrBkSttlmAmt`, `MD01` a facilitator that is not a participant.
- **Idempotent** by `EndToEndId` for 24 h: a repeat gets the existing outcome and isn't forwarded again.
- **Returns (`pacs.004`)** go through the same cycle the other way; the `pacs.002` carries the `RtrId` as
  `OrgnlInstrId`. The SPI rejects `DT05` (over 90 days), `AG13` (return of a return) and `CH16` (original missing, not
  settled, or not received by the sender); the receiver can reject `AM09` (returns above the original). The MED
  reasons follow the same rules.
- **Reports (`trck.002`)** record transactions settled outside the SPI (book transfers), one `camt.025` per transaction.
  A direct participant also reports for its indirect ones, and `BOK2` is accepted between participants that settle in the
  same PI account. The answer is `ACPT`, or `RJCT` with `FF08` (over 30 days or in the future), `AM01`, `RC09`/`RC10`,
  `AG01` (`BOK2` between different PI accounts), `AM18`, `DT02`, `ED05`. Reporting twice is accepted.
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
- With `withdrawal` it makes the charge of a Pix Saque or Pix Troco (manual, section 2.7.1.1), the bank as the
  withdrawal service facilitator: `{"kind":"saque","amount":"80.00","agent_mode":"AGTEC"}`, optionally `editable` (the
  payer chooses the cash; `amount` a suggestion) and `facilitator` (an ISPB, default the bank). `kind` `saque` needs
  `amount` `0.00`; `troco` needs a purchase above zero, agent `AGTEC` or `AGTOT`, and the charge not `editable`. Not with
  `due_date`. The payload carries `valor.retirada`.
- With `due_date` (`YYYY-MM-DD`) it makes a charge with a due date (`cobv`, Anexo III of the manual) instead:
  `debtor_name` and `debtor_tax_id` (CPF or CNPJ) are required, `validity_after_due` (calendar days, default 30) and the
  terms `multa`, `juros`, `abatimento` and `desconto`, written as the API Pix's `CobVValor`
  (`"multa":{"modalidade":2,"valorPerc":"2.00"}`), are optional; `editable` and `expiration` do not apply. Any due date
  is taken, past ones included, so a late payment can be tried. The answer adds `due_date`, `terms` and `final_today`
  (`valor.final` if paid today). The calculation is the wallet's (see the wallet's README, Pix Cobrança): business days
  Monday to Friday, less the national bank holidays (no state or municipal ones).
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
    `valor.final` of the day; for a saque or troco, the payment's purpose, agent, facilitator, purchase or cash is not
    the charge's (a plain payment of it included, or a saque or troco of a plain charge).

  Otherwise it answers by account, as in [Seed data](#seed-data).

## Pix Automático

The SPI forwards the messages of the Pix Automático (catalog `spi.5.13.2`, Manual de Fluxos section 5) from one
participant to the other, rewriting the `AppHdr` (`Fr` the SPI, `To` the other participant): a `pain.009` and a
`pain.013` go to the payer's participant (`DbtrAgt`), a `pain.014` to the receiver's (`OrgnlTxRef/CdtrAgt`), a `pain.011`
and a `pain.012` to the other agent of the recurrence. It checks only what it needs to route them; a sender that is not an
agent of the recurrence, or a recurrence whose two agents are the same participant, gets an `admi.002`. The business
rules are the participants'. The `camt.055` and `camt.029` that cancel one charge go from `Assgnr` (the sender) to
`Assgne`; other uses of those two messages are not supported.

The simulated banks play the **receiver's PSP**, for a company of the seed (Mercadinho do Zé at Banco Beta):

- `POST /mock/automatic/recurrences` creates a recurrence and sends the `pain.009`:
  `{"participant":"99000003","account":"00678901","payerIspb":"99000001","payerBranch":"0001","payerAccount":"00123456","payerTaxId":"52998224725","firstDate":"2026-12-10","amount":"49.90"}`;
  optional `frequency` (`WEEK`, `MNTH` by default, `QURT`, `MIAN`, `YEAR`), `finalDate`, `minimumAmount` (instead of
  `amount`: the amount varies and the payer may set a maximum of at least this), `contract`, `description`, `retries`
  (the id starts `RR` and allows new tries after a due date; `RN` otherwise) and `expiresIn` (seconds the payer has to
  confirm, default a day). The account must be a company's (CNPJ).
- The bank follows the answers: `RECEIVED` once the payer's participant acknowledges it (`pain.012` `PDNG`), `APPROVED`
  when the payer confirms (`CFDB`; the bank confirms back with its own `pain.012` `CFDB` referring to the payer's), and
  `REJECTED` on a refusal. A confirmation after `expiresIn` or after the bank cancelled is answered `AP07`.
- `POST /mock/automatic/recurrences/{id}/instructions` sends a charge (`pain.013`) of an approved recurrence:
  `{"date":"2026-12-10","amount":"49.90"}`, optional `message`, `purpose` (`AGND` by default, `NTAG` for a new try after
  the due date, `RIFL`) and `txid` (required for `NTAG` and `RIFL`: the charge's). The `EndToEndId` it carries is made by
  the bank with 15:00 UTC (noon in Brasília) of the date, so the payment is within the SPI's 12 hours all that day. The
  instruction goes `SCHEDULED` or `REFUSED` (with the reason) by the `pain.014`, and `PAID` when its `pacs.008` settles.
- `DELETE /mock/automatic/recurrences/{id}` cancels it (`pain.011`: `ERSL` for a request not yet confirmed, `SLCR` for an
  approved one); its unpaid instructions are cancelled. A `pain.011` from the payer's participant cancels it too, and is
  answered with a `pain.012` `CCLD` (`MD01` when the bank does not have it active).
- `GET /mock/automatic/recurrences/{id}` reads it with its instructions; `GET /mock/automatic/instructions/{endToEndId}`
  one instruction.
- The `pacs.008` of a charge comes with `NORM`, `PAGAGD`, initiation `AUTO`, no key, the instruction's `EndToEndId` and its
  `txid` as `TxId`. The bank checks it before the account, and rejects it with `UPAY` (no instruction with that
  `EndToEndId`, the recurrence not approved, or the instruction cancelled or refused) or `INDT` (`TxId`, amount, payer
  or creditor account other than the instruction's).
- `DELETE /mock/automatic/instructions/{endToEndId}[?reason=]` asks the payer's participant to cancel a charge sent or
  scheduled (`camt.055`, `SLCR` by default, or `ACCT`, `BLCK`, `OTHR`). The instruction's `cancellation` is `PENDING`
  until the `camt.029`: `ACCEPTED` (the instruction goes `CANCELLED`) or `REJECTED` with its code. The bank does not
  check the deadline (22:00 of the day before the due date): the payer's participant does.
- A `camt.055` of the payer's participant cancels the instruction, whatever the date, and is answered `ACCR`, or `RJCR`
  with `FF08` (unknown), `CH16` (another `txid`), `DENC` (another payer's participant) or `PRJL` (already paid).

The simulated banks also play the **payer's PSP**, for a receiver at the wallet:

- A `pain.009` for one of their customers is refused (`pain.012`) with `AC01` (no such account), `AC04`/`AC06` (closed or
  blocked), `AP02` (another holder) or `AM05` (the same recurrence again); otherwise it is kept `PENDING` and
  acknowledged (`PDNG`). Carlos Mendes (Banco Alfa, `00456789`) accepts at once; any other customer waits for
  `POST /mock/automatic/authorizations/{id}/accept` (optional `{"max_amount":"80.00"}` when the amount varies) or
  `/reject` (`{"reason":"AP13"}` or `AP14`). Accepting sends `pain.012` `CFDB` with `AUT1` and the municipality.
- `DELETE /mock/automatic/authorizations/{id}` has the customer cancel (`pain.011` `SLDB`); the receiver's `pain.011`
  is answered `CCLD` (`MD01` when there is nothing to cancel). `GET /mock/automatic/authorizations/{id}` shows it with
  its charges.
- A `pain.013` is scheduled (`pain.014` `ACSP`) or refused with `MIDI`, `MSUC`, `DENC`, `CRNC`, `AC05`, `AC06`, `AM09`,
  `AM02`, `DTED`, `FCD1`, `FCD2` (only for a past date: today is taken, unlike a real PSP) or `IRNT`. Every second the
  bank pays the charges due today with a `pacs.008` `AUTO` (`NORM`, `PAGAGD`, the charge's `TxId`); one whose day went by
  fails.
- A receiver's `camt.055` cancels a scheduled charge, up to 22:00 (Brasília) of the day before its date, and is answered
  `ACCR`, or `RJCR` with `FF08` (unknown), `CRNC` (another receiver's participant), `CH16` (another `txid`), `PRJL`
  (already sent or paid) or `FBRD` (too late).

**By QR code** (Jornadas 2 to 4), with no `pain.009`: `POST /mock/automatic/qr-recurrences` creates a recurrence
`OFFERED` and returns its composite BR Code (`payload`, the "Pix Copia e Cola") and `location`:
`{"participant":"99000003","account":"00678901","firstDate":"2026-12-10","amount":"9.90","debtorName":"Ana Souza","debtorTaxId":"52998224725"}`,
with the optional fields above. That alone is journey 2; `chargeTxid` (a charge of the account made with
`POST /mock/charges`) adds an immediate payment (journey 3) or a due-date one (journey 4); `key` and `keyAmount` a
static one (journey 4). The location (`GET /qr/v2/{ispb}/rec/{token}`) serves the recurrence as a JWS signed with the
bank's key. The payer's `pain.012` `CFDB` (`AUT2`, `AUT3` or `AUT4`) approves it and is confirmed back; it is refused
with `AP07` (expired, cancelled or already taken), `AP08` (journey 3, the charge not paid through the payer's
participant), `CH16` (another journey) or `AP06` (another receiver). Cancelling an `OFFERED` one sends nothing.

## Seed data

Same accounts as the [DICT seed](../dict/README.md#seed-data) ([`internal/seed/data.go`](internal/seed/data.go)); a test
fails if the two differ, or if an account is missing here. A simulated bank answers by creditor account: no such
account (or another branch) is `AC03`, a holder document that differs from the account's is `BE01`.

| Participant | Account | Holder | Answers |
|-------------|---------|--------|---------|
| Wallet `99000001` | `00123456` `CACC`, `00234567` `SVGS`, `00345678` `CACC` | Ana Souza, Bruno Lima, Padaria Pão Quente | the wallet decides |
| Banco Alfa `99000002` | `00456789` `CACC` | Carlos Mendes | accepts |
| Banco Beta `99000003` | `00567890` `TRAN`, `00678901` `CACC` | Daniela Rocha, Mercadinho do Zé | accepts |
| Banco Gama `99000004` (indirect) | `00789012` `CACC` | Paula Gomes | accepts |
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
The charge creation and Pix Automático JSON decoders read at most 1 MiB; an oversized JSON document returns `400` in the usual control error envelope.

| | |
|-|-|
| `GET /mock/accounts` | test accounts and how each answers |
| `GET /mock/payments[?status=&kind=&participant=&limit=]`, `/mock/payments/{id}` | payments and returns |
| `GET /mock/reports/{id}` | a reported transaction |
| `GET /mock/messages[?participant=&direction=in\|out&limit=]` | messages with their XML |
| `POST /mock/inbound/payments` | a simulated bank pays someone (the wallet, usually); `initiation` `QRES` or `QRDN` with `key` and `tx_id` pays a QR code; `withdrawal` makes it a Pix Saque, or a Troco with `purchase` (`agent_mode`, default `AGTEC`; `facilitator`, default `to`) |
| `POST /mock/inbound/returns` | a simulated bank returns a payment it received (`reason` `MD06`, `SL02`, `BE08` or `FR01`) |
| `POST /mock/charges`, `GET`, `DELETE /mock/charges/{ispb}/{txid}` | charges of a dynamic QR code of a simulated bank (see above) |
| `POST /mock/automatic/qr-recurrences` | a recurrence offered by composite QR code (see above) |
| `POST`, `GET`, `DELETE /mock/automatic/recurrences[/{id}]`, `POST .../{id}/instructions`, `GET`, `DELETE /mock/automatic/instructions/{e2e}` | the simulated banks as receivers of the Pix Automático (see above) |
| `GET`, `DELETE /mock/automatic/authorizations/{id}`, `POST .../{id}/accept`, `POST .../{id}/reject` | the simulated banks as payers of the Pix Automático |
| `POST /mock/reset` | clears messages, payments, reports, charges, recurrences and faults |
| `POST /mock/faults`, `GET`, `DELETE /mock/faults[/{id}]` | `429`/`503` with `Retry-After`, or slow answers |

The inbound endpoints build the message a real bank would send and push it through the normal path.

A fault rule hits the first matching request. Its `path_prefix` is matched against the path, so a rule with `/qr/` hits
the simulated banks' QR code locations too (useful to test `UNAVAILABLE` on the payer side); a rule without a prefix
hits them as well. `/mock/` and `/healthz` are never affected.

## Simplifications

- With `PKI_MODE=off` the `{ispb}` in the path is the only identification and nothing is signed.
- With `PKI_MODE=off` the QR code locations are plain HTTP and their JWS carries no certificate: the key comes from the
  `jku` alone.
- One port and one queue per participant (no primary/secondary split); parallel streams may see the same messages, so
  dedupe by `ResourceId`.
- Orders are processed inside the sender's `POST`. No 6-stream limit, no rate limit of its own, no `Host` check.
  `MsgId` repeats aren't checked.
- PI accounts: no liquidity transfers from the STR, no remuneration, no minimum operating balance, no statement of
  entries (`camt.052`, `camt.054`).

## Direct and indirect participants (phase 14)

`GET /mock/pi-accounts` lists the direct ones: the wallet (`99000001`), Banco Alfa (`99000002`) and Banco Beta
(`99000003`). Banco Gama (`99000004`) is indirect and settles through Banco Alfa, as in the flows of the manual
(Fluxos, 3.2 to 3.4): it has no PI account and no connection to the SPI. Banco Alfa sends its orders and returns and
receives its statuses, and the money moves in Banco Alfa's account. Between an indirect participant and the one that
settles for it, nothing moves and no funds are needed. Pix Automático with an indirect participant is not simulated.

## PI accounts (Conta PI, phase 13)

Resolução BCB 195: the SPI settles each order on its own and at once (real-time gross settlement, every hour of every
day), blocks the amount when it accepts the order (art. 36 §2) and refuses for good one the available balance does not
cover (art. 36 §4), with `AM04`. There is no queue, netting or settlement window.

Every participant starts with a balance large enough never to run out. `PUT /mock/pi-accounts/{ispb}`
`{"balance_cents": 1000}` sets one, `GET /mock/pi-accounts` reads them all, and `POST /mock/reset` removes them. A
participant reads its own with a `camt.060` (`camt.053`, balance `CSA`), now or at the end of a previous day, answered
with a `camt.053`: available (`SADP`) and blocked (`SABK`). The balances are computed from the payments, so they cannot
drift from them.

## Specification source

The SPI has no OpenAPI file: it's PDF manuals plus the message catalog (XSD), downloaded from bcb.gov.br (dates in
[`docs/specs.md`](../../docs/specs.md)) and kept in [`docs/`](docs/): Interfaces 1.12, Fluxos 2.1, Tempos 7.0, and the catalog in
[`docs/catalog/`](docs/catalog/README.md). The Manual de Padrões para Iniciação do Pix 2.10.0 (QR codes; Instrução
Normativa BCB nº 769, of 2026-08-19) too. SHA-256, to notice when Bacen replaces a file:

```
913d7f0a8274c1e86aa7b3990021a83fb5a20fb003c85414af71b42ecb779fa9  Manual-das-Interfaces-de-Comunicacao-1.12.pdf
0c312291c48ab12d973f5ef62bdd83a6ade75b178daa7852650877740fe7ebca  Manual-de-Fluxos-Efetivacao-do-Pix.pdf
edf73b0a457a18053496426a96673ad64ed6b97ef58e12c0366e097dd70f48b4  Manual-de-Tempos-do-Pix.pdf
fd4422bac3bb3237d26decedc8725c08449aeb7729c243165fbe5832cb236b3d  Manual-de-Padroes-para-Iniciacao-do-Pix-2.10.0.pdf
```
