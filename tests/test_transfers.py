import json
import unittest
from concurrent.futures import ThreadPoolExecutor
from threading import Barrier

import psycopg

from tests import fresh_schema
from wallet.api import post
from wallet.store import initialize


class Transfers(unittest.TestCase):
    def setUp(self):
        self.dsn = fresh_schema(self)
        initialize(self.dsn, demo=True)
        self.db = psycopg.connect(self.dsn, autocommit=True)
        self.addCleanup(self.db.close)

    def send(self, key="one", **updates):
        body = dict(
            idempotencyKey=key,
            fromWalletId="wallet_1",
            toWalletId="wallet_2",
            amount=100,
        )
        return post(self.dsn, json.dumps(body | updates).encode())

    def balances(self):
        return self.db.execute("SELECT balance FROM wallets ORDER BY id").fetchall()

    def test_processed_and_replayed(self):
        original = self.send()
        self.assertEqual(original[0], 201)
        self.assertEqual(original[1]["state"], "PROCESSED")
        initialize(self.dsn, demo=True)
        self.assertEqual(self.send(), original)
        self.assertEqual(self.send(amount=1)[0], 409)
        self.assertEqual(self.balances(), [(900,), (100,)])
        self.assertEqual(
            self.db.execute(
                "SELECT wallet_id, kind, amount FROM ledger_entries WHERE transfer_id=%s ORDER BY wallet_id",
                (original[1]["transferId"],),
            ).fetchall(),
            [("wallet_1", "DEBIT", 100), ("wallet_2", "CREDIT", 100)],
        )

    def test_failed_replay_after_funding(self):
        failure = self.send(fromWalletId="wallet_2", toWalletId="wallet_1")
        self.assertEqual(failure[0], 422)
        self.assertEqual(failure[1]["state"], "FAILED")
        self.assertEqual(self.send("fund")[0], 201)
        self.assertEqual(
            self.send(fromWalletId="wallet_2", toWalletId="wallet_1"), failure
        )
        self.assertEqual(self.balances(), [(900,), (100,)])

    def test_unknown_and_overflow(self):
        self.assertEqual(self.send(toWalletId="missing")[0], 404)
        self.db.execute(
            "UPDATE wallets SET balance=%s WHERE id='wallet_2'", (2**63 - 1,)
        )
        self.assertEqual(self.send("full")[0], 422)
        self.assertEqual(self.balances(), [(1000,), (2**63 - 1,)])
        self.assertEqual(
            self.db.execute("SELECT count(*) FROM ledger_entries").fetchone(), (0,)
        )

    def test_invalid_requests_leave_key_available(self):
        for change in [dict(amount=value) for value in [False, 0, -1, 2**63, 0.5]] + [
            dict(toWalletId="wallet_1"),
            dict(fromWalletId=""),
            dict(extra=True),
        ]:
            with self.subTest(change=change):
                self.assertEqual(self.send(**change)[0], 400)
        self.assertEqual(post(self.dsn, b"{")[0], 400)
        self.assertEqual(self.send()[0], 201)

    def race(self, keys):
        barrier = Barrier(len(keys))

        def attempt(key):
            barrier.wait(timeout=5)
            return self.send(key, amount=700)

        with ThreadPoolExecutor(len(keys)) as pool:
            return list(pool.map(attempt, keys))

    def test_racing_duplicates(self):
        results = self.race(["one"] * 6)
        self.assertTrue(all(item == results[0] for item in results))
        self.assertEqual(results[0][0], 201)
        self.assertEqual(self.balances(), [(300,), (700,)])

    def test_racing_debits(self):
        results = self.race([str(i) for i in range(6)])
        self.assertEqual(sorted(r[0] for r in results), [201] + [422] * 5)
        self.assertEqual(self.balances(), [(300,), (700,)])
        self.assertEqual(
            self.db.execute("SELECT count(*) FROM ledger_entries").fetchone(), (2,)
        )

    def test_partial_write_rolls_back(self):
        self.db.execute("""CREATE FUNCTION inject() RETURNS trigger LANGUAGE plpgsql
            AS $$ BEGIN RAISE EXCEPTION 'test failure'; END $$""")
        self.db.execute("""CREATE TRIGGER inject BEFORE INSERT ON ledger_entries
            FOR EACH ROW WHEN (NEW.kind = 'CREDIT') EXECUTE FUNCTION inject()""")
        with self.assertLogs(level="ERROR"):
            self.assertEqual(self.send()[0], 500)
        self.assertEqual(self.balances(), [(1000,), (0,)])
        for table in ("transfers", "ledger_entries"):
            self.assertEqual(
                self.db.execute(f"SELECT count(*) FROM {table}").fetchone(), (0,)
            )
        self.db.execute("DROP TRIGGER inject ON ledger_entries")
        self.assertEqual(self.send()[0], 201)

    def test_busy_wallet_can_retry(self):
        with self.db.transaction():
            self.db.execute("SELECT 1 FROM wallets WHERE id='wallet_1' FOR UPDATE")
            self.assertEqual(self.send()[0], 503)
        self.assertEqual(self.send()[0], 201)

    def test_terminal_replay_while_wallets_locked(self):
        success = self.send()
        failure = self.send("poor", amount=1001)
        with self.db.transaction():
            self.db.execute("SELECT 1 FROM wallets FOR UPDATE")
            self.assertEqual(self.send(), success)
            self.assertEqual(self.send("poor", amount=1001), failure)
            self.assertEqual(self.send(amount=99)[0], 409)
