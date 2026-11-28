# 02 — Design

Status: **In progress**. This doc is built step by step: §1 is approved, and the later sections are added as each one is agreed.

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
- A flat string→string object, validated by the app: ≤ 20 keys, key ≤ 40 chars, value ≤ 500 chars. The DB checks above (must be an object, ≤ 4 KB) are a backstop.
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
    response_body    JSONB,
    transfer_id      UUID        UNIQUE REFERENCES transfers (id) ON DELETE RESTRICT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

- `request_hash` = SHA-256 of the canonical `(from, to, amount, metadata with sorted keys)`.
- `response_*` are NULL only *inside* the transaction that claims the key. They're filled before COMMIT, and the post-test invariant asserts that no committed row has them NULL.

### 1.5 Triggers

| Trigger | Enforces |
|---|---|
| `ledger_entries_immutable` (BEFORE UPDATE OR DELETE) | Raises an error, because corrections are new entries. |
| `transfers_guard_update` (BEFORE UPDATE) | Only `PENDING→PROCESSED` / `PENDING→FAILED`. `idempotency_key`, the wallets, `amount`, `currency` and `metadata` are immutable. |
| `transfers_ledger_balanced` (CONSTRAINT TRIGGER, DEFERRABLE INITIALLY DEFERRED) | At COMMIT, a `PROCESSED` transfer has exactly a DEBIT on `from` and a CREDIT on `to`, each of `amount`. A `FAILED` transfer has no entries. |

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
