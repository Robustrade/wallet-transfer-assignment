# 01 — Test strategy

Status: **Draft for discussion**. This supersedes the short list in `00-research.md` §6.

This doc is the plan for *proving* the transfer service is correct, not only showing that it works on a good day. A test that passes is evidence only if it would have **failed** against the bug it targets, so many of the tests below have a deliberately broken counterpart (§4).

---

## 1. What the research says

| Source | Lesson | How we apply it |
|---|---|---|
| **Jepsen "bank" test** (used on Galera, TiDB, CockroachDB) | Run concurrent transfers between accounts and check that **the total balance never changes**. It catches read skew and lost money. It does *not* catch write skew. | Our core concurrency test is a bank test. Our critical invariant (`balance >= 0`) concerns a single row and is protected by `FOR UPDATE` + `CHECK`, so write skew across rows is not a risk for it. |
| **Hermitage** (Kleppmann), isolation-level test suite | Postgres **READ COMMITTED does not prevent lost updates** (P4). Only explicit locks or a stronger isolation level do. | We write a **negative control**: a naive read-then-write transfer without `FOR UPDATE` must *lose money* under the same test. That shows the test can catch the bug. |
| **TigerBeetle VOPR** (deterministic simulation) | Inject faults on purpose, make every random run reproducible from a seed, and check invariants after every step. | We don't build a simulator, but we borrow the ideas: seeded randomness that is logged on failure, killed connections mid-transaction, and invariant checks after every scenario. |
| **Practitioner write-ups** (Go and Postgres ledgers) | Mocks hide concurrency bugs. `-race` finds memory races, **not** logic races such as double spend. One green run proves nothing. | Concurrency tests run only against real Postgres (testcontainers). They run with `-race` and repeated with `-count`. |
| **pgx behaviour** (maintainer notes in pgx issues) | Cancelling the context usually **closes the connection**. pgx doesn't auto-rollback because of the context, so callers must `defer tx.Rollback()`. | Fault tests cancel contexts and terminate backends mid-transaction, then assert nothing partial was committed. |
| **rapid** (`pgregory.net/rapid`) | Property-based and *state-machine* testing with automatic shrinking. Better than `testing/quick`, which is feature-frozen and doesn't shrink. | A model-based test drives random operation sequences against an in-memory reference ledger and compares the results. |

---

## 2. Test pyramid for this service

| Layer | What it tests | DB? | Location |
|---|---|---|---|
| **L1 Domain unit** | State machine, validation, money arithmetic, overflow | No | `internal/domain/*_test.go` |
| **L2 DB constraint** | The schema itself rejects bad data, using raw SQL that bypasses the app | Real PG | `internal/repository/schema_test.go` |
| **L3 Repository** | SQL correctness: locking query, inserts, lookups | Real PG | `internal/repository/*_test.go` |
| **L4 Service integration** | The full transfer flow, idempotency, failure outcomes | Real PG | `internal/service/*_test.go` |
| **L5 Concurrency / stress** | Bank test, hot wallet, deadlocks, concurrent same key | Real PG | `internal/service/concurrency_test.go` |
| **L6 Fault injection** | Killed backend, cancelled context, lost response | Real PG | `internal/service/fault_test.go` |
| **L7 HTTP handler** | JSON contract, status codes, header/body key rules, fuzzed input | Real PG via `httptest` | `internal/handler/*_test.go` |
| **L8 Property / model-based** | Random operation sequences compared against a reference model | Real PG + in-memory | `internal/service/model_test.go` |

The `-short` flag runs only L1 and the fuzz seed corpus, with no Docker. DB tests call `testdb.New(t)`, which skips with a clear message when Docker isn't available.

---

## 3. Invariants, checked after every DB test

One helper, `assertLedgerInvariants(t, db)`, runs after **every** L3–L8 test:

1. **Zero sum:** `Σ CREDIT − Σ DEBIT = 0` across the whole ledger.
2. **Balance = ledger:** for every wallet, `balance == Σ credits − Σ debits` on its entries.
3. **Two legs:** every `PROCESSED` transfer has exactly one DEBIT (on `from`) and one CREDIT (on `to`), each of exactly `amount`.
4. **No legs on failure:** `FAILED` transfers have zero ledger entries.
5. **No negative balances**, except the SYSTEM wallet.
6. **Nothing stuck:** no `PENDING` transfers remain after a commit.
7. **Idempotency linkage:** every idempotency record that has a `transfer_id` points to exactly one transfer, and no two records point to the same transfer.
8. **Total money is constant:** Σ balances of all wallets including SYSTEM = 0, which follows from 1 and 2.

These are written as SQL so they check the database's real state, not the app's view of it.

---

## 4. Concurrency tests (L5) — the core of the evidence

### Mechanics that make the tests real
- **Start barrier:** every goroutine blocks on `<-start`. The test calls `close(start)` once, so all requests hit the database at the same moment instead of trickling in.
- **Pool size ≥ goroutine count** in tests. Otherwise the `pgxpool` queue serialises the requests and the test proves nothing.
- **Widening the race window:** a test-only hook (an option on the service, nil in production) runs `SELECT pg_sleep(0.01)` between "lock wallets" and "write balances". A real race then shows up on every run instead of one run in a thousand.
- **Negative control:** a deliberately broken transfer function with no `FOR UPDATE` (read the balance, check it in Go, write it back) is run through the same test. That test is **expected to fail**: it asserts the broken version loses or creates money. If it ever passes, our concurrency tests have gone blind.
- **Repetition:** `make test-stress` reruns the concurrency, deadlock and fault tests with `-count=5`; the CI command runs everything once with `-race`. Seeds come from `time.Now()`, are logged with `t.Logf`, and can be overridden with `TEST_SEED=` to reproduce a failure.
- **Timeout:** the deadlock tests (C4, C5) run under a one-minute `context.WithTimeout` with retries off, so a deadlock fails them with a clear message. The other concurrency tests use a background context and are bounded by `go test -timeout`; a hang there also fails the run, with goroutine dumps instead of a message. Tests that pause a transaction and wait on channels use `wait.For` (10 s bound) and release the paused transaction in `t.Cleanup`, so a failing assertion fails fast instead of leaving a connection checked out and hanging the pool's cleanup.

### Scenarios
| # | Scenario | Assertion |
|---|---|---|
| C1 | **Hot wallet drain:** A=1,000. 200 goroutines each send 10 from A to B. | Exactly 100 `PROCESSED` and 100 `FAILED(insufficient_funds)`. A=0, B=+1,000, all invariants hold. |
| C2 | **Exact boundary race:** A=100, 2 goroutines each send 100. | Exactly 1 succeeds, A=0, and A was never −100. |
| C3 | **Bank test:** 10 wallets, 50 goroutines × 40 random transfers (random pairs and amounts, some larger than the balance). | Total money unchanged, all invariants hold, and each wallet's final balance equals the model's replay of the `PROCESSED` transfers. |
| C4 | **Deadlock bait:** 50 goroutines A→B and 50 goroutines B→A, simultaneously and repeatedly. | No `40P01` deadlock errors, done before the timeout, invariants hold. |
| C5 | **Three-way cycle:** A→B, B→C, C→A concurrently. | Same as C4. The fixed lock order covers cycles, not only pairs. |
| C5b | **Hidden FK lock regression:** C4 with the race-widening hook placed *after* the transfer insert. Negative control: a variant that inserts before locking with `FOR UPDATE`. | The real flow never deadlocks. The negative control **must** hit `40P01`, which proves the FK `KEY SHARE` interaction is covered (`00-research.md` §4.1). |
| C6 | **Concurrent same key, same payload:** 50 goroutines, one key. | 1 transfer, 2 ledger rows, 50 identical response bodies, 50 identical status codes. |
| C7 | **Concurrent same key, different payloads:** 50 goroutines, one key, varying amounts. | Exactly one payload wins. Every other request gets the winner's replay (same payload) or 422 (different payload). Only one transfer exists. |
| C8 | **Same key where the first attempt fails:** a concurrent burst with one key when funds are insufficient. | One `FAILED` transfer. All requests get the same failure response. No ledger rows. |
| C9 | **Readers during writes:** 20 goroutines poll `GET /wallets/{id}` while C1 runs. | Reads never block for longer than the lock hold time, never see a negative balance and never see a value outside [0, 1,000]. |
| C10 | **Negative control:** the naive no-lock transfer under the C1 load, with the database balance guards (migration 00004) switched off. | **Fails**: money is lost or created, or the balance goes negative. This proves the invariant checks can detect the bug. |
| C10b | The same naive transfer with the balance guards on. | Postgres refuses the lost updates (SQLSTATE 23000) and every invariant holds: the database stops the bug even when the Go code is wrong. |

---

## 5. Fault injection and retries (L6)

| # | Fault | How | Assertion |
|---|---|---|---|
| F1 | **Response lost after commit** | Call the service, throw away the result, call again with the same key. | The second call returns the identical stored response. There is still 1 transfer. Implemented as `TestIdempotency_RetryAfterLostResponseReplaysTheOriginal`. |
| F2 | **Backend killed mid-transaction** | The hook captures `pg_backend_pid()`, and a side connection runs `pg_terminate_backend(pid)` after the locks are taken. | The call returns an error (mapped to 503). Nothing partial is stored: no transfer, no idempotency record, balances unchanged. A retry with the same key **succeeds exactly once**. |
| F3 | **Client context cancelled mid-transaction** | Cancel the context inside the hook. | Same as F2. The connection goes back to the pool or is discarded cleanly, so the pool doesn't leak (pool stats are checked). |
| F4 | **Deadline exceeded while waiting for a lock** | Hold a wallet lock from a side transaction, and give the request a 200 ms timeout. | The request errors. The side transaction then rolls back, and the state is consistent. |
| F5 | **Serialization or deadlock error surfaces** | A test hook forces a `40001` error once. | The `withTx` retry succeeds on the second attempt. Exactly one transfer is recorded. |
| F6 | **Retry limit exhausted** | Force `40001` on every attempt. | The call errors after N attempts. Nothing is committed. |
| F7 | **DB unavailable** | Point the pool at a dead port. | 503 with `Retry-After`. (A retry after recovery is not tested separately; it is the ordinary same-key path, covered by F1 and the idempotency tests.) |
| F8 | **COMMIT acknowledgement lost** | A TCP proxy (`internal/testutil/faultproxy`) forwards the COMMIT to Postgres and drops its reply. | The service returns 503 (outcome unconfirmed), yet the transfer did commit. A retry with the same key replays that transfer: 201, `Idempotent-Replayed`, money moved once. |

---

## 6. Edge cases, by function

### 6.1 `POST /transfers` — request validation (L7, plus fuzz)
| Input | Expected |
|---|---|
| `amount`: `0`, `-1` | 400 `invalid_amount` |
| `amount`: `100.5`, `"100"`, `1e2`, `null`, missing | 400. Integers only, decoded with `json.Decoder.UseNumber`. |
| `amount` > max int64, e.g. `9223372036854775808` | 400, never wrapping round to a negative number |
| `fromWalletId == toWalletId` | 400 `same_wallet` (also a DB `CHECK`) |
| Missing or empty `fromWalletId` / `toWalletId` | 400 |
| `idempotencyKey` missing in both body and header | 400 `missing_idempotency_key` |
| Key empty, whitespace only, > 255 chars, or containing control chars | 400 |
| Body key and `Idempotency-Key` header both present but different | 400 `idempotency_key_mismatch` |
| Body key and header both present and equal | Accepted |
| Unknown JSON fields | 400 (`DisallowUnknownFields`), which catches client typos like `ammount` |
| Malformed JSON, empty body, trailing garbage after the JSON object | 400 |
| Body > 1 MB | 413 (`http.MaxBytesReader`) |
| Wrong `Content-Type` | 415 |
| `GET /transfers` or `PUT /transfers` | 405 |
| Native Go fuzz target on the decoder | Never panics, never 5xx |

### 6.2 Transfer business rules (L4)
| Case | Expected |
|---|---|
| Amount == balance | Succeeds, balance becomes exactly 0 |
| Amount == balance + 1 | `FAILED insufficient_funds` (422), stored and replayable |
| Unknown `from` or `to` wallet | 404 `wallet_not_found`. Not stored as a transfer, because an FK can't reference a missing wallet. The decision on storing an idempotency record for this case is in Q-T1. |
| Currency mismatch | 422 `currency_mismatch`. The response is stored under the idempotency key for replay; no transfer row is written, because the transfer never existed for these wallets. |
| Credit would overflow int64 on `to` | Rejected (domain check, plus Postgres `bigint out of range` as a backstop). The transaction rolls back cleanly. |
| SYSTEM wallet as `from` | Allowed, because that's how funding works. Whether it's exposed via the public API is Q-T2. |
| SYSTEM wallet as `to` | Allowed (a withdrawal to the outside world), or rejected (Q-T2) |
| Minimal amount `1` | Succeeds |

### 6.3 Idempotency (L4, plus C6–C8)
| Case | Expected |
|---|---|
| Same key + same payload, sequential | The identical status and body are replayed. No new transfer. |
| Same key + different amount, from or to | 422 `idempotency_key_reused`. No change. |
| Same key after the first attempt got a **400** (validation) | Treated as new: 400 responses are not stored. |
| Same key after the first attempt got a **422** insufficient funds, now funded | Replays the 422 (assumption A7, open as Q5). |
| Same key after a **5xx** or crash (nothing committed) | Processed fresh and succeeds once. |
| Payload equivalent but formatted differently (field order, whitespace) | Treated as the **same** request, because the fingerprint is computed on canonical fields, not raw bytes. |
| Key case sensitivity (`ABC` vs `abc`) | Different keys, compared exactly as given. |
| Replay status code | The original code (201 or 422), plus an `Idempotent-Replayed: true` header so the client can tell. |

### 6.4 State machine (L1, plus DB trigger in L2)
| Transition | Expected |
|---|---|
| PENDING→PROCESSED, PENDING→FAILED | Allowed |
| PROCESSED→FAILED, FAILED→PROCESSED, PROCESSED→PENDING, X→X | Rejected by the domain **and** by the DB trigger (raw SQL `UPDATE`) |
| Status value `'DONE'` | Rejected by the `CHECK` |
| Guarded update `WHERE status='PENDING'` matching 0 rows | The service treats it as a conflict and never silently succeeds |

### 6.5 Database constraints, via raw SQL (L2)
Each of these must fail at the **database**, which proves the protection doesn't depend on the Go code:
- Inserting a ledger entry with a nonexistent `transfer_id` or `wallet_id` (FK).
- `UPDATE` or `DELETE` on `ledger_entries` (immutability trigger).
- A third entry for one transfer, or two DEBITs (`UNIQUE (transfer_id, direction)`).
- Committing a `PROCESSED` transfer with one leg, unequal legs, or legs on the wrong wallets (deferred constraint trigger, which fires at `COMMIT`).
- A user wallet balance of `-1` (`CHECK`). A SYSTEM wallet at `-1` succeeds.
- `amount <= 0` on transfers or entries, `from = to`, duplicate `idempotency_key`.
- Deleting a wallet that has ledger entries (FK `RESTRICT`).

### 6.6 Read endpoints (L7)
- `GET /wallets/{id}` for an unknown id returns 404, and a valid id returns the balance, currency and `updatedAt`.
- The balance read right after a 201 reflects the transfer (read-your-writes on the primary).

---

## 7. Property-based / model-based (L8)

Using `pgregory.net/rapid`:
- **Domain properties (no DB):** for any valid amount and balance, `debit` followed by `credit` conserves the total. A debit greater than the balance always errors. State transitions form exactly the allowed graph.
- **Model-based test (real DB):** rapid generates a random sequence of `Transfer(from,to,amt,key)` and `Replay(key)` operations. The in-memory model is a map of balances plus a map from key to result. After every step, the real service's response must equal the model's, and the invariants in §3 must hold. On failure, rapid **shrinks** the sequence to the minimal failing case and prints its seed.

---

## 8. Test hygiene

- **Isolation:** one Postgres container per package run. Each test gets a **fresh database**, cloned from a migrated `TEMPLATE` database (`CREATE DATABASE t_x TEMPLATE base`), which takes milliseconds and keeps tests independent and parallel-safe.
- **Behavioural naming:** for example `TestTransfer_ConcurrentDebits_NeverOverdraw` or `TestIdempotency_SameKeyDifferentPayload_Rejected`.
- **TDD order:** each feature commit is preceded by its failing test (red), as the assignment asks.
- **CI command:** `go test ./... -race -cover -count=1`. A separate stress target runs `-count=5 -run Concurrency`.
- **No sleeps for synchronisation.** Tests use barriers, channels and `WaitGroup`. `pg_sleep` exists only inside the race-widening hook.
- **Coverage is reported but not targeted.** The evidence is the invariants and the negative controls, not a percentage.

---

## 9. Decisions

- **Q-T1, unknown wallet (404):** **Not stored.** It isn't a business outcome, and the wallet might be created later, so the same key can be retried.
- **Q-T2, SYSTEM wallet via the public API:** **Rejected.** `POST /transfers` refuses any transfer that involves a SYSTEM wallet. Funding goes only through an internal seed path, so clients can't mint money.
- **Q-T3, negative control (C10):** **Kept in the main suite.** It asserts that the naive transfer *breaks* the invariants, which keeps it cheap and visible to reviewers.

---

## Sources
- Jepsen, *TiDB 2.1.7* (bank test, snapshot isolation) — https://jepsen.io/analyses/tidb-2.1.7
- Kyle Kingsbury, *Jepsen: MariaDB Galera Cluster* (origin of the bank test) — https://aphyr.com/posts/327-jepsen-mariadb-galera-cluster
- Jepsen, *PostgreSQL 12.3* — https://jepsen.io/analyses/postgresql-12.3
- Martin Kleppmann, *Hermitage: Testing the "I" in ACID* — https://martin.kleppmann.com/2014/11/25/hermitage-testing-the-i-in-acid.html and https://github.com/ept/hermitage
- PostgreSQL docs, *Transaction Isolation* — https://www.postgresql.org/docs/current/transaction-iso.html
- TigerBeetle, *VOPR* — https://docs.tigerbeetle.com/about/vopr
- TigerBeetle blog, *Simulation Testing for Liveness* — https://tigerbeetle.com/blog/2023-07-06-simulation-testing-for-liveness/
- *The race condition a stress test found in my double-entry ledger* — https://dev.to/xidoke/the-race-condition-a-stress-test-found-in-my-double-entry-ledger-and-how-i-fixed-it-b5o
- *Your Go code passes -race, so why is it still losing data?* — https://blog.stackademic.com/your-go-code-passes-race-so-why-is-it-still-losing-data-5345aa9517d6
- pgx issues on context cancellation — https://github.com/jackc/pgx/issues/2100 and https://github.com/jackc/pgx/issues/679
- lib/pq `pg_terminate_backend` test pattern — https://sources.debian.org/src/golang-github-lib-pq/1.10.9-2/go19_test.go
- Brandur, *A TestTx helper in Go using t.Cleanup* — https://brandur.org/fragments/go-test-tx-using-t-cleanup
- rapid (property-based and state-machine testing for Go) — https://pkg.go.dev/pgregory.net/rapid
- Testcontainers for Go, Postgres module — https://golang.testcontainers.org/modules/postgres
