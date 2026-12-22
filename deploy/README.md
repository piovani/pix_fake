# Running it as a service (phase 15)

## Kubernetes

`k8s/base` is the wallet: two API replicas with a disruption budget, one worker that is replaced when it dies, probes,
resource limits and a locked-down container. `k8s/local` adds what a local cluster needs: PostgreSQL, the DICT and SPI
mocks with PKI off, and development passwords. `./kind.sh` deploys it on [kind](https://kind.sigs.k8s.io) and sends
payments while killing pods; `./kind.sh down` deletes it. There is no Helm chart: kustomize comes with `kubectl`.

For a real cluster, an overlay of your own has to provide:

- the Secret `wallet` (`database-url`) from a secrets manager, never from a file in the repository;
- the PKI files as Secrets mounted at `/pki`, `PKI_MODE=on`, and mTLS on the wallet's own ports (phase 8);
- a highly available PostgreSQL (a managed service, or an operator such as CloudNativePG);
- an image without the demo seed: the entrypoint seeds demo accounts when the API starts.

The worker runs once: its operations are safe to repeat, but two side by side were not tested. While it is being
replaced, payments wait and are then processed.

## Disaster recovery

The database is the only state of the wallet. `./dr-drill.sh` backs it up with `pg_dump`, restores it into an empty
database, compares the rows of every table and runs `reports balance-check` on the copy.

A dump loses what happened after it. A real deployment needs continuous archiving of the WAL (point-in-time recovery),
which is not set up here. After any restore, payments made since the backup exist in the SPI and not in the wallet:
reconcile with the SPI's statements before reopening.

## Load and chaos

`make load` and [`docs/performance.md`](../docs/performance.md) give the baseline, `make e2e` includes failures of the
API, the SPI and the DICT, and `kind.sh` kills pods. **Throughput at Pix scale was not tested**: a laptop cannot show it.
