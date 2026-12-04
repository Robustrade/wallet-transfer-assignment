import json
import random
import subprocess
import sys
import unittest
from concurrent.futures import ThreadPoolExecutor
from threading import Barrier

import psycopg

from tests import fresh_schema
from wallet.api import post
from wallet.domain import StorageError
from wallet.store import initialize, reconcile

PENDING = """INSERT INTO transfers (request_key, source, destination, amount, state)
VALUES (%s, 'wallet_1', 'wallet_2', 100, 'PENDING') RETURNING id"""
POST = "INSERT INTO ledger_entries VALUES (%s, %s, %s, 100)"
FINISH = "UPDATE transfers SET state=%s, reason=%s WHERE id=%s"


def command(key, source="wallet_1", destination="wallet_2", amount=100):
    return json.dumps(
        dict(
            idempotencyKey=key,
            fromWalletId=source,
            toWalletId=destination,
            amount=amount,
        )
    ).encode()


class Integrity(unittest.TestCase):
    def setUp(self):
        self.dsn = fresh_schema(self)
        initialize(self.dsn, demo=True)
        self.db = psycopg.connect(self.dsn, autocommit=True)
        self.addCleanup(self.db.close)

    def test_invalid_transfers_cannot_commit(self):
        cases = {
            "pending only": [],
            "one leg, processed": [("DEBIT", "wallet_1"), ("PROCESSED", None)],
            "postings, failed": [
                ("DEBIT", "wallet_1"),
                ("FAILED", "insufficient_funds"),
            ],
            "credit to wrong wallet": [
                ("DEBIT", "wallet_1"),
                ("CREDIT", "wallet_1"),
                ("PROCESSED", None),
            ],
        }
        for name, steps in cases.items():
            with self.subTest(name), self.assertRaises(psycopg.IntegrityError):
                with self.db.transaction():
                    transfer_id = self.db.execute(PENDING, (name,)).fetchone()[0]
                    for first, second in steps:
                        if first in ("DEBIT", "CREDIT"):
                            self.db.execute(POST, (transfer_id, first, second))
                        else:
                            self.db.execute(FINISH, (first, second, transfer_id))
        self.assertEqual(
            self.db.execute("SELECT count(*) FROM transfers").fetchone(), (0,)
        )
        self.assertEqual(post(self.dsn, command("key"))[0], 201)

    def test_history_cannot_be_edited(self):
        self.assertEqual(post(self.dsn, command("key"))[0], 201)
        for statement in [
            "UPDATE transfers SET amount=1",
            "DELETE FROM transfers",
            "DELETE FROM ledger_entries",
            "UPDATE ledger_entries SET amount=1",
            "UPDATE wallets SET opening_balance=1",
            "DELETE FROM wallets",
            "TRUNCATE transfers CASCADE",
            "TRUNCATE ledger_entries",
            "TRUNCATE wallets CASCADE",
            "INSERT INTO wallets VALUES ('wallet_3', 5, 0)",
            """INSERT INTO transfers
               SELECT id, request_key, source, destination, amount, 'PENDING', NULL
               FROM transfers ON CONFLICT (id) DO UPDATE SET state='PENDING', reason=NULL""",
        ]:
            with self.subTest(statement), self.assertRaises(psycopg.IntegrityError):
                self.db.execute(statement)
        reconcile(self.dsn)

    def test_foreign_transaction_cannot_post_to_uncommitted_transfer(self):
        with psycopg.connect(self.dsn) as owner:
            transfer_id = owner.execute(PENDING, ("owner",)).fetchone()[0]
            with self.assertRaises(psycopg.IntegrityError):
                self.db.execute(POST, (transfer_id, "DEBIT", "wallet_1"))
            owner.rollback()

    def test_audit_detects_wrong_wallet_even_if_total_matches(self):
        self.db.execute(
            "UPDATE wallets SET balance=balance + CASE id WHEN 'wallet_1' THEN -1 ELSE 1 END"
        )
        with self.assertRaisesRegex(StorageError, "ledger implies"):
            reconcile(self.dsn)

    def test_conflicting_first_attempts(self):
        barrier = Barrier(2)

        def send(amount):
            barrier.wait(timeout=5)
            return post(self.dsn, command("same", amount=amount))

        with ThreadPoolExecutor(2) as pool:
            results = list(pool.map(send, [100, 200]))
        self.assertEqual(sorted(r[0] for r in results), [201, 409])
        for amount, result in zip([100, 200], results):
            self.assertEqual(post(self.dsn, command("same", amount=amount)), result)
        reconcile(self.dsn)

    def test_exit_before_and_after_commit(self):
        worker = """
import os, sys
from wallet import store
from wallet.api import post
if sys.argv[2]=='before':
    original = store.settle
    def settle(*args):
        original(*args)
        os._exit(83)
    store.settle = settle
assert post(sys.argv[1],sys.stdin.buffer.read())[0]==201
os._exit(83)
"""
        for stage in ["before", "after"]:
            result = subprocess.run(
                [sys.executable, "-c", worker, self.dsn, stage],
                input=command(stage),
            )
            self.assertEqual(result.returncode, 83)
            previous = self.db.execute(
                "SELECT id FROM transfers WHERE request_key=%s", (stage,)
            ).fetchone()
            self.assertEqual(previous is None, stage == "before")
            status, body = post(self.dsn, command(stage))
            self.assertEqual(status, 201)
            if previous:
                self.assertEqual(body["transferId"], previous[0])
        self.assertEqual(
            dict(self.db.execute("SELECT id, balance FROM wallets").fetchall()),
            {"wallet_1": 800, "wallet_2": 200},
        )
        reconcile(self.dsn)

    def test_history_matches_independent_model(self):
        rng = random.Random(775)
        balances = {"wallet_1": 1000, "wallet_2": 0}
        history = {}
        postings = []
        for i in range(100):
            src, dst = rng.sample(list(balances), 2)
            amount = rng.randint(1, 650)
            key = str(i)
            body = command(key, src, dst, amount)
            status, result = post(self.dsn, body)
            if balances[src] >= amount:
                self.assertEqual(status, 201)
                balances[src] -= amount
                balances[dst] += amount
                postings.extend(
                    [
                        (result["transferId"], "DEBIT", src, amount),
                        (result["transferId"], "CREDIT", dst, amount),
                    ]
                )
            else:
                self.assertEqual((status, result["error"]), (422, "insufficient_funds"))
            history[key] = (body, (status, result))
            prior, expected = rng.choice(list(history.values()))
            self.assertEqual(post(self.dsn, prior), expected)
            self.assertEqual(post(self.dsn, command(key, src, dst, amount + 1))[0], 409)
            self.assertEqual(
                dict(self.db.execute("SELECT id, balance FROM wallets").fetchall()),
                balances,
            )
            self.assertCountEqual(
                self.db.execute(
                    "SELECT transfer_id, kind, wallet_id, amount FROM ledger_entries"
                ).fetchall(),
                postings,
            )
        reconcile(self.dsn)
