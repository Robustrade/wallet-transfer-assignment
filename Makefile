.PHONY: run fmt-check vet test integration check migrate seed

run:
	go run ./cmd/server

fmt-check:
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }

vet:
	go vet ./...

test:
	go test -race -cover ./...

integration:
	@test -n "$$TEST_DATABASE_URL" || { echo 'Set TEST_DATABASE_URL to a disposable PostgreSQL database'; exit 1; }
	mkdir -p coverage
	go test -tags=integration -race -count=1 -coverpkg=./... -coverprofile=coverage/integration.out ./...

check: fmt-check vet test integration

migrate:
	@test -n "$$DATABASE_URL" || { echo 'Set DATABASE_URL'; exit 1; }
	psql "$$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f migrations/001_init.sql

seed:
	@test -n "$$DATABASE_URL" || { echo 'Set DATABASE_URL'; exit 1; }
	psql "$$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f migrations/seed.sql
