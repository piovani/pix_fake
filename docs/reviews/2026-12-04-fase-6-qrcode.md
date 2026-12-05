# Revisão da fase 6: QR Code estático e dinâmico (2026-12-04)

Base revisada: branch `feat/qrcode-dynamic`, commit `c7b689d`, os 12 commits de `a5bdbff` a `c7b689d`. Este arquivo é uma
lista de trabalho para outros modelos: não faz parte da documentação do projeto. Pode ser apagado quando os itens forem
processados.

## 1. O que foi validado

| Verificação | Resultado |
|---|---|
| `go build ./...` e `go vet ./...` nos 5 módulos | ok |
| `make lint`, `make staticcheck`, `make tidy`, `cd wallet && make proto-check` | ok |
| Testes com `-race` contra o Postgres (12 pacotes da carteira e 12 do mock do SPI) | ok, nenhum data race |
| `make e2e` (45 testes, entre eles os 6 novos do QR dinâmico) | ok |
| `make coverage` (mínimo de 85% em `wallet/internal/`) | 88,0% |
| `make vuln` (govulncheck) | não rodado: precisa de rede |

Conferido contra as especificações, sem problemas:

- **BR Code.** Batem com o Manual de Padrões para Iniciação do Pix 2.10.0, incluindo os exemplos do manual (CRC `1D3D` e
  `64E4`):
  - o formato TLV e o CRC16;
  - os campos 00, 01, 26, 52, 53, 54, 58, 59, 60, 62 e 63;
  - no dinâmico, `01=12` e `62-05=***`;
  - a URL sem protocolo e com no máximo 77 caracteres.
- **Valor.** As regras de `valor.original` e `modalidadeAlteracao` (manual §2.7.1.1): zero só com modalidade 1, o valor
  sugerido, e o pagador digita o valor quando a sugestão é zero.
- **txid.** No estático, até 25 caracteres alfanuméricos ou `***`. No dinâmico, de 26 a 35, tanto no pacs.008 quanto na
  API Pix.
- **Ciclo da cobrança.** `revisao` só sobe em PATCH, `CONCLUIDA` é final e uma cobrança removida não pode ser alterada.
- **Location indisponível.** As respostas 404 e 410 são tratadas como cobrança indisponível (manual §2.7.3).
- **trck.002.** O relatório de transferência interna não tem `TxId` no schema `trck.002.spi.1.1`, então não falta nada
  ali.
- **Testes dos subagentes.** Os testes escritos por outros modelos (`pixapi_test.go`, com 100% de cobertura, e os 6 e2e)
  foram revisados e não têm erro de lógica. As observações menores estão no item B13.

Os achados A2 e A4 foram reproduzidos com testes temporários, que já foram apagados.

## 2. Regras comuns: colar no prompt de cada subagente, junto com o item

```
Repositório: /Users/allison.piovani/projects/pix_fake (monorepo Go). Módulos com go.mod próprio: mock/dict, mock/spi,
wallet, e2e, simulator. Rode os comandos go DENTRO do diretório do módulo.

Convenções:
- Código, comentários, nomes de testes e documentação (README, docs/) em inglês. Comentários esparsos: só o porquê que
  não é óbvio.
- A carteira (wallet) nunca importa pacotes dos mocks, nem escreve URLs, "localhost" ou ISPBs de participantes simulados
  fora de wallet/internal/platform/config/config.go (há um teste de fronteira: internal/platform/config/boundary_test.go).
- Nunca edite uma migration existente: crie a próxima (wallet/migrations/000014_..., mock/spi/internal/postgres/migrations/011_...).
- Não faça commit nem push, e não rode comandos git que mudem estado: quem orquestra commita.
- Se achar um bug fora do escopo do item, não corrija: relate.

Verificação obrigatória antes de responder:
- No módulo alterado: gofmt -l . (vazio), go vet ./..., go build ./...
- Carteira: cd wallet && WALLET_TEST_DATABASE_URL="postgres://wallet:wallet@localhost:5434/wallet?sslmode=disable" go test -race -count=1 ./...
- Mock do SPI: cd mock/spi && SPI_TEST_DATABASE_URL="postgres://spi:spi@localhost:5433/spi?sslmode=disable" go test -race -count=1 ./...
- Se mexeu em .proto: cd wallet && make proto && make proto-check
- Na raiz, quando o item pedir: make lint; make staticcheck; make e2e (uns 4 minutos; timeout de 10 min).

Responda com: arquivos alterados, o que foi feito, resultado de cada verificação e qualquer bug encontrado fora do escopo.
```

## 3. Ordem sugerida

Rode em paralelo só os itens que não mexem nos mesmos arquivos. A cada onda, quem orquestra roda `make lint`,
`make staticcheck` e `make e2e`, e faz um commit por item.

| Onda | Itens (em paralelo) | Motivo da ordem |
|---|---|---|
| 1 | A1a, A2, A3, A4, M6 | Arquivos disjuntos. A4 mexe em `cob.go`, `cmd/api` e `charge/`, que as ondas 2 e 3 também usam |
| 2 | A1b, A1c, M3 | A1b mexe em `payment/` e `cob/`; A1c, no mock do SPI; M3, em `payment/qrcode.go` |
| 3 | A1d+M4 (um único agente de e2e), M1, M2 | Dependem de A1b e A1c; M1 e M2 tocam `cmd/api` e `cob.go` depois de A1b |
| 4 | M5, B1–B8, B10–B13 | Melhorias. B9 (documentação) por último, num agente só |

Modelo sugerido em cada item: **Haiku** para mudanças pequenas e mecânicas, **Sonnet** para lógica com testes.

---

## 4. Itens de prioridade ALTA

### A1a: carteira: mapear as recusas BE17, DUPL e INDT

- **Modelo:** Haiku. **Tipo:** realismo (catálogo do SPI). **Depende de:** nada.
- **Contexto:** o catálogo do SPI 5.13.2 (`mock/spi/docs/catalog/spi.5.13.2/xlsx/PACS002.xlsx`) define três motivos de
  recusa gerados pelo participante do recebedor, específicos de QR Code:
  - `BE17`: "QR Code rejeitado pelo participante do usuário recebedor."
  - `DUPL`: "Pagamento efetuado em duplicidade [...] IdConciliacaoDoRecebedor iguais para um mesmo usuário recebedor."
  - `INDT`: "Conteúdo da mensagem incompatível com os parâmetros atribuídos à cobrança (QR Code) [...]."

  A tabela da carteira (`wallet/internal/pix/spi_reasons.go:37`) não conhece nenhum dos três. Hoje caem em
  `CauseUnknown`, que dispara alerta para a operação (`Alert()`) e mostra uma mensagem genérica ao cliente.
- **O que fazer:** no mapa `reasons`, no bloco "the receiving participant refused it", adicione os três com
  `Cause: CauseRecipient` e `TryAgain: false`, mensagens em inglês no estilo das que já existem:
  - `BE17`: "The receiver refused the QR code: the charge does not exist, was removed or expired."
  - `DUPL`: "This charge was already paid."
  - `INDT`: "The payment does not match the charge (for example, a different amount)."

  Atualize `wallet/internal/pix/spi_reasons_test.go` se ele enumerar os códigos conhecidos.
- **Aceite:** `go test ./internal/pix/` passa; `ReasonOf("BE17").Cause == CauseRecipient` e `Alert() == false` (o mesmo
  vale para DUPL e INDT).

### A1b: carteira como PSP recebedor: recusar pagamentos de cobrança que não podem ser pagos

- **Modelo:** Sonnet. **Tipo:** bug de realismo, com efeito sobre dinheiro. **Depende de:** A1a (só para o pagador exibir
  bem a recusa; a implementação não depende).
- **Contexto:** hoje a carteira aceita qualquer pacs.008 `QRDN`. O txid nunca é conferido contra as cobranças
  (`wallet/internal/payment/receive.go:14-56`, `OnPaymentOrder` e `receiverOf`). As consequências:
  - uma cobrança paga duas vezes recebe os dois Pix (dois pagadores que resolveram o QR antes do primeiro pagamento);
  - um Pix de valor diferente do fixado conclui a cobrança;
  - um Pix de cobrança removida ou expirada é aceito;
  - um txid inexistente é aceito.

  O mesmo vale para a transferência interna (cobrança de um cliente paga por outro), que passa por `Service.Pay` e
  `payInside` (`wallet/internal/payment/payment.go:289`, `book.go:24`) sem consultar a cobrança.
- **O que fazer:**
  1. **Interface no pacote `payment`.** O pacote `cob` já importa `payment`, então a interface tem de ficar em `payment`,
     senão as importações formam um ciclo:
     ```go
     // OwnCharges are the charges of the wallet's customers (API Pix), checked when a payment of one arrives.
     type OwnCharges interface {
         // PaymentReason is the code a payment of the charge must be refused with; "" accepts it.
         PaymentReason(ctx context.Context, accountID, txID string, amountCents int64) (string, error)
     }
     func (s *Service) WithOwnCharges(c OwnCharges) *Service
     ```
  2. **Implementação em `cob.Service`** (`wallet/internal/cob/cob.go`):
     - cobrança inexistente, `REMOVIDA_*`, ou expirada (`now >= CreatedAt + Expiration` segundos) → `"BE17"`;
     - já existe um pagamento recebido com esse txid e status `PENDING` ou `SETTLED` → `"DUPL"`. O `PENDING` entra porque
       o crédito só acontece no ACCC, e um segundo Pix pode chegar antes disso;
     - `!Editable && amountCents != AmountCents` → `"INDT"`;
     - nos demais casos, `""`.

     Para o `DUPL`, adicione no `payment` uma consulta que inclua os pendentes. Uma opção é um campo
     `Statuses []Status` em `ReceivedQuery`; mantenha o padrão `SETTLED` para não mudar o `GET /pix`.
  3. **Recebimento via SPI.** Em `OnPaymentOrder`, quando `o.Initiation == "QRDN"` e `OwnCharges` estiver configurado,
     chame `PaymentReason(acct.ID, o.TxID, o.AmountCents)` depois de `receiverOf`. Se vier um código, responda RJCT com
     ele (`s.answer(ctx, o.EndToEndID, pix.StatusRejected, reason)`) e não grave nada, igual às outras recusas.
     `QRES`, `DICT` e `MANU` não mudam.
  4. **Transferência interna.** Em `Pay`, antes de reservar o saldo, quando `res.BookTransfer && res.Initiation == "QRDN"`,
     chame `PaymentReason(res.PayeeAccountID, res.TxID, in.AmountCents)`:
     - `BE17` ou `DUPL` → `ErrChargeUnavailable`, que o gRPC já mapeia para `FAILED_PRECONDITION`;
     - `INDT` → `ErrInvalid`.

     Nada pode ser gravado nem reservado nesse caminho.
  5. **Ligação.** O pacs.008 recebido é tratado pelo worker. Em `wallet/cmd/worker/main.go`, crie o `cob.Service`
     (`cob.New(...)`, com `signer` `nil`, que o worker não usa) e chame `payments.WithOwnCharges(charges)`. Em
     `wallet/cmd/api/main.go`, faça o mesmo com o `charges` que já existe, para cobrir a transferência interna. Como
     `cob.New` recebe `payments`, crie `payments` primeiro e chame `WithOwnCharges` depois.
  6. **Corrida.** Ainda sobra uma janela entre a checagem e o `Insert` do pendente. Documente isso num comentário curto
     ou feche a janela com um índice único parcial em `payments (account_id, tx_id)
     WHERE direction='INBOUND' AND initiation='QRDN' AND status IN ('PENDING','SETTLED')`, numa migration nova
     `000014`. O índice só vale se o fluxo de `Insert` com `ON CONFLICT DO NOTHING` continuar correto: confira
     `existingOf` em `payment/postgres.go`. Na dúvida, documente e não crie o índice.
- **Testes:**
  - Em `cob`, um caso de `PaymentReason` para cada código. Use `fakePayments`, que precisa conhecer `Statuses`.
  - Em `payment`, com um `OwnCharges` falso:
    - `QRDN` recusado → o pacs.002 sai com o código e nada é gravado;
    - `QRDN` aceito → segue o fluxo normal;
    - `QRES` não consulta a cobrança;
    - transferência interna recusada → `ErrChargeUnavailable` ou `ErrInvalid` e o saldo intacto.
- **Aceite:** os testes da carteira passam e `make e2e` também. Os e2e de A1d virão depois.

### A1c: mock do SPI: os bancos simulados também recusam pagamentos de cobrança inválidos

- **Modelo:** Sonnet. **Tipo:** realismo. **Depende de:** nada; pode rodar junto com A1b.
- **Contexto:** os bancos simulados decidem pelo `pix.AccountResponder` (`mock/spi/internal/pix/responder.go:42`), que
  só olha a conta. Um `QRDN` de cobrança removida, já concluída, expirada, inexistente ou de valor errado é aceito e
  liquidado. Depois `charge.Service.OnSettled` (`mock/spi/internal/charge/charge.go:163`) simplesmente não conclui nada.
  Isso esconde da carteira, como pagadora, as recusas `BE17`, `DUPL` e `INDT`.
- **O que fazer:**
  1. **Responder.** Em `mock/spi/internal/charge`, crie um `Responder` que implemente `pix.Responder`:
     ```go
     type Responder struct {
         Charges *Service
         Next    pix.Responder
     }
     func (r Responder) Decide(ctx context.Context, p pix.Payment) pix.Decision
     ```
     Quando `p.Kind == pix.KindPayment && p.Initiation == "QRDN" && participants.Simulated(p.PayeeISPB)`, busque
     `store.Charge(p.PayeeISPB, p.TxID)` e decida:
     - não encontrada, `Removed`, expirada (`now >= CreatedAt + Expiration`), `charge.Key != p.PayeeKey` ou
       `charge.Account != p.PayeeAccount` → `pix.Decision{ReasonCode: "BE17", Detail: ...}`;
     - `Concluded` → `"DUPL"`;
     - `!Editable && p.AmountCents != charge.AmountCents` → `"INDT"`;
     - fora isso, `r.Next.Decide(ctx, p)`.

     O helper `decline` de `pix` não é exportado: monte o `pix.Decision` direto.
  2. **Ligação.** Em `mock/spi/cmd/spi/main.go:64-67`, crie `charges` antes do processor e passe
     `charge.Responder{Charges: charges, Next: pix.AccountResponder{Accounts: repo}}` para `pix.NewProcessor`. Ajuste o
     `newEnv` de `mock/spi/internal/control/control_test.go`, que também liga as cobranças.
  3. **Documentação** (em inglês):
     - Em `mock/spi/docs/catalog/data-contract.md`, adicione as linhas `BE17`, `DUPL` e `INDT`, gerados pelo
       "Receiving participant", à tabela da seção de recusas (perto da linha 100).
     - Em `mock/spi/README.md`, na seção "Dynamic QR codes of the simulated banks", diga o que cada caso devolve.
- **Testes:**
  - Em `charge_test.go`: cada decisão e o repasse ao `Next` (pagamentos que não são `QRDN`, ou de participantes que não
    são simulados).
  - Em `control_test.go` ou `processor_test.go`: um `QRDN` para uma cobrança removida termina `REJECTED` com `BE17`, e a
    cobrança continua removida.
- **Aceite:** os testes do mock do SPI passam e `make e2e` também.

### A1d: e2e das recusas de cobrança

- **Modelo:** Sonnet. Use o mesmo agente de M4. **Depende de:** A1a, A1b e A1c.
- **Onde:** `wallet/e2e/qrcode_dynamic_test.go`. Reaproveite `alfaCharge`, `createCob`, `bankPays`, `resolveQR`, `pay`,
  `waitFinished`, `mockPayment` e `wantCode`.
- **Cenários:**
  1. **Pagamento em duplicidade (Alfa).** Ana resolve a mesma cobrança do Alfa duas vezes e paga a primeira (liquida).
     Ao pagar a segunda, o pagamento termina `REJECTED` com `reject_code` `DUPL`, e o saldo da Ana volta.
  2. **Cobrança removida depois da leitura (Alfa).** Ana resolve, o Alfa remove (`DELETE /mock/charges/...`) e Ana paga.
     Resultado: `REJECTED` com `BE17`.
  3. **Recebimento duplicado (carteira).** Ana cria uma cobrança pela API Pix. O Alfa paga duas vezes via
     `/mock/inbound/payments` com o mesmo `tx_id`. A segunda termina `REJECTED` com `DUPL` no mock, e `GET /api/v2/cob`
     mostra 1 Pix só.
  4. **Valor errado (carteira).** O Alfa paga uma cobrança da carteira de valor fixo com outro valor → `INDT`.
  5. **Transferência interna duplicada.** Bruno cria uma cobrança; Ana resolve duas vezes e paga as duas. A segunda falha
     com `FailedPrecondition`.
- **Aceite:** `make e2e` passa completo.

### A2: segurança: não seguir redirect e validar a URL da location antes de acessar

- **Modelo:** Sonnet. **Tipo:** segurança. **Depende de:** nada.
- **Contexto (reproduzido):**
  - **Redirect.** `pix.NewLocationClient` (`wallet/internal/pix/cob.go:80-81`) cria
    `&http.Client{Timeout: 5 * time.Second}`, que segue até 10 redirects. O mesmo cliente busca o JWKS
    (`wallet/internal/jws/jws.go:128`, `Verifier.key`). Se o host da location responder 302 no `jku` para outro host, a
    chave daquele outro host é aceita. Isso anula a checagem de que o `jku` está no host da location
    (`jws.go:106`). Teste feito: um payload assinado com uma chave servida em outro host, via redirect, foi aceito.
  - **URL não validada.** O manual 2.10.0, §2.5.2, nota 14, diz que toda URL de QR deve ser "completamente avaliada
    quanto à presença de caracteres inválidos e suas partes constituintes [...] antes de qualquer tentativa de acesso".
    Hoje `ReadCharge` só corta o host em `/` (`cob.go:86`) e acessa.
- **O que fazer:**
  1. **Desligar redirects.** Em `NewLocationClient`, configure
     `CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }`. Em `jws.Verifier`,
     quando `Client` for nil, não use `http.DefaultClient`: use um cliente sem redirect e com timeout. Uma resposta 3xx
     cai no caminho que já existe para status diferente de 200 (`ErrUnavailable`).
  2. **Validar a URL antes do acesso.** Em `ReadCharge`, faça o parse de `scheme + "://" + location` com `net/url`. Recuse
     com `ErrChargeInvalid`, sem nenhuma requisição, quando a URL tiver qualquer destes:
     - `User` (`@`), query (`?`) ou fragmento (`#`);
     - host vazio;
     - hostname que não seja nome DNS válido (`^[A-Za-z0-9.-]+$`, rótulos de até 63) nem IP;
     - porta não numérica;
     - path sem `/` inicial, com caractere fora de `[A-Za-z0-9._~/-]` ou com segmento `..`;
     - `\` ou espaço.

     Use `u.Host` (com a porta) como o host comparado com o `jku`.
  3. **Opcional (SSRF):** config `WALLET_QR_ALLOWED_HOSTS` (lista de `host[:porta]` separada por vírgula; vazia aceita
     qualquer uma), lida em `config.go` e passada ao `LocationClient`. Se fizer, documente no `wallet/README.md`.
- **Testes:**
  - Em `internal/pix/cob_test.go`:
    - um 302 na location não é seguido;
    - um 302 no `jku` não é seguido, e o resultado é erro, não payload;
    - tabela de URLs inválidas (`user@host/x`, `host/x?a=1`, `host/x#f`, `host/../x`, `ho st/x`, `host:abc/x`), com um
      servidor que conta requisições para provar que nenhuma foi feita.
  - Em `internal/jws/jws_test.go`: um `Verifier` com `Client` nil não segue redirect.
- **Aceite:** os testes da carteira passam e `make e2e` também.

### A3: ambiente local: o padrão `https` quebra o QR dinâmico com `make up` e `make sim`

- **Modelo:** Haiku. **Tipo:** bug de experiência de desenvolvimento. **Depende de:** nada.
- **Contexto:** `wallet/internal/platform/config/config.go:40` tem `WALLET_QR_LOCATION_SCHEME` com padrão `https`. O
  próprio arquivo diz que os padrões são os do ambiente local (`make up`), e lá o mock do SPI serve HTTP simples na porta
  8081 e a carteira serve a API Pix em HTTP simples na 9091. Seguindo o quick start do README (`make up` e
  `go run ./cmd/api`) ou rodando `make sim` (`scripts/sim.sh:20` sobe a API sem nenhuma env):
  1. pagar um QR dinâmico de banco simulado falha com `UNAVAILABLE`, porque é TLS contra HTTP;
  2. a carteira assina os próprios payloads com `jku=https://localhost:9091/qr/v2/jwks` (`wallet/cmd/api/main.go:64`),
     então pagar uma cobrança da própria carteira também falha.

  Só funciona no `make e2e`, porque `scripts/e2e.sh` define `WALLET_QR_LOCATION_SCHEME=http`.
- **O que fazer:**
  - Mude o padrão para `http` em `config.go` e ajuste o comentário do campo: `https` no mundo real.
  - Na tabela de variáveis do `wallet/README.md` (por volta da linha 146), registre o padrão `http` (mocks locais) e
    diga que produção usa `https`. Revise a frase da linha 139, que diz que o local precisa de `http`.
  - Mantenha o `WALLET_QR_LOCATION_SCHEME=http` explícito no `scripts/e2e.sh`.
- **Testes:** se `internal/platform/config` tiver teste de padrões, inclua o novo valor.
- **Aceite:** os testes da carteira passam e `make e2e` também. Opcional: com `make up` e `go run ./cmd/api`, crie uma
  cobrança no mock (`curl -s -X POST localhost:8081/mock/charges -d '{"participant":"99000002","account":"00456789","key":"+5521999990003","amount":"1.00"}'`)
  e resolva o `payload` via gRPC (`ResolveQRCode`): deve funcionar.

### A4: host público longo: a cobrança é gravada e a resposta é 500

- **Modelo:** Sonnet. **Tipo:** bug. **Depende de:** nada.
- **Contexto (reproduzido):**
  - **Carteira.** A location é `WALLET_PUBLIC_HOST + "/qr/v2/cob/" + token de 32 caracteres` e o BR Code aceita no
    máximo 77 (manual §2.5.2). Qualquer host com mais de 34 caracteres estoura. `cob.Service.Create`
    (`wallet/internal/cob/cob.go:161-206`) grava a location e a cobrança antes de alguém montar o BR Code; o
    `pixapi.writeCob` (`wallet/internal/pixapi/pixapi.go:258`) monta depois e devolve 500. Com um host de 45 caracteres,
    o `Create` passou, o `BRCode` falhou com "URL without protocol, up to 77 characters" e a cobrança ficou gravada. Se
    o cliente repetir o PUT com o mesmo txid, recebe 400 "txid already used".
  - **Mock do SPI.** Acontece o mesmo: `charge.Service.Create` (`mock/spi/internal/charge/charge.go:94-132`) grava antes
    de `BRCode` (`payload.go:116-126`). Lá a location é `host + "/qr/v2/{ispb}/cob/" + 32`, então quebra com um host
    de `SPI_PUBLIC_URL` acima de 25 caracteres.
- **O que fazer:**
  1. **Carteira.** Crie `cob.CheckHost(host string) error`, que confere se `len(host) + len("/qr/v2/cob/") + tokenLen`
     cabe em `brcode.MaxURL` e se o host não traz esquema. Chame em `wallet/cmd/api/main.go` antes de subir os
     servidores e saia com erro claro. Em `Create`, valide o tamanho da URL (ou monte o BR Code) **antes** de gravar e
     devolva `ErrInvalid` se não couber.
  2. **Mock do SPI.** Crie `charge.CheckBase(base string) error`, chame em `mock/spi/cmd/spi/main.go` e faça a mesma
     validação antes de `CreateCharge`.
  3. **Opcional:** encurte o token para abrir espaço, mantendo pelo menos 128 bits. Por exemplo, 26 caracteres base32
     (130 bits) em vez de 32 hex.
- **Testes:**
  - Unitário do `cob` com host longo: `Create` devolve erro e `Get` não acha nada gravado.
  - O mesmo no `charge` do mock.
  - Testes de `CheckHost` e `CheckBase`.
- **Aceite:** os testes dos dois módulos passam e `make e2e` também.

---

## 5. Itens de prioridade MÉDIA

### M1: subida do servidor HTTP: falhar cedo e esperar a porta no e2e

- **Modelo:** Haiku. **Depende de:** A4 e A1b, que também mexem em `cmd/api/main.go`.
- **Contexto:** `wallet/cmd/api/main.go:70-78` sobe a API Pix numa goroutine com `ListenAndServe`. Se a porta estiver
  ocupada, só loga o erro e o processo segue sem API Pix. Além disso, o `scripts/e2e.sh:96` espera apenas a porta gRPC.
- **O que fazer:**
  - Abra o listener HTTP com `net.Listen("tcp", cfg.HTTPAddr)` logo depois do listener gRPC (linha 54), com
    `os.Exit(1)` em caso de erro, e sirva com `web.Serve(lis)`.
  - No `e2e.sh`, espere também `$WALLET_HTTP_PORT`, com o mesmo laço `/dev/tcp`.
  - Opcional: envolva o handler em `otelhttp.NewHandler`, se a dependência já estiver no `go.mod` (senão,
    `go get` e `make tidy`).
- **Aceite:** `make e2e` passa. Com a porta 9091 ocupada, `go run ./cmd/api` sai com erro.

### M2: cobrança cuja chave deixou de ser da conta, ou de conta inativa → `REMOVIDA_PELO_PSP`

- **Modelo:** Sonnet. **Depende de:** A1b, que também mexe em `cob.go`.
- **Contexto:** `cob.Service.Get` e `Payload` (`wallet/internal/cob/cob.go:260` e `279`) servem `ATIVA` enquanto o status
  gravado for ATIVA e ninguém tiver pago. Dois casos ficam errados:
  - **Chave que mudou de dono.** Se a chave for excluída ou reivindicada por outra pessoa, o pagador resolve a `chave` no
    DICT e paga o dono atual com o txid da cobrança da Ana.
  - **Conta inativa.** Se a conta for encerrada ou bloqueada, o pagador vê ATIVA e o Pix é recusado depois
    (`AC06`/`AC07`).

  O status `REMOVIDA_PELO_PSP` existe na especificação para isso (`pix.CobRemovedByPSP` já está definido).
- **O que fazer:**
  - Em `Get`, se o status gravado for ATIVA e a cobrança não estiver paga, mas `keys.AccountOf(c.Key)` não apontar para a
    conta da cobrança ou a conta não estiver `ledger.Active`: devolva e persista `REMOVIDA_PELO_PSP`. Use um método novo
    `SetStatus` no store, **sem** incrementar `revisao`: o manual manda incrementar só em PUT ou PATCH.
  - Crie a migration `000014` (ou a próxima livre) para incluir `'REMOVIDA_PELO_PSP'` no `CHECK` de `charges.status`.
  - O `Revise` já recusa status diferente de ATIVA. Em A1b, `PaymentReason` deve tratar esse status como removido
    (`BE17`).
- **Testes:**
  - Unitários do `cob`: uma chave falsa que aponta para outra conta e uma conta fechada. Nos dois, o status vira
    `REMOVIDA_PELO_PSP`, persiste e não muda a revisão.
  - Um e2e opcional: Bruno exclui a chave (`DeleteKey` via gRPC) depois de criar a cobrança, e Ana recebe
    `FailedPrecondition` ao resolver.
- **Aceite:** os testes da carteira passam e `make e2e` também.

### M3: recusar a location de cobrança com vencimento (`/cobv/`)

- **Modelo:** Haiku. **Depende de:** nada.
- **Contexto:** pelo manual, §2.5.2, o fragmento `/cobv/` na URL leva a payloads de cobrança com vencimento, e o pagador
  precisa enviar `codMun` e `DPP` na query. Pela especificação (`wallet/docs/api-pix/openapi-2.10.0.yaml`,
  `CobVPayloadValor`), o valor a pagar é `valor.final` (obrigatório), não `valor.original`. A carteira trata toda URL
  dinâmica como cobrança imediata (`wallet/internal/payment/qrcode.go:119`, `resolveCharge`). Diante de uma `cobv`, ou
  recusaria por falta de `valor.original`, ou pagaria o valor errado.
- **O que fazer:** em `resolveCharge`, antes de qualquer requisição, se algum segmento do path da URL for `cobv`,
  devolva `ErrQRCodeUnsupported` ("charges with a due date (cobv) are not supported yet"). No `wallet/README.md`, seção
  "Paying dynamic QR codes", acrescente esse caso ao `UNIMPLEMENTED`.
- **Testes:** em `payment/qrcode_test.go`, um BR Code dinâmico com URL `pix.example.com/qr/v2/cobv/tok` dá
  `ErrQRCodeUnsupported`, e o `fakeCharges` não é chamado (`len(asked) == 0`).
- **Aceite:** `go test ./internal/payment/` passa.

### M4: e2e: cenários que faltam

- **Modelo:** Sonnet. Use o mesmo agente de A1d. **Depende de:** A1a–A1c para os itens marcados com (A1).
- **Onde:** `wallet/e2e/qrcode_dynamic_test.go`.
- **Cenários:**
  1. Ana cria uma cobrança pela API Pix e a remove por `PATCH` (`{"status":"REMOVIDA_PELO_USUARIO_RECEBEDOR"}`). Bruno
     resolve e recebe `FailedPrecondition`; a location mostra o status removido.
  2. `PATCH` do valor de "10.00" para "12.00": a resolução seguinte traz 1200, o payload tem `revisao` 1, e pagar 1000
     dá `InvalidArgument`.
  3. Cobrança expirada (`expiracao: 1`, espere 2 segundos): resolver dá `FailedPrecondition`.
  4. `POST /api/v2/cob` sem txid (a carteira gera um de 32 caracteres), e `POST /api/v2/loc` seguido de
     `PUT /api/v2/cob/{txid}` com `{"loc":{"id":N}}`: a cobrança usa essa location, e `GET /api/v2/loc/{id}` passa a
     mostrar o txid.
  5. Location indisponível: injete uma falha no mock do SPI com `POST /mock/faults` e
     `{"path_prefix":"/qr/","status":503}` (confira o formato em `mock/spi/README.md`). `ResolveQRCode` dá `Unavailable`.
     Limpe a falha com `t.Cleanup` (`DELETE /mock/faults`).
  6. (A1) Os cenários de A1d.
- **Aceite:** `make e2e` passa completo. Sem `t.Parallel`: os testes compartilham o seed.

### M5: gRPC: dizer por que a cobrança não pode ser paga, e quando expira

- **Modelo:** Sonnet. **Depende de:** nada. Mexe em proto e no código gerado; não rode em paralelo com outro item que
  mexa em proto.
- **Contexto:**
  - O manual, §6.5.2, item 3, diz: "se mesmo assim o usuário pagador ler o QR Code, o PSP Pagador deverá indicar que a
    cobrança foi excluída". Hoje removida, paga, expirada e desconhecida saem todas como o mesmo `FAILED_PRECONDITION`
    com texto livre.
  - A tela de confirmação de exemplo do manual (§2.7.2) mostra "Expira em". `ResolveQRCodeResponse` não traz a
    expiração.
- **O que fazer:**
  - Em `wallet/internal/payment/qrcode.go`, crie erros-sentinela que embrulhem `ErrChargeUnavailable`, para o
    `errors.Is` atual continuar valendo: `ErrChargeConcluded`, `ErrChargeRemoved`, `ErrChargeExpired`,
    `ErrChargeNotFound`.
  - Em `wallet/internal/grpcapi/payment.go`, anexe `errdetails.ErrorInfo{Reason: "CHARGE_CONCLUDED"|"CHARGE_REMOVED"|"CHARGE_EXPIRED"|"CHARGE_NOT_FOUND", Domain: "pixfake.wallet"}`
    ao status. Use `google.golang.org/genproto/googleapis/rpc/errdetails`; confira se já está no `go.mod`.
  - Adicione `google.protobuf.Timestamp charge_expires_at = 9;` em `ResolveQRCodeResponse`
    (`wallet/api/proto/wallet/v1/payment.proto`), preenchido só para QR dinâmico. Rode `make proto`.
  - Documente no `wallet/README.md`.
- **Testes:** em `grpcapi/payment_test.go`, cada reason no detalhe e o timestamp. Em `payment/qrcode_test.go`, o
  sentinela de cada caso.
- **Aceite:** testes, `make proto-check` e `make e2e` passam.

### M6: API Pix: autenticação e paginação

- **Modelo:** Haiku ou Sonnet. **Depende de:** nada.
- **Contexto (`wallet/internal/pixapi/pixapi.go`):**
  - **Autenticação.** O `auth` (linha 77) só exige que o header exista. Para uma conta inexistente, `GET /api/v2/pix`
    responde 200 com lista vazia; para um id que não é UUID, idem (o store engole o erro `22P02`). As rotas de escrita
    respondem 403. A resposta é inconsistente.
  - **Paginação.** Em `listPix` (linha 371), `Offset: page * size` estoura com `paginacao.paginaAtual` muito grande; o
    serviço devolve `payment.ErrInvalid`, e qualquer erro vira 500.
- **O que fazer:**
  - Dê ao `Server` um `Accounts` (`Account(ctx, id) (ledger.Account, error)`) e confira a conta no `auth`:
    inexistente ou não-UUID → 403 `AcessoNegado`. Em `cmd/api`, passe o `accounts`.
  - Limite `paginaAtual` (por exemplo a 1.000.000) com 400 `PixConsultaInvalida`, e mapeie `payment.ErrInvalid` de
    `ReceivedPix` para 400.
- **Testes:** em `pixapi_test.go`, ajuste o fixture com um `fakeAccounts` e cubra: conta desconhecida → 403 em todas as
  rotas autenticadas; página enorme → 400.
- **Aceite:** `go test ./internal/pixapi/` passa, com cobertura de pelo menos 95%.

---

## 6. Itens de prioridade BAIXA

### B1: guardar o JWS lido junto com a resolução

- **Modelo:** Sonnet. O manual, §2.7.1.1 ("Revisão"), recomenda que o PSP pagador armazene o payload assinado, para
  resolver divergências entre PSPs.
- **O que fazer:**
  - `pix.LocationClient.ReadCharge` passa a devolver também o JWS bruto.
  - Crie a migration `000014`/`000015` com as colunas `charge_jws text NOT NULL DEFAULT ''` e
    `charge_revision integer NOT NULL DEFAULT 0` em `resolutions`.
  - Preencha em `resolveCharge` e persista em `payment/postgres.go` (`SaveResolution` e `Resolution`).
- **Testes:** unitários da `payment` conferindo que a resolução guarda o token.

### B2: txid único por CPF/CNPJ do recebedor, não por conta

- **Modelo:** Sonnet. O manual (§2.7.1.1, "Identificador da transação") diz que o txid "é único por CPF/CNPJ do usuário
  recebedor e PSP. Cabe ao PSP do recebedor validar essa regra na API Pix". Hoje a PK é `(account_id, tx_id)`
  (`wallet/migrations/000013_charges.up.sql`), então um cliente com duas contas repete o txid.
- **O que fazer:** em `cob.Service.Create`, recuse com `ErrInvalid` se outra conta com o mesmo `TaxID` (ledger) já tiver
  esse txid. Precisa de uma consulta nova no store (JOIN com `accounts`). Opcional: uma constraint por titular, numa
  migration nova.
- **Testes:** duas contas do mesmo titular (abra no fixture do `cob`) e o mesmo txid → a segunda falha.

### B3: location e cobrança numa transação só

- **Modelo:** Sonnet. `cob.Service.Create` cria a location (`store.CreateLocation`) e depois a cobrança
  (`store.CreateCharge`). Se a segunda falhar (txid tomado por outra requisição concorrente), sobra uma location órfã.
- **O que fazer:** um método `CreateChargeWithLocation` no `cob.Postgres`, que use `pool.BeginTx`, insira a location e a
  cobrança e faça commit. O `Create` usa esse método quando `LocationID == 0`.
- **Testes:** unitário provocando conflito de txid: nenhuma location nova gravada.

### B4: mock do SPI: conferir a chave da cobrança

- **Modelo:** Sonnet. `charge.Service.Create` (`mock/spi/internal/charge/charge.go:98`) aceita qualquer `key`. Uma
  cobrança do Alfa com a chave da Ana (da carteira) faz o pagador resolver a chave no DICT e pagar a Ana, enquanto a
  cobrança do Alfa nunca conclui. A1c já recusa no pagamento (a `Key` diferente vira `BE17`).
- **O que fazer:** na criação, se `SPI_DICT_URL` estiver configurado, consulte a chave no DICT mock e exija participante
  e conta iguais aos da cobrança (422 caso contrário). Veja como o mock já fala com o DICT em
  `mock/spi/internal/dictfeed`. Sem DICT configurado, mantenha o comportamento atual e documente.
- **Testes:** com um DICT falso (httptest): chave de outra conta → 422.

### B5: endurecer o pacote `jws`

- **Modelo:** Haiku. Em `wallet/internal/jws/jws.go`:
  - **JWK.** Em `Verifier.key`, ignore JWKs com `use` diferente de `""`/`"sig"` ou com `alg` diferente de `""`/`"RS256"`.
  - **`crit`.** Recuse um header com `crit` (RFC 7515 §4.1.11: parâmetros críticos desconhecidos invalidam).
  - **Content-Type.** Em `pix.LocationClient.ReadCharge`, recuse uma resposta 200 cujo `Content-Type` não comece com
    `application/jose` (manual §2.7.2, nota 49). Cuidado: o mock do SPI e a carteira já enviam esse tipo; confira os
    testes que servem a location sem header.
- **Testes:** um caso por regra em `jws_test.go` e `pix/cob_test.go`.

### B6: chave de assinatura persistente e cache de JWKS

- **Modelo:** Sonnet. Hoje a carteira gera uma chave RSA a cada partida (`wallet/cmd/api/main.go:64`). Com duas
  instâncias atrás de um balanceador, uma não conhece o `kid` da outra e a verificação falha de forma intermitente.
- **O que fazer:**
  - Config `WALLET_QR_SIGNING_KEY_FILE` (PEM PKCS#1 ou PKCS#8). Vazia mantém a chave efêmera.
  - `jws.NewSignerFromPEM`, com `kid` derivado da chave (por exemplo o thumbprint RFC 7638), para ser estável.
  - Opcional: cache do JWKS no `Verifier` por `jku` e `kid`, com TTL de alguns minutos.
- **Testes:** unitários de `NewSignerFromPEM` (mesmo PEM gera o mesmo `kid`).

### B7: testes de fuzz

- **Modelo:** Haiku ou Sonnet. Adicione `FuzzParse` em `wallet/internal/brcode`: nunca entra em pânico, e quando `Parse`
  aceita, `Encode` do resultado é parseável e equivalente. Use como corpus os exemplos do manual e os casos de
  `brcode_test.go`. Faça o mesmo com `FuzzVerify` (tokens arbitrários nunca entram em pânico) em `jws` e com `FuzzCents`
  em `pixapi`.
- **Aceite:** `go test -fuzz=FuzzParse -fuzztime=30s ./internal/brcode/` (e os outros) sem falhas. O corpus fica em
  `testdata/fuzz` só se encontrar caso novo.

### B8: simplificações e detalhes

- **Modelo:** Haiku.
  - **Nome no BR Code.** O código que adapta o nome (sem acento, cortado em 25) está duplicado em
    `wallet/internal/payment/qrcode.go:75-78` e `wallet/internal/cob/cob.go:120-123`, e deixa espaço no fim (por
    exemplo, "Ana Souza de Albuquerque "). Crie `brcode.Name(s string) string`, que faz `Fold`, corta em `MaxName` e
    aplica `TrimSpace`, e use nos dois lugares. Ajuste `TestCreateAndRead` em `cob_test.go`, que hoje espera o espaço.
  - **Comentário.** O de `Resolution.Initiation` (`wallet/internal/payment/payment.go:74`) está desatualizado: hoje é
    DICT, QRES ou QRDN.
  - **Migration nova.** `CHECK (expiration > 0)` em `charges.expiration`. Não edite a `000013`.
- **Aceite:** testes da carteira passam.

### B9: documentação (por último, num agente só)

- **Modelo:** Haiku.
  - **`mock/spi/README.md`.** Uma regra de falha com `path_prefix` `/qr/` atinge as locations dos bancos simulados (útil
    para testar `UNAVAILABLE` no pagador), e uma regra sem prefixo também as atinge.
  - **`wallet/README.md`, seção "API Pix".** Liste o que falta em relação à especificação: `GET /cob` (lista),
    `GET /cob/{txid}?revisao=`, trocar `loc` no PATCH, `chave` no `/pix`, os filtros `cpf`, `cnpj`, `txIdPresente` e
    `devolucaoPresente` do `GET /pix`, e `GET /loc` (lista) e `DELETE /loc/{id}/txid`.
  - **Itens anteriores.** Registre o que A1–M6 mudaram e que ainda não estiver documentado.

### B10: API Pix mais completa (opcional)

- **Modelo:** Sonnet. Implementar o que B9 lista como ausente:
  - `GET /api/v2/cob`, com `inicio`, `fim`, `cpf`, `cnpj`, `status` e `paginacao`;
  - `GET /api/v2/cob/{txid}?revisao=N`, o que exige guardar as revisões numa tabela `charge_revisions`;
  - `chave` no objeto Pix, o que exige gravar a chave recebida nos pagamentos de entrada. Hoje `ParsePacs008` lê
    `o.Key`, mas `OnPaymentOrder` não grava (migration nova `payments.received_key`).
- Um sub-item por agente, cada um com seus testes.

### B11: simulador: fluxos de QR (opcional)

- **Modelo:** Sonnet. O simulador (`simulator/`, interface web em :8090) não tem QR. Faltam três ações: gerar QR
  estático (`CreateStaticQRCode`), criar uma cobrança pela API Pix da carteira e pagar um "Pix Copia e Cola"
  (`ResolveQRCode` seguido de `CreatePayment`). Siga o padrão de `simulator/api.go` e `simulator/web/index.html`.

### B12: mock do SPI: `OnSettled` que falha deixa a cobrança ATIVA

- **Modelo:** Sonnet. Em `mock/spi/internal/pix/processor.go`, no `finalize`, um erro de `OnSettled` só é logado, e a
  cobrança fica ATIVA depois de paga. Com A1c, um segundo Pix seria aceito.
- **O que fazer:** tente de novo algumas vezes, com backoff curto. Ou, de forma mais simples, conclua a cobrança na
  decisão do `Responder` de A1c (antes de liquidar) e desfaça se a liquidação falhar. Documente a escolha.

### B13: e2e: detalhes dos helpers

- **Modelo:** Haiku. Em `wallet/e2e/qrcode_dynamic_test.go`:
  - `alfaCharge`, `alfaChargeStatus` e o `DELETE` usam `http.Post`, `http.Get` e `http.DefaultClient` sem contexto. Use
    `http.NewRequestWithContext(ctx(t), ...)` e um cliente com timeout.
  - `TestPixAPIErrors` não tem o comentário de uma linha que descreve o cenário, como os outros testes.
