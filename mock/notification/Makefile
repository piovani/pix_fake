DATABASE_URL ?= postgres://notification:notification@localhost:5436/notification?sslmode=disable

.PHONY: run test test-integration lint db-up db-down

run: db-up
	NOTIFICATION_DATABASE_URL=$(DATABASE_URL) go run ./cmd/notification

test:
	go test -race ./...

test-integration: db-up
	NOTIFICATION_TEST_DATABASE_URL=$(DATABASE_URL) go test -race -count=1 ./...

lint:
	gofmt -l . && go vet ./...

db-up:
	docker compose up -d --wait postgres

db-down:
	docker compose down
