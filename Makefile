.PHONY: run fmt-check vet test integration check migrate harden runtime-setup seed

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
	@for file in migrations/[0-9]*.sql; do psql "$$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f "$$file" || exit 1; done

seed:
	@test -n "$$DATABASE_URL" || { echo 'Set DATABASE_URL'; exit 1; }
	psql "$$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f migrations/seed.sql

# For an existing database that already has migration 001 (one-time upgrade).
harden:
	@test -n "$$DATABASE_URL" || { echo 'Set DATABASE_URL to the migration owner URL'; exit 1; }
	psql "$$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f migrations/002_protect_truncation.sql

# One-time setup in a dedicated development database. Requires administrative privileges.
runtime-setup:
	@test -n "$$ADMIN_DATABASE_URL" || { echo 'Set ADMIN_DATABASE_URL'; exit 1; }
	psql "$$ADMIN_DATABASE_URL" -X -v ON_ERROR_STOP=1 -f scripts/development_roles.sql
	psql "$$ADMIN_DATABASE_URL" -X -v ON_ERROR_STOP=1 -v schema=public -v runtime_role=wallet_runtime -f scripts/runtime_grants.sql
