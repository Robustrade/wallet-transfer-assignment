"""PostgreSQL repository for transfers.

Owns every SQL statement, the lock order, the transaction settings, and the
mapping from psycopg errors to StorageBusy / StorageError. Nothing outside this
module imports psycopg or sees a SQLSTATE.

Lock order for every write path, in this order and no other:
    1. the idempotency key   (CLAIM; a duplicate waits on the key's owner)
    2. wallet rows, ascending id in COLLATE "C"   (LOCK_WALLETS, one statement)
A transaction waits on a key only as its first statement, while holding
nothing, and waits on wallets only in ascending order, so the waits-for graph
between transfers has no cycle. Any new write path must take the same order.
"""

import logging
import queue
from contextlib import contextmanager
from pathlib import Path

import psycopg

from .domain import Failed, Processed, Request, SavedTransfer, StorageBusy, StorageError

# A new backend compiles the trigger functions on first use, inside the wallet
# lock window, so warm connections keep wallet locks short. With a new
# connection per request, one busy wallet managed about 90 transfers a second.
# ponytail: stdlib pool, one per conninfo, slots filled lazily. No health check,
# so after a database restart each stale connection costs one 503 before it is
# replaced. Use psycopg_pool if a second dependency is ever allowed.
POOL_SIZE = 16
_pools: dict[str, queue.LifoQueue] = {}

CONNECT = dict(autocommit=True, connect_timeout=2)

# lock_timeout turns a wait for a key or wallet longer than 2 s into 55P03, then
# 503. idle_in_transaction_session_timeout frees the locks of a client that
# vanished mid-transaction without closing its socket. _connect sets both with
# set_config, because a libpq `options=` argument would replace options the
# conninfo already carries (the tests' search_path).
SESSION = """SELECT set_config('lock_timeout', '2s', false),
       set_config('idle_in_transaction_session_timeout', '10s', false)"""

# After these errors the client can retry the request unchanged. Either the
# transaction rolled back, or its outcome is unknown and the retry's claim finds
# out. _translate also treats every class 08 code as retryable.
RETRYABLE = {
    "40001",  # serialization_failure: not expected at READ COMMITTED
    "40P01",  # deadlock_detected: means a write path broke the lock order
    "55P03",  # lock_not_available: lock_timeout expired
    "53300",  # too_many_connections
    "57014",  # query_canceled
    "57P01",  # admin_shutdown, including pg_terminate_backend
    "57P02",  # crash_shutdown
    "57P03",  # cannot_connect_now
}

CLAIM = """
INSERT INTO transfers (request_key, source, destination, amount, state)
VALUES (%(key)s, %(source)s, %(destination)s, %(amount)s, 'PENDING')
ON CONFLICT (request_key) DO NOTHING
RETURNING id"""

LOOKUP = """
SELECT id, source, destination, amount, state, reason
FROM transfers WHERE request_key = %s"""

LOCK_WALLETS = """
SELECT id, balance FROM wallets
WHERE id = ANY(%s)
ORDER BY id
FOR UPDATE"""

MOVE = "UPDATE wallets SET balance = balance + %s WHERE id = %s"

POST = """
INSERT INTO ledger_entries (transfer_id, kind, wallet_id, amount)
VALUES (%s, %s, %s, %s)"""

FINISH = """
UPDATE transfers SET state = %s, reason = %s
WHERE id = %s AND state = 'PENDING'"""

FIRST_BAD_TRANSFER = "SELECT id FROM invalid_terminal_transfers LIMIT 1"

# In PostgreSQL SUM(bigint) returns numeric, which is exact and cannot overflow.
FIRST_UNRECONCILED_WALLET = """
SELECT w.id, w.opening_balance + COALESCE(SUM(
           CASE e.kind WHEN 'CREDIT' THEN e.amount ELSE -e.amount END), 0) AS implied,
       w.balance
FROM wallets AS w LEFT JOIN ledger_entries AS e ON e.wallet_id = w.id
GROUP BY w.id
HAVING w.opening_balance + COALESCE(SUM(
           CASE e.kind WHEN 'CREDIT' THEN e.amount ELSE -e.amount END), 0) <> w.balance
ORDER BY w.id
LIMIT 1"""

DEMO_WALLETS = [("wallet_1", 1000), ("wallet_2", 0)]


def _connect(dsn):
    conn = psycopg.connect(dsn, **CONNECT)
    conn.execute(SESSION)
    # Set on the connection so a server default such as SERIALIZABLE cannot
    # change what CLAIM and LOCK_WALLETS do after a wait.
    conn.isolation_level = psycopg.IsolationLevel.READ_COMMITTED
    return conn


def _slots():
    slots = queue.LifoQueue()  # LIFO keeps the same few backends warm
    for _ in range(POOL_SIZE):
        slots.put(None)
    return slots


@contextmanager
def transaction(dsn):
    """Yield a pooled connection inside one READ COMMITTED transaction.

    Commits when the block exits normally and rolls back when it raises. A
    COMMIT whose acknowledgement was lost with the connection raises
    StorageBusy, so a caller never reports an outcome that might not be durable.
    A COMMIT that an integrity trigger refuses raises StorageError. Waiting more
    than 2 s for a free connection also raises StorageBusy.
    """
    pool = _pools.get(dsn) or _pools.setdefault(dsn, _slots())
    try:
        conn = pool.get(timeout=2)
    except queue.Empty:
        raise StorageBusy("no free database connection") from None
    try:
        if conn is None or conn.broken:
            conn = None
            conn = _connect(dsn)
        with conn.transaction():
            yield conn
    except psycopg.Error as exc:
        raise _translate(exc) from exc
    finally:
        pool.put(None if conn is None or conn.broken else conn)


def _translate(exc):
    state = exc.sqlstate
    if state == "40P01":
        logging.warning("Deadlock: a write path broke the key, then wallets lock order")
    if (state is None and isinstance(exc, psycopg.OperationalError)) or (
        state is not None and (state.startswith("08") or state in RETRYABLE)
    ):
        return StorageBusy(str(exc))
    return StorageError(str(exc))


def claim(conn, command: Request) -> str | None:
    """Insert the PENDING transfer for command.key and return its id, or None if the key is taken.

    Runs first, before any wallet lock, so duplicates never wait on a wallet.
    If another transaction holds the key uncommitted, this waits for it: an
    owner that commits makes this return None, one that rolls back lets this
    claim win. ON CONFLICT keeps the transaction usable for the lookup.
    """
    row = conn.execute(
        CLAIM,
        dict(
            key=command.key,
            source=command.source,
            destination=command.destination,
            amount=command.amount,
        ),
    ).fetchone()
    return row[0] if row else None


def lookup(conn, key: str) -> SavedTransfer:
    """Return the committed transfer that owns key. Call only after claim returned None.

    At READ COMMITTED this statement takes a fresh snapshot, so it sees the
    owner that the claim waited for.
    """
    row = conn.execute(LOOKUP, (key,)).fetchone()
    if row is None:
        raise StorageError(f"Idempotency key {key!r} is taken but has no transfer")
    transfer_id, source, destination, amount, state, reason = row
    if state == "PROCESSED":
        outcome = Processed(transfer_id)
    elif state == "FAILED":
        outcome = Failed(transfer_id, reason)
    else:
        raise StorageError(f"Unexpected committed state for transfer {transfer_id}")
    return SavedTransfer(Request(key, source, destination, amount), outcome)


def lock_balances(conn, command: Request) -> dict[str, int]:
    """Lock both wallet rows in ascending id order and return {wallet_id: balance}.

    After any wait, READ COMMITTED returns the latest committed balance, so the
    domain decides on current money. A missing wallet is absent from the dict.
    """
    return dict(
        conn.execute(LOCK_WALLETS, ([command.source, command.destination],)).fetchall()
    )


def settle(conn, transfer_id: str, command: Request, reason: str | None) -> None:
    """Write the decided outcome of a claimed transfer. Call after lock_balances.

    No reason: move both balances, insert the DEBIT and CREDIT, mark PROCESSED.
    A reason: mark FAILED with no balance change and no postings. The database
    checks the posting pair again at COMMIT.
    """
    if reason is None:
        with conn.cursor() as cur:
            cur.executemany(
                MOVE,
                [
                    (-command.amount, command.source),
                    (command.amount, command.destination),
                ],
            )
            cur.executemany(
                POST,
                [
                    (transfer_id, "DEBIT", command.source, command.amount),
                    (transfer_id, "CREDIT", command.destination, command.amount),
                ],
            )
    state = "PROCESSED" if reason is None else "FAILED"
    if conn.execute(FINISH, (state, reason, transfer_id)).rowcount != 1:
        raise StorageError(f"Expected one pending transfer {transfer_id}")


def initialize(dsn: str, demo: bool = False) -> None:
    """Create the schema if absent and optionally add the demo wallets, in one transaction.

    ponytail: no schema version table. Add one with the second schema version.
    """
    with transaction(dsn) as conn:
        if conn.execute("SELECT to_regclass('wallets')").fetchone()[0] is None:
            conn.execute(Path(__file__).with_name("schema.sql").read_text())
        if demo:
            conn.cursor().executemany(
                """INSERT INTO wallets (id, balance, opening_balance) VALUES (%s, %s, %s)
                   ON CONFLICT (id) DO NOTHING""",
                [(w, n, n) for w, n in DEMO_WALLETS],
            )


def reconcile(dsn: str) -> None:
    """Raise StorageError unless every transfer is terminal and valid and every wallet
    equals its opening balance plus credits minus debits.

    One REPEATABLE READ READ ONLY transaction: one snapshot, no locks taken.
    """
    try:
        with psycopg.connect(dsn, **CONNECT) as conn:
            conn.isolation_level = psycopg.IsolationLevel.REPEATABLE_READ
            conn.read_only = True
            with conn.transaction():
                bad = conn.execute(FIRST_BAD_TRANSFER).fetchone()
                wallet = conn.execute(FIRST_UNRECONCILED_WALLET).fetchone()
    except psycopg.Error as exc:
        raise _translate(exc) from exc
    if bad:
        raise StorageError(f"Invalid historical transfer {bad[0]}")
    if wallet:
        raise StorageError(
            f"Wallet {wallet[0]}: ledger implies {wallet[1]}, stored {wallet[2]}"
        )
