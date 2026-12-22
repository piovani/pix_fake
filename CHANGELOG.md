# Changelog

Each component is versioned on its own, with [semantic versioning](https://semver.org) tags: `dict/vX.Y.Z`,
`spi/vX.Y.Z`, `sta/vX.Y.Z`,
`notification/vX.Y.Z`, `openfinance/vX.Y.Z` and `wallet/vX.Y.Z`. The `v1.*` tags made before this rule cover the whole repository.

The release rule: move the component's entries from _Unreleased_ under the new version and date, merge, and tag that
commit on `main`. The tag builds, scans and publishes the image (`.github/workflows/release.yml`). A change that breaks
a consumer (a removed or renamed endpoint, a different default, a stored format that cannot be read back) is a major
version. Each pull request adds its line here.

## Unreleased

### dict

- MED: infraction reports, fraud markers, refunds, funds recovery, statistics and event notifications.
- Simulated PKI: mTLS, request signing and signed answers, on by default (`PKI_MODE=off` turns it off).
- Controllable clock at `/mock/clock`, for deadlines.

### spi

- Indirect participants: Banco Gama settles through Banco Alfa.
- PI accounts: funds blocked on acceptance, `AM04` without balance, `camt.060` answered with `camt.053`.
- Messages of the SPI for payments, returns and Pix Automático, signed with XMLDSig when PKI is on.
- Simulated participants, inbound payments and QR code locations through the control API; controllable clock.

### sta

- The certificate base of the Bacen: upload, activation and published files.

### openfinance

- New mock: the account holder institution of Open Finance Brasil (Payments API 4.0.0): consents, Pix payments and a
  control API for the user's authorisation and the processing of the payment. Security profile simplified.

### notification

- A mock of a push, SMS and e-mail provider: keeps what it is asked to send, with failures on demand.

### wallet

- Notifications of Pix received, sent, failed and returned, contests and MED blocks, through an outbox
  (`WALLET_NOTIFICATION_URL`).
- Payment initiation through Open Finance (`OpenFinanceService`, `WALLET_OPENFINANCE_URL`): pay a Pix key from an
  account held at another institution.
- gRPC API and API Pix: keys, payments, returns, QR codes, charges, Pix Agendado and Pix Automático, MED.
- Operators' back office, webhooks, limits, risk signals and audit log.
- Data retention and customer export; load scripts.
- Container image, and the `wallet` profile of the Compose file.
- Kubernetes manifests and a backup and restore drill (`deploy/`).
