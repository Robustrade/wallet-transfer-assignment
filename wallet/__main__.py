import argparse
import logging
from http.server import ThreadingHTTPServer

from .api import Handler
from .domain import StorageError
from .store import initialize, reconcile


def main():
    parser = argparse.ArgumentParser(
        description="Run the wallet transfer API on localhost"
    )
    parser.add_argument("--db", default="dbname=wallet", help="libpq conninfo")
    parser.add_argument("--port", type=int, default=8000)
    parser.add_argument(
        "--demo", action="store_true", help="create two example wallets if absent"
    )
    parser.add_argument(
        "--check", action="store_true", help="audit the database and exit"
    )
    args = parser.parse_args()
    logging.basicConfig(level=logging.INFO)
    try:
        if args.check:
            reconcile(args.db)
            print("Ledger and wallet balances reconcile.")
            return
        initialize(args.db, args.demo)
    except StorageError as exc:
        parser.exit(1, f"{exc}\n")
    with ThreadingHTTPServer(("127.0.0.1", args.port), Handler) as server:
        server.dsn = args.db
        logging.info("Listening on http://127.0.0.1:%s", server.server_port)
        server.serve_forever()


if __name__ == "__main__":
    main()
