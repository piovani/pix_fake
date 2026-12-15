# Phase 8: findings closed without an identity model

The findings of phase 7 ([wave 1](2026-12-14-phase-7-wave-1.md), [3](2026-12-14-phase-7-wave-3.md) and
[4](2026-12-15-phase-7-wave-4.md)) that do not depend on who the caller is. Each fix turned its `TestExploit...` test
into a `Test...Defense_...` test in the same change, and each was checked by mutation: undoing the fix fails the test.

| Id | Was | Fix | Test now |
|---|---|---|---|
| H1 | a NUL byte in a filter or txid was a storage error, a 500 on the API Pix | the API Pix answers 400 for a NUL in a path or query (`refuseNul`); the `cob`, `payment` and Pix Automático stores treat SQLSTATE 22021 as they do 22P02: an empty list or not found | `TestHDefense_ANulByteInAFilterIsAnAnswerNotAStorageError` (cob), `TestGDefense_ANulByteInThePathOrTheQueryIsRefused...` (pixapi), `TestHDefense_ANulByteInAPixAPIPathOrQueryIsRefused` (e2e) |
| H2 | the Pix Automático lists answered a non-UUID account with SQLSTATE 22P02 | the lists answer empty, as `cob` and `payment` do | `TestHDefense_ANonUUIDAccountIsAnEmptyListInTheReceiverLists` |
| G5 | the API Pix ignored JSON after the first value of a body | `decode` refuses anything but whitespace after it (400) | `TestGDefense_JSONAfterTheBodyIsRefused`, `TestGDefense_AWhitespaceAfterTheBodyIsAccepted` |
| K1 | no security header on any answer | `X-Content-Type-Options: nosniff` and `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'` everywhere, and `Cache-Control: no-store` on all but the JWKS (public and cacheable) | `TestKDefense_EveryAnswerCarriesTheSecurityHeaders` |
| J4 | the customer's own Pix key was logged at error level | the log names the account | `TestJDefense_AnOwnKeyMissingLocallyIsLoggedWithoutTheKey` |
| C1 | the location and `jku` fetch reached loopback, private and link-local addresses | with `WALLET_QR_LOCATION_SCHEME=https` the client dials only public addresses, checked at connect time (so decimal and hex notations, names and DNS rebinding are covered) and uses no proxy; with `http`, the local mode, the mocks stay reachable | `TestCDefense_TheHTTPSClientRefusesNonPublicAddresses`, `TestCDefense_TheHTTPSClientNeverReachesALoopbackLocation`, `TestCDefense_TheLocalModeStillReachesTheMocksOnLoopback`, `TestCDefense_OnlyPublicAddressesPass` |
| J3 | Grafana without a login and the OTLP port were published on every interface | both ports are published on `127.0.0.1` only; the login-less access stays, as the simulator frames the dashboard | `TestJDefense_TheLoginlessGrafanaIsPublishedOnLoopbackOnly` (e2e module) |

## Still open

- **A1 to A5 and L1** (no caller identity): they need the customers and accounts model of phase 27, and OAuth 2.0 over
  mTLS of phase 32. The exploit tests stay as they are.
- **D1, D2, D4** (participant spoofing): phase 32.
- **E2** (no daily cap on Saque and Troco), **F1** (number of Pix Automático charges per cycle) and **I** (no rate limit or
  quota): each needs a product decision, and F1 a check against the Bacen rules.
- **J3, the rest of it:** the mocks' own ports (`8080`, `8081`) are still published on every interface, with their control
  endpoints on; that is the local-dev design and was not changed.
