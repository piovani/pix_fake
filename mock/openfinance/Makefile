DATABASE_URL ?= postgres://openfinance:openfinance@localhost:5437/openfinance?sslmode=disable

.PHONY: run test test-integration lint db-up db-down

run: db-up
	OPENFINANCE_DATABASE_URL=$(DATABASE_URL) go run ./cmd/openfinance

test:
	go test -race ./...

test-integration: db-up
	OPENFINANCE_TEST_DATABASE_URL=$(DATABASE_URL) go test -race -count=1 ./...

lint:
	gofmt -l . && go vet ./...

db-up:
	docker compose up -d --wait postgres

db-down:
	docker compose down
