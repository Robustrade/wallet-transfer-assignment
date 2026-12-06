# make run       create the database if missing, apply new migrations and seeds, start the server
# make migrate   create the database if missing and apply new db/migrations/*.sql
# make seed      apply new db/seed/*.sql (runs migrate first)
# make db-reset  drop the database and build it again from migrations and seeds
# make db-drop   drop the database
# make test      run the tests (they build their own schemas in wallet_test)
# make test-report  run the tests with -race and rewrite TEST_REPORT.md with the results
#
# Each migration and seed file runs once: its name is recorded in schema_migrations,
# so restarting the server keeps the data and only applies files added since.
# Add a change as a new file (0002_....sql); never edit a file that has been applied.

-include .env # KEY=value settings shared with the app; see .env.example

PG_URL       ?= postgres://localhost:5432
DB_NAME      ?= wallet_db
DATABASE_URL ?= $(PG_URL)/$(DB_NAME)?sslmode=disable
ADMIN_URL    ?= $(PG_URL)/postgres?sslmode=disable
TEST_DB_NAME ?= wallet_test

PSQL = PGOPTIONS='--client-min-messages=warning' psql -X -q -v ON_ERROR_STOP=1

.PHONY: run migrate seed db-create db-drop db-reset test test-report

run: seed
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/wallet-transfer-app

db-create:
	@$(call create_db,$(DB_NAME))

db-drop:
	$(PSQL) "$(ADMIN_URL)" -c 'DROP DATABASE IF EXISTS "$(DB_NAME)" WITH (FORCE)'

db-reset: db-drop
	@$(MAKE) --no-print-directory seed

migrate: db-create
	@$(PSQL) "$(DATABASE_URL)" -c 'CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())'
	@$(call apply,db/migrations)

seed: migrate
	@$(call apply,db/seed)

test:
	@$(call create_db,$(TEST_DB_NAME))
	go test -count=1 ./... # -count=1: the cache does not notice changes to db/migrations

# The report is written even when tests fail; the target then fails too.
test-report:
	@$(call create_db,$(TEST_DB_NAME))
	go run ./cmd/test-report

# create_db creates database $(1) unless it already exists.
define create_db
	if [ -z "$$($(PSQL) "$(ADMIN_URL)" -tAc "SELECT 1 FROM pg_database WHERE datname = '$(1)'")" ]; then \
		echo "creating database $(1)"; \
		$(PSQL) "$(ADMIN_URL)" -c 'CREATE DATABASE "$(1)"'; \
	fi
endef

# apply runs each $(1)/*.sql not yet in schema_migrations, in file-name order. A file
# and its schema_migrations row commit in one transaction: a failed file leaves no trace.
define apply
	for f in $(1)/*.sql; do \
		[ -e "$$f" ] || continue; \
		v="$(notdir $(1))/$$(basename $$f)"; \
		if [ -z "$$($(PSQL) "$(DATABASE_URL)" -tAc "SELECT 1 FROM schema_migrations WHERE version = '$$v'")" ]; then \
			echo "applying $$v"; \
			$(PSQL) "$(DATABASE_URL)" -1 -f "$$f" -c "INSERT INTO schema_migrations (version) VALUES ('$$v')" || exit 1; \
		fi; \
	done
endef
