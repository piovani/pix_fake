# pix_fake

[English](README.md)

[![CI](https://github.com/piovani/pix_fake/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/piovani/pix_fake/actions/workflows/ci.yml)
[![License: Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)](wallet/go.mod)
[![Coverage](https://img.shields.io/badge/coverage-86%25-brightgreen)](scripts/coverage.sh)
[![Dependabot](https://img.shields.io/badge/dependabot-enabled-025E8C?logo=dependabot&logoColor=white)](.github/dependabot.yml)
[![Last commit](https://img.shields.io/github/last-commit/piovani/pix_fake)](https://github.com/piovani/pix_fake/commits/main)

[![gRPC](https://img.shields.io/badge/gRPC-API-244c5a?logo=grpc&logoColor=white)](wallet/api/proto/wallet/v1)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-17-4169E1?logo=postgresql&logoColor=white)](docker-compose.yml)
[![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-traces%20%C2%B7%20metrics%20%C2%B7%20logs-425CC7?logo=opentelemetry&logoColor=white)](#monitoramento)
[![Grafana](https://img.shields.io/badge/Grafana-dashboards-F46800?logo=grafana&logoColor=white)](monitoring/dashboards)
[![Docker](https://img.shields.io/badge/Docker-compose-2496ED?logo=docker&logoColor=white)](docker-compose.yml)
[![ISO 20022](https://img.shields.io/badge/ISO%2020022-pacs%20%C2%B7%20camt%20%C2%B7%20trck-6a737d)](mock/spi/README.md#messages)

Uma carteira Pix desenvolvida com simuladores da infraestrutura do Banco Central do Brasil (BCB).
O acesso ao Pix real é restrito aos participantes autorizados. Para permitir testes locais, o projeto
simula o **DICT** (Diretório de Identificadores de Contas Transacionais) e o **SPI** (Sistema de
Pagamentos Instantâneos), seguindo os contratos publicados pelo BCB. A carteira usa as mesmas
interfaces e permite configurar os endereços dos serviços.

| Componente | Função | Documentação |
| --- | --- | --- |
| `mock/dict` | API do DICT v2.13.0 via HTTP e XML. Oferece gestão de chaves, conciliação e Mecanismo Especial de Devolução (MED), com notificações, devoluções e recuperação de valores. | [README](mock/dict/README.md) |
| `mock/spi` | Processa pagamentos, devoluções e relatórios no padrão ISO 20022 e informa ao DICT os pagamentos liquidados. | [README](mock/spi/README.md) |
| `wallet` | Carteira em Go com gRPC e banco de dados próprio, independente dos simuladores. Suporta chaves, MED, QR Codes, Pix Agendado, Pix Cobrança, Pix Saque, Pix Troco e Pix Automático como PSP do pagador e do recebedor. | [README](wallet/README.md) |
| `simulator` | Interface web para executar e acompanhar os cenários de teste. | [Simulador](#simulador) |

```mermaid
flowchart LR
    User([Usuário da carteira]) -- gRPC --> Wallet[Carteira]
    Wallet -- "chaves, MED" --> DICT["Simulador do DICT"]
    Wallet -- "pacs.008, pacs.004, trck.002" --> SPI["Simulador do SPI"]
    SPI -- "pacs.002, pacs.008, pacs.004, camt.025" --> Wallet
    SPI -- "pagamentos liquidados" --> DICT
```

Consulte a [arquitetura](docs/architecture.md) para entender os fluxos, o [guia de integração](docs/integration-guide.md)
para desenvolver um participante com os simuladores e o [plano do projeto](docs/roadmap.md) para acompanhar as decisões.

## Como executar

Instale o Go 1.27.3 ou superior e o Docker. Na raiz do repositório, inicie os simuladores, o banco
da carteira e o Grafana. Em seguida, execute a API gRPC na porta 9090.

```sh
make up
cd wallet
go run ./cmd/api
```

Em outro terminal, entre na pasta `wallet` e execute o processo de trabalho.

```sh
go run ./cmd/worker
```

Ao terminar, interrompa os dois processos e execute `make down` na raiz do repositório.

| Comando | Função |
| --- | --- |
| `make sim` | Inicia a API da carteira, o worker e o simulador web na porta 8090 após `make up`. |
| `make setup` / `make reset` | Sobe apenas os simuladores com os dados iniciais ou restaura esses dados. |
| `make check` | Executa o teste de fechamento no ambiente preparado com `make setup`. |
| `make test` / `make test-integration` | Executa os testes unitários ou a suíte completa com PostgreSQL. |
| `make e2e` | Testa os simuladores e a carteira de ponta a ponta em bancos temporários. Encerre antes o ambiente iniciado por `make up`. |
| `make coverage` | Mede a cobertura dos testes de ponta a ponta e dos testes unitários da carteira. |
| `make lint`, `make staticcheck`, `make vuln` | Executa, respectivamente, gofmt e go vet, staticcheck e govulncheck. |
| `make tidy`, `make proto-check` | Verifica se o go.mod e o código gRPC gerado estão atualizados. |

O DICT usa a porta 8080 (administração em 9080) e o SPI usa 8081 (administração em 9081).
O PostgreSQL dos simuladores usa 5432 e 5433, e o da carteira usa 5434. As demais portas são
9090 para a API da carteira, 8090 para o simulador web, 3000 para o Grafana e 4318 para OTLP.

## Simulador

Para usar a interface web, execute `make up` e depois `make sim`. Acesse http://localhost:8090.
Cada ação pode ser acompanhada até o estado final nas duas pontas, com links para os rastros e
logs no Grafana.

- Pague uma chave como cliente da carteira. Há opções para cada resposta das contas de teste do SPI
  (liquidação, `AC07`, `AC06`, tempo esgotado, `FRAD` e outras) e para transferências internas.
- Simule um banco que paga uma conta da carteira e teste `BE01`, `AC14`, conta bloqueada ou limite excedido.
- Gere um QR Code estático (`CreateStaticQRCode`), crie uma cobrança pela API Pix da carteira
  (`/api/v2/cob`) ou pague um Pix Copia e Cola com `ResolveQRCode` seguido de `CreatePayment`.
- Teste devoluções nos dois sentidos, chaves, situação das contas, limites, notificações recusadas
  e falhas (`429`, `503` e respostas lentas). Consulte também as mensagens ISO 20022 trocadas pelo SPI.

O simulador é um módulo independente (`simulator/`). Ele acessa a carteira por gRPC e pela API Pix
(`SIM_WALLET_PIX_URL`, padrão `http://localhost:9091`) e os simuladores do DICT e do SPI apenas por HTTP.

## Monitoramento

Com `make up`, o Grafana fica disponível em http://localhost:3000 sem login. Prometheus, Loki e Tempo
ficam atrás de um coletor OpenTelemetry. A carteira e os simuladores enviam rastros, métricas e logs
via OTLP. O painel **Pix overview** ([monitoring/dashboards](monitoring/dashboards)) mostra pagamentos
por estado e motivo, taxas e latências de gRPC e HTTP, resultados do SPI e rastros dos avisos e erros.

- Um rastro acompanha a chamada da API da carteira até o DICT ou o SPI. Os logs incluem o `trace_id`.
- Como o fluxo do SPI não propaga o contexto de rastreamento, cada serviço inclui `pix.end_to_end_id`
  nos seus spans. No Tempo, use `{ span.pix.end_to_end_id = "E..." }` para localizar todos os rastros de um pagamento.
- Os simuladores só exportam dados quando `OTEL_EXPORTER_OTLP_ENDPOINT` está definido, como no arquivo
  do Compose. A carteira exporta para `localhost:4318` por padrão. Para desativar a exportação,
  defina `OTEL_SDK_DISABLED=true`.

## O que foi simplificado

O ambiente não usa certificados da ICP-Brasil nem assinaturas XML. O mTLS fica desativado por padrão
(`off`) até a implementação do cliente da carteira na fase 32.9. Com `PKI_MODE=on make setup`, os
simuladores do DICT e do SPI exigem um certificado de cliente simulado. Consulte os respectivos READMEs.

O DICT identifica o participante pelo cabeçalho `X-Participant-ISPB` e o SPI pelo parâmetro `{ispb}`
no caminho da requisição. Não há liquidação nem movimentação de liquidez reais. Cada simulador
documenta as próprias simplificações.

## Estrutura

```
mock/dict, mock/spi     simuladores com módulos, bancos e READMEs próprios
wallet/                 carteira independente de mock/
simulator/              interface web para executar e observar cenários (make sim)
e2e/                    testes de fechamento dos dois simuladores em conjunto
scripts/                e2e.sh e coverage.sh
monitoring/             painéis do Grafana
docs/                   arquitetura, guia de integração e plano do projeto
```

## Referências

- Pix no Banco Central: https://www.bcb.gov.br/estabilidadefinanceira/pix (documentação técnica e manuais do SPI)
- API do DICT: https://www.bcb.gov.br/content/estabilidadefinanceira/pix/API-DICT.html
- API Pix do Banco Central (OpenAPI): https://github.com/bacen/pix-api
- Mensagens ISO 20022: https://www.iso20022.org/iso-20022-message-definitions

Cada simulador guarda a especificação usada na implementação em `docs/`, com a versão e a data.

## Licença

[Apache License 2.0](LICENSE). Consulte [NOTICE](NOTICE).
