# 00 — Research: how wallet-to-wallet transfers are done in practice

Status: **Draft for discussion**. The decisions marked *Proposed* are not final until the Q&A in §7 is settled.

This is the first step of a research → plan → implement flow. It records what established payment and ledger systems do, the options open to us for each concern, and the assumptions we have to make because the assignment leaves them out.

---

## 1. Problem in one paragraph

`POST /transfers` moves an integer amount from one wallet to another. The move must happen at most once per `idempotencyKey`. It must be atomic, and two ledger entries (a debit and a credit) must record it. It has to stay correct when many requests hit the same wallet at once, when a client retries, and when a response is lost after the commit. The reviewers' rubric asks three things in particular: *"Is there any read-then-write race?"*, *"What happens if the first request commits and the response is lost?"* and *"Does the code rely on application logic where the database should enforce correctness?"*

---

## 2. What other systems do

| System | Relevant idea | What we take from it |
|---|---|---|
| **Stripe** (Brandur Leach's idempotency write-up) | The client sends an `Idempotency-Key`. The server stores the key together with the response. When a request has external side effects, it is split into *atomic phases* with *recovery points*, and a background process finishes requests that were left half done. | Store the key and the response durably, and replay the stored response. Atomic phases are needed only because Stripe calls third parties. **Our transfer is a purely local DB write, so it fits in one transaction and needs no recovery points.** |
| **IETF draft `Idempotency-Key` header** (httpapi WG, draft-07) | 400 when the key is missing. 422 when a key is reused with a *different* payload, detected by a request fingerprint. 409 when a request with the same key is still in flight. | Same status codes. Store a fingerprint of the request and reject a reused key whose payload differs. |
| **TigerBeetle** | Accounts plus immutable transfers. Each account stores `debits_posted` and `credits_posted` counters. The database itself enforces limits such as "debits must not exceed credits". Two-phase (pending → post or void) is available for reservations. | Balances that are stored and updated in the same atomic step as the entries, invariants enforced by the database, an immutable ledger. Two-phase is an option we note but don't need. |
| **Modern Treasury Ledgers** | Entries are immutable and changes are written as new records. Optimistic `lock_version` per account. Warns that version locking suffers on *hot accounts*. | Immutability enforced in the DB. Optimistic locking is a real alternative, but it degrades exactly in our test scenario (many writers on one wallet). |
| **Uber (payments platform, LedgerStore)** | "Zero sum by design": every credit has an equal debit. Records are append-only, and a correction is a new record, never an edit. | The ledger sum must be zero by construction, verified in tests and checkable at any time. Corrections are new entries, not updates. |
| **PostgreSQL docs and mailing list** | Lock rows in a consistent order (by id) to avoid deadlocks, and still retry on `40P01`. `SERIALIZABLE` needs the whole transaction retried on `40001`. | Lock both wallets in ascending id order, plus a small retry wrapper for `40001`/`40P01` as a safety net. |
| **Testcontainers for Go** | `postgres.Run(...)` starts a real Postgres in Docker for each test package, with pgx v5. | Concurrency is proven against real Postgres, not mocks. |

Sources are listed in §8.

---

## 3. Design options per concern

### 3.1 Balance: stored or derived from the ledger

| Option | Pros | Cons |
|---|---|---|
| **A. Stored `wallets.balance`, updated in the same transaction as the ledger insert** *(Proposed)* | O(1) reads. A `CHECK (balance >= 0)` lets the database itself prevent overdraft. The wallet row is a natural lock target. | Two copies of the truth. Mitigation: an integration test (and an optional SQL audit query) asserts `balance == Σcredits − Σdebits` for every wallet. |
| B. Derived only (`SUM` over the ledger) | One source of truth. | The overdraft check is a read-then-write over an aggregate, which needs `SERIALIZABLE` or a separate lock row anyway. Reads get slower as the ledger grows. |

### 3.2 Concurrency control

| Option | How | Verdict |
|---|---|---|
| **A. Pessimistic row locks in a fixed order** *(Proposed)* | In one transaction, `SELECT … FOR NO KEY UPDATE` both wallets **before any insert that references them** (see §4.1), **one statement per wallet, lowest id first**. This avoids the plan-order caveat with a single `ORDER BY` query. Then check the funds and update. | Predictable, needs no retry storm, and A→B / B→A traffic can't deadlock. It serialises writers on a hot wallet, which is acceptable at this scale. |
| B. Atomic conditional update | `UPDATE wallets SET balance = balance - $amt WHERE id=$from AND balance >= $amt`. Zero rows affected means insufficient funds. | No read-then-write at all. It still needs a fixed order across the two rows, so it's a refinement of A rather than a replacement. We can combine the two: lock in order, then use the guarded update as a second line of defence behind the CHECK. |
| C. Optimistic `version` column | Read the version, then `UPDATE … WHERE version = $v`, and retry on conflict. | Breaks down on hot wallets, which is exactly the "many goroutines on one wallet" test, because of the retry storm. |
| D. `SERIALIZABLE` isolation | Let Postgres SSI detect anomalies and retry on `40001`. | Correct, but correctness then rests on the retry loop, and failures surface under load. We keep a retry wrapper anyway, so this becomes a fallback rather than the main mechanism. |

Isolation level: **READ COMMITTED + explicit row locks** *(Proposed)*. This is the Postgres default and is enough once the locks are held.

### 3.3 Idempotency

| Option | How | Notes |
|---|---|---|
| **A. `idempotency_records` table, written in the same transaction as the transfer** *(Proposed)* | `INSERT … ON CONFLICT (key) DO NOTHING` as the first statement of the transaction. If the key is new, do the transfer and store the response (status code, body, request fingerprint), then commit. If the key exists, return the stored response, or 422 when the fingerprint differs. | A concurrent duplicate **blocks on the unique index** until the first transaction commits, then sees the conflict and replays the result. Exactly-once follows without an `IN_PROGRESS` state. If the response is lost after the commit, the retry gets the stored response. The process can restart safely because everything is in Postgres. |
| B. `transfers.idempotency_key UNIQUE` only | The key lives on the transfer row. | Simpler, but it can't store a *failed* outcome that never created a transfer, and it mixes HTTP replay concerns into the domain table. Kept as an extra safeguard: `transfers.idempotency_key` is also UNIQUE and has an FK. |
| C. Redis or an in-memory cache | Fast lookup. | Not durable and not atomic with the DB write, so it fails the rubric question about process restarts. Rejected. |

### 3.4 Transfer state machine (`PENDING → PROCESSED | FAILED`)

| Option | How | Trade-off |
|---|---|---|
| **A. One transaction** *(Proposed)* | Insert the transfer as `PENDING`, move the money, then `UPDATE … SET status='PROCESSED' WHERE id=$1 AND status='PENDING'`, all in one transaction. On a business failure (insufficient funds), set `FAILED` instead. | Simple and atomic. `PENDING` is never visible outside the transaction, but the transition is still enforced. Honest framing: the state machine exists, but in this flow its value is guarding against retries and duplicates rather than showing long-running work. |
| B. Two transactions (accept, then process) | Transaction 1 commits `PENDING` and returns 202. A worker (transaction 2) processes it. Crash recovery picks up stale `PENDING` rows. | Closer to real payment rails, where an external settlement step makes `PENDING` meaningful. It adds a worker, a recovery sweep and async API semantics. Too much for the 3–5 hour scope unless you want it. |

Transitions are guarded in two places: in the domain (`Transfer.MarkProcessed()` returns an error unless the status is `PENDING`) **and** in the DB (a trigger rejects any transition other than `PENDING→PROCESSED` or `PENDING→FAILED`, and the status `CHECK` constraint limits values to the three states).

### 3.5 How money enters the system

The ledger must sum to zero, so a wallet can't simply be given a balance from nowhere.

| Option | Notes |
|---|---|
| **A. A system "funding" wallet that may go negative** *(Proposed)* | Seeding is a normal transfer from `system_funding` to the user wallet. Every unit of money has a ledger trail, and the global sum stays zero. The exemption is encoded explicitly: `CHECK (balance >= 0 OR kind = 'SYSTEM')`. |
| B. Seed balances directly in the migration or test setup | Simpler, but the zero-sum invariant breaks unless we also seed "opening balance" ledger entries. |

### 3.6 Database guarantees (the user's first requirement)

The database, not only the Go code, enforces everything in this list:

- `wallets`: `PK id`, `balance BIGINT NOT NULL CHECK (balance >= 0 OR kind='SYSTEM')`, `currency CHAR(3)`.
- `transfers`: `PK id`, `FK from_wallet_id` and `FK to_wallet_id`, `CHECK (from_wallet_id <> to_wallet_id)`, `CHECK (amount > 0)`, `CHECK (status IN (...))`, `UNIQUE (idempotency_key)`.
- `ledger_entries`: `FK transfer_id`, `FK wallet_id`, `CHECK (direction IN ('DEBIT','CREDIT'))`, `CHECK (amount > 0)`, and `UNIQUE (transfer_id, direction)`, so there is at most one debit and one credit per transfer.
- A **deferred constraint trigger** checks at COMMIT that every `PROCESSED` transfer has exactly two entries, that they are equal and opposite, and that they post to the transfer's own wallets.
- **Immutability trigger:** `UPDATE` and `DELETE` on `ledger_entries` raise an error.
- `idempotency_records`: `PK key`, `request_hash NOT NULL`, `response_status`, `response_body JSONB`, `FK transfer_id NULL`.
- Indexes: `ledger_entries (wallet_id, created_at)` for history and balance audit, and `transfers (from_wallet_id, created_at)` and `(to_wallet_id, …)` for the optional history API.

### 3.7 Read path: latency, DB load and caching

**What other systems say.** Modern Treasury describes *balance caching*: keep the latest known balance outside the ledger for fast reads, with the ledger still the source of truth, and reconcile because caches drift. Payment write-ups draw one firm line: **a stale balance is acceptable for display and never acceptable for authorising a debit.** For read replicas, asynchronous replication breaks read-your-writes: the client gets a 201, reads from a replica and sees the old balance. The usual fixes are primary reads for critical paths, a sticky-primary window after a write, or LSN fencing.

**Why reads are cheap here.** Postgres MVCC means a plain `SELECT` takes no row lock. A transfer holding `FOR UPDATE` on a wallet does **not** block someone reading that wallet's balance, and readers never slow writers down on row locks. A balance read is a primary-key lookup on `wallets` because the balance is stored (3.1-A), not a `SUM` over the ledger. The stored balance is effectively a cache that is updated inside the same transaction, so it can't drift.

| Layer | v1 (this assignment) | When load demands it |
|---|---|---|
| Funds check (write path) | Always reads the **locked primary row**. Never a cache, never a replica. | Unchanged. This is a hard rule. |
| `GET /wallets/{id}` balance | Plain `SELECT` on the primary (PK lookup, sub-millisecond). The response includes `updatedAt`. | Add a Redis read-through cache, **invalidated after commit**, with a short TTL as a backstop. It is labelled non-authoritative and used for display only. |
| History / ledger listing | Keyset pagination on `(wallet_id, created_at, id)`. No `OFFSET`. | Serve from a read replica, accepting bounded lag. Route a session's reads to the primary for a short window after it writes. |
| Idempotency replay | PK lookup on `idempotency_records`. | Unchanged. It must be strongly consistent, so it stays on the primary. |
| Connections | `pgxpool` with a bounded pool size, and context timeouts on every query. | PgBouncer in transaction mode in front of Postgres. |
| Abusive polling | Out of scope. | Rate limiting at the gateway, ETag/`If-None-Match` keyed on the wallet version, or push via webhooks/SSE instead of polling. |

**Decision (Proposed): no cache in v1.** A cache brings the invalidation and drift problems above. At this scale an indexed PK read on the primary is faster than the network hop to Redis would save. It is listed as the first scaling step, together with the rule that it never feeds the funds check.

**The real bottleneck is writes, not reads.** With pessimistic locks, every transfer touching a hot wallet serialises on that row. Throughput on one wallet is roughly 1 / (lock hold time). We keep the transaction short (no network calls inside it, constant-time statements) and measure it in the load test. Known remedies, out of scope here: split a hot wallet into N sub-account rows, or batch postings, as TigerBeetle does.

**Observability to prove it:** p50/p99 latency per endpoint, lock-wait time (`pg_stat_activity` wait events, or timing around the `FOR UPDATE`), pool acquire wait and saturation, and the count of transfers by outcome.

---

## 4. Proposed flow (one transaction)

```
BEGIN (READ COMMITTED)
 1. INSERT idempotency_records(key, request_hash) ON CONFLICT DO NOTHING
      └─ 0 rows → SELECT stored record → hash differs? 422 : replay stored response. ROLLBACK/END.
 2. SELECT … FROM wallets WHERE id = min(from,to) FOR NO KEY UPDATE
    SELECT … FROM wallets WHERE id = max(from,to) FOR NO KEY UPDATE   ← fixed order, BEFORE any FK insert
 3. INSERT transfers (..., status='PENDING')                            ← FK check takes FOR KEY SHARE
 4. domain check: same currency, sufficient funds
      └─ fail → UPDATE transfers SET status='FAILED' WHERE status='PENDING'
 5. UPDATE wallets SET balance = balance - amt  (from)   ← CHECK (balance>=0) is the last line of defence
    UPDATE wallets SET balance = balance + amt  (to)
    INSERT ledger_entries (DEBIT from), (CREDIT to)
    UPDATE transfers SET status='PROCESSED' WHERE id=$1 AND status='PENDING'
 6. UPDATE idempotency_records SET response_status, response_body, transfer_id
COMMIT                                 ← deferred ledger-balance trigger fires here
```

### 4.1 Hidden foreign-key locks (found in review, reproduced on Postgres 17.12)

When a row is inserted into `transfers` or `ledger_entries`, the FK check silently takes **`FOR KEY SHARE`** on each referenced `wallets` row. `FOR KEY SHARE` conflicts with **`FOR UPDATE`**, but *not* with `FOR NO KEY UPDATE`. A plain `UPDATE wallets SET balance = …` takes `FOR NO KEY UPDATE`, because `balance` isn't in any unique key.

The earlier draft of this flow inserted the transfer *before* locking the wallets, and that order deadlocks:

```
X (A→C): INSERT transfer → KEY SHARE on A, C      Y (C→A): INSERT transfer → KEY SHARE on C, A
X: SELECT A FOR UPDATE → waits for Y's KEY SHARE  Y: SELECT A FOR UPDATE → waits for X's KEY SHARE
                                   → ERROR: deadlock detected
```

Experiment: two concurrent opposite transfers, one run per combination.

| Order | Wallet lock | Result |
|---|---|---|
| insert first | `FOR UPDATE` | **deadlock detected** |
| insert first | `FOR NO KEY UPDATE` | both commit |
| lock first | `FOR UPDATE` | both commit |
| lock first | `FOR NO KEY UPDATE` | both commit |

**Decision: both fixes, as defence in depth.**
1. **Lock wallets first**, in id order, before any insert that references them. No hidden lock is taken before the explicit, ordered ones.
2. **Use `FOR NO KEY UPDATE`, not `FOR UPDATE`.** We never change wallet keys, so the weaker lock is enough to serialise balance changes, and it doesn't block other transactions' FK checks.

Rules that follow from this:
- Never `UPDATE` key columns (`wallets.id`, `wallets.currency`) during normal operation. That would take `FOR UPDATE` and bring the conflict back.
- A hot wallet referenced by many concurrent inserts accumulates `KEY SHARE` lockers in a *MultiXact*. That's correct, but it has a cost at very high write volume. Monitor `pg_stat_slru` / MultiXact age if this ever runs at scale.
- Test C4/C5 (opposite and cyclic transfers) is the regression test. It must stay green, and it would have caught this bug.

The whole function runs inside a `withTx` helper that retries on `40001` and `40P01` with jitter and a small attempt cap. We don't expect either error, but the retry makes the code safe even if a lock order is ever wrong.

---

## 5. Proposed stack

- **Go 1.24** in `go.mod` to match CI (CI pins 1.24 even though Go 1.27 is installed locally). Stdlib `net/http` with 1.22+ method patterns, so no web framework.
- **pgx v5** (`pgxpool`), hand-written SQL in the repository layer, no ORM. Queries stay visible for review.
- **Migrations:** plain `.sql` files embedded with `embed` and applied by a small runner or `golang-migrate`.
- **Tests:** stdlib `testing` + `testcontainers-go/modules/postgres`, plus `-race`. Unit tests for the domain (state machine, validation) need no DB.
- **Local run:** `docker compose up` for Postgres and the app, and a `Makefile` (or PowerShell-friendly scripts) with `test`, `lint` and `run`.
- **golangci-lint v1.64.8** config to match CI.
- Layout: `cmd/server`, `internal/{domain,service,repository,handler,platform/db}`, `migrations/`, `docs/design/`.

---

## 6. Test plan (concurrency first)

> Superseded by **[01-test-strategy.md](01-test-strategy.md)**, which has the researched plan, the invariants, the negative controls, fault injection and edge cases for each function. The summary below is kept for context.

1. **Hot wallet drain:** wallet A has 1,000. 200 goroutines each transfer 10 from A to B. Exactly 100 succeed and 100 fail with insufficient funds, the final balance of A is 0, and it never goes negative.
2. **Conservation:** many goroutines do random transfers among N wallets. Afterwards, Σ balances is unchanged, Σcredits − Σdebits = 0 globally, and every wallet's `balance` equals its ledger sum.
3. **Deadlock freedom:** A→B and B→A in a tight loop from many goroutines. No `40P01`, and the test finishes within a timeout.
4. **Concurrent same idempotency key:** 50 goroutines send one key at once. One transfer and two ledger entries are created, and all 50 receive the identical response.
5. **Sequential replay:** a lost response is simulated by calling twice, and both calls return the same body.
6. **Key reuse with a different payload** returns 422 and changes nothing.
7. **Failure cases:** insufficient funds, the same wallet on both sides, a non-positive amount, an unknown wallet and a currency mismatch. Each returns the right status, and no ledger rows are written.
8. **The DB rejects bad writes directly:** raw SQL tries to update a ledger row, insert a negative balance, or commit a one-legged entry. Each is refused, which proves the constraints hold even if the app has a bug.
9. **State-machine unit tests:** legal and illegal transitions.

---

## 7. Assumptions and open questions

### 7.1 Assumptions I'm making unless you say otherwise

| # | Assumption | Why the assignment needs one |
|---|---|---|
| A1 | Amounts are **integer minor units** (`BIGINT`), so `100` means 100 cents. No floats. | The example uses `100` with no unit. |
| A2 | **Single currency per wallet.** Transfers between different currencies are rejected (no FX). | Currency isn't mentioned at all. |
| A3 | Wallets **already exist**. They are created by migration seed or test setup, and possibly by a minimal `POST /wallets`. | Only `/transfers` is required. |
| A4 | **No authentication or authorisation.** The idempotency key is global, not per client. | Not mentioned. In production the key would be scoped per client or merchant. |
| A5 | Idempotency keys are **kept forever** (no TTL). Stripe uses about 24 hours. | Not specified. A TTL sweeper is noted as future work. |
| A6 | **Synchronous API.** The response is the final state (`PROCESSED` or `FAILED`). | The state list includes PENDING, but no async contract is described. |
| A7 | **Insufficient funds is a business outcome.** It is persisted as a `FAILED` transfer, and a replay returns the same failure. Malformed requests (400) are **not** stored, so the key can be reused after the client fixes them. | Retry semantics for failures aren't defined. |
| A8 | One Postgres primary, one region, no sharding. The service may run as several stateless replicas. | Scale isn't specified. |
| A9 | No fees, limits, holds, reversals or refunds. A reversal would be a new compensating transfer. | Out of scope. |
| A10 | Wallet IDs are strings like `wallet_1`, as in the example. Internally they could be `TEXT` PKs or UUIDs. | The example uses readable IDs. |

### 7.2 Things this assignment deliberately does not cover

These are left out of the design: external payment rails and settlement, KYC and AML, multi-currency/FX, overdrafts and credit lines, sharding or partitioning of hot accounts (TigerBeetle- or Uber-scale), event streaming or an outbox to downstream systems, and reconciliation against a bank.

### 7.3 Decisions so far

| Q | Decision |
|---|---|
| Q1 State machine | **One synchronous transaction** (3.4-A). |
| Q2 Money entry | **System funding wallet** (3.5-A). A single `kind='SYSTEM'` wallet is the only wallet allowed to go negative, and every deposit is an ordinary transfer from it. |
| Q3 Key transport | **Body `idempotencyKey`, plus an optional `Idempotency-Key` header.** Both present and different → 400. |
| Q4 Test DB | **testcontainers-go.** DB tests skip cleanly when Docker is unavailable. |

### 7.4 Questions for you

Q1–Q4 are asked interactively. The rest default to the assumptions above.

1. **State machine:** one synchronous transaction (3.4-A), or a real async `PENDING` with a worker (3.4-B)?
2. **Money entry:** a system funding wallet (3.5-A), or directly seeded balances?
3. **Idempotency key transport:** the request body only (as in the assignment example), or also the `Idempotency-Key` header (IETF style)?
4. **Test DB:** testcontainers-go (self-contained `go test`), or `docker compose` plus an env var DSN? The CI runner (`actions_runner_dev_new`) may not have Docker.
5. Should failed (insufficient-funds) outcomes replay, or should a later retry with the same key be allowed to succeed once funds arrive? (Default: replay, A7.)
6. Optional APIs: `GET /wallets/{id}` (balance) and `GET /wallets/{id}/transfers` (history)? (Default: balance only.)
7. Commit message style: Conventional Commits with a layer scope, e.g. `feat(domain): …`, `feat(db): …`, `feat(repository): …`, `test(integration): …`, `docs(design): …`?

---

## 8. Sources

- Brandur Leach, *Implementing Stripe-like Idempotency Keys in Postgres* — https://brandur.org/idempotency-keys
- Brandur Leach, *Using Atomic Transactions to Power an Idempotent API* — https://brandur.org/http-transactions
- Stripe, *Designing robust and predictable APIs with idempotency* — https://stripe.com/blog/idempotency
- IETF, *The Idempotency-Key HTTP Header Field* (draft-07) — https://datatracker.ietf.org/doc/html/draft-ietf-httpapi-idempotency-key-header
- TigerBeetle, *Two-Phase Transfers* — https://docs.tigerbeetle.com/coding/two-phase-transfers/ and *Transfer reference* — https://docs.tigerbeetle.com/reference/transfer
- Jepsen, *TigerBeetle 0.16.11* — https://jepsen.io/analyses/tigerbeetle-0.16.11
- Modern Treasury, *Designing Ledgers with Optimistic Locking* — https://moderntreasury.com/journal/designing-ledgers-with-optimistic-locking
- Modern Treasury, *Enforcing Immutability in your Double-Entry Ledger* — https://www.moderntreasury.com/journal/enforcing-immutability-in-your-double-entry-ledger
- Modern Treasury docs, *Design a Ledger for Concurrency* — https://docs.moderntreasury.com/ledgers/docs/handle-concurrency
- Uber Engineering, *Uber's Payments Platform* — https://www.uber.com/blog/ubers-payments-platform
- Uber Engineering, *How LedgerStore Supports Trillions of Indexes* — https://www.uber.com/blog/how-ledgerstore-supports-trillions-of-indexes
- PostgreSQL docs, *Serialization Failure Handling* — https://www.postgresql.org/docs/current/mvcc-serialization-failure-handling.html
- pgsql-general, Tom Lane on lock ordering with `SELECT … FOR UPDATE` — https://postgresql.org/message-id/16757.1349921393%40sss.pgh.pa.us
- Testcontainers for Go, *Postgres module* — https://golang.testcontainers.org/modules/postgres
- Modern Treasury, *What is balance caching* — https://www.moderntreasury.com/learn/what-is-balance-caching
- *Caching in payment systems: serving reads without a stale balance* — https://levelup.gitconnected.com/caching-in-payment-systems-how-redis-serves-millions-of-reads-without-a-stale-balance-aec70ef2cd26
- *PostgreSQL read-your-writes with WAL/LSN replica routing* — https://dzone.com/articles/postgresql-read-your-write-wal-replica-routing
- Google Cloud SQL, *Replication lag* — https://docs.cloud.google.com/sql/docs/postgres/replication/replication-lag
- PostgreSQL docs, *Explicit locking* (row locks don't block readers) — https://www.postgresql.org/docs/current/explicit-locking.html
