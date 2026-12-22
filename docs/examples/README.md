# Examples

The flows of the [integration guide](../integration-guide.md) as runnable scripts against the wallet: `curl` for HTTP,
`grpcurl` for gRPC, one script per flow, plus a Postman collection of the wallet's API Pix.

```sh
PKI_MODE=off make up   # the mocks without mTLS, and the wallet's database
make examples          # starts the wallet, runs every script and the collection, stops it
```

With the wallet already running without mTLS, run one script at a time: `./docs/examples/01-pay-a-key.sh`. The scripts
need `curl`, `jq` and `grpcurl`; `run.sh` installs `grpcurl` for the run when it is missing, and uses `npx` for the
collection. With mTLS on, clients also need the certificates of the
[guide](../integration-guide.md#connecting-with-your-own-certificate).
