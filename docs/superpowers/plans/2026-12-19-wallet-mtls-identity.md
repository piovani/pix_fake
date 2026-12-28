# Wallet identity over mTLS Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The wallet's gRPC and API Pix servers require a client certificate from the simulated PKI and take the actor from it, so A1 to A5 and L1 are closed.

**Architecture:** A new `CERTCLI` purpose in the `pki` tool issues client certificates whose URI SAN names a customer or an operator. A new `wallet/internal/identity` package verifies the chain, purpose and environment during the TLS handshake and turns the leaf into a `Principal`. The gRPC interceptor and the API Pix middleware read the principal; the header identity is read only when mTLS is off.

**Tech Stack:** Go 1.27 standard library (`crypto/tls`, `crypto/x509`), grpc-go `credentials`, the `pki` tool, bash scripts.

**Spec:** `docs/superpowers/specs/2026-12-19-wallet-mtls-identity-design.md`

## Changes from the spec (found reading the code; the owner confirms them with this plan)

1. **Operator is a superuser, not an impersonator.** An operator certificate is authorized on every account and sends no header; a customer certificate acts only as itself. The header (`x-customer-id`, and the customer part of `X-Account-Id` checks) never decides anything when mTLS is on. This removes the "operator names a customer" rule of the spec and keeps its anti-goal.
2. **Own server settings.** `WALLET_TLS_CERT`/`WALLET_TLS_KEY` are the wallet's *client* certificate (`CERTPIC`) toward the DICT and SPI, so they cannot serve the wallet's own servers. New settings: `WALLET_SERVER_MTLS` (`on`/`off`, default `off`), `WALLET_SERVER_CERT`, `WALLET_SERVER_KEY` (a `bc-channel` server certificate), and `WALLET_TLS_ROOTS` is reused as the trust anchor. It is a switch of its own, not `WALLET_PKI_MODE`, so the e2e suite can run the wallet over mTLS while the mocks stay on plain HTTP.
3. `WALLET_REQUIRE_ACTOR` keeps its meaning only while `WALLET_SERVER_MTLS=off`.

## Global Constraints

- RSA 2048, exponent 65537, SHA-256 with RSA; a new key per certificate; subject `O=SIMULATED - NOT ICP-BRASIL`; environment letter `t` by default (`pki-profile.md` R1, R4 to R8).
- `WALLET_SERVER_MTLS=off` keeps today's behaviour exactly (header identity, `WALLET_REQUIRE_ACTOR`).
- TLS 1.2 minimum, the cipher suites of `mock/dict/internal/pki/pki.go` `TLSConfig`.
- Every refusal says the same thing whatever the reason (no oracle): gRPC `Unauthenticated`/`PermissionDenied` with fixed text, API Pix `403` with `AcessoNegado`.
- Commit messages in English, one line, no trailers; work on a branch, never `main`.

## Review Focus

- A certificate of another purpose (a participant `CERTPIC`, a `bc-channel` server certificate) used as a customer certificate: refused. (Task 1, Task 2)
- An expired or not-yet-valid customer certificate, and one of the other environment: refused at the handshake. (Task 2)
- A customer certificate that also sends `x-customer-id` / `X-Account-Id` naming someone else: the header changes nothing. (Task 3, Task 4)
- A valid certificate whose SAN names a customer that has no access (or does not exist): `PermissionDenied`, not `Internal`. (Task 3)
- A plain-text client talking to the TLS port, or TLS 1.1: the connection fails, no request reaches a handler. (Task 2, Task 5)

---

### Task 1: `CERTCLI` purpose in the `pki` tool

**Files:**
- Modify: `pki/internal/pki/pki.go` (Purpose consts, `Purposes`, `Options`, `validate`, `subjectOf`, `Issue`, `checkPurpose`), `pki/internal/cli/cli.go` (`sign`: `--principal` flag), `docs/security/pki-profile.md` (new row), `pki/README.md`
- Test: `pki/internal/pki/pki_test.go`, `pki/internal/cli/cli_test.go`

**Interfaces:**
- Produces: `pki.CLI Purpose = "cli"`; `Options.Principal string` (a `urn:pixfake:customer:<uuid>` or `urn:pixfake:operator:<name>`); `pki.PrincipalOf(cert *x509.Certificate) (string, bool)`. CLI: `pki issue --type cli --name <n> --ispb <8 digits> --principal <urn>`.

- [ ] **Step 1: Write the failing tests** in `pki_test.go`: `TestIssueCLICertificate` issues a `cli` certificate and asserts: one URI SAN equal to the principal, `ExtKeyUsage == [ClientAuth]`, key usage digital signature + key encipherment, no SISBACEN OU, `Check(cert, CLI, ...)` is nil; `TestCLIAndPICDoNotVerifyAsEachOther` asserts `Check(cliCert, PIC, ...)` and `Check(picCert, CLI, ...)` both return `ErrWrongPurpose`; `TestCLIRequiresAWellFormedPrincipal` asserts `Issue` returns `ErrInvalid` for an empty principal, `urn:pixfake:other:x`, and `urn:pixfake:customer:not-a-uuid`; `TestOnlyCLICarriesAURISAN` asserts an issued `pia`/`pic` has none and `Issue` refuses `--principal` for them. In `cli_test.go`: `TestIssueCLIFromTheCommandLine` runs `issue --type cli ... --principal ...` and asserts exit 0 and the files in `certs/` and `keys/`.
- [ ] **Step 2: Run** `cd pki && go test ./...` — expected: FAIL (`undefined: CLI`).
- [ ] **Step 3: Implement** the purpose: `CLI` joins `Purposes` (no `FileCodes` entry, it is not uploaded to the STA); `validate` requires `ISPB`, no SISBACEN, a name, and a principal matching `^urn:pixfake:(customer:[0-9a-f-]{36}|operator:[a-z][a-z0-9-]{1,30})$` for `CLI` and an empty principal for the others; `subjectOf` gives `CN="<name> <E><nnn>"` with `OU=ISPB-<ispb>` only; `Issue` writes the URI SAN; `checkPurpose` for `CLI` expects client-auth EKU with encipherment and exactly one URI SAN that matches the pattern, and for every other purpose expects none.
- [ ] **Step 4: Run** `cd pki && go test -race ./...` — expected: PASS.
- [ ] **Step 5: Document** the row `CERTCLI | (none) | wallet client: customer or operator | digital signature, key encipherment | client authentication | ours` and the SAN grammar in `pki-profile.md`; one usage example in `pki/README.md`.
- [ ] **Step 6: Commit** `git commit -am "add the CERTCLI purpose to the pki tool"`.

### Task 2: the `identity` package

**Files:**
- Create: `wallet/internal/identity/identity.go`, `wallet/internal/identity/verify.go`, `wallet/internal/identity/identitytest/identitytest.go`
- Test: `wallet/internal/identity/identity_test.go`, `wallet/internal/identity/verify_test.go`

**Interfaces:**
- Produces:
  - `type Kind string` with `Customer`, `Operator`; `type Principal struct { Kind Kind; ID string }`.
  - `func FromContext(ctx context.Context) (Principal, bool)`; `func WithPrincipal(ctx context.Context, p Principal) context.Context`.
  - `func ParsePrincipal(uri *url.URL) (Principal, error)` for the SAN grammar of Task 1.
  - `type Config struct { RootsFile, CertFile, KeyFile, Env string; Now func() time.Time }`; `func NewVerifier(Config) (*Verifier, error)`; `func (v *Verifier) TLSConfig() *tls.Config` (TLS 1.2+, server certificate from `CertFile`/`KeyFile`, `ClientAuth: tls.RequireAnyClientCert`, `VerifyConnection` doing the chain, client-auth usage, purpose, environment letter, validity and SAN checks); `func (v *Verifier) Principal(cs tls.ConnectionState) (Principal, error)`.
  - `identitytest`: `func New(t *testing.T) *Chain` with `(*Chain).Roots() string` (file path), `ServerPair() (certFile, keyFile string)`, `Client(p Principal, opts ...Option) tls.Certificate`, options `Expired()`, `Production()`, `AsParticipant()` (a `CERTPIC` shape), `AsServer()`. Pure standard library, in memory, keys written under `t.TempDir()`.

- [ ] **Step 1: Write the failing tests** in `verify_test.go`: `TestAValidCustomerCertificateIsAccepted` (real TLS handshake over `net.Pipe`/loopback, `Principal` returns `{Customer, id}`); one `TestRefused…` per case: no client certificate, another CA, expired, production certificate with `Env: "t"`, a `CERTPIC` shape, a server-auth shape, a SAN of an unknown grammar, TLS 1.1 client. Each asserts the handshake fails and never yields a principal. `identity_test.go`: `TestParsePrincipal` table (customer, operator, bad scheme, bad uuid, extra path).
- [ ] **Step 2: Run** `cd wallet && go test ./internal/identity/...` — expected: FAIL (package missing).
- [ ] **Step 3: Implement** `NewVerifier` and `TLSConfig` following `mock/dict/internal/pki/pki.go` (`Guard.TLSConfig`/`verify`): same cipher suites, `RequireAnyClientCert` plus `VerifyConnection` so the failure reason is ours; the chain is checked with `x509.VerifyOptions{Roots, Intermediates (from the presented chain), CurrentTime: Now(), KeyUsages: ClientAuth}`; the purpose rules are the `CLI` rules of Task 1 (client-auth EKU, digital signature and key encipherment, exactly one matching URI SAN, organisation, environment letter equal to `Env`). `identitytest` builds root → intermediate → leaves with the standard library.
- [ ] **Step 4: Run** `cd wallet && go test -race ./internal/identity/...` — expected: PASS.
- [ ] **Step 5: Commit** `git commit -am "add the identity package: principal and mTLS verification"`.

### Task 3: gRPC takes the actor from the certificate

**Files:**
- Modify: `wallet/internal/grpcapi/authorization.go`
- Create: `wallet/internal/grpcapi/identity.go`
- Test: `wallet/internal/grpcapi/identity_test.go`, `wallet/internal/grpcapi/security_test.go` (A1), `wallet/internal/grpcapi/authorization_test.go`

**Interfaces:**
- Consumes: `identity.Verifier`, `identity.Principal`, `identity.FromContext/WithPrincipal` (Task 2); `Authorizer`, `Owners` (existing).
- Produces: `func Identity(v *identity.Verifier) []grpc.ServerOption` returning `grpc.Creds(credentials.NewTLS(v.TLSConfig()))` and a first unary interceptor that reads `peer.FromContext` → `credentials.TLSInfo` → `v.Principal` and stores it in the context; `AuthorizationInterceptor(a Authorizer, owners Owners, require bool)` keeps its signature and now reads `identity.FromContext` first: a customer principal is the actor (the `x-customer-id` metadata is ignored), an operator principal is allowed on everything (no `Authorize` call, one `slog.InfoContext` line with the operator id and the method), no principal falls back to today's header rules.

- [ ] **Step 1: Write the failing tests.** `identity_test.go` (unit, fake authorizer and owners): `TestACustomerPrincipalIsTheActorWhateverTheHeaderSays` (principal ana, header `x-customer-id: bruno` → `Authorize` is called with actor `ana`); `TestAnOperatorIsAllowedOnEveryMethod` (every key of `methodActions` and `methodObjects`, no `Authorize` call, handler called); `TestAPrincipalWithNoAccessIsPermissionDenied` (authorizer returns `customer.ErrDenied` for a customer that does not exist → `PermissionDenied`, not `Internal`); `TestWithAPrincipalTheRequirementFlagIsMoot`. Real-server test with `identitytest`: `TestA1_GetBalanceOfAnotherAccount` rewritten from `TestExploitA1_...` in `security_test.go`: a server with `Identity` and the real `customer.Service` over the in-memory store (or `fakeAuthorizer`) — no certificate → the dial/call fails, customer A's certificate on account B → `PermissionDenied`, on its own account → the balance.
- [ ] **Step 2: Run** `cd wallet && go test ./internal/grpcapi/ -run 'Principal|Operator|A1'` — expected: FAIL.
- [ ] **Step 3: Implement** `Identity` in `identity.go` and the principal branch in `AuthorizationInterceptor` (extract the actor choice into `func actorOf(ctx context.Context) (actor string, operator bool, ok bool)`).
- [ ] **Step 4: Run** `cd wallet && go test -race ./internal/grpcapi/...` — expected: PASS, including the unchanged header-mode tests.
- [ ] **Step 5: Commit** `git commit -am "take the gRPC actor from the client certificate"`.

### Task 4: API Pix takes the actor from the certificate

**Files:**
- Modify: `wallet/internal/pixapi/pixapi.go` (`auth`, `WithAccounts`, new `WithIdentity`)
- Test: `wallet/internal/pixapi/security_test.go` (A5), `wallet/internal/pixapi/identity_test.go`

**Interfaces:**
- Consumes: `identity.Verifier`, `identity.FromContext/WithPrincipal`; `customer.Action` (`Read` for `GET`, `Manage` otherwise).
- Produces: `type Authorizer interface { Authorize(ctx context.Context, actor, accountID string, action customer.Action, amountCents int64) error }`; `func (s *Server) WithIdentity(v *identity.Verifier, a Authorizer) *Server`. `cmd/api` serves the API Pix with `tls.NewListener(lis, v.TLSConfig())`. With `WithIdentity`, `auth` reads the principal from `r.TLS` (via `v.Principal(*r.TLS)`), then: customer → `Authorize(customerID, accountFromHeader, action)`, denied → `403 AcessoNegado`; operator → any existing account; no TLS state → `403`.

- [ ] **Step 1: Write the failing tests.** `TestExploitA5_…` becomes `TestA5_ACertificateOfAnotherCustomerGetsForbidden` using `httptest.NewUnstartedServer` + `identitytest`: no certificate → client error at the handshake; customer A's certificate with `X-Account-Id` of customer B → `403`; with its own account → `200`; customer A's certificate and a header naming B in `x-customer-id` → still decided by A; an operator certificate on any existing account → `200`; an unknown account → `403` with the same body as a forbidden one.
- [ ] **Step 2: Run** `cd wallet && go test ./internal/pixapi/ -run 'A5|Identity'` — expected: FAIL.
- [ ] **Step 3: Implement** `WithIdentity` and the extra branch in `auth`; the `403` body is the existing `problem(w, 403, "AcessoNegado", "Acesso Negado", ...)` with one fixed detail text for every denial.
- [ ] **Step 4: Run** `cd wallet && go test -race ./internal/pixapi/...` — expected: PASS, header-mode tests unchanged.
- [ ] **Step 5: Commit** `git commit -am "take the API Pix actor from the client certificate"`.

### Task 5: configuration and wiring in `cmd/api`

**Files:**
- Modify: `wallet/internal/platform/config/config.go`, `wallet/cmd/api/main.go`
- Test: `wallet/internal/platform/config/config_test.go`

**Interfaces:**
- Consumes: `identity.NewVerifier`, `grpcapi.Identity`, `pixapi.Server.WithIdentity`.
- Produces: `Config.ServerMTLS bool`, `Config.ServerCertFile`, `Config.ServerKeyFile`, `Config.PKIEnv string` from `WALLET_SERVER_MTLS` (`on`/`off`, anything else is an error), `WALLET_SERVER_CERT`, `WALLET_SERVER_KEY`, `WALLET_PKI_ENV` (default `t`); `WALLET_TLS_ROOTS` is the trust anchor.

- [ ] **Step 1: Write the failing tests** in `config_test.go`: default is off; `on` requires `WALLET_SERVER_CERT`, `WALLET_SERVER_KEY` and `WALLET_TLS_ROOTS` (error names the missing one); `maybe` is an error.
- [ ] **Step 2: Run** `cd wallet && go test ./internal/platform/config/` — expected: FAIL.
- [ ] **Step 3: Implement** config parsing; in `main.go`, when `ServerMTLS`: build the verifier, add `grpcapi.Identity(v)...` before `grpcapi.Authorization(...)`, wrap the HTTP listener with `tls.NewListener(httpLis, v.TLSConfig())`, call `WithIdentity(v, customers)`; log `mtls on` at start; when off, log a warning line `server identity is a header (WALLET_SERVER_MTLS=off)`.
- [ ] **Step 4: Run** `cd wallet && go build ./... && go test ./internal/platform/config/` — expected: PASS.
- [ ] **Step 5: Commit** `git commit -am "serve the wallet over mTLS when WALLET_SERVER_MTLS is on"`.

### Task 6: certificates for the environment and the scripts

**Files:**
- Create: `scripts/pki-wallet.sh`
- Modify: `Makefile` (`pki-wallet` target, listed in `.PHONY`), `scripts/e2e.sh`, `scripts/sim.sh`, `scripts/coverage.sh` if it starts the wallet

**Interfaces:**
- Produces: idempotent `scripts/pki-wallet.sh` issuing into `.pki/certs` and `.pki/keys`: `wallet-api-server` (`--type bc-channel --host wallet-h --ispb 99000001`), `operator-simulator` (`--type cli --principal urn:pixfake:operator:simulator`), and `customer-ana`, `customer-bruno`, `customer-padaria`, `customer-eduarda` (`--principal urn:pixfake:customer:<seed id>`, ids from `wallet/internal/seed`). A `chain` file `.pki/wallet-api-server-chain.pem` like `pki-seed.sh` writes for the mocks.

- [ ] **Step 1: Write** the script following the structure of `scripts/pki-seed.sh` (`set -euo pipefail`, build the `pki` binary into a temp dir, skip what exists).
- [ ] **Step 2: Run** `make pki && ./scripts/pki-wallet.sh && ./scripts/pki-wallet.sh` — expected: second run prints nothing new and exits 0; `openssl x509 -in .pki/certs/customer-ana.pem -noout -ext subjectAltName` shows the `urn:pixfake:customer:` URI.
- [ ] **Step 3: Wire** `e2e.sh` and `sim.sh`: run `make pki-wallet` first, export `WALLET_SERVER_MTLS=on`, `WALLET_SERVER_CERT=.pki/wallet-api-server-chain.pem`, `WALLET_SERVER_KEY=.pki/keys/wallet-api-server.key`, `WALLET_TLS_ROOTS=.pki/root.pem` for the API; `e2e.sh` also exports `WALLET_E2E_CERT_DIR=.pki`, `WALLET_E2E_TLS_SERVER_NAME=wallet-h`; the readiness probes of `e2e.sh` (`/dev/tcp`) keep working because they only open the TCP port.
- [ ] **Step 4: Commit** `git commit -am "issue the wallet's certificates and start the wallet over mTLS in the scripts"`.

### Task 7: the e2e suite acts through certificates; A2 to A4 and L1 become refusals

**Files:**
- Modify: `wallet/e2e/keys_test.go` (`setup`, the gRPC client), `wallet/e2e/automatic_test.go` and `wallet/e2e/schedule_test.go` (their own `grpc.NewClient`), `wallet/e2e/security_bola_test.go`, `wallet/e2e/security_med_test.go`, `wallet/e2e/security_object_authorization_test.go`, `wallet/e2e/security_spoof_test.go` if it names `x-customer-id`
- Create: `wallet/e2e/identity_test.go`

**Interfaces:**
- Consumes: `WALLET_E2E_CERT_DIR`, `WALLET_E2E_TLS_SERVER_NAME` (Task 6), the certificates named there.
- Produces: `func dialWallet(t *testing.T, who string) *grpc.ClientConn` where `who` is `operator-simulator` or `customer-<name>`; `env` keeps its fields and gains `asCustomer(t, name) env` (a copy bound to that customer's connection), replacing the `asCustomer` metadata helper of `security_object_authorization_test.go`. `setup(t)` uses the operator by default so the existing tests keep their meaning.

- [ ] **Step 1: Write the failing tests** in `identity_test.go`: `TestAConnectionWithoutACertificateIsRefused` (insecure client and TLS client without a certificate both fail on the first call), `TestACertificateOfAnotherPurposeIsRefused` (the wallet's own `CERTPIC` from `.pki/certs/wallet-pic.pem` if present, else skip with the reason), `TestACustomerActsOnlyOnItsAccounts` (Ana reads her balance and the joint account's; Bruno gets `PermissionDenied` on Ana's), `TestTheHeaderChangesNothingOverMTLS` (Bruno's certificate with `x-customer-id` of Ana is still refused on Ana's account). Rewrite `TestExploitA2_/A3_/A4_` and `TestExploitL1_` as `TestA2_…`, `TestA3_…`, `TestA4_…`, `TestL1_…` asserting `PermissionDenied` for another customer's certificate; adapt the three tests of `security_object_authorization_test.go` to `e.asCustomer`.
- [ ] **Step 2: Run** `make e2e` — expected: FAIL before the helpers exist.
- [ ] **Step 3: Implement** `dialWallet` (TLS 1.2+, `ServerName` from the env, roots from `root.pem`, client certificate from the named files) and switch every `grpc.NewClient(os.Getenv("WALLET_E2E_GRPC_ADDR"), insecure…)` to it; the API Pix HTTP client in `e2e` also gets the operator certificate and an `https` base URL (the env var `WALLET_E2E_PIX_API_URL` becomes `https://localhost:<port>` in `e2e.sh`).
- [ ] **Step 4: Run** `make e2e` — expected: PASS, no skips beyond those already present.
- [ ] **Step 5: Commit** `git commit -am "run the e2e suite through certificates and turn the exploit tests into refusals"`.

### Task 8: the simulator presents the operator certificate

**Files:**
- Modify: `simulator/main.go` (`config`, `grpc.NewClient`), `simulator/api.go` (`http` client), `scripts/sim.sh`
- Test: `simulator/main_test.go` (config), `simulator/api_test.go`

**Interfaces:**
- Produces: `SIM_WALLET_TLS_CERT`, `SIM_WALLET_TLS_KEY`, `SIM_WALLET_TLS_ROOTS`, `SIM_WALLET_TLS_SERVER_NAME`; when unset the simulator dials as today (plain), so it still runs against a wallet with mTLS off. `SIM_WALLET_PIX_URL` becomes `https://localhost:9091` in `sim.sh`.

- [ ] **Step 1: Write the failing test** `TestTheSimulatorBuildsTLSCredentialsFromItsSettings` (a config with the four settings from `identitytest`-like files yields a client config with one certificate, the roots, and the server name; with none set, `nil`); the existing `X-Account-Id` tests keep passing.
- [ ] **Step 2: Run** `cd simulator && go test ./...` — expected: FAIL.
- [ ] **Step 3: Implement** a `tlsConfig(cfg) (*tls.Config, error)` used by both the gRPC dial (`credentials.NewTLS`) and the `http.Transport`; `sim.sh` exports the four variables with the operator certificate.
- [ ] **Step 4: Run** `cd simulator && go test -race ./... && make sim` (start, `curl -sk https://localhost:9091/api/v2/...` refused without a certificate, the simulator page lists accounts) — expected: PASS and the page loads the balances.
- [ ] **Step 5: Commit** `git commit -am "make the simulator call the wallet with the operator certificate"`.

### Task 9: documentation and findings

**Files:**
- Modify: `docs/roadmap.md` (phase 8 items, table row), `docs/security/pki-profile.md` ("What the simulation changes"), `docs/architecture.md`, `wallet/README.md`, `README.md`, `docs/reviews/2026-12-14-phase-7-wave-1.md` and `2026-12-14-phase-7-wave-3.md` (status of A1 to A5, L1), the spec (apply the three changes above)
- Create: `docs/reviews/2026-12-19-phase-8-wallet-mtls.md`

- [ ] **Step 1: Write** the review note: what was closed (A1 to A5, L1) with the test that proves each, what is not (a stolen client key; no revocation check, as `pki-profile.md` R9 says; OAuth scopes are stage 2).
- [ ] **Step 2: Update** the roadmap: the "Real authentication" item is done, a new item "OAuth 2.0 with scopes on the API Pix (stage 2)" is added open, the table says `Phase 8: In progress (wallet identity done; OAuth scopes open)`.
- [ ] **Step 3: Update** the READMEs and `architecture.md` where they say the wallet's identity is a header; add the new environment variables to the wallet README table.
- [ ] **Step 4: Run** the whole battery: `make lint staticcheck vuln tidy proto-check test test-integration e2e` — expected: every target exits 0.
- [ ] **Step 5: Commit** `git commit -am "document the wallet identity over mTLS and close the phase 7 findings it answers"`.
