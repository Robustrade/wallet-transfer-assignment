import os
from uuid import uuid4

import psycopg
from psycopg import sql

from wallet import store

# A role that may CREATE SCHEMA in this database. CI sets it. An unreachable
# server fails the suite instead of skipping it, so CI can't pass on no tests.
ADMIN_DSN = os.environ.get("WALLET_TEST_DSN", "dbname=postgres")


def fresh_schema(test) -> str:
    """Create an empty schema for this test, drop it afterwards, and return a conninfo that uses it.

    The schema's own guards refuse TRUNCATE and DELETE, so each test needs a
    fresh namespace. DROP SCHEMA ... CASCADE fires none of those triggers.
    """
    name = "t_" + uuid4().hex[:12]
    with psycopg.connect(ADMIN_DSN, autocommit=True) as admin:
        admin.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(name)))
    dsn = psycopg.conninfo.make_conninfo(
        ADMIN_DSN, application_name=name, options=f"-c search_path={name}"
    )
    test.addCleanup(_drop, name, dsn)
    return dsn


def _drop(name, dsn):
    # Close the connections the store pooled for this test before dropping.
    pool = store._pools.pop(dsn, None)
    while pool is not None and not pool.empty():
        conn = pool.get_nowait()
        if conn is not None:
            conn.close()
    with psycopg.connect(ADMIN_DSN, autocommit=True) as admin:
        admin.execute(
            "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = %s",
            (name,),
        )
        admin.execute(sql.SQL("DROP SCHEMA {} CASCADE").format(sql.Identifier(name)))
