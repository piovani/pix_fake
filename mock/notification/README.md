# Notification mock (phase 17)

Stands in for a provider of push, SMS and e-mail: it keeps what it was asked to send and sends nothing. There is no
Bacen specification for this; the contract is the project's own.

```bash
make run             # :8083, its PostgreSQL on :5436
make test-integration
```

| Endpoint | |
|----------|-|
| `POST /notifications` | `{"id","accountId","event","channel":"push\|sms\|email","data":{}}`: 201 when new, 200 when the id was already there |
| `GET /mock/notifications?accountId=` | what was received, oldest first |
| `POST /mock/faults` | `{"status":503,"count":3,"delayMs":0}`: the next sends fail or wait |
| `GET /mock/faults` | how many failures are still to happen |
| `POST /mock/reset` | forgets everything |
| `GET /healthz` | |

The recipient is the wallet's account: finding the person's phone or address is the provider's job, as the wallet keeps
neither. `NOTIFICATION_CONTROL=off` removes the `/mock` endpoints.

## What the wallet sends

With `WALLET_NOTIFICATION_URL` set (`make sim` and the `wallet` compose profile set it), the worker sends, on the `push`
channel: `pix.received`, `pix.sent`, `pix.failed`, `pix.returned`, `contest.updated`, `money.blocked` (MED) and `pix.schedule_failed`
(a scheduled Pix or Pix Automático debit that failed before any payment was created; `data` has `scheduleId`, `occurrenceId`, `amountCents`
and `reason`, such as `INSUFFICIENT_FUNDS`). The
database writes them to `notification_outbox` in the transaction of the event, so none is lost while the service is down;
a send is retried with a delay that doubles up to one hour, and the id keeps it from arriving twice.

The outbox is filled even without the URL: setting it later sends what is still there. The retention
sweep removes, after 90 days, only what was already sent or given up on.
