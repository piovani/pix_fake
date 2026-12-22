# Open Finance mock: the account holder institution

The institution that holds the payer's account in Open Finance Brasil, as the payment initiator (the wallet) sees it:
the Payments API 4.0.0 kept in [docs/](docs/README.md), plus a control API that plays what happens in the holder's own
channels. Run it with `make run` (PostgreSQL on :5437, the service on :8084); `make test` needs no database, and
`OPENFINANCE_DATABASE_URL=memory` keeps everything in memory.

## API (under `/open-banking/payments/v4`)

| Call | What it does |
|------|--------------|
| `POST /consents` | a consent, `AWAITING_AUTHORISATION` for 5 minutes |
| `GET /consents/{consentId}` | the consent: `AUTHORISED` for 60 minutes, then `CONSUMED`, or `REJECTED` with a reason |
| `POST /pix/payments` | the payment of an authorised consent, `RCVD`; it consumes the consent |
| `GET /pix/payments/{paymentId}` | its status |

`x-fapi-interaction-id` is required and mirrored. `x-idempotency-key` is required on both `POST`s: the same key and body
get the first answer again, another body gets `ERRO_IDEMPOTENCIA`.

## Control API

| Call | What it does |
|------|--------------|
| `GET /mock/consents`, `GET /mock/payments` | what the initiator asked for |
| `POST /mock/consents/authorise` | `{"consentId": "..."}`: the user says yes; `debtorAccount` picks the account |
| `POST /mock/consents/reject` | `{"consentId": "...", "code": "REJEITADO_USUARIO"}` |
| `POST /mock/payments/status` | `{"paymentId": "...", "status": "ACSC"}`: `ACCP`, `ACPD`, `PDNG`, `ACSC` or `RJCT` with a `code` |
| `POST /mock/reset`, `/mock/clock` | as in the other mocks |

A payment stays `RCVD` until the control API moves it. **No money moves**: `ACSC` sends nothing to the SPI and credits
nobody.

## What is simplified

The specification's security profile is replaced by a stand-in, for this local mock only:

- No OAuth, dynamic client registration or redirect to the holder. The client credentials token is the static
  `OPENFINANCE_TOKEN` (`dev-initiator`). The authorisation code token, which carries the scope `consent:{consentId}`, is
  stood in by `<token>:<consentId>`, so whoever has the initiator's token can pay any authorised consent.
- No mTLS, and no signed payloads: bodies and answers are `application/json`, not `application/jwt`, with no
  `aud`, `iss`, `iat` or `jti` claims.
- `401`, `404`, `409` (control API) and `415` answers carry the specification's error envelope with codes of this mock.

## Left out

- Cancelling (`PATCH /pix/payments/{paymentId}` and `PATCH /pix/payments/consents/{consentId}`).
- Scheduled and recurring payments (`schedule`): only one immediate payment per consent.
- Multiple approvers (`PARTIALLY_ACCEPTED`) and business users (`businessEntity` is checked but not used).
- Local instruments other than `DICT` (`MANU`, `INIC`, `QRES`, `QRDN`, so also `qrCode` and
  `transactionIdentification`), and the `CIBA` and `FIDO` flows.
- Checks of the holder's own: DICT lookup of the proxy, balance and limits (reject through the control API instead).
- The 429/529 traffic limits.
