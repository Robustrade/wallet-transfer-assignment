"""Tests for what PostgreSQL adds over a single SQLite writer. Transfers on
unrelated wallets run at the same time, the lock order prevents deadlocks, and
the idempotency key settles failures around the connection."""

import json
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from threading import Barrier, Event
from unittest import mock

import psycopg

from tests import fresh_schema
from wallet import store
from wallet.api import post
from wallet.store import initialize, reconcile


class Locking(unittest.TestCase):
    def setUp(self):
        self.dsn = fresh_schema(self)
        initialize(self.dsn, demo=True)
        self.db = psycopg.connect(self.dsn, autocommit=True)
        self.addCleanup(self.db.close)
        self.db.execute(
            "INSERT INTO wallets VALUES ('wallet_3', 500, 500), ('wallet_4', 0, 0)"
        )

    def send(self, key, source="wallet_1", destination="wallet_2", amount=100):
        body = dict(
            idempotencyKey=key,
            fromWalletId=source,
            toWalletId=destination,
            amount=amount,
        )
        return post(self.dsn, json.dumps(body).encode())

    def wait_until_blocked(self):
        name = psycopg.conninfo.conninfo_to_dict(self.dsn)["application_name"]
        for _ in range(250):
            waiting = self.db.execute(
                """SELECT count(*) FROM pg_stat_activity
                   WHERE application_name = %s AND wait_event_type = 'Lock'""",
                (name,),
            ).fetchone()[0]
            if waiting:
                return
            time.sleep(0.02)
        self.fail("no transfer is waiting on a lock")

    def test_disjoint_pair_runs_while_another_pair_is_locked(self):
        with self.db.transaction():
            self.db.execute(
                "SELECT 1 FROM wallets WHERE id IN ('wallet_1', 'wallet_2') FOR UPDATE"
            )
            started = time.perf_counter()
            self.assertEqual(self.send("x", "wallet_3", "wallet_4")[0], 201)
            self.assertLess(time.perf_counter() - started, 0.5)

    def test_reverse_direction_waits_on_lower_id_without_holding_higher(self):
        with ThreadPoolExecutor(1) as pool:
            with self.db.transaction():
                self.db.execute("SELECT 1 FROM wallets WHERE id='wallet_1' FOR UPDATE")
                reply = pool.submit(self.send, "back", "wallet_2", "wallet_1")
                self.wait_until_blocked()
                with psycopg.connect(self.dsn) as probe:
                    probe.execute(
                        "SELECT 1 FROM wallets WHERE id='wallet_2' FOR UPDATE NOWAIT"
                    )
            self.assertEqual(reply.result(timeout=5)[0], 422)  # wallet_2 is empty

    def deadlocks(self):
        self.db.execute("SELECT pg_stat_force_next_flush()")
        return self.db.execute(
            "SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()"
        ).fetchone()[0]

    def test_opposite_directions_race_without_error(self):
        self.send("fund", amount=500)
        before = self.deadlocks()
        with ThreadPoolExecutor(2) as pool:
            for i in range(50):
                barrier = Barrier(2)

                def attempt(key, source, destination):
                    barrier.wait(timeout=5)
                    return self.send(key, source, destination, 3)

                replies = [
                    pool.submit(attempt, f"ab{i}", "wallet_1", "wallet_2"),
                    pool.submit(attempt, f"ba{i}", "wallet_2", "wallet_1"),
                ]
                self.assertEqual([r.result(timeout=10)[0] for r in replies], [201, 201])
        self.assertEqual(self.deadlocks(), before)
        reconcile(self.dsn)

    def test_inflight_duplicate_waits_then_replays(self):
        parked, release = Event(), Event()
        settle = store.settle

        def park(*args):
            parked.set()
            release.wait(timeout=5)
            settle(*args)

        with ThreadPoolExecutor(2) as pool, mock.patch.object(store, "settle", park):
            owner = pool.submit(self.send, "k")
            self.assertTrue(parked.wait(timeout=5))
            duplicate = pool.submit(self.send, "k")
            self.wait_until_blocked()
            release.set()
            first, second = owner.result(timeout=5), duplicate.result(timeout=5)
        self.assertEqual(first[0], 201)
        self.assertEqual(first, second)

    def test_uncommitted_key_holder_gives_503_then_key_is_free(self):
        with self.db.transaction():
            self.db.execute(
                store.CLAIM,
                dict(key="k", source="wallet_1", destination="wallet_2", amount=100),
            )
            started = time.perf_counter()
            self.assertEqual(self.send("k")[0], 503)
            self.assertLess(time.perf_counter() - started, 3)
            raise psycopg.Rollback()
        self.assertEqual(self.send("k")[0], 201)

    def test_lost_commit_acknowledgement_is_503_then_replay(self):
        original = psycopg.Connection.transaction

        @contextmanager
        def lost_ack(conn, *args, **kwargs):
            with original(conn, *args, **kwargs) as tx:
                yield tx
            raise psycopg.OperationalError("server closed the connection unexpectedly")

        with mock.patch.object(psycopg.Connection, "transaction", lost_ack):
            self.assertEqual(self.send("k"), (503, {"error": "database_busy"}))
        committed = self.db.execute(
            "SELECT id FROM transfers WHERE request_key='k'"
        ).fetchone()[0]
        self.assertEqual(
            self.send("k"), (201, {"transferId": committed, "state": "PROCESSED"})
        )
        self.assertEqual(
            self.db.execute("SELECT count(*) FROM ledger_entries").fetchone(), (2,)
        )

    def test_backend_terminated_mid_transaction(self):
        settle = store.settle

        def killed(conn, *args):
            self.db.execute("SELECT pg_terminate_backend(%s)", (conn.info.backend_pid,))
            settle(conn, *args)

        with mock.patch.object(store, "settle", killed):
            self.assertEqual(self.send("k")[0], 503)
        self.assertEqual(
            self.db.execute("SELECT count(*) FROM transfers").fetchone(), (0,)
        )
        self.assertEqual(self.send("k")[0], 201)
