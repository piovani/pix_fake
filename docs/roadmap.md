# Roadmap

What comes first and what depends on what. No dates.

```mermaid
flowchart LR
    P1["1. DICT mock<br/>Done"] --> P2["2. SPI mock<br/>Done"]
    P2 --> P3["3. Wallet<br/>Done"]
    P3 --> P4["4. MED<br/>Done"]
    P4 --> P5["5. Pix Offline<br/>Later"]
    P5 --> P6["6. More Pix products<br/>In progress"]
    P6 --> P7["7. Security testing<br/>Planned"]
    P7 --> P8["8. Real security<br/>Planned"]
    P8 --> P9["9. Key claims<br/>Planned"]
    P9 --> P10["10. API Pix completion<br/>Planned"]
    P10 --> P11["11. Simulator refresh<br/>Planned"]
    P11 --> P12["12. Wallet MCP server<br/>Planned"]
    P12 --> P13["13. SPI settlement<br/>Later"]
    P13 --> P14["14. Participants<br/>Later"]
    P14 --> P15["15. Production<br/>Later"]
    P15 --> P16["16. Open Finance / Internacional<br/>Later"]
    P4 --> P18["18. Payer limits<br/>Planned"]
    P4 --> P19["19. Idempotency and resilience<br/>Planned"]
    P4 --> P20["20. Statement, receipts, export<br/>Planned"]
    P20 --> P21["21. Contacts<br/>Planned"]
    P4 --> P22["22. Privacy and audit<br/>Planned"]
    P4 --> P23["23. Contract and test hardening<br/>Planned"]
    P18 --> P24["24. Payer risk signals<br/>Planned"]
    P4 --> P25["25. Time control and scenarios<br/>Planned"]
    P10 --> P26["26. API Pix conformance and client kit<br/>Planned"]
    P3 --> P27["27. Customers and accounts<br/>Planned"]
    P27 --> P8
    P22 --> P28["28. Back office<br/>Planned"]
    P22 --> P29["29. Data lifecycle<br/>Planned"]
    P4 --> P30["30. Performance baseline<br/>Planned"]
    P4 --> P31["31. Release engineering<br/>Planned"]
    P4 --> P32["32. Simulated PKI and certificates<br/>Planned"]
    P32 --> P8
```

| Phase | What | Status |
|-------|------|--------|
| 1 | DICT mock: Pix key directory | Done |
| 2 | SPI mock: instant payment settlement | Done |
| 3 | Wallet, its Pix integration and key reconciliation | Done |
| 4 | MED: infraction reports, refunds, funds recovery | Done |
| 5 | Pix Offline: paying with no internet | Later (no spec yet) |
| 6 | More Pix products: BR Code, charges, Pix Automático... | In progress (static and dynamic QR codes done) |
| 7 | Security testing: attack plan against the wallet and mocks | Planned |
| 8 | Real security: mTLS, ICP-Brasil, XML signatures, wallet auth | Planned |
| 9 | Key claims and portability in the DICT | Planned |
| 10 | API Pix completion: webhooks and devolutions | Planned |
| 11 | Simulator / control dashboard refresh | Planned |
| 12 | Wallet MCP server | Planned |
| 13 | SPI settlement and liquidity realism | Later |
| 14 | Multiple and indirect participants | Later |
| 15 | Production readiness and platform | Later |
| 16 | Open Finance (PISP) and Pix Internacional | Later |
| 18 | Payer-side limits: night, per transaction, daily | Planned |
| 19 | Idempotency of every state-changing call and chaos tests | Planned |
| 20 | Statement filters, receipts and export | Planned |
| 21 | Contacts (saved keys) | Planned |
| 22 | Privacy (masked logs) and audit trail | Planned |
| 23 | Contract and test hardening: fuzzing, spec drift | Planned |
| 24 | Payer risk signals: fraud markers, statistics, velocity | Planned |
| 25 | Time control and a scenario library | Planned |
| 26 | API Pix conformance to the official OpenAPI, and a client kit | Planned |
| 27 | Customers and accounts model (before phase 8) | Planned |
| 28 | Back office: MED queue and operations | Planned |
| 29 | Data lifecycle (LGPD): retention, export, anonymization | Planned |
| 30 | Performance baseline | Planned |
| 31 | Release engineering: images, versions, SBOM | Planned |
| 32 | Simulated PKI: production-like certificates, mTLS and XML signatures, at no cost | Planned |

Phase 17 (notification mock) is in [PR #18](https://github.com/piovani/pix_fake/pull/18); the numbers 18 and up were
chosen to not collide with it. Phases 18 to 32 are independent of each other and of phases 7 to 16, with these
exceptions: 21 after 20, 24 after 18, 26 after 10, 28 and 29 after 22. Phase 32 comes **before phase 8** and takes over
its certificate items. Phase 27 is meant to come **before phase 8**
(real authentication needs the customer model). Run one at a time. Phases 20 and 21 add reads and writes by account,
so run them after phase 27 (its `Authorize` hook) if possible, or ship them with a cross-account test (a customer must
not read another's data).

## Principles

- **Follow the Bacen contracts**: same paths, XML, field names and rules, so going live is a base URL change.
- **Follow the inconvenient rules too.** A payment between two customers of the same institution never touches the DICT
  or the SPI, but is reported afterwards ([architecture](architecture.md#payments-inside-the-wallet-book-transfer)).
- **Security is simplified on purpose**: no mTLS, no XML signatures.
- **Each mock is self-contained** (`mock/<name>/`: Go, `net/http`, PostgreSQL, its own seed) and keeps the spec it was
  built from in its `docs/`, with version and date.
- **Fixed, shared test data**: a key found in the DICT can be paid in the SPI.
- **Tests at three levels**: unit, PostgreSQL, end to end.

## Done

**1. DICT mock** ([README](../mock/dict/README.md)), DICT API v2.13.0: entries, `checkKeys`, the reconciliation (CIDs,
sync verifications, CID files and events), and the MED of phase 4.

**2. SPI mock** ([README](../mock/spi/README.md)), catalog 5.13 (`spi.5.13.2`): the pull model with long polling,
`pacs.008`/`pacs.002` in two phases with simulated banks, `pacs.004` returns, `trck.002` reports with `camt.025`
receipts. XML is checked against the official XSDs in contract tests. Closing test:
[`e2e/closing_test.go`](../e2e/closing_test.go).

**3. Wallet** ([README](../wallet/README.md)): keys, paying another bank, book transfers, receiving, returns both ways,
statement, account status and receive limit, the worker's sweeps, ops commands, and the reconciliation of its keys with
the DICT. Decisions:

- **Go + gRPC, modular monolith** (`ledger`, `pixkey`, `payment`, `med`, `pix`, `grpcapi`): modules never touch each
  other's tables, so they can be split later. Two processes: API and worker.
- **Ledger**: a balance per account with reservations, not double-entry. Centavos as integers.
- **pgx, no ORM**, so the money SQL is explicit (`UPDATE ... WHERE available_cents >= $1`). golang-migrate.
- **Independent of the mocks**: own module, database and tests. A boundary test fails if it imports a mock or
  hard-codes an endpoint.
- **Paying is two steps** (`ResolveKey`, `CreatePayment`), so the user sees the payee first; the resolution carries the
  `EndToEndId` and makes the payment idempotent.
- **No authentication yet.** The ISPB is fictional (`WALLET_ISPB`, default `99000001`).

**4. MED** (fraud handling, where the DICT API puts it): in `mock/dict` the infraction reports, fraud markers,
refunds, statistics, funds recovery (the `AUTOMATED` flow) and event notifications; in `mock/spi` the settled payments
told to the DICT and the MED returns (`pacs.004` `FR01` and `BE08`), closing test [`e2e/med_test.go`](../e2e/med_test.go);
in the wallet ([README](../wallet/README.md#med)) both sides. As the payee's participant it blocks the money reported,
analyses it (`cmd/med`) and answers the refunds with a return; as the payer's it contests a payment (`ContestService`)
with a report, or with a funds recovery that follows the money, and follows the DICT's event notifications.

**Environment and quality**: `make up`/`setup`/`e2e`/`coverage`; CI with lint, tidy, staticcheck, govulncheck,
generated code, unit, PostgreSQL and e2e tests (coverage floor 85%); Dependabot; contract tests; faults and a control API
in both mocks; the [integration guide](integration-guide.md); the simulator; OpenTelemetry with Grafana.

The Bacen specs were re-checked on 2026-11-25 (DICT API v2.13.0, SPI catalog 5.13, Interfaces manual 1.12). Re-check at
every new version.

## Phase 5: Pix Offline (later)

Paying by proximity when the payer has no internet. It is on the Bacen's agenda for 2026 and 2027, but no spec was
published yet (checked 2026-11-23), so this phase waits for one.

- [ ] Get the spec and keep it in the mock's `docs/`, with version and date
- [ ] Decide whether it extends `mock/spi` or becomes its own mock
- [ ] Wallet side

## Phase 6: More Pix products

- [x] Static QR codes (BR Code): the wallet makes and pays them; the SPI mock takes `QRES` and `QRDN` with the `TxId`
- [x] Dynamic QR codes: the wallet's API Pix (`/cob`, `/loc`, `/pix`) and its locations, signed (JWS); the SPI mock's
  simulated banks make charges too
- [ ] Pix charges
- [ ] Pix Automático
- [ ] Scheduled payments
- [ ] Pix Saque and Pix Troco

## Phase 7: Security testing (planned)

An authorized penetration test of the wallet and the mocks, run locally and in isolation, using
[The-Art-of-Hacking/h4cker](https://github.com/The-Art-of-Hacking/h4cker) as the methodology reference
(its `web-application-testing` API-security domains plus the application-logic and SSRF/SQLi material).
The full plan is in [`security/2026-12-05-plano-de-ataque.md`](security/2026-12-05-plano-de-ataque.md):
12 chapters (A–L) mapped to the nine API-security domains plus business logic, each anchored to a
file and line, with hypothesis, steps, tools, success criteria and expected mitigation. Nothing is
executed yet. Given the simplified security (no mTLS, no XML signatures), the point is not to rediscover
that, but to check that object-level authorization, the JWS/`jku` verification, the SSRF hardening, the
withdrawal limits and the charge-settlement races hold up.

- [ ] Wave 1 (high): BOLA/IDOR (gRPC and API Pix), QR forgery via JWS (`jku`), SSRF, participant spoofing (SPI/DICT)
- [ ] Wave 2 (high/medium): settlement races, withdrawal/change limits, double-spend, Pix Automático and Scheduled
- [ ] Wave 3 (medium): input validation and fuzzing, DoS/rate limiting, information disclosure, MED abuse
- [ ] Wave 4 (low/verify): SQLi (queries are parameterized — confirm), CORS and security headers
- [ ] Turn each confirmed finding into a `docs/reviews/` item (severity, file:line, repro, fix)

## Phase 8: Real security (planned)

Undo the simplifications that are "on purpose" today, so the security layer matches Bacen too and the
Phase 7 findings are closed. This flips the **"Security is simplified on purpose"** principle, so it keeps
a local-dev switch that still runs without certificates.

- [ ] mTLS between the wallet and the DICT/SPI (and between participants), replacing the header/path identity: **moved to phase 32**
- [ ] ICP-Brasil certificate chain validation (the real trust anchor): **moved to phase 32**, with a simulated chain
- [ ] XML digital signatures (XMLDSig) on the DICT and SPI messages: **moved to phase 32**
- [ ] OAuth 2.0 over mTLS on the API Pix, replacing the `X-Account-Id` stand-in
- [ ] Real authentication and object-level authorization in the wallet (closes the BOLA findings of phase 7)
- [ ] A local-dev switch to keep `make up`/`make sim` working without certificates (phase 32 builds it: `PKI_MODE=off`)

## Phase 9: Key claims and portability (planned)

Bring back the DICT claim flow left out to keep the mock lean. The first-version design is already written
down (see [Left out on purpose](#left-out-on-purpose)): its own service and repository, one open claim per
key (a partial unique index), `confirm` and `complete` each in one transaction, 7-day deadlines, no automatic
transitions, visible only to donor and claimer.

- [ ] Ownership claim (same person proving a key held elsewhere)
- [ ] Portability claim (moving a key between participants)
- [ ] Claim service and repository, isolated from the other DICT tables
- [ ] Wallet side: open, confirm, cancel and complete a claim; follow the DICT's notifications
- [ ] Closing e2e test, as the other phases have

## Phase 10: API Pix completion (planned)

Fill the gaps of the wallet's API Pix: today it has `/cob`, `/cobv`, `/loc` and `/pix` (read only). The two
missing pieces of the real contract are webhooks and devolutions.

- [ ] Webhooks: `PUT`/`GET`/`DELETE /api/v2/webhook/{chave}`, with delivery and retries
- [ ] Push to the receiver when a `cob`/`cobv` is paid (the notification the webhook carries)
- [ ] Devolutions through the API Pix: `PUT /api/v2/pix/{e2eid}/devolucao/{id}` and its `GET`
- [ ] Closing e2e test for both

## Phase 11: Simulator / control dashboard refresh (planned)

The simulator ([`simulator/`](../simulator)) is the control dashboard built to drive and watch every
situation in the dev environment. It has fallen behind the products added in phase 6 (and will fall behind
phases 8-10), so this phase brings it back in sync.

- [ ] Audit what is outdated against the current features (dynamic QR, charges, Pix Automático, scheduled payments, Pix Saque/Troco)
- [ ] Add the missing flows so every product can be driven and observed from the simulator
- [ ] Cover the new phase 8-10 flows (auth, claims, webhooks, devolutions) as they land
- [ ] Make "keep the simulator in sync with new products" part of each future phase's definition of done

## Phase 12: Wallet MCP server (planned)

Expose the wallet to AI agents through an MCP (Model Context Protocol) server, so an agent can read balances
and statements and drive Pix operations through well-defined tools.

- [ ] **Study how to build it** (design spike): which MCP SDK/transport, which wallet operations become tools, the auth model (tie into phase 8), read-only vs read-write boundaries, and the safety rules for money-moving tools
- [ ] Define the tool surface (e.g. balance, statement, keys, resolve key, create payment, charges)
- [ ] Implement the MCP server against the wallet's gRPC API / modules
- [ ] Guardrails: confirmation and limits for any tool that moves money
- [ ] Tests and an example agent session

## Phase 13: SPI settlement and liquidity realism (later)

Model the settlement the mock skips today ("No real settlement or liquidity"). Big, so it waits until the
core is solid.

- [ ] PI accounts (Conta PI): a balance per participant
- [ ] Settlement with liquidity limits (LDL) and settlement windows
- [ ] End-of-day and reconciliation of the PI accounts
- [ ] Queue or reject payments that exceed available liquidity

## Phase 14: Multiple and indirect participants (later)

Today there is a single fictional ISPB. Bring back the indirect participants left out on purpose and a real
directory of institutions.

- [ ] A directory of several direct participants
- [ ] Indirect participants settling through a direct one
- [ ] Flows that cross real institution boundaries, not one ISPB

## Phase 15: Production readiness and platform (later)

Today it is docker-compose only. This phase is the operational side, not a Pix product.

- [ ] Kubernetes/Helm, high availability and secrets management
- [ ] Disaster recovery
- [ ] Load testing at Pix-scale throughput, plus chaos and resilience testing

## Phase 16: Open Finance (PISP) and Pix Internacional (later)

On the Bacen's agenda but with incomplete specs, so this waits like phase 5.

- [ ] Open Finance payment initiation (PISP), the wallet as initiator
- [ ] Pix Internacional (cross-border), once a spec is published

## How to run phases 18 to 32 (a guide for a smaller model)

Phases 18 to 32 are cut into steps small enough to give to a cheaper model, one step per branch and per pull request.
Steps tagged **[judgment]** need a design decision or an audit: give them to a stronger model, or review the result
carefully. Untagged steps are mechanical once the earlier steps are in.

Rules for every step:

- Read the files the step lists before changing anything. If a file, function or table the step names does not exist,
  stop and report instead of inventing a replacement.
- Touch only what the step lists. A new need found on the way becomes a note in the pull request, not code.
- Follow the neighbouring code: same package layout, `pgx` with explicit SQL, no ORM, centavos as integers, a clock
  injected as the `now` field the services already have (never `time.Now()` in the logic), errors as the module's
  existing gRPC status codes.
- A migration is a pair (`.up.sql` and `.down.sql`) with the next free number of the wallet's `migrations/` folder
  (check it after the open pull requests merge, the numbers move).
- A change in a `.proto` needs `make proto-check` (it needs `protoc`) and the regenerated `wallet/gen`.
- Tests are part of the step: unit tests, PostgreSQL tests for SQL and an end-to-end test in `wallet/e2e/` when a
  user-visible flow changes. A bug found gets a test that fails without the fix.
- Before the pull request: `make lint tidy staticcheck vuln test`, plus `make test-integration` (Docker, stop
  `make setup` first) whenever SQL changed, plus `make e2e` for a flow.
- Update the module README and, when the step adds a user-visible flow, the simulator (phase 11 keeps the full list).
- Done means: the "Done when" line holds, the commands above pass, and the checkbox here is ticked in the same pull
  request.

Prompt template for a step: "Do step X.Y of docs/roadmap.md. Follow 'How to run phases 18 to 32'. Do not start the
next step."

## Phase 18: Payer-side limits (planned)

Today the wallet has only a **receive** limit (`ledger.Account.ReceiveLimitCents`, checked in
`wallet/internal/payment/receive.go`, set by `Ledger.SetReceiveLimit` and `cmd/accounts`). The Bacen requires the
payer's institution to limit what a customer sends, with a lower limit at night and the customer choosing their own
values. Nothing limits a payment today.

- [ ] **18.1 [judgment] Spec check.** Read the Bacen rules on Pix limits (night period, per transaction, daily,
  the delay before an increase takes effect, the cases the limit does not apply to, such as a return). Write the
  summary with source, version and date in `wallet/docs/limits.md`. Defaults become config (`wallet/internal/platform/config`),
  never constants, because the Bacen changes them. Done when: the file lists every rule the next steps implement and
  every rule they skip, with the reason.
- [ ] **18.2 Schema and ledger.** Migration: nullable `per_transaction_limit_cents`, `daily_limit_cents`,
  `night_limit_cents` on `accounts` (null = the config default), and a `limit_changes` table (account, kind, new value,
  `effective_at`, `applied_at`) for increases that wait. Ledger methods beside `SetReceiveLimit` in
  `wallet/internal/ledger/ledger.go`: read the limits, set one (a decrease is immediate, an increase is queued). Done
  when: PostgreSQL tests cover set, read, decrease, queued increase and the "0 or null means default" rule.
- [ ] **18.3 Enforcement.** One function that answers "may this account send `n` cents now", used by every path that
  sends money: `payment.go` (Pix), `book.go` (transfers inside the wallet), and whatever `schedule` and the Pix
  Automático debit call (check that they go through the same function; if one does not, route it, do not copy the
  check). The daily total sums the payments of the account in the calendar day of America/Sao_Paulo that are not failed
  or returned. The check runs **in the same transaction** that reserves the balance, so two concurrent payments cannot
  both pass. Returns and MED refunds are not limited. Failure is `FAILED_PRECONDITION` with a reason that says which
  limit. Done when: unit tests for each limit and the night boundary (19:59, 20:00, 05:59, 06:00), a PostgreSQL test
  with concurrent payments that overshoot the daily limit (exactly the allowed ones succeed), and a test per path.
- [ ] **18.4 Worker sweep.** The worker applies the queued increases whose `effective_at` passed (look at how
  `cmd/worker` registers its other sweeps). Done when: a test with a fake clock moves an increase from queued to
  applied, once, even when the sweep runs twice.
- [ ] **18.5 API.** `GetLimits` and `SetLimits` in `account.proto`, handlers in `wallet/internal/grpcapi`, `cmd/accounts`
  commands to set them, seed with sensible values. Done when: gRPC tests (including another account's ID being refused),
  and an end-to-end test `wallet/e2e/limits_test.go` for: paying above the limit fails, paying at night fails, raising
  the limit waits, lowering it is immediate.

## Phase 19: Idempotency and resilience (planned)

`CreatePayment` is idempotent through the resolution (`resolution_id`, which carries the `EndToEndId`). Other
state-changing calls may not be: a client that retries after a timeout could create two of them. And no test shows what
happens to the money when a process dies halfway.

- [ ] **19.1 [judgment] Audit.** List every RPC in `wallet/api/proto/wallet/v1/*.proto` that changes state
  (`CreatePayment`, `ReturnPayment`, `SchedulePayment`, `ContestPayment`, `RegisterKey`, `RemoveKey`, the QR code
  creations, the schedules...) and, for each, what a repeated call does today: same result, an error, or a duplicate.
  Put the table in `wallet/README.md`. Done when: every state-changing RPC has a row, and each duplicate is a proven
  one (point to the test or write one that shows it, marked as failing until 19.2).
- [ ] **19.2 Idempotency keys.** For the RPCs the audit marked as duplicating: an optional `idempotency_key` field in
  the request, and a table `idempotency_keys` (account, key, rpc, request hash, response, created) unique on
  (account, key, rpc). Same key and same request returns the stored response; same key and a different request is
  `ALREADY_EXISTS`; no key behaves as today. The worker purges rows older than a configurable TTL (default 24 h). One
  helper in `wallet/internal/platform`, used by the handlers. Done when: a test per marked RPC (repeat = same response,
  one effect), a test for the mismatch, a test for the purge.
- [ ] **19.3 [judgment] Chaos tests.** `wallet/e2e/chaos_test.go`, on the faults the mocks already have (control API,
  see the mock READMEs) and by stopping the wallet processes. Scenarios: the SPI is down when a payment is sent; the SPI
  answers after the wallet restarted; the DICT is down while a key is resolved and while a key is registered; the API
  process is killed after the balance is reserved and before the message goes out. Each scenario ends with the same
  question: did the worker settle or release the reservation, and was the customer debited exactly once. Done when:
  every scenario passes or has a bug item in `docs/reviews/` with the reproduction.
- [ ] **19.4 Balance invariant.** A `reports balance-check` command (in `wallet/cmd/reports`) that fails when any
  account has negative available, a reservation without an open payment, or a payment settled without a debit. The chaos
  tests call it at the end. Done when: tests with a deliberately broken row show each of the three findings.

## Phase 20: Statement filters, receipts and export (planned)

`GetStatement` already paginates (`page_size`, `page_token`). It cannot filter, there is no receipt for a payment, and
nothing leaves the wallet as a file.

- [ ] **20.1 Filters.** `from`, `to`, direction (in or out) and kind (Pix, transfer, return, charge) in
  `GetStatementRequest`, applied in `wallet/internal/payment/statement.go`, with the index the query needs (migration)
  and a page token that stays valid with the filters. Done when: tests for each filter alone and combined, the page
  token across a filter change is refused, and an `EXPLAIN` in the PostgreSQL test shows the index is used for the date range.
- [ ] **20.2 [judgment] Receipt.** `GetReceipt(payment_id)`: a structured message with the `EndToEndId`, payer and
  payee names, tax ids partially masked as the Bacen shows them (`***.123.456-**`), amount, message, timestamps and
  final status. A PDF is not part of this step. Only the payer or the payee account can read it. Done when: tests for a
  sent, a received, a returned and a failed payment, and a cross-account test that is refused.
- [ ] **20.3 Export.** A CSV of the statement with the same filters, as a `reports statement <account> --from --to`
  command (look at how `reports list` is built in `wallet/cmd/reports/main.go`). Amounts in decimal reais with two
  places, dates in RFC 3339. Done when: a golden-file test, and a test that a cell starting with `=`, `+`, `-` or `@`
  is escaped (spreadsheet injection).

## Phase 21: Contacts (planned)

Saved keys, so a customer pays someone again without typing the key. After phase 20.

- [ ] **21.1 Schema and module.** `contacts` (account, id, nickname, key value, key type, created), unique on
  (account, key value), at most a configurable number per account (default 200). A small module `contact`, like
  `pixkey` (own repository, no access to other modules' tables). It stores the key, never the holder's name or tax id,
  because those go stale. Done when: PostgreSQL tests for add, duplicate, list, remove and the cap.
- [ ] **21.2 API.** `AddContact`, `ListContacts`, `RemoveContact` in a new `contact.proto`, handlers in `grpcapi`.
  Paying a contact is `ResolveKey` with the stored key: no new payment path. Done when: gRPC tests, a cross-account
  test (cannot list or remove another account's contact), and an end-to-end test that adds a contact, resolves it and
  pays.

## Phase 22: Privacy and audit (planned)

Logs and spans may carry tax ids, key values and names. The wallet and the mocks hold that data on purpose (they are
mocks of regulated systems), but a log line should not.

- [ ] **22.1 [judgment] Inventory.** Find every `slog` call and every span attribute in `wallet/` and `mock/` that can
  carry a tax id, a key, a name, an e-mail or a phone (`wallet/internal/platform/telemetry` and the `otel.go` files
  are the start). Table in `docs/security/` with: place, field, decision (mask, drop, keep and why). Done when: the table
  covers every logging and tracing call.
- [ ] **22.2 Masking.** One package with a function per kind (tax id, e-mail, phone, random key, name), used at every
  place the inventory marked. Done when: unit tests per function and edge cases (empty, short, non-ASCII), and an
  end-to-end test that runs the main flows with captured logs and fails if the output has a full CPF (11 digits) or
  CNPJ (14 digits) from the seed.
- [ ] **22.3 Audit trail.** Append-only `audit_log` (account, actor, action, subject id, time, details without personal
  data), written **in the same transaction** as the change for: key registered and removed, payment created, limit
  changed, contest opened, schedule created and cancelled. Only inserts are granted in the code (no update or delete
  method exists). An ops command `reports audit <account>` lists it. Done when: a test per action, and a test that a
  rolled-back change leaves no audit row.

## Phase 23: Contract and test hardening (planned)

Fuzzing already exists for `brcode`, `jws` and `pixapi`. The XML parsers, which take whatever a participant sends, have
none, and the Bacen spec versions are re-checked by hand.

- [ ] **23.1 Fuzz the XML parsers.** `Fuzz*` tests with seeds taken from the existing test data for the parsers in
  `mock/spi/internal/iso` (`ParsePacs002`, `ParsePacs004`, `ParseAdmi002` and the others there), the DICT's XML
  handlers in `mock/dict`, and the wallet's `wallet/internal/pix` readers (`spi_wire.go`, `dict_types.go`). The property
  is: never panics, and when it parses, formatting and parsing again gives the same value. Done when: each parser has a
  fuzz test that ran 60 seconds without a crash, and any crash found is fixed with a regression case in the corpus.
- [ ] **23.2 `make fuzz` and a nightly job.** A target that runs every fuzz test for a configurable time (default
  20 s each), and a scheduled workflow (not on pull requests) that runs it and uploads any new corpus entry as an
  artifact. Done when: the target works locally and the workflow file passes `actionlint` (or the CI lint already used).
- [ ] **23.3 Spec register.** `docs/specs.md`: one row per Bacen document the project follows (name, version, date
  checked, URL, which folder uses it), replacing the dates now scattered in the READMEs, which then point to it. A
  monthly scheduled workflow opens an issue "re-check the Bacen specs" listing the file (no scraping: the Bacen site
  blocks automated clients). Done when: the file is complete against the mock READMEs and the workflow runs by hand
  (`workflow_dispatch`).
- [ ] **23.4 Race detector everywhere.** `make test` runs with `-race`; check that the PostgreSQL tests
  (`test-integration`) and the end-to-end run do too, and add it where it is missing, fixing the races it finds.
  Done when: all three run with `-race` in CI, green.

## Phase 24: Payer risk signals (planned)

The DICT mock already keeps fraud markers and statistics (`POST /fraud-markers`, `GET /persons/{TaxIdNumber}/statistics`,
`GET /entries/{Key}/statistics`, and `getEntry` with `IncludeStatistics=true`), but the wallet never reads them, so a
customer pays a key with a fraud marker as if nothing was known. After phase 18, so it reuses its payment checks.

- [ ] **24.1 [judgment] Rules.** Decide which signals the wallet acts on and how: a fraud marker on the payee, a key
  registered very recently, a high count of rejected or reported payments, an amount far above the payer's usual, and
  many payments in a short window (velocity). For each: warn, ask for confirmation, or refuse. Write the table in
  `wallet/docs/risk.md` with the DICT field each one comes from. Done when: every rule has a source field, a decision
  and a configurable threshold.
- [ ] **24.2 Read the DICT signals.** `ResolveKey` asks the DICT with `IncludeStatistics=true` (see
  `wallet/internal/pix/dict.go`) and keeps the numbers in the resolution; no extra call per payment. The decision is
  not stored in the DICT types: a small `risk` function takes the statistics and the payer's history and returns a
  verdict. Done when: unit tests per rule at the threshold boundary, and the DICT being down gives the documented
  fallback (default: allow and log), tested.
- [ ] **24.3 API.** `ResolveKeyResponse` gains `risk` (level and reasons), `CreatePayment` takes an explicit
  `acknowledge_risk` for the "confirm" level and refuses the "refuse" level. Same for `ResolveQRCode`. Done when: gRPC
  tests for each level and an end-to-end test where the seed has a key with a fraud marker created through the DICT
  control API: the payment is refused, then allowed after the marker is cancelled.
- [ ] **24.4 Velocity.** Count of payments per account per window in one SQL query (index on account and time),
  checked in the same transaction as the limits of phase 18. Done when: a PostgreSQL test with concurrent payments, as
  in 18.3.

## Phase 25: Time control and scenario library (planned)

Pix Automático, scheduled payments, limits (night, daily), charge due dates and MED deadlines all depend on the clock.
Tests wait for real time or inject a clock in unit tests only, and no mock can be told that "tomorrow" has come.

- [ ] **25.1 [judgment] Design.** One way to move time in the whole environment: a control endpoint in each mock
  (`POST /mock/clock` with a fixed instant or an offset, `DELETE` to go back to the real clock), and the same for the
  wallet processes through an env var read at startup plus an ops command. Decide whether the wallet takes the time from
  the mocks or has its own. Write it in `docs/architecture.md`. Done when: the doc answers how each deadline kind
  (SPI timeouts, charge due dates, claim and MED deadlines, schedule sweeps) sees the controlled time.
- [ ] **25.2 Mock clocks.** The `now` already injected in the services reads the controlled clock, in `mock/dict` and
  `mock/spi` (the `charge` package already has `Today`). Done when: control API tests, and `make reset` also puts the
  clock back.
- [ ] **25.3 Wallet clock.** The same for `cmd/api` and `cmd/worker` (the `now` field each service has), with a clear
  failure when a controlled clock is set outside the dev environment (a config flag that is off by default). Done
  when: tests that move the clock and see a schedule and a limit change react.
- [ ] **25.4 Scenarios.** A `scenarios/` folder of named, versioned scripts (JSON or Go) the simulator and the e2e
  tests both run: "scheduled payment on a holiday", "Pix Automático without balance, then with", "contest then funds
  recovery", "night limit". A `make scenario NAME=...` target and a list in the simulator. Done when: every scenario
  runs green on `make e2e` and is listed in the simulator.
- [ ] **25.5 Remove sleeps.** The end-to-end tests use waits and polling in several places (`wallet/e2e`); replace them
  with clock moves where the wait was for time to pass. Done when: no `time.Sleep` for business time is left in
  `wallet/e2e`.

## Phase 26: API Pix conformance and client kit (planned)

The official OpenAPI of the API Pix (`wallet/docs/api-pix/openapi-2.10.0.yaml`) is only mentioned in docs; no test checks
the wallet against it. After phase 10, so webhooks and devolutions are in the check too.

- [ ] **26.1 Contract test.** Every response of the wallet's `/api/v2` routes, in the existing tests, is validated
  against the schema of that operation (an OpenAPI validator library already in `go.mod` of some module, or the one the
  project picks, with the reason in the PR). Done when: the test fails on a renamed field or a wrong type, and a list
  of the operations not yet covered is printed.
- [ ] **26.2 Fix the gaps.** Each difference the test finds becomes a fix or an entry in "Left out on purpose" with the
  reason. Done when: the uncovered list is empty or explained.
- [ ] **26.3 Version register.** The API Pix version moves into `docs/specs.md` (phase 23.3), and a re-check names the
  OpenAPI file to compare. Done when: the file has the row.
- [ ] **26.4 Client kit.** A Postman collection of the wallet's API Pix and gRPC examples (a `docs/examples/` folder
  with `curl` and `grpcurl` for each flow of the integration guide), kept running by a CI job that runs them against
  `make up`. Done when: the job is green and a broken example fails it.

## Phase 27: Customers and accounts model (planned)

The wallet has accounts that carry the holder (`holder_name`, `tax_id` in `accounts`). There is no customer, so no one
person with two accounts, no joint account and no company with people allowed to act for it. Phase 8 needs this to say
who is authenticated and what they may do, so it comes first.

- [ ] **27.1 [judgment] Model.** Decide: `customers` (a person or a company), `accounts` owned by one or more customers
  (joint), and `access` (who may act on an account and with what role: owner, delegate with limits, read only). Keys
  stay tied to an account. Write the decision and what happens to the existing rows in `docs/architecture.md`. Done
  when: the migration path from the current table is written, with the rollback.
- [ ] **27.2 Migration.** New tables, existing accounts become one customer each with an `owner` access, the old
  columns stay until 27.4. Done when: a PostgreSQL test migrates a database filled with the old shape and every account
  has exactly one customer and one owner access.
- [ ] **27.3 Module.** A `customer` module (own repository, no access to other modules' tables) with create, read,
  link account, grant and revoke access. The ledger reads the holder through it. Done when: unit and PostgreSQL tests,
  including a joint account and a delegate.
- [ ] **27.4 Use it.** `ResolveKey` and the statement show the holder from the customer, the seed creates customers
  and a joint account and a company, and the old columns are dropped in a later migration. Done when: all existing
  tests pass without edits to their expectations (if one needs an edit, the PR says why), and an end-to-end test pays
  from and to a joint account.
- [ ] **27.5 Authorization hook.** One function `Authorize(ctx, actor, account, action)` in the module, returning
  allow or deny from the `access` table, called by every gRPC handler that takes an `account_id` (the handlers listed
  in `wallet/internal/grpcapi`). No authentication yet: the actor still comes from the stand-in. Done when: every
  handler has a test of an actor without access being refused, which phase 8 and the BOLA tests of phase 7 reuse.

## Phase 28: Back office (planned)

The analysis of MED reports is the CLI `cmd/med` (`list`, `agree`, `disagree`), and report resend is `cmd/reports`. An
operator has no single place to see what needs a decision. After phase 22, so every action is audited.

- [ ] **28.1 Operator API.** HTTP endpoints, separate from the customer's gRPC and on another port, for: the queue of
  reports under analysis with the blocked amount and the deadline, agree and disagree, the book transfers whose report
  the SPI refused and their resend, accounts in a blocked state. Each action writes the audit row of 22.3 with the
  operator. Done when: handler tests, and the CLIs call the same functions (no duplicated logic).
- [ ] **28.2 Operator identity.** A simple operator list in config with a role each (analyst, supervisor); a refusal
  of a supervisor-only action by an analyst. Real authentication stays with phase 8. Done when: tests per role.
- [ ] **28.3 Screens.** A back-office page in the simulator (or beside it), with the queue and the actions, following
  the existing page's style. Done when: the page drives an end-to-end MED case from report to closed.
- [ ] **28.4 Deadline alerts.** A metric and a Grafana panel for reports near the MED's response deadline, in the
  existing `monitoring/dashboards`. Done when: a test of the metric with a fake clock, and the dashboard file lints.

## Phase 29: Data lifecycle (planned)

How long personal data stays and how a person gets it or loses it, as an actual rule in code. After phase 22.

- [ ] **29.1 [judgment] Policy.** Per table with personal data (accounts, customers, contacts, payments, the audit
  log, the DICT and SPI mocks' own data): retention period, what is anonymized and what is kept for the Pix's own
  record-keeping duties. Write it in `docs/security/`. Done when: every table with personal data has a row.
- [ ] **29.2 Export.** `reports export-customer <id>` (a JSON file with the customer's own data: accounts, keys,
  contacts, payments with the other party's data masked). Done when: a golden-file test and a test that nothing of
  another customer is in the file.
- [ ] **29.3 Anonymize and retention sweep.** A worker sweep that anonymizes what the policy says after its period
  (names and tax ids replaced, amounts and dates kept) and never touches rows still needed by an open payment, MED
  case or charge. Done when: tests with a fake clock, an open-case row left alone, and running the sweep twice changing
  nothing the second time.

## Phase 30: Performance baseline (planned)

Phase 15 asks for Pix-scale load. Before that, a small repeatable measurement tells whether a change made things
slower.

- [ ] **30.1 Scenarios.** A `load/` folder with k6 (or the Go tool the project prefers, with the reason) scripts for
  the wallet's hot paths: resolve a key, pay (book transfer and through the SPI), read the statement, create a `cob`.
  Seeded accounts with balance. Done when: each script runs for 60 seconds against `make up` and prints latency
  percentiles and the error rate.
- [ ] **30.2 Baseline file.** The numbers of one reference run in `docs/performance.md` with the machine and the
  date, and a `make load` target. Done when: the doc says how to repeat it.
- [ ] **30.3 Regression gate.** A manual or scheduled workflow (not on pull requests) that runs it and fails when p95
  is more than a configurable percentage above the baseline. Done when: the workflow runs by hand.
- [ ] **30.4 Fix the first bottleneck.** The first run will show one; fix it (an index, a lock, a missing batch) with
  a before and after. Done when: the doc has both numbers.

## Phase 31: Release engineering (planned)

Today the mocks have a Dockerfile each (`mock/dict`, `mock/spi`) but the wallet has none and nothing is versioned or
published. This matters when other teams run the mocks as their own test environment.

- [ ] **31.1 Wallet Dockerfile.** `wallet/Dockerfile` for `cmd/api`, `cmd/worker` and the ops commands, small and
  non-root like the mocks', and the wallet in `docker-compose.yml` as an option beside the mocks. Done when: `docker
  compose up` runs the wallet and `make check` passes against it.
- [ ] **31.2 Versioning.** Semantic version tags per component (`dict/vX.Y.Z`, `spi/vX.Y.Z`, `wallet/vX.Y.Z`) and a
  `CHANGELOG.md` written from the pull requests. Done when: the release rule is in `CONTRIBUTING` or the README.
- [ ] **31.3 Publish.** A workflow that on a tag builds the images, scans them (Trivy or the project's scanner),
  generates an SBOM and pushes to the GitHub registry. Done when: a tag on a fork runs it green (the real push may be
  skipped without credentials, and says so).
- [ ] **31.4 Consumer guide.** In the integration guide, how another project runs only the mocks from the published
  images with the seed and the control API. Done when: the commands in it were run from an empty folder.

## Phase 32: Simulated PKI, production-like certificates (planned)

Production Pix is secured in three layers (Manual de Segurança do SFN, Vol. II, v6.01, 2026-11-09): **mTLS** over the
RSFN (TLS 1.2 or later, `ECDHE-RSA-AES-128-GCM-SHA256` at least, certificates on both sides), **XMLDSig** on every SPI
and DICT message (exclusive c14n, SHA-256, RSA-SHA256, signer identified by issuer and serial) and **ICP-Brasil
certificates in the SPB standard, one per purpose** (`CERTPIC` for the channel, `CERTPIA` for message signing,
`CERTQRC` for the dynamic QR code sites), sent through the STA, activated by the Bacen after up to 7 days, and
deactivated automatically 24 hours before they expire. This project does none of it: the caller is a header or a path
segment, and the SPI's `Sgntr` is empty. Phase 8 listed it as "later"; this phase is the work, and it moves out of
phase 8 everything about certificates.

**Nothing here costs money or needs the Bacen.** A real ICP-Brasil certificate, homologation, the RSFN, the STA and the
SPB-Web are paid, regulated or closed. The project builds a **simulated** chain with Go's standard library
(`crypto/x509`), keeps the same shape (a root, an intermediate, one certificate per purpose and participant) and
simulates the services around it (STA, SPB-Web, the Bacen's own certificates). Rules that keep it honest:

- Every simulated authority has `SIMULATED - NOT ICP-BRASIL` in its subject name, so no certificate can pass for a real
  one. The simulated root is never trusted outside this project.
- The private keys are generated at `make setup`/`make pki` time into a git-ignored folder, never committed.
- `PKI_MODE=off` keeps today's behaviour (header and path identity, no signatures), so `make up` and the simulator work
  without certificates, and every existing test must pass in both modes.
- Where the real profile is not public or was not read, the project makes a choice, writes it as a choice in
  `docs/security/pki-profile.md`, and does not claim it is the Bacen's.
- Not read yet, to read in 32.1: Manual de Segurança do SFN **Vol. I** (the SPB certificate profile), the DICT's own
  signing flow (the Vol. II sections after 3.2), the SPI errors for an invalid signature, and the Manual de Redes.

Decisions that apply to the whole phase:

- **Where the code lives.** The modules are self-contained (`mock/dict`, `mock/spi`, `wallet`), and each Docker build
  uses its own folder as context, so a shared Go module referenced with `replace` would not build in the images.
  Either the XML signature code is copied per module (and kept equal by a test), or the compose build contexts move to
  the repository root. Decided in 32.5.
- **Hostnames.** The real Pix host is `*.pi.rsfn.net.br` and the participant must check it in the CN. The simulation
  uses a reserved domain, `pi.rsfn.test` (configurable), with the compose service names as aliases, and `localhost` in
  the SAN for runs on the host. It never uses a real domain.

- [ ] **32.1 [judgment] Profile and gap list.** Read the documents listed above. Write `docs/security/pki-profile.md`
  with: per certificate (`CERTPIC`, `CERTPIA`, `CERTQRC`, the Bacen's channel and signing certificates, the JWS one)
  the key type and size, key usage, extended key usage, validity, subject fields and where the participant's ISPB is
  carried; the chain depth; what the simulation copies and what it chooses on its own (marked as such). Include the
  list of Vol. II sections that become tests. Done when: every number in the later steps has a source line or a
  "chosen here" mark.
- [ ] **32.2 The `pki` tool.** A Go command in its own module, `pki/`, standard library only, no network:
  `pki init` (simulated root and "AC SPB" intermediate), `pki csr` (the participant makes the key and the request, so
  the private key never leaves it), `pki sign` (the simulated authority issues from a request), `pki issue` (both in
  one for the seed and tests: `--type pic|pia|qrc|jws|bc-channel|bc-sign`, `--ispb`, `--not-before`, `--not-after`),
  `pki revoke`, and `pki list`. Output PEM in `.pki/` (git-ignored). Targets `make pki` and `make pki-clean`, and
  `make setup` runs `make pki` first. Deliberately bad certificates for the tests: expired, not yet valid, wrong
  usage, wrong chain. Done when: tests check each issued type with `x509.Verify` against the chain and its key usages,
  a `pic` cannot verify as a `pia`, and the bad ones fail for the stated reason.
- [ ] **32.3 STA and registry mock.** A new mock, `mock/sta` (own module, PostgreSQL and seed, as the others),
  standing in for what the Bacen runs beside the SPI. It takes a certificate upload by purpose code (`CPIC`, `CPIA`,
  `CQRC`) and applies the Vol. II 5.2 rules: PEM, no chain, no private key, valid chain and usage for the purpose. It
  answers with the same states as the manual ("Arquivo aceito" / "Certificado digital aceito e ativado"), activates
  after a delay (default instant in dev, `7d` as an option, read from the clock of phase 25 when it exists), and
  deactivates every certificate 24 hours before it expires. It keeps the participants' registered IPs (Vol. II 2.1)
  and publishes: the active certificates per participant, the Bacen's own, and the deactivations. A control API like
  the other mocks (reset, move a certificate's state, faults). Done when: tests for each upload rule, each state, the
  activation delay and the 24-hour rule with a fake clock. Alternative to weigh in the PR: put the registry inside
  `mock/spi`; it is smaller but the DICT would then depend on the SPI.
- [ ] **32.4 mTLS in the mocks.** `mock/dict` and `mock/spi` serve TLS 1.2 or later and require a client certificate
  (`RequireAndVerifyClientCert`), checked against the simulated chain **and** the registry (active, purpose `CERTPIC`,
  not deactivated), with at least the suite above. The caller's ISPB comes from the certificate, and a different ISPB in
  the header (`X-Participant-ISPB`) or in the path `{ispb}` is `403`: the spoofing of phase 7 stops working. The
  allowed IP list of 32.3 is enforced too. `/healthz` and the control API move to a separate plain listener inside the
  container (compose healthchecks keep working). The simulated banks inside `mock/spi` get their own certificates from
  the seed. Done when: tests for no certificate, wrong chain, wrong purpose, expired, deactivated, ISPB mismatch and IP
  not allowed, plus `PKI_MODE=off` unchanged.
- [ ] **32.5 [judgment] XML signature spike.** Go's standard library has no XMLDSig. Choose between a maintained open
  source library (check that it supports exclusive c14n, RSA-SHA256, several `Reference` with enveloped-signature
  transforms and the Pix's detached `AppHdr` and `Document` layout, with the licence and maintenance checked) and a
  small implementation of exactly the profile. Also decide where the code lives (decision above). Done when: a throwaway
  test signs and verifies the manual's example `pacs.008` (section 3.2) and rejects it after one changed byte, in the
  chosen approach, and the decision and the rejected option are written in the PR.
- [ ] **32.6 Sign and verify SPI messages.** The signing and verifying code of 32.5, used by the wallet (signs what it
  sends with its `CERTPIA`, verifies what the SPI forwards), by `mock/spi` (verifies the sender, signs what it sends
  with the Bacen's signing certificate, including the simulated banks with their own keys) and `Sgntr` filled in.
  The verifier checks: digests, signature, the signer's certificate by issuer and serial in the registry, purpose
  `CERTPIA`, not deactivated, and that the signer's ISPB is the message's sender. Rejection follows the SPI's own error
  (found in 32.1). Done when: tests for each failed check, the XSD contract tests still pass with a signature present,
  and an end-to-end payment signed in both directions.
- [ ] **32.7 Sign and verify DICT messages.** The same for the DICT, in its own layout (read in 32.1), in `mock/dict`
  and in the wallet's DICT client, including the MED and reconciliation calls. Done when: the same failure tests as
  32.6 and the e2e flows (keys, MED, reconciliation) green with signatures on.
- [ ] **32.8 The wallet's client side.** The HTTP clients of the wallet (SPI, DICT) present its `CERTPIC`, and check the
  server as the manual says (5.4.3): the chain, the host in the CN, not expired, accepting **more than one** active
  certificate from the Bacen. Keys and certificates are read from files (paths in config), reloaded without restart when
  the file changes. An ops command `cmd/certs` shows what the wallet has, when each expires and what the registry says.
  Done when: tests for a server with the wrong host, an expired one, a second active one, and a reload.
- [ ] **32.9 QR code sites and the JWS certificate.** Dynamic QR code locations are served over HTTPS with a `CERTQRC`
  like certificate (a "-h" suffix on the homologation host, no wildcard, 5.1) and the JWS carries `x5c` with the whole
  chain (and `x5t`), as 5.1 and 4.2 ask. The wallet's JWS check (today without `x5t`) validates the chain against the
  simulated public authority, not only the key at `jku`. Done when: tests for a wrong chain, a wildcard host, a
  missing `x5c`, and an end-to-end dynamic QR code payment.
- [ ] **32.10 Lifecycle scenarios.** In the STA mock's control API and the simulator, and as the named scenarios of
  phase 25 when they exist: rotation of a participant's certificate with both active at once; a certificate expiring
  and being deactivated 24 hours before; the Bacen activating a new channel or signing certificate one site at a time
  after a notice of at least 7 days; a revoked certificate (the mocks read the deactivations from the registry, there
  is no online CRL or OCSP, as in 5.6); a participant's certificate uploaded with the wrong purpose. Done when: an e2e
  test per scenario, and each leaves the wallet paying again after the fix.
- [ ] **32.11 Failure injection for signatures.** Faults in both mocks' control APIs for: the signature removed, the
  digest altered, the content changed after signing, the wrong signer, the expired signer; and a test client (in `e2e/`)
  that sends such messages. Done when: each fault is refused as the profile says and shows in the metrics.
- [ ] **32.12 Docs, simulator and CI.** Remove the "no mTLS / no signatures" lines (`docs/architecture.md`,
  `docs/integration-guide.md`, `mock/dict/README.md`, `mock/spi/README.md`, `wallet/README.md`) and replace them with how
  the simulation works and how to turn it off. The simulator shows each participant's certificates and their state.
  The integration guide gets a section for a client that connects to the mocks with its own certificate (using the
  `pki` tool, and `openssl` commands as the manual route). CI runs the end-to-end tests in both modes. Done when: the
  closing tests (`e2e/closing_test.go`, `e2e/med_test.go`) pass with `PKI_MODE=on` and `off` in CI, and a grep for
  "no mTLS" in the docs finds nothing stale.

## Left out on purpose

| Item | Why |
|------|-----|
| Claims (ownership, portability) | Not needed to pay or receive |
| Rate-limit policies | Failure simulation covers the `429` case |
| Pix Parcelado, Pix Garantido | On the Bacen's agenda but no spec checked yet; they wait for one like phases 5 and 16 |
| Reconciliation with SPI statements | Same: the spec was not checked; phase 13 is where it would come in |
| Real ICP-Brasil certificates, Bacen homologation, RSFN | Paid, regulated or closed; phase 32 simulates the chain and the services around it |
| Online certificate revocation checks (CRL, OCSP) | The Pix does not do them either (Vol. II 5.6); revocation comes from the registry |
| Receipts as PDF | The structured receipt (phase 20) is what a front end needs; a PDF is presentation |
| Indirect participants | Only direct participants exist |

If claims come back, the first version (removed to keep the mock lean) was: its own service and repository, one open
claim per key (a partial unique index), `confirm` and `complete` each in one transaction, deadlines of 7 days by
default, no automatic transitions, visible only to donor and claimer.
