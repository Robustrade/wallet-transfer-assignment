# 02 — Design

Status: **Approved**. §1–§6 were agreed step by step. The visual summary is [system-design.html](system-design.html).

Background and alternatives: [00-research.md](00-research.md). Tests: [01-test-strategy.md](01-test-strategy.md).

---

## 1. Schema (approved)

```
wallets ──< transfers >── wallets          (from / to)
   │            │
   │            ├──< ledger_entries        (exactly 2 per PROCESSED transfer)
   └────────────┘        │
                         └─> wallets
idempotency_records ──> transfers           (nullable: some outcomes have no transfer)
```

Conventions: money is `BIGINT` in minor units, timestamps are `TIMESTAMPTZ`, enumerations are `TEXT` + `CHECK` (easier to evolve than `ENUM`), and every FK is `ON DELETE RESTRICT`.

### 1.1 `wallets`

```sql
CREATE TABLE wallets (
    id          TEXT        PRIMARY KEY CHECK (id ~ '^[A-Za-z0-9_-]{1,64}$'),
    kind        TEXT        NOT NULL DEFAULT 'USER' CHECK (kind IN ('USER', 'SYSTEM')),
    currency    CHAR(3)     NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    balance     BIGINT      NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT wallets_balance_non_negative CHECK (kind = 'SYSTEM' OR balance >= 0),
    CONSTRAINT wallets_id_currency_key      UNIQUE (id, currency)
);
CREATE UNIQUE INDEX wallets_one_system_per_currency ON wallets (currency) WHERE kind = 'SYSTEM';
```

- `id` is TEXT so the API keeps the assignment's `wallet_1` style.
- `kind = 'SYSTEM'` marks the funding wallet. It's the only kind allowed to go negative, and the public API rejects transfers that involve it.
- `UNIQUE (id, currency)` is the target of the composite FKs, so the database blocks cross-currency postings.
- `id` and `currency` are **never updated** (see §2.2).

### 1.2 `transfers`

```sql
CREATE TABLE transfers (
    id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key  TEXT        NOT NULL UNIQUE,
    from_wallet_id   TEXT        NOT NULL,
    to_wallet_id     TEXT        NOT NULL,
    amount           BIGINT      NOT NULL CHECK (amount > 0),
    currency         CHAR(3)     NOT NULL,
    status           TEXT        NOT NULL DEFAULT 'PENDING'
                                 CHECK (status IN ('PENDING', 'PROCESSED', 'FAILED')),
    failure_reason   TEXT,
    metadata         JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT transfers_distinct_wallets CHECK (from_wallet_id <> to_wallet_id),
    CONSTRAINT transfers_failure_reason_iff_failed
        CHECK ((status = 'FAILED') = (failure_reason IS NOT NULL)),
    CONSTRAINT transfers_metadata_is_object CHECK (jsonb_typeof(metadata) = 'object'),
    CONSTRAINT transfers_metadata_size      CHECK (octet_length(metadata::text) <= 4096),
    CONSTRAINT transfers_from_fk FOREIGN KEY (from_wallet_id, currency)
        REFERENCES wallets (id, currency) ON DELETE RESTRICT,
    CONSTRAINT transfers_to_fk   FOREIGN KEY (to_wallet_id, currency)
        REFERENCES wallets (id, currency) ON DELETE RESTRICT
);
CREATE INDEX transfers_from_wallet_created_idx ON transfers (from_wallet_id, created_at, id);
CREATE INDEX transfers_to_wallet_created_idx   ON transfers (to_wallet_id,   created_at, id);
```

**`metadata` rules**
- A flat string→string object, validated by the app: ≤ 20 keys, key ≤ 40 chars, value ≤ 500 chars, **and ≤ 4096 bytes in total, measured the way Postgres prints it (`jsonb::text`, with a space after each `:` and `,`)**. The per-field limits alone allow about 11 KB, so the app checks the total too, using the same measure as the DB `CHECK` (`domain.MetadataTextLen`, tested against Postgres). A valid request can then never trip the `CHECK`, which stays as a backstop.
- **No business logic reads it.** Anything that affects money gets a real column.
- It's **part of the idempotency fingerprint**: same key + different metadata returns 422.
- It goes on `transfers` only, never on `ledger_entries`, which stays strict and immutable.
- No index for now. Add a GIN index only if someone needs to query by it.
- API docs say: no PII or secrets in metadata.

### 1.3 `ledger_entries` (append-only)

```sql
CREATE TABLE ledger_entries (
    id             BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    transfer_id    UUID        NOT NULL REFERENCES transfers (id) ON DELETE RESTRICT,
    wallet_id      TEXT        NOT NULL,
    direction      TEXT        NOT NULL CHECK (direction IN ('DEBIT', 'CREDIT')),
    amount         BIGINT      NOT NULL CHECK (amount > 0),
    currency       CHAR(3)     NOT NULL,
    balance_after  BIGINT      NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT ledger_entries_one_leg_per_direction UNIQUE (transfer_id, direction),
    CONSTRAINT ledger_entries_wallet_fk FOREIGN KEY (wallet_id, currency)
        REFERENCES wallets (id, currency) ON DELETE RESTRICT
);
CREATE INDEX ledger_entries_wallet_created_idx ON ledger_entries (wallet_id, created_at, id);
```

- `balance_after` is the wallet's balance right after this posting. It's exact because the wallet row is locked while it's written. It supports statements and audits, and the invariant test checks that the latest `balance_after` per wallet equals `wallets.balance`.

### 1.4 `idempotency_records`

```sql
CREATE TABLE idempotency_records (
    key              TEXT        PRIMARY KEY CHECK (char_length(key) BETWEEN 1 AND 255),
    request_hash     TEXT        NOT NULL,
    response_status  INT,
    response_body    BYTEA,      -- was JSONB; changed by migration 00003 (see below)
    transfer_id      UUID        UNIQUE REFERENCES transfers (id) ON DELETE RESTRICT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

- `response_body` is **BYTEA, not JSONB**. JSONB normalizes documents (it reorders keys and rewrites whitespace), so a replay was equivalent JSON but not the same bytes. The service tests caught this, and migration 00003 changed the type.
- `request_hash` = SHA-256 of the canonical, parsed request, metadata included (see §4).
- `response_*` are NULL only *inside* the transaction that claims the key. They're filled before COMMIT, and the database refuses to commit a record without them (migration 00006). After that the record is frozen (00008).

### 1.5 Triggers

| Trigger | Enforces |
|---|---|
| `ledger_entries_immutable` (BEFORE UPDATE OR DELETE) | Raises an error, because corrections are new entries. |
| `transfers_guard_update` (BEFORE UPDATE) | Only `PENDING→PROCESSED` / `PENDING→FAILED`. `idempotency_key`, the wallets, `amount`, `currency` and `metadata` are immutable. |
| `transfers_ledger_balanced` (CONSTRAINT TRIGGER, DEFERRABLE INITIALLY DEFERRED) | At COMMIT, a `PROCESSED` transfer has exactly a DEBIT on `from` and a CREDIT on `to`, each of `amount`. A `FAILED` transfer has no entries. |
| `ledger_entries_running_balance` (BEFORE INSERT, migration 00004) | A new entry's `balance_after` equals the wallet's previous `balance_after` (0 for the first) ± `amount`, so `balance_after` is always the wallet's ledger sum. It takes the wallet's `FOR NO KEY UPDATE` lock, which the service already holds, so writers that skip the lock are serialized too. |
| `wallets_balance_matches_ledger`, `ledger_entries_wallet_matches` (CONSTRAINT TRIGGERS, deferred, migration 00004) | At COMMIT, every wallet that was written or posted to has `balance` equal to its latest `balance_after` (0 with no entries). |
| `ledger_entries_running_balance`, extended (migration 00005) | Also requires a new entry's `id` to be above the wallet's latest, so "latest entry" (highest id) is always the newest. |
| `idempotency_records_completed` (CONSTRAINT TRIGGER, deferred, migration 00006) | At COMMIT, a claimed key has its response status and body. |
| `idempotency_records_transfer_key_fk` (FOREIGN KEY, migration 00007) | `(transfer_id, key)` references `transfers (id, idempotency_key)`, so a record can only point at the transfer created under its own key. A NULL `transfer_id` (an outcome with no transfer) is not checked. |
| `idempotency_records_guard_change`, `idempotency_records_no_truncate` (BEFORE UPDATE OR DELETE, BEFORE TRUNCATE, migration 00008) | `key`, `request_hash` and `created_at` never change; a claim can be completed once and is frozen after that; records are never deleted or truncated. |

The 00004 triggers were added after an independent review: the transfer check alone let an `UPDATE wallets SET balance = …` with a wrong value, such as a lost update, commit cleanly. With them, `wallets.balance = SUM(ledger)` holds for every wallet at every commit, enforced by Postgres. `TestConcurrency_DatabaseRefusesTheNaiveTransfer` races a no-lock transfer and shows the database refusing the lost updates. Copilot's review of the PR then found that "latest entry" could be fooled by an out-of-order id, which 00005 closes.

Migrations 00006 to 00008, also from the PR reviews, do the same for idempotency: a stored outcome is complete at commit, belongs to its own key, and never changes afterwards.

---

## 2. Row locking

### 2.1 Lock modes in Postgres (strongest last)

| Row lock | Taken by | Conflicts with |
|---|---|---|
| `FOR KEY SHARE` | **Implicitly, by FK checks** on the referenced row | `FOR UPDATE` only |
| `FOR SHARE` | Explicit | `FOR NO KEY UPDATE`, `FOR UPDATE` |
| `FOR NO KEY UPDATE` | Explicit, **or any `UPDATE` that doesn't change a key column** | `FOR SHARE`, `FOR NO KEY UPDATE`, `FOR UPDATE` |
| `FOR UPDATE` | Explicit, or `DELETE`, or an `UPDATE` of a key column | Everything, including FK `KEY SHARE` |

Plain `SELECT` takes no row lock at all (MVCC), so balance reads are never blocked.

### 2.2 Decision: lock order first, `FOR NO KEY UPDATE`

```sql
SELECT id, kind, currency, balance FROM wallets WHERE id = $lower_id  FOR NO KEY UPDATE;
SELECT id, kind, currency, balance FROM wallets WHERE id = $higher_id FOR NO KEY UPDATE;
-- only now: INSERT transfers / ledger_entries (their FK KEY SHARE never waits)
```

- **Ordering** prevents deadlocks between transfers.
- **`FOR NO KEY UPDATE`** is the weakest lock that still serialises two transfers on one wallet, because it conflicts with itself. It's the same lock the `UPDATE wallets SET balance` would take anyway, so the explicit lock adds no extra strength. It only moves the lock earlier, ahead of the funds check, which closes the read-then-write race.
- **`FOR UPDATE` is not used.** It's needed only to delete a wallet or change its key, and we never do either during a transfer. Using it would block every FK insert that references the wallet. That's how the deadlock in [00-research §4.1](00-research.md) happened.
- Reproduced on Postgres 17.12: insert-first + `FOR UPDATE` deadlocks, and the other three combinations commit.

---

## 3. API contract (approved)

Errors use RFC 9457 `application/problem+json` with a stable `code` extension member.

### 3.1 `POST /transfers`

```http
POST /transfers
Content-Type: application/json
Idempotency-Key: abc123            ← optional; must equal the body key if both are sent

{
  "idempotencyKey": "abc123",
  "fromWalletId":  "wallet_1",
  "toWalletId":    "wallet_2",
  "amount":        100,
  "currency":      "USD",                     ← optional assertion
  "metadata":      { "orderId": "ord_789" }   ← optional
}
```

| Field | Rules |
|---|---|
| `idempotencyKey` | Required in the body or the header. 1–255 characters, valid UTF-8, not blank, no control characters; case-sensitive. |
| `fromWalletId`, `toWalletId` | Required, `^[A-Za-z0-9_-]{1,64}$`, and different from each other. |
| `amount` | Required. A JSON integer in minor units, 1..int64 max. `100.5`, `"100"`, `1e2` and `null` are rejected. |
| `currency` | Optional, `^[A-Z]{3}$`. If present it must equal both wallets' currency, else `422 currency_mismatch`. |
| `metadata` | Optional. A flat string→string object, ≤ 20 keys, key ≤ 40, value ≤ 500. |
| Unknown fields | 400. Body ≤ 1 MB, `Content-Type: application/json`. |

Responses:
- `201 Created`: the transfer with `status: PROCESSED`.
- `422 insufficient_funds`: a problem document with a `transfer` member holding the stored `FAILED` transfer.
- A replay (same key, same fingerprint) gets the original status and body, byte for byte, plus `Idempotent-Replayed: true`.

### 3.2 Error codes

| HTTP | `code` | Stored for replay |
|---|---|---|
| 400 | `invalid_json`, `invalid_amount`, `invalid_wallet_id`, `invalid_currency`, `same_wallet`, `missing_idempotency_key`, `invalid_idempotency_key`, `idempotency_key_mismatch`, `invalid_metadata` | No |
| 403 | `system_wallet_forbidden` | No |
| 404 | `wallet_not_found` | No |
| 405 / 413 / 415 | `method_not_allowed` / `payload_too_large` / `unsupported_media_type` | No |
| 422 | `insufficient_funds` (transfer stored as FAILED) | **Yes** |
| 422 | `currency_mismatch` (no transfer row, because the composite FK forbids one) | **Yes** |
| 422 | `idempotency_key_reused` (same key, different fingerprint) | No; the original record stays |
| 503 | `service_unavailable` (DB down, `lock_timeout`, retries exhausted) + `Retry-After` | No |
| 500 | `internal_error` | No |

Rule: **only outcomes decided by business state are stored.** Every other response leaves the key free to be retried. There is no `409 in progress`, because a concurrent duplicate waits on the idempotency PK and then replays.

### 3.3 Read endpoints

- `GET /wallets/{id}` → `200 { id, currency, balance, updatedAt }` or `404 wallet_not_found`. Read from the primary.
- `GET /transfers/{id}` → `200` transfer, or `404 transfer_not_found`. Reads a transfer whose id the client knows. A client that lost the response does not know the id; it recovers by sending the same request with the same idempotency key, which replays the original result.

### 3.4 Operational limits

| Limit | Value |
|---|---|
| HTTP read/write timeout | 10 s |
| Request context deadline | 5 s |
| Postgres `lock_timeout` / `statement_timeout` | 2 s / 3 s |
| Retries on `40001` / `40P01` | 3 attempts, jittered backoff, then 503 |

---

## 4. Request fingerprint (idempotency hash)

**Goal:** the same key must mean the same request. Changes that don't alter meaning (whitespace, JSON key order, header vs body key) must hash the same. Any change that *does* alter meaning, metadata included, must hash differently.

**How:** we hash the **parsed, validated request**, never the raw body bytes.

```go
// fingerprintV1 is stable across whitespace and key order because it is
// computed from decoded values, and encoding/json sorts map keys.
type fingerprintV1 struct {
    From     string            `json:"from"`
    To       string            `json:"to"`
    Amount   int64             `json:"amount"`
    Currency string            `json:"currency"` // "" when not asserted
    Metadata map[string]string `json:"metadata"` // nil normalised to {}
}

func Fingerprint(r TransferRequest) string {
    canonical, _ := json.Marshal(fingerprintV1{...})        // compact, fixed field order, sorted map keys
    sum := sha256.Sum256(append([]byte("transfer:v1:"), canonical...))
    return hex.EncodeToString(sum[:])
}
```

| Included | Excluded |
|---|---|
| `from`, `to`, `amount`, asserted `currency`, `metadata` | `idempotencyKey` (it's the lookup key itself), whether the key came from the header or the body, whitespace, JSON key order, HTTP headers |

**Decisions**
- **Metadata is included.** If it were excluded, a retry with changed metadata would silently get the old result, and the client would believe the new metadata was saved. Returning `422 idempotency_key_reused` makes that mistake visible. Stripe behaves the same way: reusing a key with different parameters is an error.
- **Normalisation is semantic:** `metadata` absent, `null` and `{}` are all `{}`. `currency` absent is `""`, which differs from `"USD"`, because asserting a currency is a different request.
- **No Unicode normalisation.** `é` (NFC) and `e + ◌́` (NFD) are different strings and different requests. We compare exactly what the client sent.
- **Canonical form = Go `encoding/json` of a fixed struct.** Struct fields encode in declaration order, map keys are sorted, and the output is compact. JSON encoding also removes ambiguity: plain concatenation can't tell `"a|b","c"` from `"a","b|c"`, but JSON can.
- **Versioned prefix `transfer:v1:`.** If the hashed fields ever change, old records keep their v1 meaning. The version is stored implicitly in the hash domain, and a v2 hasher can be introduced deliberately.
- **Unit tests:** whitespace and key-order permutations → equal hash. Metadata value, key, amount or wallet changed → different hash. Metadata absent vs `{}` → equal. Currency absent vs `"USD"` → different. Header vs body key → equal.

---

## 5. Package layout (approved)

```
cmd/
  server/main.go            # config, pgxpool, migrations, router, graceful shutdown
  seed/main.go              # dev only: create wallets, fund them from the SYSTEM wallet
internal/
  domain/                   # pure Go: no DB or HTTP imports
    money.go  wallet.go  transfer.go  ledger.go  request.go  fingerprint.go  errors.go
  service/
    ports.go                # interfaces the service needs (consumer-defined)
    transfer_service.go     # claim key → lock → validate → post → store result
  repository/postgres/
    tx.go                   # WithinTx + retry on 40001/40P01, lock/statement timeouts
    wallet_repo.go  transfer_repo.go  ledger_repo.go  idempotency_repo.go
  handler/
    router.go  decode.go  problem.go  transfer_handler.go  wallet_handler.go
  platform/config/
  testutil/
    testdb/                 # testcontainers + template database per test
    invariants/             # the SQL ledger invariants
migrations/                 # goose SQL files, embedded
docs/design/
```

Dependencies point inward: `handler → service → domain ← repository`. The service only knows the interfaces in `ports.go`, so business logic never imports pgx.

| Decision | Choice |
|---|---|
| Migrations | `pressly/goose` with embedded SQL files. Migrations hold schema only. |
| HTTP router | stdlib `net/http` with Go 1.22+ method patterns |
| Dev data | `cmd/seed` (`make seed`), funding wallets through ordinary transfers from the SYSTEM wallet |
| Dependencies | `pgx/v5`, `goose`, `testcontainers-go`, `pgregory.net/rapid` |

---

## 6. Commit plan (approved)

Conventional Commits with a layer scope. Every commit builds and passes lint. Only the two 🔴 commits contain a deliberately failing test: red→green pairs are kept for the two headline behaviours.

| # | Commit |
|---|---|
| **Scaffold** | |
| 1 | `chore: initialise Go module and line-ending rules` |
| 2 | `chore(ci): add golangci-lint config and Makefile targets` |
| 3 | `chore(docker): add docker-compose for local Postgres` |
| **Domain** | |
| 4 | `feat(domain): add Amount with overflow-safe arithmetic` |
| 5 | `feat(domain): add Wallet with debit and credit rules` |
| 6 | `feat(domain): add Transfer state machine` |
| 7 | `feat(domain): add transfer request validation` |
| 8 | `feat(domain): add canonical request fingerprint` |
| **Database** | |
| 9 | `feat(db): add initial schema migration` |
| 10 | `feat(db): add ledger and transfer guard triggers` |
| 11 | `test(db): add testcontainers harness and ledger invariant checker` |
| 12 | `test(db): prove constraints reject invalid rows via raw SQL` |
| **Repository** | |
| 13 | `feat(repository): add transaction runner with retry on serialization and deadlock` |
| 14 | `feat(repository): lock wallets in id order with FOR NO KEY UPDATE` |
| 15 | `feat(repository): persist transfers and ledger entries` |
| 16 | `feat(repository): claim, load and complete idempotency records` |
| **Service** | |
| 17 | `test(service): specify transfer outcomes (failing)` 🔴 |
| 18 | `feat(service): implement atomic transfer workflow` 🟢 |
| 19 | `test(service): specify idempotent replay behaviour (failing)` 🔴 |
| 20 | `feat(service): make transfers idempotent` 🟢 |
| 21 | `feat(service): fund wallets from the system wallet` |
| **Concurrency and faults** | |
| 22 | `test(integration): hot-wallet drain and bank test with negative control` |
| 23 | `test(integration): opposite, cyclic and FK hidden-lock deadlock tests` |
| 24 | `test(integration): concurrent requests with one idempotency key` |
| 25 | `test(integration): fault injection for killed and cancelled transactions` |
| 26 | `test(integration): model-based transfer sequences with rapid` |
| **HTTP** | |
| 27 | `feat(handler): add strict JSON decoding and RFC 9457 problems` |
| 28 | `feat(handler): add POST /transfers` |
| 29 | `feat(handler): add GET /wallets/{id} and GET /transfers/{id}` |
| 30 | `test(handler): fuzz the transfer request decoder` |
| **App and docs** | |
| 31 | `feat(cmd): wire server with config, logging and graceful shutdown` |
| 32 | `chore(docker): add Dockerfile, app service and seed command` |
| 33 | `docs: add README with run, test and design overview` |

The plan is a guide, not a contract. If implementation shows a commit should be split or reordered, the change is noted in that commit's message.
