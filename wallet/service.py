from . import store
from .domain import Failed, KeyConflict, Processed, Request, SavedTransfer


def replay(saved: SavedTransfer, command: Request):
    return saved.outcome if saved.command == command else KeyConflict()


def transfer(dsn: str, command: Request) -> Processed | Failed | KeyConflict:
    """Execute command at most once per idempotency key, in one transaction.

    Claim the key. If it is taken, replay the committed owner without touching a
    wallet lock. Otherwise lock both wallets, let the domain decide, settle and
    commit. The outcome is returned only after COMMIT succeeds.
    """
    with store.transaction(dsn) as db:
        transfer_id = store.claim(db, command)
        if transfer_id is None:
            return replay(store.lookup(db, command.key), command)
        reason = command.rejection(store.lock_balances(db, command))
        store.settle(db, transfer_id, command, reason)
    return Processed(transfer_id) if reason is None else Failed(transfer_id, reason)
