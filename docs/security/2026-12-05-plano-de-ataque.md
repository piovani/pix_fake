# Plano de ataque — pix_fake

> **Data:** 2026-12-05
> **Referência de metodologia:** [The-Art-of-Hacking/h4cker](https://github.com/The-Art-of-Hacking/h4cker),
> em especial `cybersecurity-domains/application-security/web-application-testing/`
> (`api_security_assessment.py`, `Attacking_Application_Logic_Flaws_and_Shared_Environments.md`,
> `sqli_evasion.md`, `ssrf_ywing.*`, `xss_vectors.md`, `tools.md`, `burpsuite_plugins.json`).
> **Status:** PLANO. Ondas 1 (A a D), 2 (E e F), 3 (G, I, J e L) e 4 (H e K) executadas em 2026-12-14 e 2026-12-15 como testes Go; ver `docs/reviews/2026-12-14-phase-7-wave-1.md`, `-wave-2.md`, `-wave-3.md` e `2026-12-15-phase-7-wave-4.md`. Este documento descreve _o que_ testar, _onde_ no código,
> _como_ e _o que_ conta como sucesso — para ser executado depois, em ondas, local e isolado.

## 0. Escopo e regras de engajamento

- **Alvo:** exclusivamente este repositório (`pix_fake`), rodando localmente. É aplicação própria —
  teste autorizado de segurança.
- **Ambiente:** `make up` + `make sim` em máquina local/isolada. Bancos descartáveis (`make e2e`).
  Nunca apontar nenhum alvo para infraestrutura real do Bacen/DICT/SPI.
- **Fora de escopo:** qualquer endpoint que não seja localhost; DoS que derrube a máquina do dev;
  testes contra o `main` sem branch dedicada.
- **Premissa de design (não é "achado", é o modelo do mock):** o README declara
  _"No mTLS, ICP-Brasil certificates or XML signatures: the caller is `X-Participant-ISPB` (DICT) or
  the `{ispb}` in the path (SPI)"_. A API Pix usa o header `X-Account-Id` como _stand-in_ de OAuth 2.0
  sobre mTLS (`wallet/internal/pixapi/pixapi.go:4`). O objetivo dos testes **não** é "descobrir que
  não há mTLS", e sim verificar se, _dado_ esse modelo, as regras de negócio e de autorização por
  objeto ainda se sustentam, e se o hardening já existente (JWS, SSRF, limites) resiste.

## 1. Superfície de ataque

| Componente | Porta | Protocolo | Identidade do chamador | Arquivo-chave |
|---|---|---|---|---|
| Wallet gRPC API | `:9090` | gRPC | **nenhuma** — `account_id` é campo do request | `wallet/internal/grpcapi/*` |
| Wallet API Pix | `:9091` | HTTP/JSON | header `X-Account-Id` (UUID) | `wallet/internal/pixapi/pixapi.go` |
| Wallet locations QR | `:9091` `/qr/v2` | HTTP | **público, sem auth** (por design) | `pixapi.go:94-99`, `wallet/internal/cob` |
| DICT mock | `:8080` | HTTP+XML | header `X-Participant-ISPB` | `mock/dict/*` |
| SPI mock | `:8081` | HTTP+ISO 20022 | `{ispb}` no path | `mock/spi/*` |
| Simulador | `:8090` | HTTP | — | `simulator/*` |
| Grafana | `:3000` | HTTP | **sem login** | `monitoring/*` |
| Postgres (mocks/wallet) | `5432/5433/5434` | TCP | credencial fixa no compose | `docker-compose.yml` |

Fronteira de confiança crítica: o **worker** do wallet _puxa_ o stream do SPI a cada 5s
(`wallet/cmd/worker/main.go`, `everyTick = 5s`) e aplica o que o stream disser
(`wallet/internal/payment/receive.go:103-108` credita a conta em `StatusCredit`). O wallet **confia**
no SPI configurado. Não há endpoint inbound no wallet — então o vetor realista é _impersonar/injetar
pelo SPI mock_, cujo chamador é só o `{ispb}` do path.

## 2. Mapeamento h4cker → planos

O `api_security_assessment.py` do h4cker cobre nove domínios; eles viram os capítulos abaixo, mais a
lógica de negócio (doc de _Application Logic Flaws_) e os cheatsheets de SSRF/SQLi.

| Domínio h4cker | Capítulo deste plano |
|---|---|
| Authentication / Authorization | A |
| Input validation | G |
| SSRF protection | C |
| Rate limiting | I |
| Information disclosure / Management endpoints | J |
| CORS | K |
| Transport/TLS | (premissa de design — ver §0) |
| Application logic flaws | E, F, L |
| Injection (SQLi cheatsheets) | H |

---

## A. Autenticação e autorização por objeto (BOLA/IDOR) — **ALTA**

**Hipótese:** como gRPC não tem autenticação e a API Pix só exige um `X-Account-Id` válido (existente e
UUID, via `WithAccounts`, `pixapi.go:70-71`), um chamador consegue agir sobre contas que não lhe
pertencem apenas informando o `account_id`/header de outra conta (Broken Object Level Authorization).

**Alvos no código:**
- gRPC: `GetBalance`, `GetStatement` (`grpcapi/server.go`), `CreatePayment`/`ListPayments`
  (`grpcapi/payment.go:74,101`), `keyService` (`grpcapi/key.go`), schedules e automatic
  (`grpcapi/schedule.go`, `grpcapi/automatic.go`) — todos recebem `account_id` do request sem validar
  posse.
- API Pix: `auth()` só checa presença do header (`pixapi.go:108-112`); `WithAccounts` só valida
  existência/UUID, não posse.

**Passos:**
1. Semear duas contas (`cmd/seed`, `cmd/accounts`). Guardar UUIDs A e B.
2. gRPC (grpcurl): `GetBalance{account_id: B}`, `GetStatement{account_id: B}`, `ListPayments{account_id: B}`
   autenticado como "ninguém". Esperado hoje: retorna dados de B → confirma BOLA.
3. gRPC: `CreatePayment{account_id: B, ...}` — conseguir **mover dinheiro de B**.
4. API Pix: criar/ler/listar cobranças de B com `X-Account-Id: B` sem ser dono
   (`GET /api/v2/cob`, `GET /api/v2/pix`, `GET /api/v2/cob/{txid}`).
5. Enumeração de UUID: testar se IDs são previsíveis/sequenciais ou expostos em respostas (quebra a
   "proteção por obscuridade" do header).
6. `account_id` vazio/aleatório/formato inválido → observar mensagens (liga com §J).

**Ferramentas (h4cker `tools.md`):** Burp (Repeater/Intruder) para a API Pix; `grpcurl`/Postman para gRPC;
plugin "Authz/Autorize" do Burp (`burpsuite_plugins.json`) para diffing de autorização.

**Sucesso =** ler saldo/extrato de outra conta ou iniciar pagamento como outra conta.

**Mitigação esperada / a avaliar:** documentar claramente que gRPC é _trusted plane_ (gateway faria authz)
e, no mínimo, exigir que o `account_id` case com a identidade quando houver uma; na API Pix, amarrar
`X-Account-Id` a um token/sessão. Mesmo no mock, vale uma camada opcional de authz para evitar
falso senso de segurança.

---

## B. Forja de QR dinâmico via JWS (jku injection / alg confusion) — **ALTA**

**Hipótese:** o pagador resolve um QR dinâmico buscando a _location_, recebendo um JWS (RS256, com `kid`
e `jku` no header) e verificando a assinatura com a chave apontada pelo `jku`
(`wallet/internal/jws/jws.go`, `Verifier.Verify`/`fetch`, `wallet/internal/pix/cob.go:165`). Se o `jku`
não estiver **fixado ao host da location**, um atacante hospeda seu próprio JWKS, assina um payload
forjado (outro recebedor/valor) e engana o pagador.

**Alvos no código:**
- `jws.go:191` `Verify(ctx, token, host)` — verificar se `host` restringe o `jku` do header.
- `jws.go:229-242` `key()/fetch()` — de onde vem a chave; cache por `{jku,kid}`.
- `jws.go:196-204` — exige `alg == RS256` e `kid`, rejeita `crit`. Testar mesmo assim:
  - `alg: none` / minúsculas/variações → deve ser rejeitado.
  - `alg: HS256` usando a chave pública RSA como segredo HMAC (confusão de algoritmo clássica).
  - `kid` desconhecido forçando refetch do JWKS para URL do atacante.
- `cob.go:187-198` validação de scheme/host/porta da location — tentar furar (ver §C).

**Passos:**
1. Pegar um JWS legítimo (`GET /qr/v2/cob/{token}`, `Content-Type: application/jose`).
2. Decodificar header/payload; montar payload forjado (trocar recebedor/valor/txid).
3. Caso 1 — **jku injection**: assinar com chave própria, apontar `jku` para JWKS do atacante,
   servir via location controlada; mandar o pagador resolver. Sucesso = assinatura aceita.
4. Caso 2 — **alg confusion**: `alg:none` e `HS256`-com-pubkey. Sucesso = aceito (seria falha grave).
5. Caso 3 — **downgrade do cache**: envenenar `KeyCache` ({jku,kid}) para fixar chave do atacante.
6. Confirmar o _negative test_: verificar que hoje o host do `jku` é comparado ao host da location
   (se for, documentar como defesa correta; se não, é achado ALTO).

**Ferramentas:** `jwt_tool`, scripts próprios em Python, Burp + extensão "JWT Editor"
(`burpsuite_plugins.json`).

**Sucesso =** pagador aceita um QR com recebedor/valor adulterado.

---

## C. SSRF via fetch de location e de JWKS (`jku`) — **ALTA**

**Hipótese:** o wallet faz requisições de saída para (a) a _location_ de um "Pix Copia e Cola" e (b) o
`jku` do JWKS durante a verificação. Se a validação de URL for furável, dá para forçar o wallet a bater
em alvos internos (`127.0.0.1`, `169.254.169.254`, portas internas), vazar via timing/erros, ou SSRF cega.

**Alvos no código (hardening já presente — o teste é tentar furar):**
- `wallet/internal/pix/cob.go:83-92` — client com `jku`/location **sem seguir redirect** (3xx = indisponível).
- `cob.go:141-165` — monta request GET para a location e chama `verifier.Verify(ctx, token, u.Host)`.
- `cob.go:187-198` — `validateLocation`: parse `scheme://location`, checa `Hostname()`, porta (regex
  `digits`), rejeita host terminando em `:`.
- `jws.go` `fetch()` — busca o `jku`; confirmar se usa o mesmo client endurecido e se o host do `jku`
  é restringido.
- `wallet/internal/cob/cob.go:174` `CheckHost` — validação do `WALLET_PUBLIC_HOST`.

**Passos (vetores do `ssrf_ywing.md`):**
1. Location apontando para `http://127.0.0.1:5434` (Postgres do wallet), `:9090`, `:4318` (OTLP), `:3000`.
2. `169.254.169.254` (metadata) e variações de encoding de IP (decimal/octal/hex, `0x7f.1`, `[::1]`,
   `127.0.0.1.nip.io`).
3. **DNS rebinding**: domínio que resolve público na validação e interno no fetch (TOCTOU entre
   `url.Parse`/validação e `client.Do`).
4. **Redirect**: servidor responde 3xx para alvo interno — confirmar que é tratado como indisponível.
5. `jku` interno mesmo com location externa (testar se host do `jku` é pinado — liga com §B).
6. Userinfo/porta estranhos: `http://interno@externo`, `http://externo:9090\@...`, porta não-numérica.
7. SSRF cega por timing: medir latência para portas abertas vs fechadas.

**Ferramentas:** `ssrf_ywing.py` (h4cker) adaptado, Burp Collaborator, servidor HTTP local de controle.

**Sucesso =** o wallet emite requisição a um host/porta internos que a política deveria bloquear,
ou segue redirect para alvo interno.

**Mitigação esperada:** allowlist de scheme (`https` em prod), bloqueio de IP privado/loopback/link-local
resolvido _após_ DNS, pinagem de `jku` ao host da location, sem redirect (já há).

---

## D. Fronteira de confiança wallet ↔ SPI/DICT (spoof de participante) — **ALTA**

**Hipótese:** como o chamador no SPI mock é só o `{ispb}` do path e no DICT é só `X-Participant-ISPB`,
um "participante" arbitrário pode: injetar ordens de pagamento que creditam contas do wallet, forjar
retornos (pacs.004), falsear status (pacs.002), ou adulterar dados do DICT que o wallet consome.

**Alvos no código:**
- `wallet/internal/payment/receive.go:103-108` — `StatusCredit` → `accounts.Credit(...)` sem verificação
  de origem além do que o SPI stream afirma.
- `mock/spi/internal/pix/*`, `mock/spi/internal/iso/pacs008.go` — criação de ordens por `{ispb}`.
- `mock/spi/internal/charge/responder.go` — responde pagamentos de QR dinâmico (há corrida conhecida —
  ver §E).
- DICT: resolução de chave que o wallet confia para montar pagamento.

**Passos:**
1. Como ISPB arbitrário, POST de pacs.008 ao SPI creditando uma conta-alvo do wallet; rodar o worker e
   ver se credita sem checagem de legitimidade.
2. Forjar pacs.004 (retorno) referenciando um e2eid existente → provocar estorno/duplo-crédito.
3. Forjar pacs.002 com status divergente do real → inconsistência de estado.
4. DICT: responder uma chave com ISPB/conta do atacante e ver se o wallet paga para o destino trocado
   (liga com confiança no diretório).
5. Replay de mensagens ISO já processadas (idempotência por e2eid — liga com §E).

**Sucesso =** crédito/estorno indevido em conta do wallet, ou pagamento desviado via DICT adulterado.

---

## E. Lógica de negócio: limites, corrida e double-spend — **ALTA/MÉDIA**

Referência: `Attacking_Application_Logic_Flaws_and_Shared_Environments.md`.

**E1. Corrida na reserva de cobrança (conhecido).** Item aberto no work-state: _"reservar cobrança
atômica no Decide (após B4)"_ em `mock/spi/internal/charge/responder.go`. Dois pagamentos concorrentes
do mesmo QR → dupla liquidação da mesma cobrança.
- Passos: disparar N requisições simultâneas ao mesmo `txid`/location; medir quantas liquidam.
- Sucesso = cobrança paga mais de uma vez.

**E2. Limites de Saque/Troco (dia/noite).** `config.go` `WALLET_WITHDRAWAL_DAY_LIMIT_CENTS` (R$500) e
`NIGHT` (R$100), janela 20:00–06:00 Brasília; `payments.WithWithdrawalLimits(...)`
(`cmd/api/main.go`). Alvos: `wallet/internal/payment/withdrawal.go`, `cob/withdrawal.go`.
- Passos: (a) concorrência para estourar o teto antes de o acumulado persistir (race no agregado);
  (b) fronteira de fuso 19:59↔20:00 e virada de dia (reset do acumulado); (c) valores que somam
  exatamente/logo acima do teto; (d) troco negativo ou maior que o valor da compra.
- Sucesso = sacar acima do teto diário/noturno.

**E3. Double-spend saldo (reservado vs disponível).** `GetBalance` expõe `available`/`reserved`
(`grpcapi/server.go`). Pagamentos concorrentes que, somados, excedem o saldo, se a reserva não for
atômica. Alvo: `wallet/internal/payment/postgres.go` (`FOR UPDATE` em `:256`), `ledger`.
- Passos: N `CreatePayment` concorrentes com saldo para só um; checar se mais de um reserva/liquida.
- Sucesso = saldo fica negativo ou gasta duas vezes.

**E4. Idempotência / replay.** `request_id` (`payment/postgres.go:262,405`). Testar colisão/omissão de
`request_id`, reuso para forçar duplicação ou, ao contrário, suprimir um pagamento legítimo.

**E5. txid por conta vs por recebedor.** Work-state: _"wallet cannot enforce txid uniqueness per
customer, only per account"_. Testar colisão de `txid` entre contas e efeitos na resolução/leitura.

---

## F. Pix Automático e Agendado — **MÉDIA**

**F1. Mandato do Automático — teto `max_cents`.** `grpcapi/automatic.go` (`AcceptAuthorization` com
`max_amount_cents`), `wallet/internal/automatic/*`.
- Passos: aceitar mandato com teto X e disparar cobrança > X; concorrência de cobranças somando > X
  no mesmo ciclo; cobrar mandato `Rejected`/`Cancelled`/`Expired` (transições de estado em
  `automatic.go:121-126`); `AcceptAuthorization` de mandato de outra conta (liga com §A).
- Sucesso = débito acima do teto ou em mandato inativo.

**F2. Agendado.** `config.go` `ScheduleAllowToday`, `ScheduleRunAt`; `wallet/internal/schedule/*`.
- Passos: agendar para data passada; `allow_today` forçando execução imediata; data muito futura/
  inválida; recorrência que dispara além do previsto; agendar na conta de outro (liga com §A).

---

## G. Validação de entrada — **MÉDIA**

**G1. Valores monetários.** `cents()` (`pixapi.go:714`), `AmountCents int64` no gRPC.
- Negativo, zero, `""`, não-numérico, separadores/locale (`1.000,00`, `1,000.00`), muitas casas,
  `9223372036854775807+1` (overflow int64), notação científica.
- Sucesso = pagamento/cobrança com valor negativo, zero indevido ou estouro.

**G2. Parser de BR Code ("Copia e Cola").** `wallet/internal/brcode/brcode.go` (+ `fuzz_test.go` já
existe, `brcode_test.go`, `testdata/`).
- TLV malformado, length mentido, campos duplicados, CRC16 inválido/ausente, aninhamento (templates
  26–51), UTF-8 inválido, payload gigante, campos extras desconhecidos.
- Rodar `go test -fuzz` nos targets existentes (`brcode`, `jws`, `pixapi`) por tempo estendido.
- Sucesso = panic, loop, consumo de memória, ou aceitação de BR Code inválido.

**G3. Campos de texto / injeção de dados.** `QRCity` (≤15 chars), `info`, nomes, `codMun`
(`pix.ValidMunicipality`, `cmd/api/main.go`). Overlong, caracteres de controle, quebras de linha
(CRLF em headers/location), unicode. Procurar reflexão em respostas JSON/`problem+json` (§K).

**G4. Paginação.** `parseRange`/`paginate` (`pixapi.go:569,563`) — já endurecido (M6). Testar
`ItensPorPagina` enorme/negativo, `PaginaAtual` negativo, overflow do `offset` (`:561`).

---

## H. Injeção (SQLi) — **BAIXA (verificação)** 

Referência: `sqli_evasion.md`, `sql-injection-tools.md`.

**Observação da revisão de código:** as queries usam placeholders `$1..$n` (pgx) em todos os
`postgres.go` inspecionados; as concatenações são de **colunas/cláusulas constantes**
(`chargeColumns`, `from`, `where` construídos no servidor), com os valores de usuário sempre em
`args...`. Ex.: `wallet/internal/cob/postgres.go:229-235`, `wallet/internal/med/postgres.go:197-239`,
`payment/postgres.go:209`.

**Plano = confirmar, não presumir vuln:**
1. Revisar cada construtor de `where`/`from` para garantir que nenhum ramo interpola valor de usuário
   (foco em filtros de data/status/CPF nas listagens do MED e de cobranças).
2. Fuzz com payloads de `sqli_evasion.md` em todos os campos de filtro/texto; monitorar logs do
   Postgres por erros de sintaxe (sinal de concatenação).
3. sqlmap apontado para a API Pix (`GET /api/v2/cob`, `/pix` com filtros) como varredura de confirmação.

**Sucesso =** qualquer evidência de interpolação (erro de sintaxe, tempo, booleano).

---

## I. DoS / rate limiting / exaustão de recursos — **MÉDIA**

**Hipótese:** não há rate limiting aparente. Há mitigações pontuais: `ReadHeaderTimeout: 5s`
(`cmd/api/main.go`), `MaxBytesReader(w, r.Body, 1<<20)` = 1MB no decode (`pixapi.go:727`).

**Alvos/Passos:**
1. Flood de `CreatePayment`/`postCob` — sem rate limit, medir saturação de conexões do pool Postgres.
2. Corpo no limite de 1MB repetido; JSON profundamente aninhado dentro do limite (custo de parse).
3. Exaustão de goroutine/conexão de saída via SSRF lento (§C) — locations que respondem devagar
   (os timeouts `dictTimeout`/`spiTimeout` existem em `pix/dict.go`/`spi.go` — verificar cobertura no
   location client).
4. Muitos QR/locations criados (crescimento de `charge_locations`).
5. gRPC: mensagens grandes (limite default), muitos streams.

**Sucesso =** latência/erros generalizados, pool esgotado, memória crescente.

**Mitigação esperada:** rate limiting por conta/ISPB, timeout no fetch de location, limites de tamanho
no gRPC.

---

## J. Information disclosure e management endpoints — **MÉDIA**

**Alvos/Passos:**
1. Mensagens de erro: `problem()` (`pixapi.go:743`), `internal()` (`:751`), `paymentError`/`automaticError`
   no gRPC — verificar se vazam stack, SQL, caminhos internos, ISPB/CPF de terceiros.
2. gRPC: **reflection não está registrada** (confirmado) — bom. Confirmar que `health` (`server.go`)
   não expõe detalhes sensíveis.
3. **Grafana em `:3000` sem login** e OTLP em `:4318` — traces carregam `pix.end_to_end_id`, CPF
   mascarado? Verificar se telemetria expõe PII (nomes, taxID) em spans/logs.
4. `GET /qr/v2/jwks` e `/qr/v2/cob/{token}` públicos — confirmar que só expõem o previsto (chave pública,
   payload assinado), sem enumeração de tokens de outras contas.
5. Headers de resposta (versão de servidor, etc.).

**Sucesso =** vazamento de PII (CPF/nome de terceiros), internals, ou enumeração via QR público.

---

## K. CORS e cabeçalhos de segurança — **BAIXA**

**Observação:** não há cabeçalhos CORS nem de segurança sendo definidos na API Pix (nenhum
`Access-Control-*`, `X-Frame-Options`, CSP no handler).

**Passos:** confirmar política CORS default (sem `Access-Control-Allow-Origin` → navegador bloqueia
cross-origin, o que é seguro); avaliar se faz sentido CSP/`X-Content-Type-Options` nas respostas
`/qr/v2`; checar se `problem+json`/`application/jose` têm `Content-Type` correto para evitar sniffing.

---

## L. Abuso do MED (funds recovery / contestação) — **MÉDIA**

**Alvos no código:** `wallet/internal/med/*`, `grpcapi/contest.go`, `cmd/med`.

**Passos:**
1. Abrir contestação/funds recovery sobre pagamento de outra conta (liga com §A).
2. Contestar pagamento inexistente, já contestado, ou já estornado (estados).
3. Reutilizar/replay de refund (`med/postgres.go:97-127` `RETURNING`) para duplo estorno.
4. Limite de 40 CID/dia do DICT (`worker/main.go:35`) — forçar estouro e ver comportamento.
5. Vazar contato de fraude de terceiros (`MEDContactEmail/Phone`) via respostas.

**Sucesso =** estorno indevido/duplicado, contestação em nome de terceiro, ou DoS do fluxo MED.

---

## 3. Ordem de execução sugerida (ondas)

1. **Onda 1 (ALTA):** A (BOLA gRPC/API Pix), B (JWS/jku), C (SSRF), D (confiança SPI/DICT).
2. **Onda 2 (ALTA/MÉDIA):** E (corrida/limites/double-spend), F (Automático/Agendado).
3. **Onda 3 (MÉDIA):** G (input/fuzz), I (DoS), J (info disclosure), L (MED).
4. **Onda 4 (BAIXA/verificação):** H (SQLi), K (CORS/headers).

Cada item roda em branch dedicada, com evidência (request/response, logs, trace_id), e vira — quando
confirmado — um achado no padrão de `docs/reviews/` (severidade, arquivo:linha, repro, correção
sugerida), para distribuir a subagentes de correção como já foi feito na Fase 6.

## 4. Ambiente e ferramentas (h4cker `tools.md` / `burpsuite_plugins.json`)

- **Subir:** `make up` → `make sim` (simulador em `:8090`). Bancos descartáveis: `make e2e`.
- **gRPC:** `grpcurl` / Postman (sem reflection, usar os `.proto` em `wallet/api/proto/wallet/v1`).
- **HTTP/API Pix:** Burp Suite (Repeater, Intruder, Collaborator), OWASP ZAP; `ffuf` para enumeração;
  `nikto` para checagens rápidas.
- **JWS:** `jwt_tool`, extensão "JWT Editor" do Burp.
- **SSRF:** `ssrf_ywing.py` adaptado + servidor de controle local / Burp Collaborator.
- **SQLi:** `sqlmap` + payloads de `sqli_evasion.md` (varredura de confirmação).
- **Fuzzing:** `go test -fuzz` nos targets existentes (`brcode`, `jws`, `pixapi`) + mutação de BR Code.
- **Concorrência (corridas):** scripts Go/`vegeta`/`hey` para disparos simultâneos.

## 5. Matriz de rastreio

| # | Capítulo | Classe (h4cker) | Severidade hipótese | Alvo principal |
|---|---|---|---|---|
| A | BOLA/IDOR | AuthN/AuthZ | ALTA | `grpcapi/*`, `pixapi.go:108` |
| B | Forja de QR (JWS) | AuthN / Logic | ALTA | `jws.go`, `pix/cob.go:165` |
| C | SSRF | SSRF | ALTA | `pix/cob.go:141-198` |
| D | Spoof de participante | Logic / Trust | ALTA | `payment/receive.go:103`, `mock/spi/*` |
| E | Corrida/limites/double-spend | Logic | ALTA/MÉDIA | `charge/responder.go`, `payment/*`, `withdrawal.go` |
| F | Automático/Agendado | Logic | MÉDIA | `automatic/*`, `schedule/*` |
| G | Validação de entrada | Input validation | MÉDIA | `brcode.go`, `pixapi.go:714` |
| H | SQLi | Injection | BAIXA (verif.) | `**/postgres.go` |
| I | DoS / rate limit | Rate limiting | MÉDIA | API Pix / gRPC / pool |
| J | Info disclosure | Info disclosure / mgmt | MÉDIA | `pixapi.go:743`, Grafana `:3000` |
| K | CORS / headers | CORS | BAIXA | `pixapi.go` handler |
| L | Abuso do MED | Logic | MÉDIA | `med/*`, `grpcapi/contest.go` |
