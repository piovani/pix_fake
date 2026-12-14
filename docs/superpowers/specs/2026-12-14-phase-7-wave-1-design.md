# Phase 7, wave 1: security tests as Go tests (design)

Depends on PR 23 (Go 1.27.5 and updated dependencies); this branch starts from it.

## Intent

Run wave 1 of [the attack plan](../../security/2026-12-05-plano-de-ataque.md) (chapters A to D) against the wallet and
the mocks, and leave every attack in the repository as a Go test, so the result is repeatable and guards against
regressions. Phase 8 fixes what is found; this wave only finds, proves and documents.

## Goals

- One Go test per attack step of chapters A (BOLA/IDOR), B (JWS forgery), C (SSRF) and D (participant spoofing), run
  locally against test servers and throwaway PostgreSQL, never against anything real.
- Each confirmed finding becomes a `docs/reviews/` item: severity, `file:line`, reproduction (the test name), fix.
- Defenses that hold are pinned by a test, so a later change cannot remove them silently.

## Non-goals

- No fix to the product code (phase 8). No mTLS, no authentication, no new dependency.
- Waves 2 to 4 (chapters E to L) are not part of this change.
- No manual tooling (Burp, grpcurl) as a deliverable.

## Constraints

- The default suite and the CI stay green: every test passes today.
- No test is skipped or weakened (user rule). No code comments (user rule).
- Tests follow the existing layout: next to the code under test, on its existing harnesses (bufconn or the gRPC test
  server, `httptest`, `pgtest`), named after the attack.

## Approaches

1. **Go tests that assert the secure behavior, behind a build tag.** Holes show as failures. Rejected: the failing
   tests are outside the default suite, so CI would not guard them, and a tag nobody runs rots.
2. **Go tests in the default suite; a defense that holds asserts the defense, a hole asserts the exploit works,
   named `TestExploit...` with its finding id.** Chosen. CI stays green and the evidence runs on every build. When
   phase 8 fixes a hole its `TestExploit...` fails, and the author flips it into a defense test in the same change.
3. **Scripts plus a report, no tests.** Rejected by the owner (Go tests were asked for).

## How each chapter is tested (the builder may adjust within the plan)

- **A:** gRPC calls with another account's `account_id` (`GetBalance`, `GetStatement`, `ListPayments`,
  `CreatePayment`, keys, schedules, automatic) and API Pix calls with another account's `X-Account-Id`
  (`/cob`, `/pix`, `/cob/{txid}`); unknown, empty and malformed ids. Expected today: exploits succeed.
- **B:** forged JWS against `jws.Verifier`: `jku` on another host, `alg: none`, `HS256` with the public key as secret,
  unknown `kid`, `crit`, cache poisoning of `{jku, kid}`. Expected today: all rejected.
- **C:** `validateLocation` and the location fetch against loopback, link-local, encoded IPs, userinfo, odd ports,
  redirects and a DNS-rebinding stand-in (a resolver that changes answer). Whatever the code does today is pinned.
- **D:** forged `pacs.008`, `pacs.004` and `pacs.002` posted to the SPI mock as an arbitrary ISPB and consumed by the
  wallet worker; a DICT answer with another participant's data; replay of a processed message.

## Left to the builder

Test file names and helpers; how to build the wallet-plus-SPI scenario for D from the existing e2e harness; the exact
severity wording of each review item (a call to be marked as such in the item).

## Sizing

A project in volume but not in design (the plan already holds the design). No builder-check subagent: the plan is the
detailed spec. Next step after approval: the implementation plan.
