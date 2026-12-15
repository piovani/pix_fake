# STA mock

The Bacen's **certificate base**, simulated. It stands in for three real things:

- the **STA** file transfer, where a participant sends the certificate it got from a CA (`CPIC`, `CPIA`, `CQRC`) and the
  Bacen validates, stores and activates it;
- the **ARQ** published files: the active certificates, the Bacen's own, and the QR code site certificates at
  `/api/v1/download/pub/cert/certqrc.zip` (`certqrc-h.zip` on homologation);
- the **SPB-Web SPI module**: the allowed source IPs, the deactivation proposal that a second operator confirms, and the
  audit log.

The rules are in [`docs/security/pki-profile.md`](../../docs/security/pki-profile.md); the documents behind them are
listed in [`docs/README.md`](docs/README.md). Every authority and certificate is **simulated** (`O=SIMULATED - NOT
ICP-BRASIL`): the mock trusts only the root it is given, made by the `pki` tool.

What it does **not** do: it is not an ICP-Brasil registry and checks no real chain; it does not authenticate the STA
upload (the real one uses the participant's certificate over the RSFN; the mTLS of phase 32.4 will); it does not refuse
connections from IPs outside the lists (it only keeps the lists); it models no participant data beyond the ISPB in the
certificate; its operators are the fixed list in `STA_OPERATORS`, not a login (phase 8); it checks no CRL online, only
the file or the body it is given.

```sh
make run               # PostgreSQL on :5435 + the mock on :8082 (reads ../../.pki, made by `make pki` at the root)
make seed              # the allowed IPs of the project's participants (idempotent)
make test              # unit tests, no database
make test-integration  # all tests, including the PostgreSQL ones
```

## Configuration

| Variable | Default | |
|---|---|---|
| `STA_ADDR` | `:8082` | listen address |
| `STA_DATABASE_URL` | `postgres://sta:sta@localhost:5435/sta?sslmode=disable` | |
| `STA_CONTROL` | on | `off` removes `/mock` |
| `PKI_ROOT` | none, required | the simulated root PEM (a bundle with the intermediate also works) |
| `PKI_INTERMEDIATE` | none | the intermediate PEM |
| `STA_ENV` | `t` | `p` production or `t` homologation: one environment per run |
| `STA_ACTIVATION_DELAY` | `0s` | accepted to activated (the documented real value is `168h`) |
| `STA_DEACTIVATE_BEFORE` | `24h` | automatic deactivation this long before `NotAfter` |
| `STA_SWEEP_EVERY` | `1m` | how often the sweep runs |
| `STA_CRL` | none | path of a CRL (PEM, `pki crl`) that the sweep reads on every run; a missing file is ignored |
| `STA_OPERATORS` | none | JSON list of `{"name","role","token"}`, role `proponent` or `confirmacao` |

## Upload

`POST /api/v1/sta/files/{code}` with the PEM as the body (`code` is `CPIC`, `CPIA` or `CQRC`).

- `200 {"status":"Certificado digital aceito e ativado", "certificate":{...}}` when the activation delay is `0`;
  `"Arquivo aceito"` when the certificate waits for the sweep to activate it.
- `422 {"status":"Arquivo rejeitado","rule":"...","reason":"..."}` with `rule` one of `pem`, `private-key`,
  `single-certificate`, `key`, `chain`, `usage`, `subject`, `environment`, `duplicate-key`, `duplicate-serial`.
- `400` for an unknown file code or a body over 1 MiB.

Checked, in this order: PEM only; no private key; exactly one certificate and no chain; RSA 2048 with exponent 65537;
the chain verifies against the configured root and intermediate at the mock's `now`; key usage and extended key usage fit
the code (`CPIC` client authentication with key encipherment, `CPIA` digital signature only and no extended usage,
`CQRC` server authentication); the subject has exactly one `OU=ISPB-nnnnnnnn` and, for `CPIC` and `CPIA`, a CN ending in
` P###` or ` T###`; for `CQRC` the SAN host has no wildcard and equals the CN; the environment letter (or, for `CQRC`,
the `-h` suffix of the host's first label) matches `STA_ENV`; the public key is new.

The stored record: CA, serial, ISPB, file code, subject, validity, status (`habilitado`, `ativado`, `desativado`), public
key, and when it was accepted, activated and deactivated.

## States and the sweep

`Sweep` (a ticker in `cmd/sta`, also `POST /mock/sweep`) does three things on the mock's clock, and a second run changes
nothing: it deactivates certificates revoked in a CRL, deactivates those within `STA_DEACTIVATE_BEFORE` of `NotAfter`
(also ones that never activated), and activates the accepted ones whose delay has passed. Several certificates can be
active per participant and per purpose.

## Published files

All `GET`, no authentication, with `ETag`, `Last-Modified` and `Cache-Control: no-cache`; a conditional request
(`If-None-Match`, `If-Modified-Since`) gets `304`. Only active certificates are listed; `Last-Modified` is the latest
change among the certificates in the file, deactivations included.

| Path | Content |
|---|---|
| `/api/v1/download/pub/cert/participants/{ispb}` | PEM bundle of the participant's active certificates (404 if it never sent any) |
| `/api/v1/download/pub/cert/bacen` | PEM bundle of the active certificates of ISPB `00038166`, the simulated Bacen |
| `/api/v1/download/pub/cert/ativados.zip[?code=CPIC]` | zip of every active certificate, `{ispb}-{code}-{serial}.pem` per file |
| `/api/v1/download/pub/cert/certqrc.zip` (production) or `certqrc-h.zip` (homologation) | zip of the active `CQRC` certificates of the participants; the other path answers 404; the Bacen's own `CQRC` certificates are in `bacen`, not here |

## SPB-Web operations

Under `/spbweb/api/v1`, with `Authorization: Bearer <token>` of an operator of `STA_OPERATORS` (`401` otherwise).

| | |
|---|---|
| `GET /participants/{ispb}/ips` | the allowed source IPs |
| `POST /participants/{ispb}/ips` `{"ip":"10.0.0.1"}` | add an IP or a CIDR range (`201`, `409` if there) |
| `DELETE /participants/{ispb}/ips/{ip}` | remove one (`204`, `404`) |
| `POST /certificates/{serial}/deactivation-proposals` `{"justification":"..."}` | a proposal, justification optional up to 1000 characters; the certificate stays as it is |
| `GET /deactivation-proposals[?status=pendente\|aprovada\|rejeitada]` | the proposals |
| `POST /deactivation-proposals/{id}/approve` and `/reject` | needs the role `confirmacao` and a different operator from the proponent (`403` otherwise); approving deactivates the certificate at once |
| `GET /audit[?kind=certificate\|connection]` | the audit log: uploads, activations, deactivations, proposals and decisions (`certificate`), IP changes (`connection`) |

## Control API

Not part of the Bacen contract (`STA_CONTROL=off` removes it): `GET /mock/certificates[?ispb=&status=]`,
`POST /mock/reset` (empties everything, loads the seed, clears the faults), `POST /mock/sweep`,
`PUT /mock/crl` (a PEM CRL signed by a configured authority as the body; read by the next sweep),
`GET|POST|DELETE /mock/faults` (429, 503 or delays, like the other mocks).
