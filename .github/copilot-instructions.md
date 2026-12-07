# Repository coding instructions

- Use idiomatic Go and run `gofmt` on all Go files.
- Keep HTTP handlers thin; business rules belong in `internal/service`.
- Keep SQL and database operations in `internal/repository`.
- Use parameterized SQL; never concatenate untrusted input into SQL.
- All money values are integer minor units (paise for INR), never float values.
- Every transfer must update both wallet balances, create exactly two balanced ledger entries,
  update its state, and persist its idempotency response in one PostgreSQL transaction.
- Lock wallet rows in deterministic wallet-ID order using `SELECT ... FOR UPDATE`.
- Add behavioral tests for every new business rule and failure mode.
- Never log credentials, database URLs, or sensitive wallet data.
