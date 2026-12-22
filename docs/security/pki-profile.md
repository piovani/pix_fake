# Simulated PKI profile (phase 32.1)

What the simulation issues and checks, and where each rule comes from. Every later step of phase 32 cites a row of this
file. Sources: Manual de Segurança do SFN Vol. II v6.01 (Pix, 2026-11-09) and Vol. I v6.01 (the SPB certificate
profile), Manual das Interfaces de Comunicação 1.12, Manual do Módulo SPI do SPB-Web 4.0, Informe SPI 007/2026 (read on
2026-12-11; the Manual de Redes was not read). "Ours" marks what the documents do not state and the project chose.

## Rules for the whole simulation

| # | Rule | Source |
|---|---|---|
| R1 | Every simulated authority and certificate says `SIMULATED - NOT ICP-BRASIL` in its subject; the simulated root is trusted only by this project | Ours |
| R2 | Private keys are written at `make pki` time into the git-ignored `.pki/`, never committed | Ours |
| R3 | `PKI_MODE=off` keeps today's behaviour (header and path identity, no signatures); `on` is the default in `make up` and CI | Ours (owner, 2026-12-11) |
| R4 | One environment per run: `STA_ENV=t` (homologation) by default; a certificate whose environment letter differs from the instance's is refused | Vol. I 4.2; ours for the default |
| R5 | RSA 2048 only, public exponent 65537 (not 3), most significant bit 1; a **new key per certificate**, never shared between certificates or between production and homologation; a CSR is never reused | Vol. I 4.2.7 to 4.2.10, 4.4.16 |
| R6 | Signature algorithm of the certificates: SHA-256 with RSA (PKCS#1 v1.5) | Ours; the documents ask RSA-SHA256 for message signatures |
| R7 | Default validity: one year in development, set by `--not-after`; short validities in tests | Ours (the manuals read state none) |
| R8 | Type A1 certificates; policy OID `2.16.76.1.2.1.n`, with `n` = 1 for the simulated A1 policy | Vol. I 4.1, 4.2.6; Vol. II 3.2 |
| R9 | A CRL is issued by the intermediate; the STA mock reads it hourly in production, on the sweep interval in tests | Vol. I 4.1.6 (hourly); revocation is not checked online (Vol. II 5.6) |

## Authorities

| Certificate | Subject | Notes |
|---|---|---|
| Simulated root | `C=BR, O=SIMULATED - NOT ICP-BRASIL, CN=Simulated Root CA` | self-signed, `CA:TRUE`, path length 1, key usage certificate sign and CRL sign |
| Intermediate ("AC Exemplo") | `C=BR, O=SIMULATED - NOT ICP-BRASIL, OU=CSPB-0, CN=AC Exemplo` | signed by the root, `CA:TRUE`, path length 0; the manual's own example issuer is `CN=AC Exemplo, OU=CSPB-0` (Vol. I 4.2) |

## Participant certificates (SPB standard)

Subject: `C=BR`, `O=SIMULATED - NOT ICP-BRASIL` (replacing `O=ICP-Brasil`, a difference kept on purpose), `OU=ISPB-<8 digits>`,
`OU=SISBACEN-<code>`, `CN=<legal name> <E><nnn>`, with `E` = `P` (production) or `T` (homologation) and `nnn` a control number
(Vol. I 4.2). The issuer is the intermediate. No `DataEncipherment` in any signing certificate (Vol. I 4.1.5).

| Type | STA file code | Purpose | Key usage | Extended key usage | Source |
|---|---|---|---|---|---|
| `CERTPIC` | `CPIC` | channel (mTLS client) | digital signature, key encipherment | client authentication | Vol. II 5.1 |
| `CERTPIA` | `CPIA` | message signing (XMLDSig) | digital signature (non-repudiation allowed), **no** data encipherment | none | Vol. II 5.1; Vol. I 4.1.5 |
| `CERTQRC` | `CQRC` | QR code site (TLS server) | digital signature, key encipherment | server authentication | Vol. II 4, 5.1 |
| JWS signer | none | signs the payload of a dynamic QR code | digital signature | none | Vol. II 4, 5.1 |
| `CERTCLI` | none (not uploaded to the STA) | client of the wallet's own servers: a customer or an operator (phase 8) | digital signature, key encipherment | client authentication | Ours (the manuals read state nothing for it) |

A `CERTCLI` names who it is in a single URI SAN: `urn:pixfake:customer:<uuid>` (a customer of the wallet) or `urn:pixfake:operator:<name>` (staff and tools, with `<name>` 2 to 31 characters of `a-z`, digits and `-`). It carries `OU=ISPB-<the wallet's ISPB>` and no SISBACEN code, and no other purpose carries a URI SAN. One purpose per certificate; a `CERTPIC` must not verify as a `CERTPIA` and the reverse (the tool's tests check it).
The `CERTQRC` host is in the SAN and the CN, with no wildcard; in homologation the host ends in `-h` (Vol. II 4, 5.1). The JWS
certificate and its whole chain go in `x5c` (Vol. II 4).

## The simulated Bacen's certificates

| Type | Subject | Key usage | Extended key usage | Source |
|---|---|---|---|---|
| Channel (`bc-channel`) | `OU=ISPB-00038166`, `CN=<host> ...`, host in the SAN | digital signature, key encipherment | server authentication | Vol. II 5.4 (the Bacen uses an SSL certificate for its channel) |
| Signing (`bc-sign`) | `OU=ISPB-00038166` | digital signature | none | Vol. II 5.4 (the Bacen signs with SPB certificates) |

`00038166` is the Bacen's ISPB in the examples of the catalog. A participant must accept **more than one** active Bacen
certificate and check: the chain, the host in the CN, not expired (Vol. II 5.4). Changes are announced at least 7 days
ahead (configurable and short in tests) and may roll out gradually.

## Getting a certificate: the STA

| Rule | Source |
|---|---|
| The participant makes the key and a PKCS#10 CSR; the authority issues; the participant sends the certificate through the STA | Vol. I 4.4 |
| Upload: PEM, **no chain**, **no private key**, file code `CPIC`, `CPIA` or `CQRC` | Vol. II 5.2 |
| Answers: "Arquivo aceito", "Certificado digital aceito e ativado", or a rejection with the reason | Vol. II 5.2 |
| The Bacen keeps CA, serial, institution, validity, status and public key; a duplicate public key is refused | Vol. I 4.4.8, 4.4.9 |
| Accepted (habilitated), then activated, up to **7 days** later (the simulation: `0` by default); several active at once per participant, even for one purpose, for rotation | Vol. I 4.4.10; Vol. II 5.3 |
| Automatic deactivation **24 hours before expiry**; revoked certificates deactivated from the CAs' CRLs | Vol. II 5.5; Vol. I 4.5.11, 4.5.12 |
| Manual deactivation by a participant is a **proposal** that an operator with the "Confirmação" role approves or rejects, with an optional justification up to 1000 characters and an audit log; a proponent cannot confirm their own | SPB-Web 4.3.2 |
| Active certificates are published; the QR code site ones at `/api/v1/download/pub/cert/certqrc.zip` (`-h` for homologation), downloaded at most once per 24 h with a cache and a "modified?" check | Vol. I 4.5.6; Vol. II 5.2 |
| Participants register the source IPs allowed to reach the ICOM/SPI; other origins are refused | Vol. II 2.1 |

## Channel (mTLS)

HTTP/1.1 over TLS 1.2 or later, mutual authentication mandatory, at least `ECDHE-RSA-AES-128-GCM-SHA256` (Vol. II 2;
Interfaces 1.1). The caller's ISPB is read from the certificate's `OU=ISPB-...`.

## Message signature (XMLDSig)

| | SPI | DICT |
|---|---|---|
| References | three: `KeyInfo` (by `Id`), the BAH `AppHdr` (enveloped-signature transform) and the `Document` (empty `URI`) | two: `KeyInfo` and the XML root (empty `URI`, enveloped-signature) |
| What is signed | what a participant sends; the SPI signs what it delivers | requests that include or alter data, **not queries** (DICT OpenAPI, "Assinatura digital"); **every response is signed** |
| Canonicalization | Exclusive XML Canonicalization, without comments | same |
| Digest, signature | SHA-256, RSA-SHA256 (PKCS#1 v1.5) | same |
| `KeyInfo` | names the signer by `X509IssuerName` and `X509SerialNumber` | same |

Sources: Vol. II 3, tables 2, 3 and 4; Interfaces 3.2. Verification, in this order: the digests first, then the signature
with the public key of the certificate found by issuer and serial in the participant's base of the Bacen's certificates
(Vol. II 3.3).

### How the simulation builds the signature (ours)

The Vol. II tables are summarized above; where they leave the XML open, the simulation chose (package `internal/xmldsig`
in `mock/spi`, `mock/dict` and the wallet, a copy in each):

- `Signature` uses the prefix `ds` for `http://www.w3.org/2000/09/xmldsig#`. SPI: inside `Envelope/AppHdr/Sgntr`. DICT: the last child of the root.
- `SignedInfo` has `CanonicalizationMethod` `http://www.w3.org/2001/10/xml-exc-c14n#`, `SignatureMethod`
  `http://www.w3.org/2001/04/xmldsig-more#rsa-sha256`, and the references; each `DigestMethod` is `http://www.w3.org/2001/04/xmlenc#sha256`.
- The `KeyInfo` reference is `URI="#KeyInfo"` and the element carries `Id="KeyInfo"`; it is the only element with that Id.
- The `AppHdr` and `Document` references have `URI=""` and pick their element with an XPath transform of the exact form
  `//*[local-name()='AppHdr']` (or `Document`): the verifier accepts only that form and requires exactly one such element,
  a child of the root, so a second copy of a signed part (signature wrapping) is refused. The `AppHdr` reference also
  has the enveloped-signature transform. DICT's second reference is the root, `URI=""`, enveloped-signature.
- Transforms come in the order XPath, enveloped-signature, exclusive c14n. The verifier compares every reference with the
  layout it expects, so an unknown algorithm is `ErrAlgorithm` and any other difference is `ErrLayout`.
- `X509IssuerName` is the issuer in the Go RFC 2253 form (`pkix.Name.String()`), `X509SerialNumber` is decimal.
- Verification order: layout, then every digest, then the signature (Vol. II 3.3).
- What is outside the references (white space between `AppHdr` and `Document`, for one) is not protected, as in XMLDSig.
- Not supported by the canonicalizer: a DOCTYPE or entity declaration, and entities other than the five predefined ones and
  numeric references.

## What a failed signature answers

| Where | Answer | Source |
|---|---|---|
| SPI (ICOM) | The ingress does **not** validate syntax or signature; it accepts the message and the SPI answers later with an `admi.002` that cites the `PI-ResourceId` of the failed message in `RltdRef/Ref` (Interfaces 2.2.1, 2.2.1.3) | Interfaces 1.12 |
| SPI `admi.002` reason | The catalog fixes no code: `RjctgPtyRsn` is free text up to 35 characters (`Max35Text`, `admi.002.spi.1.5.xsd`), with `RsnDesc` up to 350. **Ours:** `RjctgPtyRsn` = `Assinatura inválida` and `RsnDesc` names the failed check (digest, signature, signer, algorithm) | Ours, within the XSD |
| DICT | The `openapi.json` (v2.13.0) models `Signature` as an element of every message and a `Problem` with `type`, `title`, `status`, `detail`, `violations`; it names no code for a bad signature, and the documented statuses are 200, 201, 400, 403, 404, 409, 429 and 503. **Ours:** 400 with `type` `.../error/BadRequest` and a violation on property `Signature`; a missing signature on a request that needs one is the same answer | Ours, within the OpenAPI |

## What the simulation changes

- `O=ICP-Brasil` becomes `O=SIMULATED - NOT ICP-BRASIL`, and the chain is a simulated root and one intermediate (R1).
- No online revocation check, as in the real RSFN; the CRL is read by the STA mock (R9).
- The QR code site and JWS certificates, which the Bacen asks from a CA known to browsers (extended validation), are issued by the same simulated chain.
- The wallet's own servers (phase 8): the gRPC API and the API Pix require a client certificate of purpose `cli` (CERTCLI), whose URI SAN names the customer (`urn:pixfake:customer:<uuid>`) or the operator (`urn:pixfake:operator:<name>`). The real Pix API authenticates its clients with OAuth 2.0 over mTLS; here the certificate is the identity and the OAuth scopes are a later stage.
- Time is injected into every service (`now`), never controlled from outside.
