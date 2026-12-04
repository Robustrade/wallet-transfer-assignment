import re
from dataclasses import dataclass


MAX_AMOUNT = 2**63 - 1
FIELDS = {"idempotencyKey", "fromWalletId", "toWalletId", "amount"}


@dataclass(frozen=True)
class Request:
    key: str
    source: str
    destination: str
    amount: int

    @classmethod
    def parse(cls, data):
        if not isinstance(data, dict) or data.keys() != FIELDS:
            raise ValueError("invalid_fields")
        for field in ("idempotencyKey", "fromWalletId", "toWalletId"):
            if not isinstance(data[field], str) or not re.fullmatch(
                "[!-~]{1,128}", data[field]
            ):
                raise ValueError("invalid_identifier")
        amount = data["amount"]
        if type(amount) is not int or not 1 <= amount <= MAX_AMOUNT:
            raise ValueError("invalid_amount")
        if data["fromWalletId"] == data["toWalletId"]:
            raise ValueError("same_wallet")
        return cls(
            data["idempotencyKey"], data["fromWalletId"], data["toWalletId"], amount
        )

    def rejection(self, balances):
        if self.source not in balances or self.destination not in balances:
            return "wallet_not_found"
        if balances[self.source] < self.amount:
            return "insufficient_funds"
        if balances[self.destination] > MAX_AMOUNT - self.amount:
            return "balance_overflow"
        return None


@dataclass(frozen=True)
class Processed:
    transfer_id: str


@dataclass(frozen=True)
class Failed:
    transfer_id: str
    reason: str


@dataclass(frozen=True)
class KeyConflict:
    pass


@dataclass(frozen=True)
class SavedTransfer:
    command: Request
    outcome: Processed | Failed


class StorageError(Exception):
    pass


class StorageBusy(StorageError):
    pass
