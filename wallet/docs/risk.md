# Payer risk rules (phase 24)

`ResolveKey` and `ResolveQRCode` ask the DICT for the anti-fraud statistics of the payee with the same query that finds
it, and return a verdict. `CreatePayment` judges again with the amount. The thresholds are ours, not the Bacen's: the
DICT only publishes the counters.

| Rule | Source | Decision | Threshold (default) |
|------|--------|----------|---------------------|
| `FRAUD_MARKER` | `OwnerStatistics` / `KeyStatistics` > `FraudMarkers`, the larger of `d90` and `m12` of every type (`m12` leaves the current month out) | refuse | `WALLET_RISK_FRAUD_MARKERS` (1) |
| `REPORTED_PAYEE` | `InfractionReports.OpenReportsDistinctReporters` | confirm | `WALLET_RISK_REPORTERS` (3) |
| `NEW_KEY` | `Entry.KeyOwnershipDate` | warn | `WALLET_RISK_NEW_KEY_AGE` (168h) |
| `UNUSUAL_AMOUNT` | average of the payer's settled payments of 90 days, at least 5 | confirm | over `WALLET_RISK_AMOUNT_FACTOR` (5) times it, from `WALLET_RISK_AMOUNT_FLOOR_CENTS` (100000) |
| velocity | the payer's payments, counted with the limits | refuse (as a limit) | `WALLET_VELOCITY_MAX` (30) in `WALLET_VELOCITY_WINDOW` (10m) |

A threshold of 0 turns its rule off. `RejectedReports` is not used: a rejected report is one found without grounds.

- **Confirm** is answered with `acknowledge_risk` in `CreatePayment`. Scheduled payments and accepted offers were
  confirmed by the holder beforehand, and Pix Automático debits are authorised: none asks again, all are still refused
  at the refuse level.
- **DICT without statistics:** the payment is allowed and the wallet logs it. With the DICT down there is no resolution
  at all, as before.
- A key of another customer of the wallet never goes to the DICT, so only the amount and velocity rules apply to it.
