# Personal data retention (phase 29)

Applied by `wallet/internal/lifecycle`: the worker sweeps every hour, and `reports export-customer <id>` gives a
customer their data.

## Periods

| Clock | Period | Source |
|-------|--------|--------|
| Record of an operation (who paid whom) | 10 years, from the first day of the year after the operation | Circular BCB 3.978/2020, art. 67, III |
| The customer's own registration | 10 years, from the first day of the year after the account is closed | Circular BCB 3.978/2020, art. 67, I |
| What is a convenience and records nothing | 90 days | project choice |

After the period the data is anonymized (LGPD, Lei 13.709/2018, art. 16, keeps it only while a duty such as the one
above asks): names, tax ids, keys, bank account numbers and free text are emptied; amounts, dates, ids and ISPBs stay.
A blocked account is not a closed one. Accounts closed before this policy count from the day of the migration.

Nothing is touched while it is still needed: a pending payment, a book transfer the SPI has not accepted the report of,
a callback not delivered, an open MED report, contest or refund (or money still blocked), an active charge,
recurrence, mandate or schedule.

This reading of the rules was not reviewed by a lawyer.

## Wallet tables

| Table | Personal data | After the period | Clock |
|-------|---------------|------------------|-------|
| `customers` | name, tax id | `ANONYMIZED`, empty tax id, once every account they hold is closed | registration |
| `accounts` | none by itself (branch and number name an account) | kept | |
| `account_access` | ids only | kept | |
| `pix_keys` | the customer's keys | deleted | registration |
| `contacts` | other people's keys, nicknames | deleted after the account closes | convenience |
| `webhooks` | key, CNPJ, address | deleted after the account closes | convenience |
| `webhook_deliveries` | key | deleted with its webhook | convenience |
| `payments` | counterparty, message, received key | emptied | operation |
| `openfinance_initiations` | key, payee, payer's tax id, description | emptied | operation |
| `resolutions` | key, payee, signed charge | emptied with its payment; unpaid ones 90 days after they expire | operation / convenience |
| `charges` | debtor, free text | emptied | operation |
| `charge_revisions` | debtor, free text | emptied with its charge | operation |
| `recurrences` | debtor | emptied | operation |
| `recurrence_requests` | debtor | emptied with its recurrence | operation |
| `recurring_charges` | debtor | emptied | operation |
| `recurring_charge_attempts` | ids only | kept | |
| `automatic_mandates` | creditor, payer, debtor, contract, description | emptied | operation |
| `automatic_instructions` | receiver, message | emptied | operation |
| `automatic_offers` | terms, signed payload, message | emptied | operation |
| `automatic_cancellations` | counterparty, originator | emptied | operation |
| `scheduled_payments` | key, message | emptied | operation |
| `scheduled_occurrences` | none | kept | |
| `med_reports` | free text | emptied | operation |
| `med_contests` | free text | emptied | operation |
| `med_refunds` | none | kept | |
| `med_event_position` | none | kept | |
| `med_watermarks` | none | kept | |
| `ledger_entries` | none | kept | |
| `reservations` | none | kept | |
| `limit_changes` | none | kept | |
| `limit_usage` | none | kept | |
| `charge_locations` | random token | kept | |
| `rec_locations` | random token | kept | |
| `key_claims` | ids only | kept | |
| `audit_log` | no personal data, by construction (`internal/platform/audit`) | kept | |
| `notification_outbox` | none: account, amounts, ids and failure codes | deleted after 90 days once sent or given up on; unsent rows are kept | convenience |
| `clock_offset` | none | kept | |
| `schema_migrations` | none | kept | |

## The mocks

The DICT and the SPI mocks play the Bacen. Their data is not the wallet's to remove, the sweep does not reach them and
they hold only test data; a real participant has no say in the Bacen's retention.

| Table | Personal data |
|-------|---------------|
| DICT `entries`, `claims` | keys, owner tax id and name, account |
| DICT `transactions`, `fraud_markers`, `infraction_reports`, `funds_recoveries`, `refunds` | tax ids, keys, free text, contacts |
| DICT `cid_events`, `cid_files`, `event_notifications`, `sync_verifications` | ids and hashes |
| SPI `accounts`, `payments`, `reported_transactions`, `charges` | names, tax ids, account numbers, keys |
| SPI `automatic_authorizations`, `automatic_charges`, `automatic_instructions`, `automatic_recurrences`, `messages` | the same, in the messages of Pix Automático |
| SPI `cursors` | none |
| Open Finance `consents`, `payments` | tax ids, names, keys, accounts |

## Export

`reports export-customer <id>` writes a JSON file with the customer's registration and, for each account they hold
(not those they were only given access to), its keys, contacts, payments and Open Finance initiations. The other party
is masked: first name and initials, a CPF in part, a contact's or an initiation's key in part.
