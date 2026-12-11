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

Phase 17 (notification mock) is in [PR #18](https://github.com/piovani/pix_fake/pull/18); the numbers 18 and up were
chosen to not collide with it. Phases 18 to 23 are independent of each other, except 21 after 20, and of phases 7 to 16:
they can run in any order, one at a time. Phases 20 and 21 add reads and writes by account, so run them after phase 8 if
possible, or ship them with a cross-account test (a customer must not read another's data).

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

- [ ] mTLS between the wallet and the DICT/SPI (and between participants), replacing the header/path identity
- [ ] ICP-Brasil certificate chain validation (the real trust anchor)
- [ ] XML digital signatures (XMLDSig) on the DICT messages, checked against the signer's certificate
- [ ] OAuth 2.0 over mTLS on the API Pix, replacing the `X-Account-Id` stand-in
- [ ] Real authentication and object-level authorization in the wallet (closes the BOLA findings of phase 7)
- [ ] A local-dev switch to keep `make up`/`make sim` working without certificates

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

## How to run phases 18 to 23 (a guide for a smaller model)

Phases 18 to 23 are cut into steps small enough to give to a cheaper model, one step per branch and per pull request.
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

Prompt template for a step: "Do step X.Y of docs/roadmap.md. Follow 'How to run phases 18 to 23'. Do not start the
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

## Left out on purpose

| Item | Why |
|------|-----|
| Claims (ownership, portability) | Not needed to pay or receive |
| Rate-limit policies | Failure simulation covers the `429` case |
| Receipts as PDF | The structured receipt (phase 20) is what a front end needs; a PDF is presentation |
| Indirect participants | Only direct participants exist |

If claims come back, the first version (removed to keep the mock lean) was: its own service and repository, one open
claim per key (a partial unique index), `confirm` and `complete` each in one transaction, deadlines of 7 days by
default, no automatic transitions, visible only to donor and claimer.
