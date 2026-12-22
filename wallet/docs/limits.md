# Payer limits (phase 18.1, spec check)

Read on 2026-12-22. The Bacen's pages did not render to the fetch tool, so **the primary text of the Regulamento do Pix
(Resolução BCB 1/2020) and of IN BCB 512/2024 was not read**. Check them before relying on any item marked unverified.

Sources:

- A: [IN BCB 669/2025](https://www.legisweb.com.br/legislacao/?id=484165), 2025-09-29, amending IN 512/2024 (copy of the text)
- B: [despezzas.com summary](https://despezzas.com/blog/limite-pix-noturno), updated 2026-12-02 (commercial blog)
- C: [O Tempo](https://www.otempo.com.br/economia/2026/12/21/pix-acima-de-r-7-mil-sera-proibido-entre-20h-e-6hs-entenda-novas-regras-das-transacoes-bancarias), 2026-12-21 (news)

## Implemented

| Rule | Source | How |
|------|--------|-----|
| Night limit for payments to a natural person, R$ 1.000,00 by default | A, art. 3 §7 | `WALLET_LIMIT_NIGHT_CENTS`; counts what was sent in the night so far |
| Night is 20:00 to 06:00, Brasília time | B, unverified | `WALLET_LIMIT_NIGHT_START`, `_END` |
| Legal-person payees have a daily limit only | A, art. 3 §8 | the night limit skips CNPJ payees |
| A limit per day | A, arts. 7 §4 and 9 §3 (no amount fixed) | `WALLET_LIMIT_DAILY_CENTS`, default R$ 100.000,00 (ours) |
| A limit per transaction | roadmap; no rule found | `WALLET_LIMIT_PER_TRANSACTION_CENTS`, default R$ 100.000,00 (ours) |
| The customer may set a limit to zero | A, art. 3 §14 | `SetLimits` with 0 blocks sending |
| A decrease is immediate, an increase waits 24 to 48 hours | B, unverified | `WALLET_LIMIT_INCREASE_DELAY`, default 24h; the worker applies it |
| Returns do not count | B, unverified | returns and MED refunds are not limited |

A rejected or failed payment gives its amount back to the limit. A payment later returned by the payee does **not**, so
that a return cannot be used to send the same amount again. Pix Automático debits count towards the per-transaction and
daily limits and skip the night one, since the customer authorised them beforehand and the PSP chooses the hour.

## Skipped

- Limits chosen from the customer's risk and behaviour profile (A, art. 3 §13): there is no profile.
- A night starting at 22:00 by the customer's choice (B): one night for the whole wallet.
- Limits per registered payee, per device or without geolocation (A §13 and §15; B): no such data.
- Pix Automático's own daily limit (A, art. 9 §3): the account's daily limit is used.
- The R$ 15.000,00 cap for institutions that are not authorised or connect through a PSTI (Res. BCB 496/2025): the
  wallet is a direct participant.
- **Res. BCB of December 2026 (number 639 by one search summary, not verified)**: R$ 7.000,00 for natural persons at
  night, weekends and holidays (C), mandatory from **2027-03-01**. Not in force, and its text was not read.
