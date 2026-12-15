DATABASE_URL ?= postgres://sta:sta@localhost:5435/sta?sslmode=disable
PKI_DIR ?= ../../.pki

.PHONY: run seed test test-integration lint db-up db-down

run: db-up
	STA_DATABASE_URL=$(DATABASE_URL) PKI_ROOT=$(PKI_DIR)/root.pem PKI_INTERMEDIATE=$(PKI_DIR)/intermediate.pem go run ./cmd/sta

seed: db-up
	STA_DATABASE_URL=$(DATABASE_URL) go run ./cmd/seed

test:
	go test -race ./...

test-integration: db-up
	STA_TEST_DATABASE_URL=$(DATABASE_URL) go test -race -count=1 ./...

lint:
	gofmt -l . && go vet ./...

db-up:
	docker compose up -d --wait postgres

db-down:
	docker compose down
