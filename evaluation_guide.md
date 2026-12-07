# Implementation and Review Guide

## Main review areas

1. **Idempotency:** `idempotency_records.idempotency_key` is unique. The request hash prevents reusing a key for a different payload. The stored response is returned on a valid retry.
2. **Atomicity:** the idempotency record, transfer, balance updates, ledger rows, final state, and response are committed in one transaction.
3. **Concurrency:** wallet rows are locked with `FOR UPDATE` in sorted ID order, preventing concurrent overspending and reducing deadlock risk.
4. **Ledger:** a successful transfer has one debit and one credit of equal amount. PostgreSQL deferred triggers validate this at commit.
5. **Money precision:** amounts are integer minor units (paise), not floating-point values.
6. **Tests:** run unit/integration tests against a dedicated PostgreSQL test database.

## Known scope limits to discuss honestly

- The API uses a single PostgreSQL database; it does not implement distributed messaging or cross-database transactions.
- A database commit can succeed even if the HTTP response is lost; the client must retry with the same idempotency key.
- Operational additions such as authentication, rate limiting, metrics, tracing, and wallet/transfer read APIs are outside the required core scope.
- Review and run the code locally before submission; do not claim tests passed until they have passed in your environment.
