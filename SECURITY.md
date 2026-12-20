# Security Policy

pix_fake is a local sandbox for Pix development: mocks of Bacen's DICT and SPI, and a reference wallet, meant to run
on a developer's own machine or CI, not as a production service. Even so, real issues worth fixing include anything
that would let the mocks or the wallet be tricked into skipping a check they claim to perform (auth bypass, SQL
injection, path traversal, BOLA/IDOR, signature or mTLS validation that doesn't actually validate).

## Reporting a Vulnerability

Please do not open a public issue for a security report. Instead, email **apiovani25@gmail.com** with a description
of the issue, steps to reproduce, and its impact. You should get a response within a few days.

## Supported Versions

This is a sandbox, not a service with long-term support branches: only the latest release is supported. Please
upgrade to the latest tag before reporting.
