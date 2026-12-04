import json
import unittest
from http.client import HTTPConnection
from http.server import ThreadingHTTPServer
from threading import Thread

from tests import fresh_schema
from wallet.api import Handler
from wallet.store import initialize


class HTTPContract(unittest.TestCase):
    def test_post_and_retry_over_http(self):
        dsn = fresh_schema(self)
        initialize(dsn, demo=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
            server.dsn = dsn
            thread = Thread(target=server.serve_forever)
            thread.start()
            try:
                body = json.dumps(
                    dict(
                        idempotencyKey="example",
                        fromWalletId="wallet_1",
                        toWalletId="wallet_2",
                        amount=25,
                    )
                )
                replies = []
                for _ in range(2):
                    conn = HTTPConnection(*server.server_address, timeout=5)
                    try:
                        conn.request(
                            "POST",
                            "/transfers",
                            body,
                            {"Content-Type": "application/json"},
                        )
                        response = conn.getresponse()
                        self.assertEqual(response.status, 201)
                        self.assertEqual(
                            response.headers["Content-Type"], "application/json"
                        )
                        replies.append(json.loads(response.read()))
                    finally:
                        conn.close()
                self.assertEqual(replies[0], replies[1])
                self.assertEqual(replies[0]["state"], "PROCESSED")
            finally:
                server.shutdown()
                thread.join()
