# Phase 8: the wallet's identity over mTLS

Closes the findings of phase 7 that came from the wallet having no identity. Design: `docs/superpowers/specs/2026-12-19-wallet-mtls-identity-design.md`; plan: `docs/superpowers/plans/2026-12-19-wallet-mtls-identity.md`.

## What was closed

With `WALLET_SERVER_MTLS=on` the gRPC API and the API Pix require a client certificate of the simulated PKI, purpose `cli` (CERTCLI), whose URI SAN names the principal: `urn:pixfake:customer:<uuid>` or `urn:pixfake:operator:<name>`. The actor is the principal. `x-customer-id` and `X-Account-Id` decide nothing. A customer certificate acts only as that customer, through the same `customer.Service.Authorize` as before; an operator certificate is allowed on every account and logged.

| Id | What was wrong | Proof |
|---|---|---|
| A1 | any caller read the balance of any account | `TestA1_ABalanceIsReadOnlyThroughACertificateWithAccess` (`wallet/internal/grpcapi/identity_test.go`) |
| A2 | statement and payments of another account | `TestA2_AnotherCustomersStatementAndPaymentsAreRefused` (`wallet/e2e/security_bola_test.go`) |
| A3 | paying from another customer's account | `TestA3_PayingFromAnotherCustomersAccountIsRefused` (e2e) |
| A4 | keys of another account | `TestA4_AnotherCustomersKeysAreRefused` (e2e) |
| A5 | the API Pix trusted the `X-Account-Id` header alone | `TestA5_ACustomerCertificateActsOnlyOnItsOwnAccount`, `TestA5_ACallWithoutACertificateNeverReachesAHandler` (`wallet/internal/pixapi/identity_test.go`), `TestTheAPIPixActsOnlyForTheAccountsOfTheCertificate` (e2e) |
| L1 | contests opened, read and cancelled by id alone | `TestL1_AnotherCustomerCannotContestListOrCancelAPayment` (e2e), with the object-level authorization of PR 33 (`TestAnObjectOfAnotherCustomerIsRefusedOnEveryMethodThatCarriesOne`) |

Also covered by e2e: a connection with no certificate, in plain text, or with a certificate of another purpose is refused (`TestAConnectionWithoutACertificateIsRefused`, `TestACertificateOfAnotherPurposeIsRefused`); the header changes nothing over mTLS (`TestTheHeaderChangesNothingOverMTLS`).

## What is not closed

- A stolen client key acts as its owner until the certificate expires: there is no revocation check, as in the real RSFN (`docs/security/pki-profile.md`, R9).
- Header mode (`WALLET_SERVER_MTLS=off`, the default) is as forgeable as before; it exists for `make up` and for the suites that do not need a certificate.
- OAuth 2.0 scopes on the API Pix are stage 2, open in the roadmap.
- The public QR locations (`/qr/`) have no certificate and are served over plain HTTP on `WALLET_QR_ADDR` when mTLS is on, until they get a CERTQRC (phase 32.10).

## Calls made while building

- The wallet's server certificate is a `qrc` certificate (the PSP's site), not the `bc-channel` the plan named.
- The QR locations moved to their own listener, because payers have no client certificate and the wallet reads them over `http`.
- `boundary_test.go` allows the ISPB and host literals under `internal/identity/identitytest/`, which holds test code only.
