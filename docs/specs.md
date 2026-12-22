# Bacen specs the project follows

One row per document. The date is when it was last read; a monthly workflow (`specs.yml`) opens an issue to check again.
The kept copies have their SHA-256 in the README beside them.

| Document | Version | Checked | Source | Used by |
|----------|---------|---------|--------|---------|
| DICT API (OpenAPI) | 2.13.0 | 2026-11-11 | [API-DICT](https://www.bcb.gov.br/content/estabilidadefinanceira/pix/API-DICT.html), [kept copy](../mock/dict/docs/openapi.json) | `mock/dict`, `wallet` |
| Catálogo de Serviços do SFN, Vol. VI, and message package `spi.5.13.2` | 5.13 | 2026-11-14 | bcb.gov.br, [kept copy](../mock/spi/docs/catalog/README.md) | `mock/spi`, `wallet` |
| Manual das Interfaces de Comunicação | 1.12 | 2026-11-14 | bcb.gov.br, [kept copy](../mock/spi/docs/) | `mock/spi`, `mock/sta`, `wallet` |
| Manual de Fluxos da Efetivação do Pix | 2.1 | 2026-11-14 | bcb.gov.br, [kept copy](../mock/spi/docs/) | `mock/spi`, `wallet` |
| Manual de Tempos do Pix | 7.0 | 2026-11-14 | bcb.gov.br, [kept copy](../mock/spi/docs/) | `mock/spi`, `wallet` |
| Manual de Padrões para Iniciação do Pix (IN BCB 769/2026) | 2.10.0 | 2026-12-04 | bcb.gov.br, [kept copy](../mock/spi/docs/) | `wallet`, `mock/spi` |
| API Pix (OpenAPI) | 2.10.0 | 2026-12-04 | [bacen/pix-api](https://github.com/bacen/pix-api), [kept copy](../wallet/docs/api-pix/) | `wallet` |
| Manual de Segurança do SFN, Vol. I and II | 6.01 | 2026-12-11 | bcb.gov.br, [notes](../mock/sta/docs/README.md) | `mock/sta`, `pki`, signing everywhere |
| Manual do Módulo SPI do SPB-Web; Informe SPI 007/2026 | 4.0; 007 | 2026-12-11 | bcb.gov.br, [notes](../mock/sta/docs/README.md) | `mock/sta` |
| Payer limits: IN BCB 669/2025 (read); Res. BCB 1/2020 and IN BCB 512/2024 (**not read**) | - | 2026-12-22 | [notes](../wallet/docs/limits.md) | `wallet` |
| Open Finance Brasil, API Payment Initiation (OpenAPI) | 4.0.0 | 2026-12-22 | [OpenBanking-Brasil/openapi](https://github.com/OpenBanking-Brasil/openapi), [kept copy](../mock/openfinance/docs/README.md) | `mock/openfinance`, `wallet` |
