# Contributing

Thanks for considering a contribution to pix_fake.

## Getting set up

Needs Go 1.27+ and Docker. `make demo` brings up the mocks, the wallet and the simulator in one command — see the
[README](README.md#running).

## Running the tests

```sh
make test              # unit and HTTP tests of the mocks and the wallet (no database needed)
make test-integration  # the same, plus the tests that need PostgreSQL (needs Docker)
make e2e               # closing tests of the mocks and the wallet together (needs Docker; stop make up first)
make lint              # gofmt + go vet
make staticcheck       # honnef.co/go/tools/staticcheck
make vuln              # govulncheck
make tidy              # fails if a go.mod/go.sum is not what `go mod tidy` makes
```

CI (`.github/workflows/ci.yml`) runs all of these on every pull request; run the ones that touch your change locally
before pushing.

## Making a change

1. Fork the repository and create a branch from `main`.
2. Keep the change focused; split unrelated changes into separate pull requests.
3. Add or update tests for the behavior you change.
4. Run `make lint` and the relevant test targets above.
5. Open a pull request describing what changed and why.

## Commit messages

Short, in English, in the imperative: `fix interest calculation`, not `Fixed a bug with interest calculation`.

## Where things live

See [Layout](README.md#layout) in the README for the module boundaries, and
[docs/architecture.md](docs/architecture.md) for how the pieces fit together.

## Adding a new error preset to the SPI mock

The SPI's test accounts (`AC07`, `AC06`, `BE01`, `FRAD`, timeouts, ...) drive most of the simulator's scenarios — see
[mock/spi/README.md](mock/spi/README.md#seed-data). A new preset usually means a seed account plus the test that
exercises it; that is a good, self-contained first contribution.

## Reporting a bug or requesting a feature

Use the issue templates — they ask for the information that makes an issue actionable (steps to reproduce, expected
vs. actual behavior, or the use case for a feature).
