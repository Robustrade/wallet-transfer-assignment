# AI Assistance Disclosure

## 1. AI Tools Used

### OpenAI ChatGPT — Primary Technical Guidance

ChatGPT was used throughout the assignment for:

- Assignment requirement analysis and technical planning.
- Application architecture and database schema design.
- Double-entry ledger design and balance consistency.
- Transaction management and concurrency control.
- Idempotency and durable failure-handling strategies.
- Implementation guidance and engineering trade-off analysis.
- Test planning, code review, and troubleshooting.
- Documentation and submission preparation.

### GitHub Copilot — Implementation Assistance

GitHub Copilot Agent in VS Code was used for implementation assistance, including:

- Go application scaffolding and configuration.
- PostgreSQL schema and database migrations.
- Repository, service, and HTTP handler implementation.
- Unit and integration test development.
- Debugging and code refinement.
- CI configuration and documentation.

GitHub Copilot automated pull request review was also used to review the technical approach in PR #226. Its feedback was incorporated into the revised technical design.

## 2. Engineering Ownership

The author directed the development process, provided assignment context, selected the technical approach, controlled repository changes, and executed local verification.

AI assistance was used to support engineering decisions and implementation. The author remains responsible for the submitted solution, its correctness, and the ability to explain its architecture, implementation, and trade-offs.

## 3. Implementation Verification

The authenticated local verification completed successfully on November 29, 2026.

| Verification | Result |
|---|---|
| Local verification checks | 15/15 passed |
| Top-level PostgreSQL integration tests | 20/20 passed |
| Repeated concurrency tests | 10/10 passed |
| Overall statement coverage | 72.7% |
| Go build | Passed |
| Go formatting | Passed |
| Go vet | Passed |
| Module checksum verification | Passed |
| Migration application and repeatability | Passed |
| Live API transfer verification | Passed |
| Idempotency response replay | Passed |
| Double-entry ledger verification | Passed |
| Insufficient-funds handling | Passed |
| Durable failure replay | Passed |
| Transaction rollback and retry safety | Passed |
| Wallet-lock timeout, rollback, and retry | Passed |
| Parent context cancellation | Passed |
| Connection-pool acquisition timeout and capacity release | Passed |
| Oversized idempotency key and unsupported wallet-ID validation | Passed |

The live API verification passed for successful transfer, exact response replay, balanced ledger and conserved balances, insufficient-funds failure, and exact failure replay. The implementation was verified locally using Go 1.27.4 and PostgreSQL 17.

Remote GitHub Actions, Go 1.24 toolchain compatibility, golangci-lint, and Linux race-detector results remain unverified.

## 4. AI Assistance Records

The assignment permits providing all prompts when a complete conversation transcript is unavailable. The prompt-based disclosure route is being used; a ChatGPT transcript translation is deferred. The original ChatGPT prompts have not yet been supplied. When provided, preserve each original prompt and add any English translation alongside it rather than replacing the original wording.

| Record | Location | Status |
|---|---|---|
| ChatGPT prompts | Intended: `ai_disclosure/chatgpt-prompts.md` | Pending; source file is not present |
| GitHub Copilot prompts | `ai_disclosure/copilot-prompts.md` | Available, except for two missing attachment contents |
| GitHub Copilot review-remediation prompts | `ai_disclosure/copilot-remediation-prompt.md` | Remediation request, investigation follow-ups, and final verification report recorded; the last prompt is preserved only through the text received |
| Automated technical approach review | Pull Request #226 | Available |

The available Copilot prompts have been preserved from accessible local session history. Two earlier attachment payloads, identified as `Pasted text #1` in turns 3 and 4, could not be recovered.

The original ChatGPT prompt record has not yet been supplied. No ChatGPT prompts or translations have been fabricated or represented as complete.

## 5. Security and Privacy

Passwords, access tokens, private credentials, and sensitive local machine information must not be included in the submitted AI assistance records.

Sensitive values are redacted where applicable while preserving substantive technical context.

## 6. Disclosure Status

**AI assistance records remain incomplete pending the original ChatGPT prompts and reconciliation of the two unavailable Copilot attachment contents.**

This document accurately describes the AI tools used, their contributions, and the verified local testing results. It does not claim that unavailable records have been recovered or that unexecuted verification checks have passed.