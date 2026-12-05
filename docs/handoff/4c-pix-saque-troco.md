# HANDOFF 4c (Pix Saque / Pix Troco)

Spec: scratchpad/item4.md. Rules: scratchpad/rules.txt. No commits. Branch feat/phase-6-complete.

## 1. Files

### Mock SPI (mock/spi)
New:
- internal/iso/withdrawal.go
- internal/pix/withdrawal.go
- internal/pix/withdrawal_test.go
- internal/charge/withdrawal.go
- internal/charge/withdrawal_test.go
- internal/postgres/migrations/013_withdrawal_charges.sql

Changed:
- internal/iso/pacs008.go: RmtInf *Remittance, with types Remittance/Structured/ReferredDocument/Adjustment.
- internal/pix/validate.go (shared with 4d):
  - checkPayment calls checkPurpose(tx).
  - checkTransaction ends with `return p.checkFacilitator(tx)`.
- internal/pix/processor.go (shared): one line in newPayment, `pay.Withdrawal = withdrawalOf(tx)`.
- internal/pix/payment.go (shared): field `Withdrawal *Withdrawal`.
- internal/pix/processor_test.go: the "purpose not supported" case now uses "REFU".
- internal/charge/charge.go, payload.go (Retirada), responder.go (INDT), http.go (`withdrawal` in the request and the view).
- internal/charge/chargetest/chargetest.go: "a troco" subtest.
- internal/postgres/charges.go: withdrawal column, stored as JSON.

### Wallet
New:
- migrations/000021_withdrawals.up.sql and .down.sql
- internal/pix/withdrawal.go, internal/pix/withdrawal_test.go
- internal/payment/withdrawal.go, internal/payment/withdrawal_test.go
- internal/cob/withdrawal.go, internal/cob/withdrawal_test.go
- internal/pixapi/withdrawal_test.go
- internal/grpcapi/withdrawal_test.go
- e2e/withdrawal_test.go

Changed:
- internal/pix: spi_wire.go (creditTransferXML.Remittance → orderRemittanceXML; remittanceXML untouched), spi_messages.go (PaymentOrder.Withdrawal, NewPacs008, ParsePacs008), cob.go (Retirada *Retirada).
- internal/payment:
  - payment.go: Resolution.Withdrawal and CashEditable, Payment.Withdrawal, limits in Service, new OwnCharges.PaymentReason signature, Pay.
  - qrcode.go: the Retirada case → resolveWithdrawal.
  - receive.go, book.go, postgres.go (withdrawal and cash_editable columns).
  - owncharges_test.go, qrcode_test.go.
- internal/cob: cob.go (Withdrawal on Charge/Input/Revision, ispb, WithISPB, PaymentReason with w), postgres.go, cob_test.go and due_test.go (pass nil).
- internal/pixapi/pixapi.go: valor.retirada on create/patch/view; componentesValor in toPix.
- internal/grpcapi/payment.go: toProtoWithdrawal.
- api/proto/wallet/v1/payment.proto: ResolveQRCodeResponse.withdrawal = 12, enum WithdrawalKind, message Withdrawal, Payment.withdrawal = 18. gen/ regenerated.
- internal/platform/config/config.go and config_test.go: WALLET_WITHDRAWAL_DAY_LIMIT_CENTS (50000) and WALLET_WITHDRAWAL_NIGHT_LIMIT_CENTS (10000).
- cmd/api/main.go: .WithWithdrawalLimits(...) on payments and .WithISPB(cfg.ISPB) on cob.New.

### Docs (targeted edits)
- wallet/README.md:
  - QR codes bullet: static fss is refused.
  - The UNIMPLEMENTED retirada line under "Paying dynamic QR codes" was removed.
  - componentesValor added to the simplifications.
  - New section "### Pix Saque and Pix Troco" after the cobv variables table.
- mock/spi/README.md: Messages table, the CH16 line (now SL02), the "SPI rejects" bullet (FF07/AM12/MD01/CH16), a `withdrawal` bullet in POST /mock/charges, and INDT.
- mock/spi/docs/catalog/data-contract.md: scope table and Purp row; new rows for modalidadeAgente, ispbFss and the amounts.
- docs/architecture.md: section "## Pix Saque and Pix Troco" with a diagram, after cobv.
- docs/integration-guide.md: the CH16 line now says "returns of Pix Saque/Troco (SL02)".

## 2. Done and tested
- Both modules build, and gofmt and vet are clean. The exception is 4d's wallet/internal/automatic/automatic_test.go, which is not gofmt-clean.
- `go test ./...` passes in mock/spi and wallet (unit tests).
- DB tests pass: mock postgres, and wallet payment/cob with WALLET_TEST_DATABASE_URL (run before the pixapi/grpcapi tests were added; those use no DB).
- The new pixapi and grpcapi tests pass.

## 3. Half done
- E2E: `bash scratchpad/e2e-4b.sh > scratchpad/e2e-4c.log` was running in the background when I stopped.
  - The mocks leg passed (ok pixfake/e2e).
  - The wallet leg, which includes e2e/withdrawal_test.go, had not been seen yet. That test compiles and vets but has not been confirmed.

## 4. Next steps
1. Read scratchpad/e2e-4c.log, or run it again: `bash scratchpad/e2e-4b.sh` from the repo root. Fix failures in e2e/withdrawal_test.go:
   - TestWithdrawAtAnotherBanksAgent
   - TestChangeAtAnotherBanksAgent
   - TestWithdrawalAboveTheLimit
   - TestChangeAtTheWalletsAgent
2. Run the DB tests again for the wallet (payment, cob, pixapi) and the mock (postgres).
3. Run the final gofmt and vet, then the short report to the coordinator.

## 5. Decisions taken
- Dynamic codes only. Static fss is still refused (UNIMPLEMENTED).
- The pacs.008 writes AGPSS as AGFSS and reads it back as AGPSS.
- Strd writes VLCP before VLDN.
- Editable cash: CreatePayment takes the total, and cash = total − purchase. It must be > 0 and within the limit. The limit is checked at Resolve (fixed cash) and at Pay.
- Night is 20h to 6h in Brasília.
- Wallet as agent: prestador must equal WALLET_ISPB.
  - On receipt it answers INDT on any difference: purpose, agent, facilitator, purchase or cash.
  - It also answers INDT for a plain payment of a withdrawal charge, and for a withdrawal on a plain charge.
- In the mock, charge.Withdrawal is a value struct (the charge must stay comparable), and pix.Payment.Withdrawal is not persisted.
- Mock SPI rejection codes:
  - FF07: Purp/Strd inconsistency, or wrong reasons.
  - CH16: bad agent or Issr.
  - AM12: wrong sum.
  - MD01: unknown facilitator.
  - AM01: an amount of zero.
- Roadmap (docs/roadmap.md, "Pix Saque and Pix Troco" item) left to the coordinator.

## 6. Known gaps
- No returns with reason SL02.
- No static-code Pix Saque (fss).
- 4d's Store.ResolutionByEndToEnd does not read the new resolutions.withdrawal and cash_editable columns.
- 4d's automatic_test.go is not gofmt-clean.

## Estado salvo (orquestrador)

- Branch `feat/pix-saque-troco-wip`, criada a partir de `feat/phase-6-complete` (465d796).
- Compila; os testes unitários e de Postgres da carteira e do mock do SPI passam. O e2e completo não terminou antes da parada.
- Separado do 4d (Pix Automático): alguns trechos mistos de docs e config ficaram aqui (os campos `AutomaticRetries`/`AutomaticRetryEvery` e o comentário `PAGAGD` em `mock/spi/internal/pix/payment.go`); eles não afetam o comportamento.
- Backup do estado original misturado: `/private/tmp/claude-501/s/177262231459/scratchpad/backup/`.
