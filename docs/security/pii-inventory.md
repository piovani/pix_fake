# Personal data in logs and spans (phase 22.1)

Made on 2026-12-22 by listing every `slog` call, span attribute and HTTP instrumentation of `wallet/` and `mock/`.

| Place | What could carry personal data | Decision |
|-------|--------------------------------|----------|
| DICT request, error and panic logs (`mock/dict/internal/httpapi/server.go`) | `path`: keys and tax ids (`/entries/{Key}`, `/persons/{TaxId}/statistics`) | mask |
| DICT seed (`mock/dict/cmd/seed`) | `key` | mask |
| HTTP spans, client and server (`otelhttp` in the wallet and the mocks) | `url.full`, `url.path`, `url.query` | mask on export |
| Every `"err"` attribute | a client error quotes the URL it called, with the key in it | mask |
| SPI and wallet logs of messages (`description`, `detail`, `reason`) | free text from the other side | mask |
| Account, payment, report, claim, schedule and message ids, `EndToEndId`, ISPB | not personal data by themselves | keep: needed to follow a payment |
| Metric attributes (kind, status, reason codes, direction) | closed sets of values | keep |
| `operator` / actor in authorization logs | the customer's or operator's id, not a tax id | keep |

No call logs a holder's name. Names cannot be recognized in free text, so they must not be logged.

The mask is applied where everything passes, not at each call: a `slog.Handler` and a span exporter wrapper
(`internal/redact` in `mock/dict` and `mock/spi`, `internal/platform/redact` in the wallet), so a new call is covered. A
random key is a UUID like any id and is only masked where the path says it is a key. `mock/sta` holds no tax ids of
people or keys and is not wrapped.

`scripts/e2e.sh` fails when a log of the run has a tax id of the seeds in full.
