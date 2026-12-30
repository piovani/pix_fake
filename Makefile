MODULES := mock/dict mock/spi mock/sta mock/notification mock/openfinance e2e wallet simulator pki mcp
# The environment has mTLS and signatures unless PKI_MODE=off.
export PKI_MODE ?= on
SCHEME := $(if $(filter on,$(PKI_MODE)),https,http)
DICT_URL ?= $(SCHEME)://localhost:8080
SPI_URL  ?= $(SCHEME)://localhost:8081
STA_URL  ?= http://localhost:8082
DICT_ADMIN_URL ?= http://localhost:9080
SPI_ADMIN_URL  ?= http://localhost:9081
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.10.0

.PHONY: up-wallet load fuzz scenario examples pki pki-wallet pki-clean sim demo up test test-integration lint staticcheck vuln tidy proto-check e2e coverage setup down reset logs status check

demo: up ## one command for everything: the mocks and the wallet's database (make up), then the wallet + simulator on :8090 (make sim). Ctrl-C stops the wallet and the simulator; `make down` stops the rest
	$(MAKE) sim

load: ## latency of the wallet's hot paths with k6, against PKI_MODE=off make up (docs/performance.md)
	./load/run.sh

examples: ## run docs/examples against PKI_MODE=off make up (stop make sim first)
	./docs/examples/run.sh

scenario: ## run a scenario on the running make sim: make scenario NAME=night-limit (without NAME, lists them)
	@if [ -z "$(NAME)" ]; then curl -fsS localhost:8090/api/scenarios; else curl -fsS -X POST localhost:8090/api/scenarios/$(NAME); fi; echo

sim: ## the wallet's API and worker plus the simulator on :8090, against make up (see scripts/sim.sh)
	./scripts/sim.sh

pki: ## make the simulated root and intermediate in .pki/ if they are not there (keys are git-ignored; see docs/security/pki-profile.md)
	@test -f .pki/root.pem || (cd pki && go run . init --dir ../.pki)

pki-wallet: pki ## issue the certificates of the wallet's own servers: the server, the operator and one per seeded customer (phase 8)
	./scripts/pki-wallet.sh
pki-clean: ## delete .pki/ (every simulated certificate and key)
	rm -rf .pki

up: setup ## start everything: both mocks (make setup) and the wallet's own database
	$(MAKE) -C wallet up

test: ## unit and HTTP tests of both mocks and of the wallet (no database needed)
	@for m in mock/dict mock/spi mock/sta mock/notification mock/openfinance wallet pki simulator mcp; do echo "==> $$m"; (cd $$m && go test -race ./...) || exit 1; done

fuzz: ## every fuzz test, one at a time, for FUZZTIME each (default 20s), see scripts/fuzz.sh
	@./scripts/fuzz.sh

test-integration: ## all tests of both mocks and the wallet, including those on PostgreSQL (needs Docker; stop make setup first, the mocks share ports with it)
	@for m in mock/dict mock/spi mock/sta mock/notification mock/openfinance wallet; do echo "==> $$m"; (cd $$m && $(MAKE) test-integration) || exit 1; done

lint: ## gofmt and go vet on every module
	@for m in $(MODULES); do echo "==> $$m"; (cd $$m && test -z "$$(gofmt -l .)" || { gofmt -l .; echo "gofmt: the files above need formatting"; exit 1; }; go vet ./...) || exit 1; done

staticcheck: ## staticcheck on every module
	@for m in $(MODULES); do echo "==> $$m"; (cd $$m && go run $(STATICCHECK) ./...) || exit 1; done

vuln: ## govulncheck on every module: fails only on a vulnerability the code actually calls
	@for m in $(MODULES); do echo "==> $$m"; (cd $$m && go run $(GOVULNCHECK) ./...) || exit 1; done

tidy: ## fail if a go.mod or go.sum is not what go mod tidy makes
	@for m in $(MODULES); do echo "==> $$m"; (cd $$m && go mod tidy -diff) || exit 1; done

proto-check: ## fail if wallet/gen is not what the .proto files generate (needs protoc)
	$(MAKE) -C wallet proto-check

e2e: ## the closing test of the mocks and the wallet's end-to-end tests, on their own PostgreSQL (needs Docker; stop make setup first), see scripts/e2e.sh; PKI_MODE=off runs without mTLS and signatures
	./scripts/e2e.sh

coverage: ## coverage of the wallet: end to end and unit tests, each and merged; report in .coverage/ (needs what e2e needs), see scripts/coverage.sh
	./scripts/coverage.sh

setup: pki ## build and start PostgreSQL and the mocks, with the seed data loaded; PKI_MODE=off runs without mTLS and signatures (needs Docker)
	docker compose up -d --build --wait sta
	STA_URL=$(STA_URL) ./scripts/pki-seed.sh
	$(if $(filter on,$(PKI_MODE)),SPI_PUBLIC_URL=https://spi-h:8443) docker compose up -d --build --wait
	@echo
	@echo "DICT mock  $(DICT_URL)   admin $(DICT_ADMIN_URL)"
	@echo "SPI mock   $(SPI_URL)   admin $(SPI_ADMIN_URL)"
	@echo "STA mock   $(STA_URL)"
	@echo "Open Finance mock http://localhost:8084"
	@echo "PKI_MODE=$(PKI_MODE). Control API at /mock on each (make reset, make check); logs with make logs."

up-wallet: setup pki-wallet ## the mocks and the wallet, all in containers (stop make sim first)
	docker compose --profile wallet up -d --build --wait

down: ## stop the environment (the data stays in the Docker volumes)
	docker compose --profile wallet down

reset: ## put both mocks back to their seed data, through the control API
	curl -fsS -X POST $(DICT_ADMIN_URL)/mock/reset
	curl -fsS -X POST $(SPI_ADMIN_URL)/mock/reset
	curl -fsS -X POST $(STA_URL)/mock/reset
	STA_URL=$(STA_URL) ./scripts/pki-seed.sh
	@echo "the three mocks are back to their seed data"

logs: ## follow the logs of the mocks
	docker compose logs -f --tail=100 dict spi sta

status: ## show what is running
	docker compose ps

check: ## run the closing test against the environment started by make setup
	cd e2e && DICT_URL=$(DICT_URL) SPI_URL=$(SPI_URL) STA_URL=$(STA_URL) $(if $(filter on,$(PKI_MODE)),E2E_PKI_DIR=$(CURDIR)/.pki \
		DICT_ADMIN_URL=$(DICT_ADMIN_URL) SPI_ADMIN_URL=$(SPI_ADMIN_URL) E2E_DICT_SERVER_NAME=dict-h E2E_SPI_SERVER_NAME=spi-h) go test -count=1 -v ./...
