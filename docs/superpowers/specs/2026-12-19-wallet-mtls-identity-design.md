# Wallet identity over mTLS (phase 8)

Status: **approved by the owner (2026-12-19), with the three changes of the plan** (`docs/superpowers/plans/2026-12-19-wallet-mtls-identity.md`: the operator is a superuser and sends no header, the server has its own settings and `WALLET_SERVER_MTLS` switch, `WALLET_REQUIRE_ACTOR` matters only with mTLS off). Where this text differs, the plan wins. Built as the plan says; two further calls made while building are in the plan's ledger rulings and in `docs/reviews/2026-12-19-phase-8-wallet-mtls.md` (the public QR locations on their own plain listener, `WALLET_QR_ADDR`; the server certificate is a `qrc` one).

## Intent

Today anyone who can reach the wallet names who they are: `x-customer-id` on the gRPC API and `X-Account-Id` on the API Pix are
plain text. Phase 7 showed what that costs (A1 to A5, L1), and phase 8 already made every gRPC method authorize against the
account it reaches (`grpcapi.Authorization`, `grpcapi.Owners`). What is missing is the other half: an identity the caller
**cannot forge**. This design gives the wallet's own servers a verified client certificate, issued by the simulated PKI of
phase 32, and makes the authorization layer take the actor from it.

The owner chose this path (mTLS on the wallet's servers) over turning `WALLET_REQUIRE_ACTOR` on by default alone, which would
only close the "no credential" case and would be thrown away later.

## Goals

- Both wallet servers (gRPC and API Pix) refuse a connection with no valid client certificate when `WALLET_PKI_MODE=on`.
- The actor of a call comes from the certificate, not from a header the caller writes.
- The exploit tests of A1 to A5 and L1 become refusal tests against a wallet with `WALLET_PKI_MODE=on`.
- `make up`, `make sim`, the simulator and `make e2e` keep working, with certificates (R3: `on` is the default in `make up` and CI).

## Non-goals

- Real ICP-Brasil certificates, or any production trust anchor (R1 of the PKI profile).
- Authentication of end users (login, passwords, a mobile app). The principal is a customer or an operator, as a system
  client.
- Per-request message signing of the wallet's own API (the XMLDSig of phase 32 is for the SPI and DICT messages).
- OAuth 2.0 tokens and scopes: a second stage (below), not this one.

## Anti-goals

- A header that still decides who the caller is when mTLS is on. If a path exists where `x-customer-id` from a client without
  a matching certificate is believed, the design failed even if the tests pass.
- Shipping a mode that works only with the mTLS stub turned off.

## Constraints

- `PKI_MODE=off` keeps today's behaviour exactly (header identity), so the local-dev switch survives (R3). The wallet reads it
  from the `WALLET_PKI_MODE` it already has for the channel to the DICT and the SPI.
- The certificate rules of `docs/security/pki-profile.md` hold: RSA 2048, SHA-256, a new key per certificate, one purpose per
  certificate, the `SIMULATED - NOT ICP-BRASIL` subject, environment letter checked.
- A customer cannot ask the wallet for another customer's data by presenting a certificate of the wrong purpose (a participant
  `CERTPIC` must not log in as a customer).

## Approaches

1. **mTLS in the wallet's own servers (chosen).** `crypto/tls` on the gRPC listener and on the API Pix `http.Server`, with the
   chain, purpose and environment checks of the mocks' `Guard`. The principal is read from the verified leaf and put in the
   request context. It is the only one that makes the identity unforgeable without new infrastructure, and it reuses the
   code and the tool of phase 32. Cost: the simulator, the e2e tests and the scripts must hold certificates.
2. **A TLS-terminating proxy in front of the wallet that writes the identity into a header.** Less Go code, but the wallet
   would trust a header again, and the header is the thing this phase is removing. It also adds a component to `make up`.
3. **Bearer tokens from a built-in issuer, no mTLS.** Simple for callers, but it does not use the PKI, does not look like the
   Bacen's model, and the issuer needs its own credentials, which is the same problem one step later.

## Design

**Principal.** A new package `wallet/internal/identity` holds `Principal` (`Kind`: customer or operator; `ID`) and the
context helpers. The authorization layer asks `identity.FromContext(ctx)` first. `x-customer-id` is read **only** in
`PKI_MODE=off`.

**The certificate.** A new purpose in the PKI profile, `CERTCLI`: the client certificate of a customer or an operator of the
wallet (ours; the manuals read state nothing for it). Key usage digital signature and key encipherment, extended key usage client
authentication, issued by the simulated intermediate, one purpose per certificate. The principal is named in a URI SAN:
`urn:pixfake:customer:<uuid>` or `urn:pixfake:operator:<name>`, with `CN` as a readable label only. A `CERTPIC`, `CERTPIA` or
`CERTQRC` does not verify as a `CERTCLI` and the reverse (the tool's tests already check this for the other types).

**Verification.** One shared function in a package both wallet servers use, copying the `Guard.verify` structure of the mocks
(chain to the simulated root, client-auth usage, purpose, environment letter, validity at the injected clock) and then
extracting the SAN. A connection that fails is refused at the handshake. The wallet's server certificate comes from the
same intermediate, purpose server authentication.

**Operators.** A customer certificate acts only as that customer: `x-customer-id` from it is ignored, and a different value is
refused (`PermissionDenied`), so the header cannot widen it. An **operator** certificate has no accounts of its own and may
name the customer it acts as in `x-customer-id`, and the call is logged with both ids. The simulator and the e2e tests use an
operator certificate. This keeps what they do today (act as many customers) without leaving the header open to everyone.
Phase 28's operator list and roles will sit on the same principal.

**The API Pix.** The same verification on the HTTP server. `X-Account-Id` stays as the way to name the account, but it is now
authorized against the principal with the customer module's `Authorize` (as the gRPC methods are), so a certificate of
customer A naming an account of customer B gets `403`, the answer the API Pix already gives for a missing identity.

**Configuration.** With `WALLET_PKI_MODE=on` the wallet already requires `WALLET_TLS_CERT`, `WALLET_TLS_KEY` and
`WALLET_TLS_ROOTS`; the server side reuses them and the same chain. `WALLET_REQUIRE_ACTOR` keeps its meaning in `off` mode and
is ignored in `on` mode (a certificate is always required).

**Tests.** Per method of both servers: no certificate, a certificate of another CA, an expired one, one of the wrong purpose, a
customer certificate that writes another customer in the header, and the operator impersonation that is allowed. The
exploit tests A1 to A5 and L1 are rewritten to run against `PKI_MODE=on` and to expect the refusal. The existing e2e suite
runs with an operator certificate and acts as customers through the header.

## Stages

1. **mTLS and the principal** (this design): the profile row and the tool support for `CERTCLI`, the shared verification, both
   servers, the authorization change, the simulator, the e2e suite, the scripts, the docs, and the exploit tests turned into
   refusals. Closes A1 to A5 and L1.
2. **OAuth 2.0 client credentials with scopes on the API Pix** (`cob.read`, `cob.write`, `pix.read`, ...), over the same
   certificate. The roadmap's "OAuth 2.0 over mTLS" line. Separate design when stage 1 is done.

## Left to the builder

- The exact SAN grammar and the error messages (kept the same for every refusal, as the gRPC authorization already does).
- Whether the verification is a package of its own or lives in `identity`.
- How `make pki` issues the default operator and customer certificates for the seed (one per seeded customer, plus one
  operator).
- The gRPC client option the simulator and the e2e suite share.

## Calls I made (to check)

- The principal in a **URI SAN**, not in the CN: the CN already carries the legal name in the participant profile.
- An **operator** certificate that can name the customer it acts as, rather than one certificate per seeded customer in the
  simulator and e2e: it keeps both unchanged in behaviour.
- A customer certificate **cannot** use the header at all.
- Stage 2 (OAuth tokens and scopes) left out on purpose.
