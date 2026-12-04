# AI Usage

## 1. Tool used

Claude Code.

## 2. How I generally use it

I use Claude Code as a pair-programmer rather than a one-shot code generator: I give it the problem spec and constraints up front, let it propose a design (schema, layering, concurrency strategy), and then push back on specific decisions — asking it to justify tradeoffs, tighten edge cases, or add tests for scenarios I think of while reviewing (e.g., "what happens if the connection drops right after commit?"). For this assignment specifically, I worked through the documentation-first flow the assignment itself recommends: had it draft the design note (`DESIGN.md`) and schema first, reviewed and revised that before any code existed, then had it implement against that spec and write tests alongside the implementation rather than after. I treat the test suite as the real verification step, not the AI's explanation of its own code — so after implementation, I ran the full test suite and linter myself against a local PostgreSQL instance to confirm the claims in the code/comments actually hold, rather than trusting the explanation at face value. I then used a second, separate Claude Code session purely to independently re-review the finished implementation against the assignment's requirements line-by-line, rerun the tests, and help structure the PR description — deliberately keeping "build" and "verify" as separate sessions so the verification pass wasn't biased by whatever reasoning produced the original code.

## 3. Transcript

Two sessions are relevant:

- **Build session** (schema, implementation, tests, design doc): prompt attached as 
1. "Here's the assignment spec [paste ASSIGNMENT.md]. Before writing any code, draft a design note covering the API contract, failure modes, idempotency behavior, retry behavior, and consistency expectations."
2. "Design the PostgreSQL schema for wallets, transfers, and ledger entries. I want duplicate transfers and orphan ledger rows to be impossible at the database level, not just checked in application code."
3. "How should the idempotency key be stored — a separate table, or folded into the transfers table? Walk me through the tradeoff."
4. "What's the locking strategy for two transfers racing on the same wallet, and for A→B racing B→A? I want to rule out deadlocks, not just handle them."
5. "Add database triggers that enforce the state machine (PENDING → PROCESSED/FAILED) and refuse edits to finished transfers or ledger entries."
6. "Implement the layered structure — handler, service, repository, domain — keeping persistence out of the service layer and business logic out of the handler."
7. "Write the transfer function: claim the idempotency key, lock both wallets in a fixed order, decide the outcome, write the postings, commit."
8. "What happens if the database connection drops right after COMMIT but before the response is sent? Make sure a retry handles that correctly."
9. "Write tests for: processed-and-replayed transfers, a failed transfer replayed after funding, racing duplicate requests, racing debits on the same wallet, and opposite-direction transfers racing without deadlocking."
10. "Add a test where the backend is killed mid-transaction, and one where the commit acknowledgement is lost — confirm the client gets a retryable error and a retry settles correctly either way."
11. "Add a --check command that reconciles every wallet's balance against its ledger history in one consistent snapshot."
12. "Run the full test suite and the linter, and fix anything that doesn't pass."


- **Review/verification session** (requirement-by-requirement check, running tests + lint locally, drafting the PR description, verifying repo completeness): full prompt list below, since this is the session with an exact record.

Review session prompts, in order:

1. "Check whether the project in the current folder is complete against the assignment requirements."
2. "Don't modify or commit any files review and verify only."
3. "Fill in the AI usage section of the PR description."
4. "Also append this session's full prompt list to the AI usage note."
5. "Add this content to the AI_USAGE.md file."
6. "Verify that all required files and the repo setup are in place before committing."
7. "Recreate the AI_USAGE.md file, and also list the prompts separately."

What it verified, concretely: ran all 24 tests against local PostgreSQL (23 passed; the 1 failure traces to local Postgres being 14.18 against a test that needs 15+, not a defect), ran `ruff check` / `ruff format --check` clean, cross-checked every functional requirement in `ASSIGNMENT.md` against the actual code (not just against the design doc's claims), and confirmed the repo's git state, PR template, CI workflow expectations, and flagged a missing `requirements.txt` plus an untracked `__pycache__` hygiene issue before commit.

