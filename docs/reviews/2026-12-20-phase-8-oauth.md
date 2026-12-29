# Phase 8: OAuth 2.0 with scopes on the API Pix

Closes phase 8. Design: `docs/superpowers/specs/2026-12-20-wallet-oauth-design.md`. Stacked on the mTLS identity of the previous review.

## What changed

With `WALLET_SERVER_MTLS=on` the API Pix needs a bearer token for every `/api/v2` route. `POST /oauth/token` (client credentials) issues it to
the holder of a client certificate; it lasts one hour and works only over that certificate. Each route asks for the scope the OpenAPI gives the
same operation (`cob.read`, `cob.write`, `pix.read`, `payloadlocation.write`, `rec.write`, ...).

| Case | Answer | Proof |
|---|---|---|
| no token, a malformed one, an unknown one | 401 `invalid_token` | `TestACallWithoutAValidTokenIs401AndNeverReachesAHandler` |
| an expired token | 401 | same test, with the clock moved two hours |
| a token over another certificate | 401 | `TestATokenOverAnotherCertificateIsRefused`, e2e `TestTheAPIPixAsksForATokenOfTheCertificateThatCalls` |
| a token without the scope of the route | 403 `insufficient_scope` | `TestATokenWithoutTheScopeOfTheRouteIs403AndNamesIt` |
| a token with the scope on another customer's account | 403 | `TestATokenWithTheScopeReachesTheHandlerAndTheAccountIsStillChecked` |
| an unknown scope, another grant | 400 `invalid_scope`, `unsupported_grant_type` | `TestTheTokenEndpointRefusesWhatRFC6749Refuses` |
| a route with no scope, or one the OpenAPI does not give it | the test fails | `TestEveryRouteAsksForTheScopeTheOpenAPIGivesIt` |
| the list of scopes drifts from the OpenAPI | the test fails | `TestTheScopesAreTheOnesOfTheOpenAPI` |
| `/qr/*` and the JWKS | open, as before | `TestTheLocationsAndTheKeysNeedNoToken` |

Checked by hand with `make up` and `make sim`: the simulator creates a charge through the wallet with its token (the wallet answered its own
validation error, so the token, scope and account passed), and with `curl` and the operator certificate: no token 401, `cob.read` on `/cob` 200,
on `/pix` 403 with `insufficient_scope`, `scope=cob.delete` 400.

## What is not closed

- A stolen certificate key still acts as its owner, and now also gets tokens (no revocation, R9).
- Any principal may ask for any scope: there is no registry that limits a client to some. The scopes limit what a token can do, not what a client may ask.
- Tokens live in memory: one wallet process, and a restart makes every client ask again (the simulator and the e2e client do, on a 401).
- The routes the wallet does not serve (webhook, lotecobv, devolucao) have scopes in the list and no route to guard.
- gRPC has no tokens: the certificate is its whole identity.
- The mTLS between participants, the ICP-Brasil chain and XMLDSig stay in phase 32.

## Calls made while building

- The OpenAPI lists no `401`; token problems answer `401` as RFC 6750 says, and a missing scope answers `403`, which the OpenAPI does list.
- The main listener of an mTLS wallet now serves `/oauth/` as well as `/api/` (the QR listener is unchanged).
- `make e2e` and `make sim` need no new variable: the clients ask for a token on their own.

## Merge notes

The base is #34 (which is stacked on #33). #35 to #37 (phase 27.4) change `ledger.New` to take its holders and add `customer.Ledger`; this branch adds
no call of `ledger.New`, so the rebase onto them only touches the roadmap rows that #32 also edits (phase 8 in the table and its heading).
