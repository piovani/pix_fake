# Handoff 4d — Pix Automático

Branch `feat/phase-6-complete`, nada commitado. Parado a pedido do usuário (limite de tokens).

## 1. Arquivos

### Mock SPI (`mock/spi`)

Novos:
- `internal/iso/pain.go`: tipos, builders e parsers de pain.009/011/012/013/014, mais `Readdress`.
- `internal/iso/pain_test.go`: round trip, XSD via xmllint e leitura dos exemplos do catálogo.
- `internal/automatic/`:
  - `automatic.go`: roteador (`Handle`), tipos e Store.
  - `bank.go`: banco simulado como PSP recebedor.
  - `responder.go`: valida o pacs.008 AUTO e implementa `OnSettled`.
  - `memory.go`
  - `http.go`: API de controle em `/mock/automatic/...`.
  - `automatic_test.go`
  - `automatictest/automatictest.go`: contrato do Store.
- `internal/postgres/automatic.go`
- `internal/postgres/migrations/014_automatic.sql`

Alterados (pontual):
- `internal/pix/processor.go`:
  - campo `Automatic spi.Handler`
  - case pain.* em `Handle`
  - `pay.Priority` e prioridade do pacs.008 encaminhado passam a vir do GrpHdr
- `internal/pix/validate.go`:
  - groupCheck aceita NORM/PAGAGD
  - checkInitiation aceita AUTO, sem Prxy e com TxId de 26 a 35 caracteres
- `internal/pix/payment.go`: comentário de `Priority`.
- `cmd/spi/main.go`:
  - `automatic.New`
  - `automatic.Responder` envolvendo `charge.Responder`
  - `proc.Automatic`
  - `OnSettled` com `errors.Join`
  - `ctl.Automatic`
- `internal/control/control.go`: campo `Automatic` montado em `/mock/automatic/`.
- `internal/postgres/admin.go`: Reset trunca `automatic_instructions` e `automatic_recurrences`.
- `internal/postgres/repository_test.go`: `TestAutomaticStore`.
- `README.md`:
  - linha na tabela de mensagens
  - seção "Pix Automático"
  - linhas na Control API
- `docs/catalog/data-contract.md`:
  - escopo AUTO/PAGAGD
  - seção nova no fim

### Carteira (`wallet`)

Novos:
- `internal/pix/automatic.go`: codec dos pain e `NewMandateID`.
- `internal/pix/automatic_test.go`: inclui XSD usando o catálogo do mock.
- `internal/payment/automatic.go`:
  - `MessageHandler`
  - `WithMessages`
  - `AutomaticOrder`
  - `ResolveAutomatic`
  - `Postgres.ResolutionByEndToEnd`
- `internal/payment/automatic_test.go`
- `internal/automatic/`:
  - `automatic.go`: tipos, Service e `HandleMessage`.
  - `payer.go`:
    - OnRequest, Accept, Reject, Cancel
    - OnCancellation, OnReport, OnInstruction
    - check
  - `executor.go`: Execute e Track.
  - `postgres.go`
  - `automatic_test.go`
- `migrations/000022_automatic.up.sql`
- `migrations/000022_automatic.down.sql`
- `api/proto/wallet/v1/automatic.proto`, mais o gerado `gen/wallet/v1/automatic*.pb.go` (via `make proto`)
- `internal/grpcapi/automatic.go`
- `e2e/automatic_test.go`

Alterados (pontual):
- `internal/pix/spi_messages.go`: NewPacs008 usa NORM/PAGAGD se `Initiation == InitiationAutomatic`.
- `internal/payment/payment.go`:
  - `Store` ganha `ResolutionByEndToEnd`
  - `Service` ganha o campo `others MessageHandler`
- `internal/payment/events.go`: o default de `Handle` chama `s.others.HandleMessage`.
- `internal/schedule/run.go`:
  - `failure.after`
  - `RetryLater(after, reason)`
  - case em `execute`
  - `Error()`
- `internal/platform/config/config.go`:
  - `AutomaticRetries`, de `WALLET_AUTOMATIC_RETRIES` (padrão 3)
  - `AutomaticRetryEvery`, de `WALLET_AUTOMATIC_RETRY_EVERY` (padrão 2h)
  - helper `count`
  - import de strconv
- `cmd/api/main.go`:
  - variável `schedules`
  - `grpcapi.RegisterAutomatic(...)`
- `cmd/worker/main.go`:
  - `auto := automatic.New(...)`
  - `payments.WithMessages(auto)`
  - `scheduled.Handle(automatic.Kind, auto)`
  - sweep `automatic-track`
  - comentário do pacote
- `README.md`:
  - layout
  - tabela de API
  - seção "Pix Automático"

### Raiz

- `docs/architecture.md`: seção "Pix Automático", com diagrama de sequência, antes de "Keys".

## 2. Pronto e testado

- Mock: gofmt, vet e build OK. Testes race passaram em:
  - `iso`
  - `automatic`
  - `pix`
  - `control`
  - `postgres` (com `SPI_TEST_DATABASE_URL`)
- Carteira: build e vet OK. Testes race passaram em:
  - `automatic`
  - `schedule`
  - `pix`
  - `grpcapi`
  - `config`
  - `payment` (subset Automatic/OtherMessages)
- `make proto` rodado.
- e2e (`e2e-4a.sh`): os 3 testes novos passaram:
  - `TestAutomaticAuthorizeAndPay`
  - `TestAutomaticCancelledByAna`
  - `TestAutomaticRejectedAndCancelledByBank`
- O mock/e2e da raiz passou.
- Duas falhas de cobv (`TestPayLateDueChargeOfTheWallet`, `TestReceiveDueChargeFromAnotherBank`, ambas com 400 no PUT /cobv) vêm de o script `e2e-4a.sh` não exportar `WALLET_COBV_ALLOW_PAST_DUE=true`, que `scripts/e2e.sh` exporta. Não são do 4d.

## 3. Pela metade

- A suíte completa da carteira (`gofmt`, `vet`, `build`, `go test -race ./...`) terminou depois: passou (15 pacotes ok, nenhum FAIL).
- Docs editados depois do e2e, só texto.
- Não rodados ainda:
  - `make proto-check`
  - `make lint` e `make staticcheck` na raiz
  - a suíte completa do mock depois das edições de docs (o código não mudou)

## 4. Próximos passos

1. Rodar as verificações:
   ```
   cd wallet && gofmt -l . && go vet ./... && WALLET_TEST_DATABASE_URL=... go test -race -count=1 ./...
   cd mock/spi && SPI_TEST_DATABASE_URL=... go test -race -count=1 ./...
   cd wallet && make proto && make proto-check
   ```
   Depois, na raiz, `make lint` e `make staticcheck`.
2. Corrigir o que lint/staticcheck apontarem nos arquivos do 4d.
3. Opcional: rodar o e2e com `WALLET_COBV_ALLOW_PAST_DUE=true` adicionado na cópia do script.
4. Opcional (baixa prioridade, não feito): lado recebedor da carteira (`/rec`, `/solicrec`, `/cobr` em pixapi, migration 000023). Hoje o README declara que não existe.
5. Relatório final ao coordenador.

## 5. Interpretação do catálogo/manual

- AppHdr: Fr é o remetente e To é o SPI (00038166). O SPI reescreve Fr=SPI e To=destino.
- Roteamento:
  - pain.009 e pain.013 vão para DbtrAgt.
  - pain.014 vai para OrgnlTxRef/CdtrAgt.
  - pain.011 e pain.012 vão para "o outro agente" da recorrência.
- Jornada 1:
  1. A carteira responde à pain.009 com PDNG (MndtRef=SC).
  2. No aceite, envia CFDB + AUT1 + PstlAdr/TwnNm, usando `WALLET_PAYER_MUNICIPALITY`, sem MndtRef.
  3. O recebedor confirma com CFDB e MndtRef = o IS da carteira.
  4. AP07 se chegar após o EXPR.
- Recusas do usuário: AP14 e AP13. Validações de conta: AC01, AC04, AC06, SA01, AP02. AM05 para duplicata.
- pain.014, em ordem:
  1. MIDI
  2. MSUC
  3. DENC, CRNC
  4. AC05, AC06
  5. AM09, AM02
  6. DTED
  7. AGND: FCD1 (>10 dias), FCD2 (<2 dias; com `WALLET_SCHEDULE_ALLOW_TODAY` aceita ≥ hoje)
  8. NTAG/RIFL: IRNT, NITX, NIPA, NIEC, DTNT (>D+7), QUNT (>3)
  9. Instrução recusada não conta como cobrança.
- pacs.008 AUTO:
  - NORM/PAGAGD
  - E2E da pain.013, TxId = PmtInfId
  - Purp IPAY, sem Prxy, Ustrd = mensagem
  - AccptncDtTm = criação do pagamento (não a hora da pain.013)
- Retentativa intradiária por saldo é do PSP pagador: `RetryLater` até N tentativas, enquanto durar a data. Depois, FAILED com INSUFFICIENT_FUNDS. Data passada vira PAST_DUE; nova tentativa é NTAG do recebedor.
- E2E da instrução no mock: data às 15:00 UTC (meio-dia BRT), cabendo na janela de ±12h do SPI durante todo o dia.
- Banco simulado:
  - só faz o papel de recebedor: recusa pain.009 (AP15) e pain.013 (MIDI) dirigidas a ele
  - pacs.008 AUTO é checado contra a instrução: UPAY ou INDT
- Pagador = Ana. O recebedor precisa ser CNPJ: Mercadinho do Zé, Banco Beta, conta 00678901.

## 6. Pendências e bugs conhecidos

- Não implementado:
  - camt.055/camt.029 (RIFL só é validado)
  - jornadas 2–4 por QR
  - unicidade por ciclo
  - dias úteis
  - UltmtDbtr
  - várias recorrências por mensagem no envio
  - lado recebedor da carteira
- Numeração: migration 000022 numa base de dev já em 000022 não aplicaria uma 000021 criada depois (golang-migrate). Só importa se o 4c criar a 000021 depois.
- Concorrência com o 4c: `wallet/internal/payment` estava temporariamente sem compilar por causa de `withdrawal.go` e `qrcode.go` do 4c; isso se resolveu sozinho. As minhas edições em `payment.go` e `events.go` são de uma linha cada.

## Estado salvo (orquestrador)

- Branch `feat/pix-automatico-wip`, criada em cima de `feat/pix-saque-troco-wip` (o 4c e o 4d mexeram nos mesmos arquivos compartilhados, como config, `cmd/api`, processor e READMEs).
- Compila; os testes unitários e de Postgres da carteira e do mock do SPI passam. O e2e (`wallet/e2e/automatic_test.go`) não foi rodado depois da parada.
- Backup do estado original misturado: `/private/tmp/claude-501/s/177262231459/scratchpad/backup/`.
