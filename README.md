# Wallet Transfer Assignment Repository

This repository is a reusable coding assignment template for evaluating backend engineers on wallet transfers, idempotency, concurrency control, and double-entry ledger design.

## Included

- `ASSIGNMENT.md` - candidate-facing prompt
- `.github/pull_request_template.md` - required PR structure
- `.github/workflows/ci.yml` - lint, format, test placeholder workflow
- `.github/workflows/sonarqube.yml` - SonarQube pull request analysis
- `.github/copilot-instructions.md` - repository-level Copilot review guidance
- `evaluation_guide.md` - reviewer rubric
- `branch-protection-checklist.md` - GitHub setup checklist

## Intended use

1. Mark this repository as a GitHub template repository.
2. Create one private repository per candidate from the template.
3. Add the candidate as a collaborator.
4. Ask them to submit via a pull request into `main`.
5. Enable required checks, SonarQube, and Copilot review in GitHub.

## Notes

- Copilot automatic pull request review is configured in GitHub repository or organization settings, not purely through files in the repo.
- The `copilot-instructions.md` file included here provides repository-specific review guidance once Copilot review is enabled.
- The CI workflow is language-agnostic by default and expects you to set the `LINT_CMD`, `FORMAT_CHECK_CMD`, and `TEST_CMD` repository variables or replace the commands directly.

## Running locally

### With Docker (recommended)

```bash
docker compose up --build     # starts PostgreSQL 16 and the service on :8080
docker compose down -v        # stop and delete the database volume
```

- The service listens on `http://localhost:8080`. PostgreSQL listens on `localhost:5432` (user `wallet`, password `wallet`, database `wallet`).
- `migrations/001_init.sql` is applied only when the database volume is first created. After changing the schema, run `docker compose down -v` and start again.

### Without Docker

Requires Go 1.22+ and a running PostgreSQL.

```bash
psql "postgres://wallet:wallet@localhost:5432/wallet" -f migrations/001_init.sql
export DATABASE_URL="postgres://wallet:wallet@localhost:5432/wallet?sslmode=disable"
go run ./cmd/server           # set ADDR to change the listen address (default :8080)
```

### Seed wallets

There is no seed data. Create wallets before making transfers:

```bash
docker compose exec db psql -U wallet -d wallet -c \
  "INSERT INTO wallets (wallet_id, balance) VALUES ('w1', 1000), ('w2', 0);"
```

### Tests

```bash
go test ./...
```

## How to Submit Assignment

1. **Fork this repository** to your own GitHub account.
2. Complete the assignment described in [`ASSIGNMENT.md`](./ASSIGNMENT.md).
3. **Raise a Pull Request** back to this repository (`main` branch) with your full solution.

Your PR branch should be named: `solution/<your-name>` (e.g., `solution/jane-doe`).
