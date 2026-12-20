# pki

A standalone program that makes the **simulated** certificates of phase 32: a root, an "AC Exemplo" intermediate and
participant certificates of each type of the Bacen's profile. Standard library only, no network, and nothing imports it.
Every authority and certificate says `SIMULATED - NOT ICP-BRASIL` in its subject. The rules are in
[`docs/security/pki-profile.md`](../docs/security/pki-profile.md).

```
make pki          # the root and the intermediate, in .pki/ (git-ignored), if they are not there
make pki-clean    # delete .pki/

cd pki
go run . init --dir ../.pki
go run . issue --dir ../.pki --name alfa-pia --type pia --ispb 99000001 --sisbacen 1234 --legal-name "Banco Alfa"
go run . csr   --dir ../.pki --name beta            # a new key and a request; the key stays in keys/
go run . sign  --dir ../.pki --name beta --type pic --ispb 99000002 --sisbacen 1 --legal-name "Banco Beta"
go run . revoke --dir ../.pki --serial <hex>
go run . crl    --dir ../.pki
go run . list   --dir ../.pki
```

Types (`--type`): `pic` (channel, mTLS client), `pia` (message signing), `qrc` (QR code site), `jws` (QR code payload
signer), `bc-channel` and `bc-sign` (the simulated Bacen's), and `cli` (the client certificate of a customer or an operator of the
wallet's own servers; it needs `--principal urn:pixfake:customer:<uuid>` or `urn:pixfake:operator:<name>`). `--env` is `t` (homologation, the default) or `p`.

What it refuses: a key that is not RSA 2048 with exponent 65537, a public key or a request that was already certified
(across purposes and environments), a wildcard host, a homologation site host that does not end in `-h` (and a production
one that does), and revoking what it did not issue. Private keys are written with mode 0600.
