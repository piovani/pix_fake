# Documents behind mock/sta

The mock follows these Bacen documents (dates read in [`docs/specs.md`](../../../docs/specs.md)). The rules taken from each, with the section they come from,
are in [`docs/security/pki-profile.md`](../../../docs/security/pki-profile.md), which is the contract of this mock.

| Document | Version | What mock/sta takes from it |
|---|---|---|
| Manual de Seguranca do SFN, Vol. II (Pix) | v6.01, 2026-11-09 | file codes `CPIC`, `CPIA`, `CQRC`; the STA upload rules and answers (5.2); the states and several active certificates (5.3); the Bacen's own certificates (5.4); deactivation 24 hours before expiry (5.5); source IPs (2.1) |
| Manual de Seguranca do SFN, Vol. I (SPB certificate profile) | v6.01 (the header still says 6.00) | the subject standard (4.2); RSA 2048 and the key rules (4.2.7 to 4.2.10, 4.4.16); what the Bacen stores and the duplicate key refusal (4.4.8, 4.4.9); CRL and manual deactivation (4.5.11, 4.5.12); publication (4.5.6) |
| Manual das Interfaces de Comunicacao | 1.12 | the channel (TLS 1.2 or later, mutual authentication), already in `mock/spi/docs/` |
| Manual do Modulo SPI do SPB-Web | 4.0 | the deactivation proposal, the "Confirmacao" role, the justification of up to 1000 characters and the audit log (4.3.2) |
| Informe SPI | 007/2026 | manual deactivation by participants from 2026-11-16 |

Not read: the Manual de Redes (RSFN), which does not change the design.
