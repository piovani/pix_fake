# Roadmap

What comes first and what depends on what. No dates.

```mermaid
flowchart LR
    P1["1. DICT mock<br/>Done"] --> P2["2. SPI mock<br/>Done"]
    P2 --> P3["3. Wallet<br/>Done"]
    P3 --> P4["4. MED<br/>Done"]
    P4 --> P5["5. Pix Offline<br/>Later"]
    P5 --> P6["6. More Pix products<br/>Done"]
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
    P3 --> P17["17. Notification mock<br/>Later"]
```

| Phase | What | Status |
|-------|------|--------|
| 1 | DICT mock: Pix key directory | Done |
| 2 | SPI mock: instant payment settlement | Done |
| 3 | Wallet, its Pix integration and key reconciliation | Done |
| 4 | MED: infraction reports, refunds, funds recovery | Done |
| 5 | Pix Offline: paying with no internet | Later (no spec yet) |
| 6 | More Pix products: BR Code, charges, Pix Automático... | Done (Pix Automático as the payer's participant; the receiver's side is in phase 10) |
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
| 17 | Notification mock: the service the wallet notifies its users through | Later |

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
- [x] Pix charges with a due date (`cobv`): fine, interest, rebate and discount; made and paid by the wallet and the
  simulated banks
- [x] Scheduled payments (Pix Agendado), single and recurring
- [x] Pix Saque and Pix Troco, by dynamic QR code (a saque also by static code, `fss`), and their returns (`SL02`): the
  wallet pays and can be the agent
- [x] Pix Automático, with the wallet as the payer's participant: authorizations, payment instructions (`pain.009` to
  `pain.014`), cancellations; the simulated banks are the receivers
- [x] Pix Automático by composite QR code (journeys 2 to 4), on the payer side
- [x] Fixes from the review of the QR codes (charge races, JWS checks, persistent signing key, API Pix lists and
  revisions, QR flows in the simulator)

The wallet as the receiver of Pix Automático is in phase 10.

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

Fill the gaps of the wallet's API Pix: today it has `/cob`, `/cobv`, `/loc`, `/pix` (read only) and, for Pix Automático,
`/rec`, `/solicrec` and `/cobr`. The main missing pieces of the real contract are webhooks, devolutions and `/locrec`.

- [ ] Webhooks: `PUT`/`GET`/`DELETE /api/v2/webhook/{chave}`, with delivery and retries
- [ ] Push to the receiver when a `cob`/`cobv` is paid (the notification the webhook carries)
- [ ] Devolutions through the API Pix: `PUT /api/v2/pix/{e2eid}/devolucao/{id}` and its `GET`
- [x] Pix Automático as the receiver's participant: `/rec`, `/solicrec` and `/cobr` (Jornada 1)
- [ ] Composite QR code of a recurrence generated by the wallet (`/locrec`), for journeys 2 to 4 on the receiver's side
- [ ] Closing e2e test for them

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

## Phase 17: Notification mock (later)

A microservice the wallet calls to notify its users: a Pix received, sent or returned, a contest that moved on, money
blocked by the MED. It is a mock too: it stands in for a real provider (push, SMS, e-mail), keeps what it was asked to
send, and lets the tests and the simulator read it. It depends only on the wallet, so it can come before the phases that
are still open.

- [ ] Decide its contract (there is no Bacen spec to follow) and the channels it simulates
- [ ] `mock/notification`, like the other mocks: Go, `net/http`, PostgreSQL, a control API to read what was sent, and
  failure simulation
- [ ] Wallet side: notify on the events above, through an outbox, so a notification survives the service being down and
  is sent once
- [ ] End-to-end tests and the simulator

## Left out on purpose

| Item | Why |
|------|-----|
| Claims (ownership, portability) | Not needed to pay or receive |
| Rate-limit policies | Failure simulation covers the `429` case |
| Indirect participants | Only direct participants exist |

If claims come back, the first version (removed to keep the mock lean) was: its own service and repository, one open
claim per key (a partial unique index), `confirm` and `complete` each in one transaction, deadlines of 7 days by
default, no automatic transitions, visible only to donor and claimer.
