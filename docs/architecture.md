# Architecture

How the wallet talks to the mocked Bacen systems. The wallet depends only on the Bacen contracts, never on the mocks'
code, so the real DICT and SPI take their place by changing URLs.

```mermaid
flowchart LR
    User([Wallet user]) -- gRPC --> API

    subgraph Wallet["wallet/"]
        API["API (cmd/api)"]
        Worker["Worker (cmd/worker)"]
        DB[(PostgreSQL)]
        API --> DB
        Worker --> DB
    end

    subgraph Mocks["mock/"]
        DICT["DICT<br/>HTTP + XML, /api/v2"]
        SPI["SPI<br/>ISO 20022, /api/v1"]
    end

    API -- "keys, contests" --> DICT
    API -- "pacs.008, pacs.004" --> SPI
    Worker -- "reads the stream; answers, reports" --> SPI
    Worker -- "follows the MED" --> DICT
    SPI -- "settled payments" --> DICT
```

- The **API** handles user calls and sends orders.
- The **worker** reads everything the SPI sends (results, incoming payments and returns, receipts) and runs the
  periodic jobs, the MED included: the DICT calls no one, so the wallet reads its lists.
- With `PKI_MODE=on` (the default of `make setup`) each participant proves who it is with its client certificate (mTLS),
  signs what changes data (XMLDSig) and checks what the Bacen signs; the certificates are published by the STA mock
  ([profile](security/pki-profile.md)). With `off`, the caller is `X-Participant-ISPB` in the DICT and the `{ispb}` of
  the path in the SPI.

## Paying a key of another bank

The `EndToEndId` is created **before** the lookup: the DICT requires it in `PI-EndToEndId`, and the same value goes in
the `pacs.008`.

```mermaid
sequenceDiagram
    autonumber
    actor U as User
    participant W as Wallet
    participant D as DICT
    participant S as SPI

    U->>W: ResolveKey("+5521999990003")
    W->>W: new EndToEndId
    W->>D: GET /entries/{Key} (PI-EndToEndId)
    D-->>W: owner + account
    W-->>U: who will be paid
    U->>W: CreatePayment(resolution, R$ 10,00)
    W->>W: reserve balance
    W->>S: pacs.008
    W-->>U: PENDING
    S-->>W: pacs.002 ACSC or RJCT (worker)
    W->>W: settle or release
```

With no answer, the SPI rejects after 40 s with `AB03`. The wallet never gives up on its own.

## Receiving

```mermaid
sequenceDiagram
    autonumber
    participant S as SPI
    participant W as Wallet (worker)

    S->>W: pacs.008 to one of our accounts
    W->>W: check account, holder, type, status, limit
    W->>S: pacs.002 ACSP, or RJCT + reason
    S->>W: pacs.002 ACCC
    W->>W: credit
```

The DICT isn't involved: the payer's bank already resolved the key. Money is credited only on `ACCC`, never on `ACSP`.

## Payments inside the wallet (book transfer)

When both sides are wallet customers:

- **No SPI.** The money moves in the wallet's own ledger, within 40 seconds.
- **No DICT.** The DICT refuses to look up a key of the asking participant (`400 EntryCannotBeQueriedForBookTransfer`),
  so the wallet finds its own keys in its own records.
- **Reported afterwards** (art. 2-A of IN BCB 32/2020): a `trck.002` within 30 days, answered with a `camt.025` per
  transaction. Rejected ones are fixed and sent again.

```mermaid
sequenceDiagram
    autonumber
    actor U as User
    participant W as Wallet
    participant S as SPI

    U->>W: pay "+5511999990002" (Bruno, also ours)
    W->>W: key found locally, no DICT
    W->>W: debit Ana, credit Bruno (one transaction)
    W-->>U: SETTLED
    W-->>S: trck.002 (worker, later)
    S-->>W: camt.025 ACPT or RJCT
```

## Scheduled payments (Pix Agendado)

Scheduling stores the dates; the key is resolved on the day of each payment, so it reaches whoever holds the key then.

```mermaid
sequenceDiagram
    autonumber
    actor U as User
    participant W as Wallet
    participant K as Worker
    participant D as DICT
    participant S as SPI

    U->>W: SchedulePayment(key, R$ 50,00, monthly, 3 times)
    W->>W: store 3 occurrences (SCHEDULED)
    Note over K: on the date, from 06:00 (Brasília)
    K->>K: claim the occurrence
    K->>D: GET /entries/{Key}
    K->>K: record the resolution
    K->>S: pacs.008 (as CreatePayment)
    K->>K: EXECUTED, with the payment
    S-->>K: pacs.002 ACSC
```

No balance or a key gone ends the occurrence `FAILED`, with no new try the next day.

## Charges with a due date (Pix Cobrança, cobv)

The receiver's PSP computes the amount for the day of payment: fine, interest, rebate and discount come from the charge's
terms, and the payer pays `valor.final` as it is. Both sides check it: the payer's PSP asks for today, the receiver's
compares the pacs.008 with its own calculation for the day it arrives.

```mermaid
sequenceDiagram
    autonumber
    actor A as Ana (payer)
    participant W as Wallet (Ana's PSP)
    participant R as Receiver's PSP (API Pix, location)
    participant S as SPI

    Note over R: PUT /cobv/{txid}: due date, multa, juros...
    A->>W: ResolveQRCode(BR Code with .../cobv/{token})
    W->>R: GET /qr/v2/cobv/{token}?DPP=today&codMun=3550308
    R-->>W: JWS: valor.original, multa, juros, final
    W-->>A: due_date, due_amount, amount = final
    A->>W: CreatePayment(final)
    W->>S: pacs.008 QRDN, txid, final
    S->>R: pacs.008
    R->>R: final of today? (INDT if not, BE17 past the last day)
    R->>S: pacs.002 ACSP
    S-->>W: pacs.002 ACSC
    Note over R: the cobv reads CONCLUIDA
```

Business days are Monday to Friday, less the national bank holidays; state and municipal holidays are not counted, so `codMun` only has its format checked.

## Pix Saque and Pix Troco

An agent (a store, or the facilitator itself) hands the payer cash and is paid by a QR code, usually a dynamic one whose `cob` has
`valor.retirada`: a saque has `original` 0, a troco the purchase. The payer's PSP limits the cash (R$ 500 by day, R$ 100
from 20:00 to 06:00) and writes the purpose and the amounts in the pacs.008; the facilitator's PSP checks them against
the charge.

```mermaid
sequenceDiagram
    autonumber
    actor A as Ana (payer)
    participant W as Wallet (Ana's PSP)
    participant R as Facilitator's PSP (API Pix, location)
    participant S as SPI

    Note over R: PUT /cob/{txid}: original 30.00, retirada.troco 50.00, AGTEC
    A->>W: ResolveQRCode(BR Code)
    W->>R: GET /qr/v2/cob/{token}
    R-->>W: JWS: valor.original, valor.retirada
    W-->>A: withdrawal: TROCO, cash 50.00, purchase 30.00
    A->>W: CreatePayment(80.00)
    W->>W: cash within the limit?
    W->>S: pacs.008 Purp GSCB, Strd: AGTEC, Issr, VLCP 30.00 + VLDN 50.00
    S->>S: FF07 / AM12 / MD01
    S->>R: pacs.008
    R->>R: as the charge? (INDT if not)
    R->>S: pacs.002 ACSP
    S-->>W: pacs.002 ACSC
    Note over R: the agent hands Ana 50.00
```

A saque goes the same way with `Purp` `OTHR` and only `VLDN`. When Bruno, a customer of the wallet, is the agent and Ana
pays him, it is a book transfer and the wallet checks the charge itself.

A saque may also use a static code with the facilitator's ISPB (`fss`): `QRES`, `Purp` `OTHR`, agent `AGTEC`, with
nothing for the facilitator's PSP to check the amount against. The receiver returns a saque or troco with a `pacs.004`
reason `SL02`, which the payer's PSP refuses (`SL02`) for any other payment.

## Pix Automático (the wallet as the payer's PSP)

A company's PSP asks for an authorization once; then each charge comes days before its date and is scheduled, so the
payment needs no action from the customer.

```mermaid
sequenceDiagram
    autonumber
    actor A as Ana (payer)
    participant W as Wallet (Ana's PSP)
    participant K as Worker
    participant S as SPI
    participant R as Receiver's PSP

    R->>S: pain.009 (recurrence, SC...)
    S->>K: pain.009
    K->>S: pain.012 PDNG
    A->>W: AcceptAuthorization(max)
    W->>S: pain.012 CFDB (AUT1, codMun)
    S->>R: pain.012 CFDB
    R->>S: pain.012 CFDB (MndtRef = the wallet's)
    S->>K: pain.012
    R->>S: pain.013 (txid, EndToEndId, due date)
    S->>K: pain.013
    K->>K: check against the authorization, schedule
    K->>S: pain.014 ACSP
    Note over K: on the due date
    K->>S: pacs.008 AUTO, NORM/PAGAGD
    S->>R: pacs.008
    R->>S: pacs.002 ACSP
    S-->>K: pacs.002 ACSC
```

A charge the authorization does not allow is answered `pain.014` `RJCT`; either side cancels with a `pain.011`. Either
side may also cancel one charge not yet settled with a `camt.055`, answered with a `camt.029`.

On the payer's side the authorization may also start at a composite QR code (journeys 2 to 4), with no `pain.009`: the wallet reads the
recurrence at its signed location and, once the customer accepts (and, in journeys 3 and 4, pays), sends the `pain.012`
`CFDB` with `AUT2`, `AUT3` or `AUT4`; the receiver's PSP confirms it.

### The wallet as the receiver's PSP

The same messages the other way round (`internal/automatic/receiver*.go`, routes `/rec`, `/solicrec` and `/cobr` of
the API Pix in `internal/pixapi`): the wallet sends the `pain.009` for a company that is its customer, confirms back the
payer's `CFDB`, sends each charge as a `pain.013`, follows its `pain.014`, and checks the `pacs.008` `AUTO` that pays it
against the charge (`UPAY`/`INDT`) before crediting the account. The worker routes a `pain.011`/`pain.012` to the
receiver side when the wallet is the creditor's agent. In the SPI mock the simulated banks play the payer's PSP.
On this side only Jornada 1 is built: the wallet does not generate the composite QR code (no `/locrec`).

## Keys

- **Registering:** `POST /entries` with a `RequestId` (UUID v4) the wallet creates, so a retry after a timeout doesn't
  make a second entry. EVP keys are generated by the DICT.
- **Removing:** asks the DICT first; a key it no longer has counts as removed.
- **Reconciling:** the wallet keeps its own copy of its keys, so the two can drift. `cmd/keys check`, and the worker
  every 6 hours, compare them the way the DICT API does: a CID per key, a VSync per key type
  (`createSyncVerification`), and the DICT's CID file only where they differ.

## MED (Mecanismo Especial de Devolução)

The SPI tells the DICT of every payment it settles (an outbox, sent to the DICT's control API), so the DICT can take a
report or a refund on it. The money itself goes back in the SPI, as a `pacs.004` with reason `FR01` (fraud) or `BE08`
(operational flaw).

**The wallet as the payer's participant** (its customer was defrauded):

```mermaid
sequenceDiagram
    autonumber
    actor U as User
    participant W as Wallet
    participant D as DICT
    participant B as Other bank
    participant S as SPI

    U->>W: ContestPayment
    W->>D: infraction report (REFUND_REQUEST)
    B->>D: acknowledge, close AGREED
    W->>D: refund (FRAUD), worker
    B->>S: pacs.004 FR01
    S->>W: pacs.004, then ACCC: credit
    B->>D: close refund (RtrId)
    W-->>U: contest REFUNDED (worker)
```

With `track_funds`, the contest is a funds recovery: the DICT follows the money beyond the first account, and tells the
wallet through event notifications.

```mermaid
sequenceDiagram
    autonumber
    actor U as User
    participant W as Wallet
    participant D as DICT
    participant B as Other banks

    U->>W: ContestPayment (track_funds)
    W->>D: funds recovery: tracking graph, a report on each transfer
    B->>D: acknowledge, close each report
    D-->>W: event FUNDS_RECOVERY_ANALYSED (worker reads it)
    W->>D: refund the funds recovery: a FRAUD refund per agreed report
    B->>D: return in the SPI, close the refunds
    D-->>W: event FUNDS_RECOVERY_COMPLETED
    W-->>U: contest REFUNDED with what came back of the payment
```

**The wallet as the payee's participant** (the money went to one of its customers):

```mermaid
sequenceDiagram
    autonumber
    participant B as Other bank
    participant D as DICT
    participant W as Wallet (worker)
    actor O as Operator
    participant S as SPI

    B->>D: infraction report
    W->>D: acknowledge
    W->>W: block the money
    O->>W: cmd/med agree (or disagree: block given back)
    W->>D: close AGREED
    B->>D: refund (FRAUD)
    W->>S: pacs.004 FR01, from the block
    S-->>W: settled
    W->>D: close refund (RtrId)
```

Sources: Manual de Tempos do Pix 7.0, the DICT API v2.13.0 and SPI catalog 5.13.

## Customers and accounts (phase 27)

Until phase 27 the holder of an account was two columns of `accounts` (`holder_name`, `tax_id`): no person with two
accounts, no joint account, no company with people allowed to act for it.

**Decision** (27.1, by judgment, to be read in the pull request):

- `customers` (`id`, `kind` PERSON or COMPANY, `name`, `tax_id`, `created_at`): a person or a company. `tax_id` is not
  unique: the real world has a CPF opening two accounts, and the migration must not fail on test data that does it.
- `account_access` (`account_id`, `customer_id`, `role`, `max_amount_cents`, `created_at`, primary key
  (`account_id`, `customer_id`)): who may act on an account.
  - `OWNER`: everything. An account with two owners is a joint account, and both owners act alone.
  - `DELEGATE`: read and pay, with a ceiling per payment in `max_amount_cents` (null: no ceiling). No key, mandate or
    contest management.
  - `READ_ONLY`: read.
- The account stays where it is (`accounts`, with its balance and its keys). `holder_name` and `tax_id` stay on it until
  a later migration drops them. Since 27.4 nothing reads them but as a fallback: the ledger takes the holder of every account it returns through the customer module (see **The holder** below).
- **The holder** (27.4). An account has one holder, the customer it is named after to the world: the DICT owner of its keys, the name on its QR codes, statements and `ResolveKey`. It is an OWNER marked `account_access.is_holder` (one per account, a partial unique index). The first OWNER an account gets is its holder; `customer.Service.SetHolder` moves it to another owner; when the holder leaves or stops being an owner it passes to the oldest remaining owner. A delegate or a reader is never the holder. Migration 30 marks the oldest owner of every existing account, and `ledger.Open` (with the holders the binaries give it, `customer.Ledger`) makes the customer of a new account, with the account's id and its name and tax id, its owner and so its holder; `Account.HolderID` links an existing customer instead, and a failed link takes the new account back. The joint account of the seed therefore shows Ana, not "Ana Souza e Bruno Lima".
- An account always has at least one `OWNER` (the module refuses to revoke the last one).

**Actions.** `read` (balance, statement, lists, resolving a key or a QR code), `pay` (a payment or a scheduled payment,
checked against the delegate's ceiling) and `manage` (keys, mandates, offers, contests, static QR codes). A role allows:
OWNER all three, DELEGATE `read` and `pay`, READ_ONLY `read`.

**Who is the actor.** With `WALLET_SERVER_MTLS=on` (phase 8) the actor is the principal of the client certificate (`internal/identity`): a customer certificate acts only as that customer, an operator certificate is allowed on every account, and `x-customer-id` and `X-Account-Id` decide nothing. The API Pix also takes an OAuth 2.0 bearer token (`POST /oauth/token`, client credentials over the same certificate, `internal/oauth`) with the scope of each route, bound to the certificate that asked for it. With it off (the default, for `make up`) the caller sends the id of the customer it acts as in the gRPC metadata `x-customer-id`, a stand-in that proves nothing. The interceptor
`grpcapi.Authorization` reads the account of the request (every request with an `account_id`) and asks
`customer.Service.Authorize(ctx, actor, account, action, amountCents)`. Without the option the server behaves as before,
for the callers that send no actor; with `Require`, a call without an actor is refused. `Require` matters only with mTLS off, since a certificate always names an actor.
Eight RPCs take no account (`CreatePayment`, `GetPayment`, `ReturnPayment`, `GetScheduledPayment`,
`CancelScheduledPayment`, `ContestPayment`, `GetContest`, `CancelContest`) and are not covered: they are the findings
A1 to A4 and L1 and need the account looked up from the resolution, the payment, the schedule or the contest, which is
phase 8's. A test lists them, so a new RPC must be given an action or be added to that list.

**Migration** (`000029_customers`): create both tables; for each account insert one customer with the same id as the
account (kind COMPANY when `tax_id` has 14 digits, else PERSON) and one `OWNER` access. The old columns stay. Rollback
(`down`): drop `account_access`, then `customers`; nothing else changed, so nothing else to undo.

**Joint accounts and the seed.** The seed adds the joint account of Ana and Bruno (two owners, `0001/00456789`) and Eduarda, a delegate of the
bakery with a ceiling of R$ 500,00 per payment, beside the three accounts that exist. `seed.Customers` runs after `seed.Run`
and is idempotent. The existing three accounts keep the customers the migration made for them (same id as the account).

## Controlled time (phase 25)

Deadlines are tested by moving the clock, not by waiting. Every process runs on the real clock plus an offset, so time
still passes after a move.

| Process | How its clock is moved |
|---------|------------------------|
| DICT and SPI mocks | `POST /mock/clock` with `{"offset": "24h"}` or `{"instant": "2027-01-02T22:00:00Z"}`, `DELETE` to go back, `GET` to read; `POST /mock/reset` puts it back too |
| Wallet `cmd/api` and `cmd/worker` | the offset in the `clock_offset` table, read every 200 ms: `go run ./cmd/clock set 24h`, the operator-only `ClockService`, or `WALLET_CLOCK_OFFSET` at startup |

The wallet has its own clock and does not read the mocks': **move the three together**. The SPI refuses a payment whose
`EndToEndId` is too far from its own time, so a wallet moved alone cannot pay through it.

The wallet's clock can only move with `WALLET_CLOCK_CONTROL=true`, off by default and for development: without it
`ClockService` is not served, `cmd/clock` refuses, and `WALLET_CLOCK_OFFSET` stops the process from starting.

| Deadline | What sees the controlled time |
|----------|-------------------------------|
| SPI payment timeout | the SPI mock compares the order's age with its clock |
| Charge due dates and expiry | the wallet's `cob`, and the SPI mock's `charge` for other banks' codes |
| Claim resolution and completion | the DICT mock; the wallet's "lapsed" check |
| MED reports, refunds and recoveries | the DICT mock's deadlines; the wallet's retry ages |
| Scheduled payments and Pix Automático | the wallet worker's sweeps: what is due today on the controlled clock |
| Night and daily limits, limit increases, velocity, risk | the wallet's ledger and payment services |

**Stays real:** certificates, signatures and CRLs, access tokens, request timeouts, how often the worker runs, and the
`DEFAULT now()` columns (the audit trail, ledger entry dates), so a moved clock does not rewrite when something was
really recorded. A forward jump ages everything at once: sweeps of stale reservations and unsent payments act sooner.

### Scenarios

`simulator/scenarios` holds named, versioned walks written in Go. The simulator runs them (its Scenarios tab, or
`make scenario NAME=...` with `make sim` up) and `make e2e` runs every one through the same code. Each starts and ends on
the real time, one at a time. What one creates keeps the dates of the moved clock, so on a database that stays it lists
as the newest until that date passes. The certificates of the simulated PKI keep real time, so their lifecycle tests still wait.

## Back office (phase 28)

`internal/backoffice` is the operators' HTTP API, served by `cmd/api` on its own port (`WALLET_BACKOFFICE_ADDR`, the
loopback by default) and only when `WALLET_BACKOFFICE_OPERATORS` lists operators. It is plain HTTP with a bearer token
per operator, enough for a machine-local tool; anything else needs TLS in front and the identity of phase 8.

| Action | Role |
|--------|------|
| Read the queues, disagree with a report, resend a refused book-transfer report | analyst |
| Agree with a report (the money goes back to the payer) | supervisor |

The API, `cmd/med` and `cmd/reports` call the same services, and the audit row is written by the store in the
transaction of the change, with `operator:<name>` or `cli` as the actor. The deadline of a report is 7 days after the
wallet learned of it; the gauge `wallet.med.reports.due` counts those with 2 days or less and those past it.

