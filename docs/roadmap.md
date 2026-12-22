# Roadmap

What comes first and what depends on what. No dates.

```mermaid
flowchart LR
    P1["1. DICT mock<br/>Done"] --> P2["2. SPI mock<br/>Done"]
    P2 --> P3["3. Wallet<br/>Done"]
    P3 --> P4["4. MED<br/>Done"]
    P4 --> P5["5. Pix Offline<br/>Later"]
    P5 --> P6["6. More Pix products<br/>Done"]
    P6 --> P7["7. Security testing<br/>In progress"]
    P7 --> P8["8. Real security<br/>Done"]
    P8 --> P9["9. Key claims<br/>Done"]
    P9 --> P10["10. API Pix completion<br/>Done"]
    P10 --> P11["11. Simulator refresh<br/>Planned"]
    P11 --> P12["12. Wallet MCP server<br/>Planned"]
    P12 --> P13["13. SPI settlement<br/>Later"]
    P13 --> P14["14. Participants<br/>Later"]
    P14 --> P15["15. Production<br/>Later"]
    P15 --> P16["16. Open Finance / Internacional<br/>Later"]
    P3 --> P17["17. Notification mock<br/>Later"]
    P4 --> P18["18. Payer limits<br/>Done"]
    P4 --> P19["19. Idempotency and resilience<br/>Done"]
    P4 --> P20["20. Statement, receipts, export<br/>Done"]
    P20 --> P21["21. Contacts<br/>Done"]
    P4 --> P22["22. Privacy and audit<br/>Done"]
    P4 --> P23["23. Contract and test hardening<br/>Done"]
    P18 --> P24["24. Payer risk signals<br/>Done"]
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
| 6 | More Pix products: BR Code, charges, Pix Automático... | Done (Pix Automático as the payer's participant; the receiver's journey 1 is already in phase 10) |
| 7 | Security testing: attack plan against the wallet and mocks | In progress (waves 1 to 4 done) |
| 8 | Real security: mTLS, ICP-Brasil, XML signatures, wallet auth | Done (mTLS on the wallet, OAuth 2.0 scopes and object-level authorization; the mTLS between participants, the chain and XMLDSig are phase 32) |
| 9 | Key claims and portability in the DICT | Done |
| 10 | API Pix completion: webhooks and devolutions | In progress (Pix Automático as the receiver, journey 1, is done) |
| 11 | Simulator / control dashboard refresh | Planned |
| 12 | Wallet MCP server | Planned |
| 13 | SPI settlement and liquidity realism | Later |
| 14 | Multiple and indirect participants | Later |
| 15 | Production readiness and platform | Later |
| 16 | Open Finance (PISP) and Pix Internacional | Later |
| 17 | Notification mock: the service the wallet notifies its users through | Later |
| 18 | Payer-side limits: night, per transaction, daily | Done |
| 19 | Idempotency of every state-changing call and chaos tests | Done |
| 20 | Statement filters, receipts and export | Done |
| 21 | Contacts (saved keys) | Done |
| 22 | Privacy (masked logs) and audit trail | Done |
| 23 | Contract and test hardening: fuzzing, spec drift | Done |
| 24 | Payer risk signals: fraud markers, statistics, velocity | Done |
| 25 | Time control and a scenario library | Planned |
| 26 | API Pix conformance to the official OpenAPI, and a client kit | Planned |
| 27 | Customers and accounts model (before phase 8) | Done |
| 28 | Back office: MED queue and operations | Planned |
| 29 | Data lifecycle (LGPD): retention, export, anonymization | Planned |
| 30 | Performance baseline | Planned |
| 31 | Release engineering: images, versions, SBOM | Planned |
| 32 | Simulated PKI: production-like certificates, mTLS and XML signatures, at no cost | In progress (32.1 to 32.6 and 32.9 done) |

Phase 17 is the notification mock; the numbers 18 and up were chosen to not collide with it. Phases 18 to 32 are independent of each other and of phases 7 to 16, with these
exceptions: 21 after 20, 24 after 18, 26 after 10, 28 and 29 after 22. Phase 32 comes **before phase 8** and takes over
its certificate items. Phase 27 is meant to come **before phase 8**
(real authentication needs the customer model). Run one at a time. Phases 20 and 21 add reads and writes by account,
so run them after phase 27 (its `Authorize` hook) if possible, or ship them with a cross-account test (a customer must
not read another's data).

## Principles

- **Follow the Bacen contracts**: same paths, XML, field names and rules, so going live is a base URL change.
- **Follow the inconvenient rules too.** A payment between two customers of the same institution never touches the DICT
  or the SPI, but is reported afterwards ([architecture](architecture.md#payments-inside-the-wallet-book-transfer)).
- **Security is simulated**: mTLS and XML signatures with certificates of a local authority, never real ones.
  `PKI_MODE=off` turns both off.
- **Each mock is self-contained** (`mock/<name>/`: Go, `net/http`, PostgreSQL, its own seed) and keeps the spec it was
  built from in its `docs/`, with version and date.
- **Fixed, shared test data**: a key found in the DICT can be paid in the SPI.
- **Tests at three levels**: unit, PostgreSQL, end to end.
- **Confirm before developing.** No phase, step or decision in this file is started before the owner confirms it
  (in the conversation or in the pull request). A step marked **[judgment]** needs the owner's answer to its open
  choice, and a step that depends on a decision listed here needs that decision written down first. When in doubt
  about scope, ask; do not assume.
- A new product is not done until the simulator can drive it (phase 11).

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

## Phase 7: Security testing (done)

An authorized penetration test of the wallet and the mocks, run locally and in isolation, using
[The-Art-of-Hacking/h4cker](https://github.com/The-Art-of-Hacking/h4cker) as the methodology reference
(its `web-application-testing` API-security domains plus the application-logic and SSRF/SQLi material).
The full plan is in [`security/2026-12-05-plano-de-ataque.md`](security/2026-12-05-plano-de-ataque.md):
12 chapters (A–L) mapped to the nine API-security domains plus business logic, each anchored to a
file and line, with hypothesis, steps, tools, success criteria and expected mitigation. Given the simplified security (no mTLS, no XML signatures), the point is not to rediscover
that, but to check that object-level authorization, the JWS/`jku` verification, the SSRF hardening, the
withdrawal limits and the charge-settlement races hold up.

- [x] Wave 1 (high): BOLA/IDOR (gRPC and API Pix), QR forgery via JWS (`jku`), SSRF, participant spoofing (SPI/DICT); the step left out then, a forged `pacs.002`, was run on 2026-12-22 and held
- [x] Wave 2 (high/medium): settlement races, withdrawal/change limits, double-spend, Pix Automático and Scheduled; findings in `docs/reviews/2026-12-14-phase-7-wave-2.md`
- [x] Wave 3 (medium): input validation and fuzzing, DoS/rate limiting, information disclosure, MED abuse; findings in `docs/reviews/2026-12-14-phase-7-wave-3.md`
- [x] Wave 4 (low/verify): SQLi (queries are parameterized — confirm), CORS and security headers; findings in `docs/reviews/2026-12-15-phase-7-wave-4.md`
- [x] Turn each confirmed finding into a `docs/reviews/` item (severity, file:line, repro, fix); done

## Phase 8: Real security (done)

Undo the simplifications that are "on purpose" today, so the security layer matches Bacen too and the
Phase 7 findings are closed. This flips the **"Security is simplified on purpose"** principle, so it keeps
a local-dev switch that still runs without certificates.

- [ ] mTLS between the wallet and the DICT/SPI (and between participants), replacing the header/path identity: **moved to phase 32**
- [ ] ICP-Brasil certificate chain validation (the real trust anchor): **moved to phase 32**, with a simulated chain
- [ ] XML digital signatures (XMLDSig) on the DICT and SPI messages: **moved to phase 32**
- [x] OAuth 2.0 with scopes on the API Pix (stage 2), as built (spec `docs/superpowers/specs/2026-12-20-wallet-oauth-design.md`, findings in `docs/reviews/2026-12-20-phase-8-oauth.md`): with `WALLET_SERVER_MTLS=on`, `POST /oauth/token` (client credentials, the client being its certificate, RFC 8705) issues a one hour bearer token bound to the certificate, and every `/api/v2` route requires the scope the OpenAPI gives it (a test checks each route against the spec). No token, an expired one or one over another certificate is 401; a missing scope is 403
- [x] Fixes of the findings that need no identity: H1, H2, G5, K1, J4, C1 and J3; see `docs/reviews/2026-12-15-phase-8-independent-fixes.md`
- [x] Object-level authorization on the 8 gRPC methods that carry an object id and no account (`CreatePayment`, `GetPayment`, `ReturnPayment`, `ContestPayment`, `GetContest`, `CancelContest`, `GetScheduledPayment`, `CancelScheduledPayment`): the object says which account it belongs to (`grpcapi.Owners`), and the same `Authorize` of phase 27 decides. An unknown id is refused like an object of someone else. Every gRPC method is now covered; the actor is still the `x-customer-id` stand-in, so a caller that names no actor still passes until `WALLET_REQUIRE_ACTOR` is the default
- [x] Real authentication in the wallet, as built (spec `docs/superpowers/specs/2026-12-19-wallet-mtls-identity-design.md`, findings in `docs/reviews/2026-12-19-phase-8-wallet-mtls.md`): with `WALLET_SERVER_MTLS=on` the gRPC API and the API Pix require a client certificate of the simulated PKI (purpose `cli`, principal in a URI SAN), the actor comes from it and the headers decide nothing; an operator certificate is allowed on every account. Planned as: an identity the caller cannot forge (replaces `x-customer-id` and `X-Account-Id`), `WALLET_REQUIRE_ACTOR` on by default with an opt-out for `make up`/`make sim`, and the exploit tests of A1 to A5 and L1 turned into refusal tests (closes the BOLA findings of phase 7)
- [x] A local-dev switch: `WALLET_SERVER_MTLS` is `off` by default (the header mode, with `WALLET_REQUIRE_ACTOR` as before); `make e2e` and `make sim` turn it on with the certificates of `make pki-wallet`

## Phase 9: Key claims and portability (done)

The DICT claim flow, first left out to keep the mock lean: its own service and repository, one open claim per key (a
partial unique index), `confirm` and `complete` each in one transaction, visible only to donor and claimer. Nothing moves
by itself in the DICT; the donor's participant acts by default after the deadlines.

- [x] Ownership claim (a phone registered to another person)
- [x] Portability claim (moving a key between participants)
- [x] Claim service and repository, isolated from the other DICT tables
- [x] Wallet side: open, confirm, cancel and complete a claim; follow the claims on the wallet's keys
- [x] Closing e2e test

## Phase 10: API Pix completion (done)

Fill the gaps of the wallet's API Pix: today it has `/cob`, `/cobv`, `/loc`, `/pix` (read only) and, for Pix Automático,
`/rec`, `/solicrec` and `/cobr`. The main missing pieces of the real contract are webhooks, devolutions and `/locrec`.

- [x] Webhooks: `PUT`/`GET`/`DELETE /api/v2/webhook/{chave}`, with delivery and retries
- [x] Push to the receiver when a `cob`/`cobv` is paid (the notification the webhook carries)
- [x] Devolutions through the API Pix: `PUT /api/v2/pix/{e2eid}/devolucao/{id}` and its `GET`
- [x] Pix Automático as the receiver's participant: `/rec`, `/solicrec` and `/cobr` (Jornada 1)
- [x] Composite QR code of a recurrence generated by the wallet (`/locrec`), for journeys 2 to 4 on the receiver's side
- [x] Closing e2e test for them

## Phase 11: Simulator / control dashboard refresh (done)

The simulator ([`simulator/`](../simulator)) is the control dashboard built to drive and watch every
situation in the dev environment. It has fallen behind the products added in phase 6 (and will fall behind
phases 8-10), so this phase brings it back in sync.

- [x] Audit what is outdated against the current features (dynamic QR, charges, Pix Automático, scheduled payments, Pix Saque/Troco)
- [x] Add the missing flows so every product can be driven and observed from the simulator
- [x] Cover the new phase 8-10 flows (auth, claims, webhooks, devolutions) as they land
- [x] Make "keep the simulator in sync with new products" part of each future phase's definition of done

The "All operations" tab drives every RPC of the gRPC contract, listed from the contract itself, and the API Pix by
path; `simulator/operations_test.go` fails if a service is not offered. Claims, MED contests, scheduled payments and Pix
Automático are driven there with a request in JSON, not with a screen of their own.

## Phase 12: Wallet MCP server (done)

Expose the wallet to AI agents through an MCP (Model Context Protocol) server, so an agent can read balances
and statements and drive Pix operations through well-defined tools.

- [x] **Study how to build it** (design spike): which MCP SDK/transport, which wallet operations become tools, the auth model (tie into phase 8), read-only vs read-write boundaries, and the safety rules for money-moving tools
- [x] Define the tool surface (e.g. balance, statement, keys, resolve key, create payment, charges)
- [x] Implement the MCP server against the wallet's gRPC API / modules
- [x] Guardrails: confirmation and limits for any tool that moves money
- [x] Tests and an example agent session

Done in [`mcp/`](../mcp/README.md): stdio transport with the official Go SDK, one configured account, payments off by
default and confirmed by the person through MCP elicitation. Charges are not offered as tools.

## Phase 13: SPI settlement and liquidity realism (done)

Model the settlement the mock skipped.

- [x] PI accounts (Conta PI): a balance per participant, with the blocked part
- [x] Refuse (`AM04`) payments and returns that exceed the available balance
- [x] Balance now and at the end of a previous day, by `camt.060`/`camt.053`, computed from the payments

The plan had deferred net settlement (LDL), settlement windows and a queue. The SPI has none of them (Resolução BCB 195,
arts. 1 and 36: real-time gross settlement, always open, immediate and definitive refusal), so they were not built.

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



Done in [`mock/notification/`](../mock/notification/README.md) and `wallet/internal/notify`: an outbox filled by database
triggers, sent on the `push` channel. `sms` and `email` are accepted by the mock; the wallet keeps no user preference to
choose them.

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

## Phase 7: Security testing (done)

An authorized penetration test of the wallet and the mocks, run locally and in isolation, using
[The-Art-of-Hacking/h4cker](https://github.com/The-Art-of-Hacking/h4cker) as the methodology reference
(its `web-application-testing` API-security domains plus the application-logic and SSRF/SQLi material).
The full plan is in [`security/2026-12-05-plano-de-ataque.md`](security/2026-12-05-plano-de-ataque.md):
12 chapters (A–L) mapped to the nine API-security domains plus business logic, each anchored to a
file and line, with hypothesis, steps, tools, success criteria and expected mitigation. Given the simplified security (no mTLS, no XML signatures), the point is not to rediscover
that, but to check that object-level authorization, the JWS/`jku` verification, the SSRF hardening, the
withdrawal limits and the charge-settlement races hold up.

- [x] Wave 1 (high): BOLA/IDOR (gRPC and API Pix), QR forgery via JWS (`jku`), SSRF, participant spoofing (SPI/DICT); the step left out then, a forged `pacs.002`, was run on 2026-12-22 and held
- [x] Wave 2 (high/medium): settlement races, withdrawal/change limits, double-spend, Pix Automático and Scheduled; findings in `docs/reviews/2026-12-14-phase-7-wave-2.md`
- [x] Wave 3 (medium): input validation and fuzzing, DoS/rate limiting, information disclosure, MED abuse; findings in `docs/reviews/2026-12-14-phase-7-wave-3.md`
- [x] Wave 4 (low/verify): SQLi (queries are parameterized — confirm), CORS and security headers; findings in `docs/reviews/2026-12-15-phase-7-wave-4.md`
- [x] Turn each confirmed finding into a `docs/reviews/` item (severity, file:line, repro, fix); done

## Phase 8: Real security (done)

Undo the simplifications that are "on purpose" today, so the security layer matches Bacen too and the
Phase 7 findings are closed. This flips the **"Security is simplified on purpose"** principle, so it keeps
a local-dev switch that still runs without certificates.

- [ ] mTLS between the wallet and the DICT/SPI (and between participants), replacing the header/path identity: **moved to phase 32**
- [ ] ICP-Brasil certificate chain validation (the real trust anchor): **moved to phase 32**, with a simulated chain
- [ ] XML digital signatures (XMLDSig) on the DICT and SPI messages: **moved to phase 32**
- [x] OAuth 2.0 with scopes on the API Pix (stage 2), as built (spec `docs/superpowers/specs/2026-12-20-wallet-oauth-design.md`, findings in `docs/reviews/2026-12-20-phase-8-oauth.md`): with `WALLET_SERVER_MTLS=on`, `POST /oauth/token` (client credentials, the client being its certificate, RFC 8705) issues a one hour bearer token bound to the certificate, and every `/api/v2` route requires the scope the OpenAPI gives it (a test checks each route against the spec). No token, an expired one or one over another certificate is 401; a missing scope is 403
- [x] Fixes of the findings that need no identity: H1, H2, G5, K1, J4, C1 and J3; see `docs/reviews/2026-12-15-phase-8-independent-fixes.md`
- [x] Object-level authorization on the 8 gRPC methods that carry an object id and no account (`CreatePayment`, `GetPayment`, `ReturnPayment`, `ContestPayment`, `GetContest`, `CancelContest`, `GetScheduledPayment`, `CancelScheduledPayment`): the object says which account it belongs to (`grpcapi.Owners`), and the same `Authorize` of phase 27 decides. An unknown id is refused like an object of someone else. Every gRPC method is now covered; the actor is still the `x-customer-id` stand-in, so a caller that names no actor still passes until `WALLET_REQUIRE_ACTOR` is the default
- [x] Real authentication in the wallet, as built (spec `docs/superpowers/specs/2026-12-19-wallet-mtls-identity-design.md`, findings in `docs/reviews/2026-12-19-phase-8-wallet-mtls.md`): with `WALLET_SERVER_MTLS=on` the gRPC API and the API Pix require a client certificate of the simulated PKI (purpose `cli`, principal in a URI SAN), the actor comes from it and the headers decide nothing; an operator certificate is allowed on every account. Planned as: an identity the caller cannot forge (replaces `x-customer-id` and `X-Account-Id`), `WALLET_REQUIRE_ACTOR` on by default with an opt-out for `make up`/`make sim`, and the exploit tests of A1 to A5 and L1 turned into refusal tests (closes the BOLA findings of phase 7)
- [x] A local-dev switch: `WALLET_SERVER_MTLS` is `off` by default (the header mode, with `WALLET_REQUIRE_ACTOR` as before); `make e2e` and `make sim` turn it on with the certificates of `make pki-wallet`

## Phase 9: Key claims and portability (done)

The DICT claim flow, first left out to keep the mock lean: its own service and repository, one open claim per key (a
partial unique index), `confirm` and `complete` each in one transaction, visible only to donor and claimer. Nothing moves
by itself in the DICT; the donor's participant acts by default after the deadlines.

- [x] Ownership claim (a phone registered to another person)
- [x] Portability claim (moving a key between participants)
- [x] Claim service and repository, isolated from the other DICT tables
- [x] Wallet side: open, confirm, cancel and complete a claim; follow the claims on the wallet's keys
- [x] Closing e2e test

## Phase 10: API Pix completion (done)

Fill the gaps of the wallet's API Pix: today it has `/cob`, `/cobv`, `/loc`, `/pix` (read only) and, for Pix Automático,
`/rec`, `/solicrec` and `/cobr`. The main missing pieces of the real contract are webhooks, devolutions and `/locrec`.

- [x] Webhooks: `PUT`/`GET`/`DELETE /api/v2/webhook/{chave}`, with delivery and retries
- [x] Push to the receiver when a `cob`/`cobv` is paid (the notification the webhook carries)
- [x] Devolutions through the API Pix: `PUT /api/v2/pix/{e2eid}/devolucao/{id}` and its `GET`
- [x] Pix Automático as the receiver's participant: `/rec`, `/solicrec` and `/cobr` (Jornada 1)
- [x] Composite QR code of a recurrence generated by the wallet (`/locrec`), for journeys 2 to 4 on the receiver's side
- [x] Closing e2e test for them

## Phase 11: Simulator / control dashboard refresh (done)

The simulator ([`simulator/`](../simulator)) is the control dashboard built to drive and watch every
situation in the dev environment. It has fallen behind the products added in phase 6 (and will fall behind
phases 8-10), so this phase brings it back in sync.

- [x] Audit what is outdated against the current features (dynamic QR, charges, Pix Automático, scheduled payments, Pix Saque/Troco)
- [x] Add the missing flows so every product can be driven and observed from the simulator
- [x] Cover the new phase 8-10 flows (auth, claims, webhooks, devolutions) as they land
- [x] Make "keep the simulator in sync with new products" part of each future phase's definition of done

The "All operations" tab drives every RPC of the gRPC contract, listed from the contract itself, and the API Pix by
path; `simulator/operations_test.go` fails if a service is not offered. Claims, MED contests, scheduled payments and Pix
Automático are driven there with a request in JSON, not with a screen of their own.

## Phase 12: Wallet MCP server (done)

Expose the wallet to AI agents through an MCP (Model Context Protocol) server, so an agent can read balances
and statements and drive Pix operations through well-defined tools.

- [x] **Study how to build it** (design spike): which MCP SDK/transport, which wallet operations become tools, the auth model (tie into phase 8), read-only vs read-write boundaries, and the safety rules for money-moving tools
- [x] Define the tool surface (e.g. balance, statement, keys, resolve key, create payment, charges)
- [x] Implement the MCP server against the wallet's gRPC API / modules
- [x] Guardrails: confirmation and limits for any tool that moves money
- [x] Tests and an example agent session

Done in [`mcp/`](../mcp/README.md): stdio transport with the official Go SDK, one configured account, payments off by
default and confirmed by the person through MCP elicitation. Charges are not offered as tools.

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

## How to run phases 18 to 32 (a guide for a smaller model)

Phases 18 to 32 are cut into steps small enough to give to a cheaper model, one step per branch and per pull request.
Steps tagged **[judgment]** need a design decision or an audit: give them to a stronger model, or review the result
carefully. Untagged steps are mechanical once the earlier steps are in.

Rules for every step:

- **Confirm first.** Before writing code, say which step you are about to do, what it will touch, and any choice it
  leaves open, and wait for the owner's confirmation. This is the first rule and it applies to every phase of this
  file, not only 18 to 32.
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

Prompt template for a step: "Confirm with me first, then do step X.Y of docs/roadmap.md. Follow 'How to run phases 18 to 32'. Do not start the
next step."

## Phase 18: Payer-side limits (done)

Today the wallet has only a **receive** limit (`ledger.Account.ReceiveLimitCents`, checked in
`wallet/internal/payment/receive.go`, set by `Ledger.SetReceiveLimit` and `cmd/accounts`). The Bacen requires the
payer's institution to limit what a customer sends, with a lower limit at night and the customer choosing their own
values. Nothing limits a payment today.

- [x] **18.1 [judgment] Spec check.** Read the Bacen rules on Pix limits (night period, per transaction, daily,
  the delay before an increase takes effect, the cases the limit does not apply to, such as a return). Write the
  summary with source, version and date in `wallet/docs/limits.md`. Defaults become config (`wallet/internal/platform/config`),
  never constants, because the Bacen changes them. Done when: the file lists every rule the next steps implement and
  every rule they skip, with the reason.
- [x] **18.2 Schema and ledger.** Migration: nullable `per_transaction_limit_cents`, `daily_limit_cents`,
  `night_limit_cents` on `accounts` (null = the config default), and a `limit_changes` table (account, kind, new value,
  `effective_at`, `applied_at`) for increases that wait. Ledger methods beside `SetReceiveLimit` in
  `wallet/internal/ledger/ledger.go`: read the limits, set one (a decrease is immediate, an increase is queued). Done
  when: PostgreSQL tests cover set, read, decrease, queued increase and the "0 or null means default" rule.
- [x] **18.3 Enforcement.** One function that answers "may this account send `n` cents now", used by every path that
  sends money: `payment.go` (Pix), `book.go` (transfers inside the wallet), and whatever `schedule` and the Pix
  Automático debit call (check that they go through the same function; if one does not, route it, do not copy the
  check). The daily total sums the payments of the account in the calendar day of America/Sao_Paulo that are not failed
  or returned. The check runs **in the same transaction** that reserves the balance, so two concurrent payments cannot
  both pass. Returns and MED refunds are not limited. Failure is `FAILED_PRECONDITION` with a reason that says which
  limit. Done when: unit tests for each limit and the night boundary (19:59, 20:00, 05:59, 06:00), a PostgreSQL test
  with concurrent payments that overshoot the daily limit (exactly the allowed ones succeed), and a test per path.
- [x] **18.4 Worker sweep.** The worker applies the queued increases whose `effective_at` passed (look at how
  `cmd/worker` registers its other sweeps). Done when: a test with a fake clock moves an increase from queued to
  applied, once, even when the sweep runs twice.
- [x] **18.5 API.** `GetLimits` and `SetLimits` in `account.proto`, handlers in `wallet/internal/grpcapi`, `cmd/accounts`
  commands to set them, seed with sensible values. Done when: gRPC tests (including another account's ID being refused),
  and an end-to-end test `wallet/e2e/limits_test.go` for: paying above the limit fails, paying at night fails, raising
  the limit waits, lowering it is immediate.

## Phase 19: Idempotency and resilience (done)

`CreatePayment` is idempotent through the resolution (`resolution_id`, which carries the `EndToEndId`). Other
state-changing calls may not be: a client that retries after a timeout could create two of them. And no test shows what
happens to the money when a process dies halfway.

- [x] **19.1 [judgment] Audit.** List every RPC in `wallet/api/proto/wallet/v1/*.proto` that changes state
  (`CreatePayment`, `ReturnPayment`, `SchedulePayment`, `ContestPayment`, `RegisterKey`, `RemoveKey`, the QR code
  creations, the schedules...) and, for each, what a repeated call does today: same result, an error, or a duplicate.
  Put the table in `wallet/README.md`. Done when: every state-changing RPC has a row, and each duplicate is a proven
  one (point to the test or write one that shows it, marked as failing until 19.2).
- [x] **19.2 Idempotency keys.** For the RPCs the audit marked as duplicating: an optional `idempotency_key` field in
  the request, and a table `idempotency_keys` (account, key, rpc, request hash, response, created) unique on
  (account, key, rpc). Same key and same request returns the stored response; same key and a different request is
  `ALREADY_EXISTS`; no key behaves as today. The worker purges rows older than a configurable TTL (default 24 h). One
  helper in `wallet/internal/platform`, used by the handlers. Done when: a test per marked RPC (repeat = same response,
  one effect), a test for the mismatch, a test for the purge.
- [x] **19.3 [judgment] Chaos tests.** `wallet/e2e/chaos_test.go`, on the faults the mocks already have (control API,
  see the mock READMEs) and by stopping the wallet processes. Scenarios: the SPI is down when a payment is sent; the SPI
  answers after the wallet restarted; the DICT is down while a key is resolved and while a key is registered; the API
  process is killed after the balance is reserved and before the message goes out. Each scenario ends with the same
  question: did the worker settle or release the reservation, and was the customer debited exactly once. Done when:
  every scenario passes or has a bug item in `docs/reviews/` with the reproduction.
- [x] **19.4 Balance invariant.** A `reports balance-check` command (in `wallet/cmd/reports`) that fails when any
  account has negative available, a reservation without an open payment, or a payment settled without a debit. The chaos
  tests call it at the end. Done when: tests with a deliberately broken row show each of the three findings.

Found by the audit: no call duplicates its effect when repeated, so 19.2 added no `idempotency_keys` table; the one
gap, a claim opened but not noted by the wallet, is closed in `ClaimKey`. The chaos tests kill the processes around the
message, not between the reservation and the payment row, which the orphan sweep's own tests cover.

## Phase 20: Statement filters, receipts and export (done)

`GetStatement` already paginates (`page_size`, `page_token`). It cannot filter, there is no receipt for a payment, and
nothing leaves the wallet as a file.

- [x] **20.1 Filters.** `from`, `to`, direction (in or out) and kind (Pix, transfer, return, charge) in
  `GetStatementRequest`, applied in `wallet/internal/payment/statement.go`, with the index the query needs (migration)
  and a page token that stays valid with the filters. Done when: tests for each filter alone and combined, the page
  token across a filter change is refused, and an `EXPLAIN` in the PostgreSQL test shows the index is used for the date range.
- [x] **20.2 [judgment] Receipt.** `GetReceipt(payment_id)`: a structured message with the `EndToEndId`, payer and
  payee names, tax ids partially masked as the Bacen shows them (`***.123.456-**`), amount, message, timestamps and
  final status. A PDF is not part of this step. Only the payer or the payee account can read it. Done when: tests for a
  sent, a received, a returned and a failed payment, and a cross-account test that is refused.
- [x] **20.3 Export.** A CSV of the statement with the same filters, as a `reports statement <account> --from --to`
  command (look at how `reports list` is built in `wallet/cmd/reports/main.go`). Amounts in decimal reais with two
  places, dates in RFC 3339. Done when: a golden-file test, and a test that a cell starting with `=`, `+`, `-` or `@`
  is escaped (spreadsheet injection).

## Phase 21: Contacts (done)

Saved keys, so a customer pays someone again without typing the key. After phase 20.

- [x] **21.1 Schema and module.** `contacts` (account, id, nickname, key value, key type, created), unique on
  (account, key value), at most a configurable number per account (default 200). A small module `contact`, like
  `pixkey` (own repository, no access to other modules' tables). It stores the key, never the holder's name or tax id,
  because those go stale. Done when: PostgreSQL tests for add, duplicate, list, remove and the cap.
- [x] **21.2 API.** `AddContact`, `ListContacts`, `RemoveContact` in a new `contact.proto`, handlers in `grpcapi`.
  Paying a contact is `ResolveKey` with the stored key: no new payment path. Done when: gRPC tests, a cross-account
  test (cannot list or remove another account's contact), and an end-to-end test that adds a contact, resolves it and
  pays.

## Phase 22: Privacy and audit (done)

Logs and spans may carry tax ids, key values and names. The wallet and the mocks hold that data on purpose (they are
mocks of regulated systems), but a log line should not.

- [x] **22.1 [judgment] Inventory.** Find every `slog` call and every span attribute in `wallet/` and `mock/` that can
  carry a tax id, a key, a name, an e-mail or a phone (`wallet/internal/platform/telemetry` and the `otel.go` files
  are the start). Table in `docs/security/` with: place, field, decision (mask, drop, keep and why). Done when: the table
  covers every logging and tracing call.
- [x] **22.2 Masking.** One package with a function per kind (tax id, e-mail, phone, random key, name), used at every
  place the inventory marked. Done when: unit tests per function and edge cases (empty, short, non-ASCII), and an
  end-to-end test that runs the main flows with captured logs and fails if the output has a full CPF (11 digits) or
  CNPJ (14 digits) from the seed.
- [x] **22.3 Audit trail.** Append-only `audit_log` (account, actor, action, subject id, time, details without personal
  data), written **in the same transaction** as the change for: key registered and removed, payment created, limit
  changed, contest opened, schedule created and cancelled. Only inserts are granted in the code (no update or delete
  method exists). An ops command `reports audit <account>` lists it. Done when: a test per action, and a test that a
  rolled-back change leaves no audit row.

## Phase 23: Contract and test hardening (done)

Fuzzing already exists for `brcode`, `jws` and `pixapi`. The XML parsers, which take whatever a participant sends, have
none, and the Bacen spec versions are re-checked by hand.

- [x] **23.1 Fuzz the XML parsers.** `Fuzz*` tests with seeds taken from the existing test data for the parsers in
  `mock/spi/internal/iso` (`ParsePacs002`, `ParsePacs004`, `ParseAdmi002` and the others there), the DICT's XML
  handlers in `mock/dict`, and the wallet's `wallet/internal/pix` readers (`spi_wire.go`, `dict_types.go`). The property
  is: never panics, and when it parses, formatting and parsing again gives the same value. Done when: each parser has a
  fuzz test that ran 60 seconds without a crash, and any crash found is fixed with a regression case in the corpus.
- [x] **23.2 `make fuzz` and a nightly job.** A target that runs every fuzz test for a configurable time (default
  20 s each), and a scheduled workflow (not on pull requests) that runs it and uploads any new corpus entry as an
  artifact. Done when: the target works locally and the workflow file passes `actionlint` (or the CI lint already used).
- [x] **23.3 Spec register.** `docs/specs.md`: one row per Bacen document the project follows (name, version, date
  checked, URL, which folder uses it), replacing the dates now scattered in the READMEs, which then point to it. A
  monthly scheduled workflow opens an issue "re-check the Bacen specs" listing the file (no scraping: the Bacen site
  blocks automated clients). Done when: the file is complete against the mock READMEs and the workflow runs by hand
  (`workflow_dispatch`).
- [x] **23.4 Race detector everywhere.** `make test` runs with `-race`; check that the PostgreSQL tests
  (`test-integration`) and the end-to-end run do too, and add it where it is missing, fixing the races it finds.
  Done when: all three run with `-race` in CI, green.

## Phase 24: Payer risk signals (done)

The DICT mock already keeps fraud markers and statistics (`POST /fraud-markers`, `GET /persons/{TaxIdNumber}/statistics`,
`GET /entries/{Key}/statistics`, and `getEntry` with `IncludeStatistics=true`), but the wallet never reads them, so a
customer pays a key with a fraud marker as if nothing was known. After phase 18, so it reuses its payment checks.

- [x] **24.1 [judgment] Rules.** Decide which signals the wallet acts on and how: a fraud marker on the payee, a key
  registered very recently, a high count of rejected or reported payments, an amount far above the payer's usual, and
  many payments in a short window (velocity). For each: warn, ask for confirmation, or refuse. Write the table in
  `wallet/docs/risk.md` with the DICT field each one comes from. Done when: every rule has a source field, a decision
  and a configurable threshold.
- [x] **24.2 Read the DICT signals.** `ResolveKey` asks the DICT with `IncludeStatistics=true` (see
  `wallet/internal/pix/dict.go`) and keeps the numbers in the resolution; no extra call per payment. The decision is
  not stored in the DICT types: a small `risk` function takes the statistics and the payer's history and returns a
  verdict. Done when: unit tests per rule at the threshold boundary, and the DICT being down gives the documented
  fallback (default: allow and log), tested.
- [x] **24.3 API.** `ResolveKeyResponse` gains `risk` (level and reasons), `CreatePayment` takes an explicit
  `acknowledge_risk` for the "confirm" level and refuses the "refuse" level. Same for `ResolveQRCode`. Done when: gRPC
  tests for each level and an end-to-end test where the seed has a key with a fraud marker created through the DICT
  control API: the payment is refused, then allowed after the marker is cancelled.
- [x] **24.4 Velocity.** Count of payments per account per window in one SQL query (index on account and time),
  checked in the same transaction as the limits of phase 18. Done when: a PostgreSQL test with concurrent payments, as
  in 18.3.

## Phase 25: Time control and scenario library (done)

Pix Automático, scheduled payments, limits (night, daily), charge due dates and MED deadlines all depend on the clock.
Tests wait for real time or inject a clock in unit tests only, and no mock can be told that "tomorrow" has come.

- [x] **25.1 [judgment] Design.** One way to move time in the whole environment: a control endpoint in each mock
  (`POST /mock/clock` with a fixed instant or an offset, `DELETE` to go back to the real clock), and the same for the
  wallet processes through an env var read at startup plus an ops command. Decide whether the wallet takes the time from
  the mocks or has its own. Write it in `docs/architecture.md`. Done when: the doc answers how each deadline kind
  (SPI timeouts, charge due dates, claim and MED deadlines, schedule sweeps) sees the controlled time.
- [x] **25.2 Mock clocks.** The `now` already injected in the services reads the controlled clock, in `mock/dict` and
  `mock/spi` (the `charge` package already has `Today`). Done when: control API tests, and `make reset` also puts the
  clock back.
- [x] **25.3 Wallet clock.** The same for `cmd/api` and `cmd/worker` (the `now` field each service has), with a clear
  failure when a controlled clock is set outside the dev environment (a config flag that is off by default). Done
  when: tests that move the clock and see a schedule and a limit change react.
- [x] **25.4 Scenarios.** A `scenarios/` folder of named, versioned scripts (JSON or Go) the simulator and the e2e
  tests both run: "scheduled payment on a holiday", "Pix Automático without balance, then with", "contest then funds
  recovery", "night limit". A `make scenario NAME=...` target and a list in the simulator. Done when: every scenario
  runs green on `make e2e` and is listed in the simulator. (In `simulator/scenarios`, so there is one interpreter.)
- [x] **25.5 Remove sleeps.** The end-to-end tests use waits and polling in several places (`wallet/e2e`); replace them
  with clock moves where the wait was for time to pass. Done when: no `time.Sleep` for business time is left in
  `wallet/e2e`.

## Phase 26: API Pix conformance and client kit (done)

The official OpenAPI of the API Pix (`wallet/docs/api-pix/openapi-2.10.0.yaml`) is only mentioned in docs; no test checks
the wallet against it. After phase 10, so webhooks and devolutions are in the check too.

- [x] **26.1 Contract test.** Every response of the wallet's `/api/v2` routes, in the existing tests, is validated
  against the schema of that operation (an OpenAPI validator library already in `go.mod` of some module, or the one the
  project picks, with the reason in the PR). Done when: the test fails on a renamed field or a wrong type, and a list
  of the operations not yet covered is printed.
- [x] **26.2 Fix the gaps.** Each difference the test finds becomes a fix or an entry in "Left out on purpose" with the
  reason. Done when: the uncovered list is empty or explained.
- [x] **26.3 Version register.** The API Pix version moves into `docs/specs.md` (phase 23.3), and a re-check names the
  OpenAPI file to compare. Done when: the file has the row.
- [x] **26.4 Client kit.** A Postman collection of the wallet's API Pix and gRPC examples (a `docs/examples/` folder
  with `curl` and `grpcurl` for each flow of the integration guide), kept running by a CI job that runs them against
  `make up`. Done when: the job is green and a broken example fails it.

## Phase 27: Customers and accounts model (done)

The wallet has accounts that carry the holder (`holder_name`, `tax_id` in `accounts`). There is no customer, so no one
person with two accounts, no joint account and no company with people allowed to act for it. Phase 8 needs this to say
who is authenticated and what they may do, so it comes first.

- [x] **27.1 [judgment] Model.** Decide: `customers` (a person or a company), `accounts` owned by one or more customers
  (joint), and `access` (who may act on an account and with what role: owner, delegate with limits, read only). Keys
  stay tied to an account. Write the decision and what happens to the existing rows in `docs/architecture.md`. Done
  when: the migration path from the current table is written, with the rollback.
- [x] **27.2 Migration.** New tables, existing accounts become one customer each with an `owner` access, the old
  columns stay until 27.4. Done when: a PostgreSQL test migrates a database filled with the old shape and every account
  has exactly one customer and one owner access.
- [x] **27.3 Module.** A `customer` module (own repository, no access to other modules' tables) with create, read,
  link account, grant and revoke access. The ledger reads the holder through it. Done when: unit and PostgreSQL tests,
  including a joint account and a delegate.
- [x] **27.4 Use it.** *Done in three PRs: every read of an account takes its holder (name and tax id: `ResolveKey`, statements, QR codes, DICT owner, charges) from the customer module, through the account's holder (`account_access.is_holder`, migration 30); `ledger.Open` makes the account's customer or links one; and migration 31 drops `accounts.holder_name` and `tax_id`. `ledger.New` now takes the `Holders` it reads and opens holders through, so no ledger can make an account without one; the binaries build it with `customer.Ledger`. The seed creates the customers, a joint account, a company and a delegate, and an end-to-end test pays from and to the joint account.* Done when: all existing
  tests pass without edits to their expectations (if one needs an edit, the PR says why), and an end-to-end test pays
  from and to a joint account.
- [x] **27.5 Authorization hook.** *Done as a gRPC interceptor (`grpcapi.Authorization`) that covers the 19 RPCs with an `account_id`; the 8 without one are phase 8's. Off until `WALLET_REQUIRE_ACTOR=true`.* One function `Authorize(ctx, actor, account, action)` in the module, returning
  allow or deny from the `access` table, called by every gRPC handler that takes an `account_id` (the handlers listed
  in `wallet/internal/grpcapi`). No authentication yet: the actor still comes from the stand-in. Done when: every
  handler has a test of an actor without access being refused, which phase 8 and the BOLA tests of phase 7 reuse.

## Phase 28: Back office (done)

The analysis of MED reports is the CLI `cmd/med` (`list`, `agree`, `disagree`), and report resend is `cmd/reports`. An
operator has no single place to see what needs a decision. After phase 22, so every action is audited.

- [x] **28.1 Operator API.** HTTP endpoints, separate from the customer's gRPC and on another port, for: the queue of
  reports under analysis with the blocked amount and the deadline, agree and disagree, the book transfers whose report
  the SPI refused and their resend, accounts in a blocked state. Each action writes the audit row of 22.3 with the
  operator. Done when: handler tests, and the CLIs call the same functions (no duplicated logic).
- [x] **28.2 Operator identity.** A simple operator list in config with a role each (analyst, supervisor); a refusal
  of a supervisor-only action by an analyst. Real authentication stays with phase 8. Done when: tests per role.
- [x] **28.3 Screens.** A back-office page in the simulator (or beside it), with the queue and the actions, following
  the existing page's style. Done when: the page drives an end-to-end MED case from report to closed.
- [x] **28.4 Deadline alerts.** A metric and a Grafana panel for reports near the MED's response deadline, in the
  existing `monitoring/dashboards`. Done when: a test of the metric with a fake clock, and the dashboard file lints.

## Phase 29: Data lifecycle (done)

How long personal data stays and how a person gets it or loses it, as an actual rule in code. After phase 22.

- [x] **29.1 [judgment] Policy.** Per table with personal data (accounts, customers, contacts, payments, the audit
  log, the DICT and SPI mocks' own data): retention period, what is anonymized and what is kept for the Pix's own
  record-keeping duties. Write it in `docs/security/`. Done when: every table with personal data has a row.
- [x] **29.2 Export.** `reports export-customer <id>` (a JSON file with the customer's own data: accounts, keys,
  contacts, payments with the other party's data masked). Done when: a golden-file test and a test that nothing of
  another customer is in the file.
- [x] **29.3 Anonymize and retention sweep.** A worker sweep that anonymizes what the policy says after its period
  (names and tax ids replaced, amounts and dates kept) and never touches rows still needed by an open payment, MED
  case or charge. Done when: tests with a fake clock, an open-case row left alone, and running the sweep twice changing
  nothing the second time.

## Phase 30: Performance baseline (30.3 to be run)

Phase 15 asks for Pix-scale load. Before that, a small repeatable measurement tells whether a change made things
slower.

- [x] **30.1 Scenarios.** A `load/` folder with k6 (or the Go tool the project prefers, with the reason) scripts for
  the wallet's hot paths: resolve a key, pay (book transfer and through the SPI), read the statement, create a `cob`.
  Seeded accounts with balance. Done when: each script runs for 60 seconds against `make up` and prints latency
  percentiles and the error rate.
- [x] **30.2 Baseline file.** The numbers of one reference run in `docs/performance.md` with the machine and the
  date, and a `make load` target. Done when: the doc says how to repeat it.
- [ ] **30.3 Regression gate.** A manual or scheduled workflow (not on pull requests) that runs it and fails when p95
  is more than a configurable percentage above the baseline. Done when: the workflow runs by hand. (The workflow is written;
  it can only be started by hand once it is on `main`, so this stays open until then.)
- [x] **30.4 Fix the first bottleneck.** The first run will show one; fix it (an index, a lock, a missing batch) with
  a before and after. Done when: the doc has both numbers.

## Phase 31: Release engineering (31.1 and 31.3 open)

Today the mocks have a Dockerfile each (`mock/dict`, `mock/spi`) but the wallet has none and nothing is versioned or
published. This matters when other teams run the mocks as their own test environment.

- [ ] **31.1 Wallet Dockerfile.** `wallet/Dockerfile` for `cmd/api`, `cmd/worker` and the ops commands, small and
  non-root like the mocks', and the wallet in `docker-compose.yml` as an option beside the mocks. Done when: `docker
  compose up` runs the wallet and `make check` passes against it. (Image and `wallet`
  profile are done. `make check` passes with `wallet-worker` stopped, not running: the check plays participant
  99000001, which is the wallet, and both read its SPI messages. Open until that is decided.)
- [x] **31.2 Versioning.** Semantic version tags per component (`dict/vX.Y.Z`, `spi/vX.Y.Z`, `wallet/vX.Y.Z`) and a
  `CHANGELOG.md` written from the pull requests. Done when: the release rule is in `CONTRIBUTING` or the README.
- [ ] **31.3 Publish.** A workflow that on a tag builds the images, scans them (Trivy or the project's scanner),
  generates an SBOM and pushes to the GitHub registry. Done when: a tag on a fork runs it green (the real push may be
  skipped without credentials, and says so). (The workflow
  is written; no tag has been pushed, so it has never run.)
- [x] **31.4 Consumer guide.** In the integration guide, how another project runs only the mocks from the published
  images with the seed and the control API. Done when: the commands in it were run from an empty folder.

## Phase 32: Simulated PKI, production-like certificates (done)

Production Pix is secured in three layers: **mTLS** over the RSFN, **XMLDSig** on the SPI and DICT messages, and
**ICP-Brasil certificates in the SPB standard, one per purpose**. This project does none of it: the caller is a header or
a path segment, and the SPI's `Sgntr` is empty. Phase 8 listed it as "later"; this phase is the work, and it takes over
everything about certificates from phase 8.

**Nothing here costs money or needs the Bacen.** A real ICP-Brasil certificate, homologation, the RSFN, the STA and the
SPB-Web are paid, regulated or closed. The project builds a **simulated** chain with Go's standard library only
(`crypto/x509`, `crypto/rsa`, `encoding/xml`), with the same shape as the real one, and simulates the Bacen systems
around it.

### Rules

- Every simulated authority and certificate says `SIMULATED - NOT ICP-BRASIL` in its subject, so none can pass for a
  real one. The simulated root is trusted only by this project.
- Private keys are generated at `make setup`/`make pki` time into a git-ignored folder, never committed.
- `PKI_MODE=off` keeps today's behaviour (header and path identity, no signatures), so `make up` and the simulator work
  without certificates, and every existing test passes in both modes.
- **No third-party library for any of it, and no shared code or data between modules.** XML canonicalization and
  XMLDSig are written from scratch, with the standard library, **once per module** (`internal/xmldsig` in `mock/spi`,
  `mock/dict` and `wallet`), each with its own tests. No module imports another's code, and no test compares them. The
  `pki` tool is a standalone program: it only writes files. Each module's tests make their certificates in-process with
  a small helper of their own, never by calling the tool.
- **Time is injected, never controlled from outside**, like the Bacen's systems read their own clock: every service takes
  `now` as a field (the pattern the wallet and the mocks already use), and tests give it a fake one. End-to-end tests
  that need time to pass use short validities and short delays set in config, not a clock endpoint.
- **Decided** (by the owner, 2026-12-11):
  1. `PKI_MODE=on` is the default in `make up` and in CI; `off` is an explicit option. CI runs both.
  2. One environment per run, homologation (`STA_ENV=t`) by default; a mismatched environment letter is refused and
     covered by a test, but compose does not start a production and a homologation pair.
  3. The first certificates enter `mock/sta` through its **upload** flow, run by `make setup` in this order: `pki`,
     `sta`, then the other services. The seed does not register certificates directly.
  4. Operators of `mock/sta` come from a list in config, each with a role (proponent, "Confirmação") and a token. Real
     authentication is phase 8.
  5. Default certificate validity is one year in dev, set by `--not-after`; the profile says it is our choice, because
     the manuals read do not state one.
  6. Phase 32 covers what the systems say to each other (wallet, SPI, DICT, QR code sites). The **API Pix as the
     receiver's PSP** (the customer's application calling the wallet, with OAuth 2.0 over mTLS) stays in phase 8, which
     uses the chain and the tools built here.
- The hostnames are the ones each service already has (compose service names and `localhost`); the certificates name
  them in the SAN. There is no domain to own or reserve.

### What the Bacen documents say (read on 2026-12-11)

Sources: Manual de Segurança do SFN **Vol. II v6.01** (Pix, 2026-11-09), **Vol. I v6.01** (the SPB certificate profile,
header still says 6.00), Manual das Interfaces de Comunicação 1.12 (already in `mock/spi/docs/`), Manual do Módulo SPI do
SPB-Web 4.0 and Informe SPI 007/2026. Not read: the Manual de Redes (RSFN network), which does not change the design.

| Topic | What the Bacen does | Where |
|---|---|---|
| Channel | HTTP/1.1 over TLS 1.2 or later, mutual authentication mandatory, at least `ECDHE-RSA-AES-128-GCM-SHA256` | Vol. II 2; Interfaces 1.1 |
| Source IPs | Participants register the IPs allowed to reach the ICOM/SPI in the SPB-Web; other origins are refused | Vol. II 2.1; SPB-Web |
| Certificate types | `CERTPIC` (channel), `CERTPIA` (message signing), `CERTQRC` (QR code sites); one purpose each, Pix only | Vol. II 5.1 |
| Subject (SPB standard) | `C=BR`, `O=ICP-Brasil`, `OU=ISPB-<8 digits>`, `OU=SISBACEN-<code>`, `CN=<legal name> P001` (`P` production, `T` homologation, `nnn` a control number), optional `L` and `S` | Vol. I 4.2 |
| Issuer | The CA adds `OU=CSPB-<n>` (the manual's own example is `CN=AC Exemplo, OU=CSPB-0`); type A1, policy OID `2.16.76.1.2.1.n` | Vol. I 4.1, 4.2.6; Vol. II 3.2 |
| Key | RSA 2048 only; public exponent not 3; most significant bit 1; **a new key per certificate**, never shared between certificates or between production and homologation; a CSR is never reused | Vol. I 4.2.7 to 4.2.10, 4.4.16 |
| Key usage | `DataEncipherment` off in signing certificates; CRL issued every hour | Vol. I 4.1.5, 4.1.6 |
| Getting one | The participant makes the key and a PKCS#10 CSR, a registered CA issues it, the participant sends the certificate through the **STA** | Vol. I 4.4 |
| STA upload rules | PEM; no chain; no private key; file codes `CPIC`, `CPIA`, `CQRC`; the Bacen validates and answers "Arquivo aceito" / "Certificado digital aceito e ativado"; it has up to **7 days** to activate; homologation and production have separate STAs | Vol. II 5.2 |
| The Bacen's base | Accepted certificates are stored in "bases de dados do Bacen" with: CA, serial, institution, validity, status, public key; a duplicate public key is refused | Vol. I 4.4.8, 4.4.9 |
| States | Habilitated (accepted) then activated (usable); several active at once per participant, even for the same purpose, for rotation (Vol. II; Vol. I's "one active at a time" is the older SPB/MES rule) | Vol. I 4.4.10; Vol. II 5.3 |
| Publication | Active certificates of all participants and the Bacen's are published (SPB: `Ativados.zip` on the RSFN portal); the QR code site certificates through the **ARQ** interface at `/api/v1/download/pub/cert/certqrc.zip` (`-h` for homologation), downloaded at most once per 24 h with a cache and a "modified?" check | Vol. I 4.5.6; Vol. II 5.2 |
| Bacen's certificates | Changes announced at least 7 days ahead (Comunicado Sisbacen), may roll out gradually; the participant must accept more than one active Bacen certificate and check: ICP-Brasil v10 chain, the host in the CN, not expired. The Bacen signs with SPB certificates, and uses an SSL certificate for its channel | Vol. II 5.4 |
| Deactivation | Automatic **24 hours before expiry**; manual by a participant through the SPB-Web SPI module (from 2026-11-16) as a **proposal** that an operator with the "Confirmação" profile approves or rejects, with an optional justification (up to 1000 characters) and an audit log; revoked certificates are deactivated from the CAs' CRLs | Vol. II 5.5; Vol. I 4.5.11, 4.5.12; SPB-Web 4.3.2 |
| Revocation | Not checked online (the RSFN has no internet); handled through the Bacen's base | Vol. II 5.6 |
| Signature, SPI | XMLDSig; three `Reference`s: `KeyInfo` (by `Id`), the BAH `AppHdr` (enveloped-signature transform) and the `Document` (empty `URI`); exclusive c14n; SHA-256; RSA-SHA256; `KeyInfo` names the signer by `X509IssuerName` and `X509SerialNumber` | Vol. II 3, tables 2 and 3 |
| Signature, DICT | Two `Reference`s: `KeyInfo` and the XML **root** (empty `URI`, enveloped-signature); everything a participant sends is signed **except key lookups**; **every DICT response is signed** | Vol. II tables 2 and 4; Interfaces 3.2 |
| Verification | Digests first, then the signature with the public key of the certificate found by issuer and serial in the participant's base of the Bacen's certificates | Vol. II 3.3 |
| Signature errors, SPI | The ICOM ingress does **not** validate syntax or signature; the SPI answers later with an `admi.002` that cites the `PI-ResourceId` of the failed message | Interfaces 2.2.1, 2.2.1.3 |
| QR code JWS | Not SPB standard: a CA known to browsers; the site certificate is EV with the host in CN or SAN, no wildcard, host ends in `-h` in homologation; the JWS certificate and its whole chain go in `x5c` | Vol. II 4, 5.1 |

Differences the simulation keeps on purpose, written in the profile: `O=ICP-Brasil` becomes a simulated organisation
(rule above); the CA chain is a simulated root and one intermediate.

### Where the registry lives

The Bacen keeps **one base of certificates**, fed by the STA, outside the SPI and the DICT, and published through
other interfaces (ARQ, the RSFN portal, the SPB-Web). The SPI and the DICT read from it; they do not own it. Decided:
the simulation does the same with a third mock, **`mock/sta`**, with its own module, PostgreSQL, seed and control API,
like `mock/dict` and `mock/spi`. Those two consult it **over HTTP** (the ARQ-like published files, cached as the manual
says), the way `mock/spi` already calls the DICT: no shared database, no shared code. The wallet reaches it the same way,
as any participant does, to send its certificates and to read the Bacen's.

- [x] **32.1 Profile document.** Write `docs/security/pki-profile.md` from the table above: for each certificate type,
  the subject, key, usages (`CERTPIC`: client authentication; `CERTPIA`: digital signature, no `DataEncipherment`;
  `CERTQRC`: server authentication; the Bacen's channel certificate: server authentication), policy OID, validity, the
  environment letter and what the simulation changes. Also find, in the SPI catalog and XSDs under `mock/spi/docs/`, the
  `admi.002` reason for a failed signature, and in the DICT `openapi.json` the error for one, and write both. Done
  when: every later step cites a row of this file, and the two error answers are recorded.
- [x] **32.2 The `pki` tool.** A standalone Go program in `pki/`, standard library only, no network, nothing imports it:
  `pki init` (a simulated root and an "AC Exemplo" intermediate with `OU=CSPB-0`), `pki csr` (the participant makes a
  **new** RSA 2048 key, exponent 65537, and a PKCS#10 request; the key never leaves it), `pki sign` (the authority
  issues from a request, refusing a reused public key), `pki issue` (both in one, for the seed:
  `--type pic|pia|qrc|jws|bc-channel|bc-sign`, `--ispb`, `--sisbacen`, `--env p|t`, `--not-before`, `--not-after`),
  `pki crl` (an hourly-style list of revoked serials), `pki revoke`, `pki list`. Output PEM in `.pki/` (git-ignored);
  targets `make pki` and `make pki-clean`, and `make setup` runs `make pki` first. Done when: tests check, with
  `x509.Verify`, each type against its chain and usage, a `pic` cannot be used as a `pia`, a reused key and a reused CSR
  are refused, and the deliberately bad ones (expired, not yet valid, wrong usage, wrong chain) fail for the stated
  reason.
- [x] **32.3 `mock/sta`: the skeleton.** `mock/sta/` like the other mocks: Go, `net/http`, PostgreSQL, its own `docs/`
  (with the manual versions of the table above), seed, control API (reset, faults), `/healthz`, telemetry, Dockerfile,
  a service in `docker-compose.yml` and a line in `make setup`, `make reset` and `make check`. The injected `now`. It
  reads the simulated root from config (`PKI_ROOT` path) and takes an environment letter (`STA_ENV=p|t`). Done when: it
  starts under `make setup`, `make reset` empties it, and the README says what it stands in for (the STA, the ARQ files,
  the SPB-Web SPI module) and what it does not.
- [x] **32.3a `mock/sta`: upload.** The STA's file transfer by file code (`CPIC`, `CPIA`, `CQRC`), applying the rules:
  PEM; no chain; no private key; valid chain, key usage and subject for the code; environment letter equal to the
  instance's; duplicate public key refused. The answer carries the manual's states ("Arquivo aceito" / "Certificado
  digital aceito e ativado" / a rejection with the reason). Stored with: CA, serial, institution (ISPB), validity,
  status, public key (Vol. I 4.4.9). Done when: a test per rule, accepted and rejected, and the stored fields.
- [x] **32.3b `mock/sta`: activation and deactivation.** A certificate is accepted, then **activated** after a
  configurable delay (default `0`; the documented real value is `7d`), several can be active per participant and per
  purpose, and every certificate is deactivated automatically **24 hours before `NotAfter`**; a CRL file (`pki crl`)
  read by the same sweep deactivates the revoked. All on the injected `now`, in a sweep like the other services'.
  Done when: tests with a fake clock for the delay, two active at once, the 24-hour rule, the CRL, and a sweep run
  twice changing nothing.
- [x] **32.3c `mock/sta`: published files.** The ARQ-like reads: the active certificates per participant, the
  simulated Bacen's own, and the QR code site certificates (`/api/v1/download/pub/cert/certqrc.zip`, `-h` on the
  homologation instance), each with `ETag` and `Last-Modified` and a `304` when nothing changed. Done when: tests for
  each file's content, only active ones appearing, and the conditional request.
- [x] **32.3d `mock/sta`: the SPB-Web operations.** The allowed IP list per participant (add, remove, list); the
  deactivation **proposal** (a proponent, an optional justification up to 1000 characters) that an operator with the
  "Confirmação" role approves or rejects, a proponent being unable to confirm their own; and the audit log of all of it
  (certificate and connection kinds). Done when: tests for both roles, the self-confirmation refused, the log, and an
  approved proposal turning the certificate inactive on the next published file.
- [x] **32.4 mTLS in `mock/dict` and `mock/spi`.** Serve TLS 1.2 or later with a required client certificate, checked
  against the simulated chain and the active `CERTPIC` list read from `mock/sta` (`32.3c`), with at least the suite above. The
  caller's ISPB comes from the certificate's `OU=ISPB-...`; a different ISPB in `X-Participant-ISPB` or in the path
  `{ispb}` is `403` (the spoofing of phase 7 stops working). The IP list of `mock/sta` is enforced. `/healthz` and the
  control API move to a plain listener on another port inside the container, so the compose healthchecks keep working.
  The simulated banks inside `mock/spi` get their own certificates from the seed. Done when: tests for no certificate,
  wrong chain, wrong purpose, expired, deactivated, wrong environment letter, ISPB mismatch and IP not allowed, and
  `PKI_MODE=off` unchanged.
- [x] **32.5 Exclusive c14n, from scratch.** In `mock/spi/internal/xmldsig`: the Exclusive XML Canonicalization
  (`xml-exc-c14n#`, without comments) for the subset of XML the Pix messages use, with the standard library only.
  Hint for a smaller model: `encoding/xml`'s `Decoder.RawToken` keeps the prefixes and the namespace declarations that
  `Token` resolves away, and the work is the namespace rendering rules (only the visibly used ones are emitted), the
  attribute order, the escaping and the line-end rules. Done when: tests with the examples of the W3C Exclusive XML
  Canonicalization specification (typed in as fixtures, with their source section), the manual's example message, and a
  fuzz test (never panics; canonicalizing twice gives the same bytes).
- [x] **32.6 Sign and verify, from scratch.** Same package: the `Signature` element builder and the verifier for the two
  layouts (SPI with three references, DICT with two), the enveloped-signature transform, SHA-256, RSA-SHA256 (PKCS#1
  v1.5), `KeyInfo` with issuer and serial, and the verification steps of Vol. II 3.3 in that order (digests first). Done
  when: tests sign and verify the manual's example `pacs.008`; reject it after any one changed byte, a removed
  reference, a swapped digest, a wrong signer and a wrong algorithm URI; and a fuzz test on the verifier. Then, in
  **separate commits, copy** the package into `mock/dict` and `wallet` (copy, not import), each with its own tests.
- [x] **32.7 SPI messages.** *Built (spec `docs/superpowers/specs/2026-12-22-spi-signatures-design.md`).* The wallet signs what it sends through the ICOM with its `CERTPIA` (the SPI's `Sgntr` is
  no longer empty) and verifies what it receives; `mock/spi` verifies the sender's signature and signs what it delivers
  with the simulated Bacen's signing certificate, and so do its simulated banks, each with its own key. As the Bacen
  does, the **ingress accepts the message first**; a failed signature or syntax produces an `admi.002` for the sender
  citing the `PI-ResourceId` (the reason found in 32.1). The verifier finds the signer's certificate by issuer and
  serial in the base it fetched from `mock/sta` (cached, refreshed no more than once per 24 h as the manual says for
  the QR code file; the participant keeps its base of the Bacen's certificates), requires purpose `CERTPIA`, active
  and not expired, and that the signer's ISPB is the message's sender. Done when: one test per failed check, the XSD
  contract tests still pass with a signature present, and an end-to-end payment signed in both directions.
- [x] **32.7a The Bacen's own certificate rotation.** *Built; the notices of `mock/sta` are kept in memory.* `mock/spi` and `mock/dict` can hold more than one signing
  certificate of the simulated Bacen, announce a change at least 7 days ahead (a notice the participants can read from
  `mock/sta`, standing for the Comunicado Sisbacen; the delay is configurable and short in tests), and then roll the new
  certificate out gradually (a percentage of messages signed with it, raised by the control API). Participants keep
  verifying with every active Bacen certificate they know. Done when: tests for the notice, the percentage, a participant
  that has not refreshed its base failing on the new certificate, and one that has, passing on both.
- [x] **32.8 DICT messages.** *Built. As the DICT OpenAPI says, only requests that include or alter data are signed:
  queries are not.* The same for
  the DICT in its layout: the wallet's DICT client signs every request except queries, `mock/dict` verifies them and **signs every response**, and the wallet verifies the responses. Includes
  the MED and the reconciliation calls. Done when: the failure tests of 32.7 and the e2e flows (keys, MED,
  reconciliation) green with signatures on, and a test that a query without a signature is accepted while a
  request that changes data without one is refused.
- [x] **32.9 The wallet's client side.** The HTTP clients of the wallet present its `CERTPIC` and check the server as
  the manual says: the chain, the expected host name from config, not expired, accepting **more than one** active Bacen
  certificate. Keys and certificates come from files (paths in config) and are reloaded without a restart when a file
  changes. An ops command `cmd/certs` shows what the wallet holds, when each expires, and what `mock/sta` says about it.
  Done when: tests for a wrong host, an expired server certificate, two active ones, and a reload.
- [x] **32.10 QR code sites and the JWS certificate.** *Built. The host names (`spi-h`, `wallet-h`) exist only in
  development: the wallet is told where they are with `WALLET_QR_HOSTS`.* Dynamic QR code locations are served over HTTPS with a `CERTQRC`
  style certificate (host with `-h` in the homologation instance, no wildcard) registered through `CQRC`, and the JWS
  carries `x5c` with the whole chain, as Vol. II 4 and 5.1 ask. The wallet's JWS check (today without `x5t`) validates
  the chain and the site against the `certqrc` file of `mock/sta`, not only the key at `jku`. Done when: tests for a
  wrong chain, a wildcard host, a missing `x5c`, a site not in the file, and an end-to-end dynamic QR code payment.
- [x] **32.11 Lifecycle scenarios.** *Built in `wallet/e2e/lifecycle_test.go`, deactivating the CERTPIA, which is
  checked on every message (a channel certificate is checked only at the handshake).* End-to-end tests with short validities and a short activation delay in config:
  rotating a participant's certificate with both active at once; a certificate being deactivated 24 hours before
  expiry (a validity just over 24 hours with a short sweep, or a unit test with a fake clock where that is not
  practical); the Bacen activating a new signing or channel certificate gradually while the participant accepts both; a
  revoked certificate coming from a CRL; a deactivation proposal approved by a second operator; a certificate uploaded
  with the wrong purpose. Each ends with the wallet paying again after the fix. Done when: one test per scenario.
- [x] **32.12 Failure injection.** *Built.* Faults in both mocks' control APIs for: the signature removed, a digest altered, the
  content changed after signing, the wrong signer, an expired signer; and a test client in `e2e/` that sends such
  messages. Done when: each fault gets the answer 32.1 recorded and shows in the metrics.
- [x] **32.13 Docs, simulator and CI.** *Built: `make setup` has PKI on by default, CI runs both modes.* Remove the "no mTLS / no signatures" lines (`docs/architecture.md`,
  `docs/integration-guide.md`, `mock/dict/README.md`, `mock/spi/README.md`, `wallet/README.md`) and replace them with how
  the simulation works and how to turn it off. The simulator shows each participant's certificates and their state, and
  can send the deactivation proposals. The "Principles" section of this file stops saying that security is simplified
  on purpose and says it is simulated, and how to turn it off. The integration guide gets a section for a client that connects with its own
  certificate (the `pki` tool, plus `openssl` commands as the manual route). CI runs the end-to-end tests in both
  modes. Done when: `e2e/closing_test.go` and `e2e/med_test.go` pass with `PKI_MODE=on` and `off` in CI, and a grep for
  "no mTLS" in the docs finds nothing stale.

## Left out on purpose

| Item | Why |
|------|-----|
| Rate-limit policies | Failure simulation covers the `429` case |
| Pix Parcelado, Pix Garantido | On the Bacen's agenda but no spec checked yet; they wait for one like phases 5 and 16 |
| Reconciliation with SPI statements | Same: the spec was not checked; phase 13 is where it would come in |
| Real ICP-Brasil certificates, Bacen homologation, RSFN | Paid, regulated or closed; phase 32 simulates the chain and the services around it |
| Online certificate revocation checks (CRL, OCSP) | The Pix does not do them either (Vol. II 5.6); revocation comes from the registry |
| Receipts as PDF | The structured receipt (phase 20) is what a front end needs; a PDF is presentation |
| Indirect participants | Only direct participants exist |
| API Pix `lotecobv` (batches of due-date charges) | Charges are made one at a time; nothing in the wallet needs batches |
| API Pix `webhookrec` and `webhookcobr` | Pix Automático changes are read by polling the API |
| API Pix `PATCH /solicrec` and `POST /cobr/{txid}/retentativa` | The wallet cancels on the payer's side over gRPC and schedules the retries itself |
