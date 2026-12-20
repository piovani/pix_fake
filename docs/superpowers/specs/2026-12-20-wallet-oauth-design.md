# Phase 8, stage 2: OAuth 2.0 with scopes on the API Pix

Stage 1 (`2026-12-19-wallet-mtls-identity-design.md`) made the client certificate the identity. This stage adds what the API Pix OpenAPI
(`wallet/docs/api-pix/openapi-2.10.0.yaml`, `securitySchemes.OAuth2`) says every route needs: a bearer token with a scope. With it the
roadmap's phase 8 is closed.

## Intent

A client of the API Pix gets a token for its certificate and calls the routes with it, as against a real PSP, and a client can be given
fewer scopes than the API has (least privilege), so the scope errors of a real integration can be tested here.

## Goals / non-goals

- Goals: `POST /oauth/token` (client credentials, the OpenAPI's `tokenUrl`); a token bound to the certificate it was issued to; every
  `/api/v2` route requires the scope the OpenAPI gives the same operation; the e2e suite, the simulator and `make sim` work with it on.
- Non-goals: tokens on the gRPC API (the certificate stays its identity); revocation (R9 of `pki-profile.md`); a registry of clients with
  per-client scopes; tokens that survive a restart; OAuth with the mTLS switch off (`WALLET_SERVER_MTLS=off` is the local-dev mode and stays as it is).
- Anti-goal: a token that works for anyone who finds it. The binding to the certificate is what stops that.

## Approaches considered

1. **Opaque tokens in memory, bound to the certificate (chosen).** Small, easy to test, and a restart only makes clients ask again.
   Costs: no survival of a restart, one wallet process only.
2. Signed JWTs (stateless). Survive restarts and need no store, but need a signing key and its rotation, and a JWT cannot be dropped
   before it expires. More machinery than a mock needs.
3. Tokens in PostgreSQL. Survive restarts and several processes, at the cost of a table, a migration and a purge job, for no gain here.

## Design (calls made while building, none of them asked)

- **Client = certificate.** The principal comes from the client certificate (stage 1); no `client_id`, no secret (RFC 8705 `tls_client_auth`).
- **Binding.** The token records the SHA-256 of the certificate (`x5t#S256`, RFC 8705 section 3); another certificate presenting it is refused.
- **Scopes.** The scopes are the 24 of the OpenAPI, kept equal by a test. No `scope` in the request grants all of them; a subset is
  granted as asked; an unknown scope is `invalid_scope`. Every principal may ask for any scope: there is no per-client registry (non-goal).
- **Account.** The token does not name an account. `X-Account-Id` still says which of the principal's accounts a call is about, and the
  `Authorize` of stage 1 still decides (a customer reaches only its accounts; an operator any). The token adds the "what", not the "who".
- **Errors.** Token missing, malformed, unknown, expired or over another certificate: `401` with `WWW-Authenticate: Bearer error="invalid_token"`,
  all alike. Scope missing: `403` `AcessoNegado` with `error="insufficient_scope"`. The OpenAPI lists no `401` for the routes; `401` is
  RFC 6750's and the call to make for a token problem.
- **One hour**, as the Bacen examples. In memory, keyed by the hash of the token; expired ones are dropped when another is issued.
- **Where.** `internal/oauth` (issuer and token endpoint), `pixapi` (the scope of each route, in one table, `Server.routes`),
  `cmd/api` (turned on with mTLS; the mTLS listener also serves `/oauth/`).
- **Clients.** The e2e suite and the simulator wrap their HTTP transport in one that asks for the token on the first call and again after a 401.

## Tests that prove it

A token over another certificate; expired and missing tokens; missing scope; every route against the OpenAPI (a route cannot be added
without a scope, or with one the spec does not name); the scope list against the spec; the locations and the JWKS need no token; the
header mode is untouched; against the real binary (e2e): 401 without token, 403 without scope, Ana's token over Bruno's certificate.
