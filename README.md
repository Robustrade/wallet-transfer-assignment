# Wallet Transfer Service

A Go service for wallet-to-wallet transfers on PostgreSQL. It provides exactly-once semantics per idempotency key, a double-entry ledger that always sums to zero, and transfers that stay correct when many requests hit the same wallet at once.

- **Design:** [docs/design/](docs/design/). The research ([00](docs/design/00-research.md)), test strategy ([01](docs/design/01-test-strategy.md)) and design ([02](docs/design/02-design.md)) docs were written and agreed before the code. A visual summary is in [system-design.html](docs/design/system-design.html).
- **Assignment:** [ASSIGNMENT.md](ASSIGNMENT.md). The original template README is kept [at the end of this file](#about-this-assignment-repository).

## Quick start

You need Docker. Go 1.24+ is needed only to run the tests outside Docker.

```sh
docker compose up -d --build --wait   # Postgres 17 + API on http://localhost:8080
docker compose run --rm seed          # demo wallets; safe to re-run
```

The seed creates `wallet_1` (1000.00 USD), `wallet_2` (500.00 USD), `wallet_3` (0 USD) and `wallet_eur` (1000.00 EUR). Amounts are integers in minor units, so `25000` is 250.00.

```sh
curl -s -X POST localhost:8080/transfers -H 'Content-Type: application/json' \
  -d '{"idempotencyKey":"demo-1","fromWalletId":"wallet_1","toWalletId":"wallet_3","amount":25000}'
# send it again: same 201 body, plus "Idempotent-Replayed: true"

curl -s localhost:8080/wallets/wallet_1     # {"id":"wallet_1","currency":"USD","balance":75000,...}
curl -s localhost:8080/transfers/<id>       # read a transfer by id (after a lost response, re-POST with the same key instead)
docker compose down                         # add -v to drop the data
```

`make up`, `make seed` and `make down` do the same things.

## API

| Endpoint | Purpose |
|---|---|
| `POST /transfers` | Move `amount` from `fromWalletId` to `toWalletId`. The `idempotencyKey` goes in the body, in the `Idempotency-Key` header, or in both (they must then match). Optional: `currency` (an assertion), `metadata` (a flat string map, max 20 keys, 4 KB). |
| `GET /wallets/{id}` | Current balance. A plain read that never waits on a transfer's lock. |
| `GET /transfers/{id}` | A transfer and its final status. |
| `GET /healthz` | Database reachability. |

| Status | When | Stored for replay? |
|---|---|---|
| 201 | Transfer `PROCESSED` | Yes |
| 422 `insufficient_funds` | Stored as a `FAILED` transfer | Yes |
| 422 `currency_mismatch` | Wallets (or the asserted currency) differ | Yes |
| 422 `idempotency_key_reused` | The same key was sent with a different request | No. The original outcome stands. |
| 400 / 403 / 404 / 405 / 413 / 415 | Invalid input, SYSTEM wallet, unknown wallet, wrong method, body > 1 MB, not JSON | No. The key can be reused. |
| 503 + `Retry-After` | Lock timeout, database down, retries exhausted | No. The outcome is unconfirmed (a lost COMMIT acknowledgement can hide a committed transfer), so retry with the same key: you get the original result if it went through. |

Errors are RFC 9457 `application/problem+json` documents with a stable `code`. The full contract is in [02-design §3](docs/design/02-design.md).

## How it works

Every transfer runs in **one Postgres transaction**:

```
claim idempotency key ─► lock both wallets (lower id first, FOR NO KEY UPDATE)
  ─► insert PENDING transfer ─► domain rule (funds, currency)
  ─► update both balances + insert DEBIT and CREDIT legs ─► PROCESSED / FAILED
  ─► store the response under the key ─► COMMIT (deferred trigger checks the legs balance)
```

| Concern | Decision | Why |
|---|---|---|
| Double spend | Row locks in a fixed order, plus `CHECK (balance >= 0)` | Predictable on busy wallets, and the database refuses an overdraft even if the code is wrong. |
| Deadlocks | Lock wallets **before** inserting rows that reference them, with `FOR NO KEY UPDATE` | Foreign-key checks take a hidden `KEY SHARE` lock. Insert-first with `FOR UPDATE` deadlocks, which we reproduced and kept as a test. |
| Idempotency | Key claimed with `INSERT … ON CONFLICT DO NOTHING` in the same transaction | A concurrent duplicate waits on the primary key, then replays. No in-progress state, and the guarantee survives restarts. The database requires the stored outcome to be complete at commit, to belong to its own key, and never to change afterwards. |
| Same request? | SHA-256 of the *parsed* request, metadata included | Whitespace and key order don't matter, and changed metadata is detected. |
| Replay | Stored response bytes (`BYTEA`, not `JSONB`) | JSONB reorders keys. The tests caught this. |
| Ledger | Append-only legs, money enters only from a SYSTEM wallet | The ledger always sums to zero, and corrections are new entries. |
| Database guards | FKs, CHECKs, UNIQUEs, guard triggers, deferred checks that each transfer's legs balance and that every wallet balance equals its ledger | A bug in Go can't commit an unbalanced transfer or a balance the ledger doesn't back. A racing no-lock transfer is refused by Postgres (tested). |

Layers: `handler → service → domain ← repository`. The service drives Postgres through interfaces it defines itself (`internal/service/ports.go`), so business logic never imports the driver.

```
cmd/server, cmd/seed           entry points
internal/domain                rules: amounts, wallets, state machine, posting, validation, fingerprint
internal/service               the transaction workflow, idempotency, funding
internal/repository/postgres   SQL, locks, retrying transaction runner
internal/handler               HTTP: strict decoding, problems, middleware
internal/api                   JSON contract types
migrations                     goose SQL migrations (schema + triggers)
internal/testutil              testcontainers harness + SQL ledger invariants
```

## Tests

```sh
go test ./... -race -cover     # everything; Postgres tests start their own container (Docker needed)
go test ./... -short           # unit tests only, no Docker
make test-stress               # concurrency, deadlock and fault tests x5
go test ./internal/handler -run '^$' -fuzz FuzzDecodeTransferRequest -fuzztime 60s
```

Every database test runs against **real Postgres 17**: a fresh database per test, cloned from a migrated template. After each test, nine SQL invariants are checked: the ledger sums to zero, each balance equals its ledger entries, processed transfers have exactly two legs, failed transfers have none, nothing is left PENDING, and so on.

| Area | Examples |
|---|---|
| Concurrency | 200 debits racing one wallet (exactly 100 succeed); a Jepsen-style bank test (seed logged, `TEST_SEED=` reproduces); reads during writes |
| Deadlocks | Opposite and cyclic transfers with retries disabled; the hidden FK-lock matrix |
| Idempotency | 50 identical requests at once (one execution, 49 identical replays); 50 different amounts under one key (one winner) |
| Faults | Backend killed, context canceled and deadline hit mid-transaction, injected serialization failures, database down |
| Model-based | `rapid` generates random transfer sequences and compares every step against a reference model |
| Schema | 35 bad writes in raw SQL, each refused by the database |
| HTTP | Edge cases for every field, end-to-end replays, and a fuzzed decoder |

Several tests have a **negative control**, a deliberately broken variant that must fail. That proves the test can see the bug: a naive no-lock transfer must break the ledger, and the insert-first + `FOR UPDATE` order must deadlock.

### CI

`.github/workflows/ci.yml` reads three repository variables:

```
LINT_CMD=golangci-lint run ./...
FORMAT_CHECK_CMD=test -z "$(gofmt -l .)"
TEST_CMD=go test ./... -race -cover
```

Database tests need Docker on the runner. Without it they skip. Set `REQUIRE_DOCKER=1` to make them fail instead of silently passing. Dependencies are pinned to versions that build with Go 1.24, the CI toolchain.

## Configuration

| Variable | Default | |
|---|---|---|
| `DATABASE_URL` | (required) | |
| `HTTP_ADDR` | `:8080` | |
| `DB_MAX_CONNS` | `20` | pool size |
| `DB_LOCK_TIMEOUT` | `2s` | a request waiting on a busy wallet gets 503 instead of hanging |
| `DB_STATEMENT_TIMEOUT` | `3s` | |
| `REQUEST_TIMEOUT` | `5s` | deadline for the whole request |
| `SHUTDOWN_TIMEOUT` | `15s` | in-flight transfers finish on SIGTERM |
| `MIGRATE_ON_START` | `true` | |
| `LOG_LEVEL` | `info` | JSON logs; one access-log line per request, including a `replayed` flag |

## Assumptions and scope

- Amounts are integers in minor units, each wallet has one currency, and there is no FX.
- There is no authentication, so idempotency keys are global and kept forever. In production they would be scoped per client, with a TTL. Expiring keys would mean replacing the guard that forbids deleting idempotency records (migration 00008) with a retention rule, not ordinary deletes.
- The API is synchronous: `PENDING` exists only inside the transaction and is never visible afterwards.
- Out of scope: payment rails, fees, holds, refunds (a refund would be a compensating transfer), sharding busy wallets, an outbox, and caching. The reasons and the next steps are in [00-research §3.7](docs/design/00-research.md).

---

## About this assignment repository

*The original README of the assignment template, kept unchanged:*

This repository is a reusable coding assignment template for evaluating backend engineers on wallet transfers, idempotency, concurrency control, and double-entry ledger design.

### Included

- `ASSIGNMENT.md` - candidate-facing prompt
- `.github/pull_request_template.md` - required PR structure
- `.github/workflows/ci.yml` - lint, format, test placeholder workflow
- `.github/workflows/sonarqube.yml` - SonarQube pull request analysis
- `.github/copilot-instructions.md` - repository-level Copilot review guidance
- `evaluation_guide.md` - reviewer rubric
- `branch-protection-checklist.md` - GitHub setup checklist

### Intended use

1. Mark this repository as a GitHub template repository.
2. Create one private repository per candidate from the template.
3. Add the candidate as a collaborator.
4. Ask them to submit via a pull request into `main`.
5. Enable required checks, SonarQube, and Copilot review in GitHub.

### Notes

- Copilot automatic pull request review is configured in GitHub repository or organization settings, not purely through files in the repo.
- The `copilot-instructions.md` file included here provides repository-specific review guidance once Copilot review is enabled.
- The CI workflow is language-agnostic by default and expects you to set the `LINT_CMD`, `FORMAT_CHECK_CMD`, and `TEST_CMD` repository variables or replace the commands directly.

### How to Submit Assignment

1. **Fork this repository** to your own GitHub account.
2. Complete the assignment described in [`ASSIGNMENT.md`](./ASSIGNMENT.md).
3. **Raise a Pull Request** back to this repository (`main` branch) with your full solution.

Your PR branch should be named: `solution/<your-name>` (e.g., `solution/jane-doe`).
