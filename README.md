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

## How to Submit Assignment

1. **Fork this repository** to your own GitHub account.
2. Complete the assignment described in [`ASSIGNMENT.md`](./ASSIGNMENT.md).
3. **Raise a Pull Request** back to this repository (`main` branch) with your full solution.

Your PR branch should be named: `solution/<your-name>` (e.g., `solution/jane-doe`).

## My Solution (solution/vikas)

Go + SQLite implementation. See the PR description for schema, idempotency, and concurrency design details.

### How to Run

```bash
CGO_ENABLED=1 go run ./cmd/server
# optional: PORT=8080 DB_PATH=wallet.db go run ./cmd/server
# to also seed wallets via POST /wallets (off by default, see below):
ENABLE_WALLET_SEEDING=true CGO_ENABLED=1 go run ./cmd/server
```

Requires `gcc` (the SQLite driver uses cgo). The SQLite driver is vendored under `vendor/`; `go build`/`go test` pick it up automatically, no extra flags needed.

Endpoints:
- `POST /transfers` — `{"idempotencyKey", "fromWalletId", "toWalletId", "amount"}`
- `POST /wallets` — `{"id", "balance"}` — only mounted when `ENABLE_WALLET_SEEDING=true`. It's an unauthenticated minting operation, not part of the transfer API, so it's opt-in and meant for local testing/seeding only.
- `GET /wallets/{id}`
- `GET /health`

### How to Test

```bash
CGO_ENABLED=1 go test ./... -race -cover
```

18 tests across repository, service, and handler layers, including idempotency-retry, idempotency-conflict, insufficient-funds, missing-wallet, ledger-balance, a 30-goroutine concurrency test, and a same-key concurrent-retry test.
