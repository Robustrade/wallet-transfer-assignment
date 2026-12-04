# HTTP contract

`POST /transfers` accepts `Content-Type: application/json` and a JSON object:

```json
{"idempotencyKey":"example-1","fromWalletId":"wallet_1","toWalletId":"wallet_2","amount":100}
```

All four fields are required. Identifiers must be nonblank, have no surrounding whitespace, and be at most 128 UTF-8 bytes, with no NUL characters. Keys are opaque, case-sensitive, globally scoped, and retained indefinitely. Source and destination must differ. Amount is an integer from 1 through 9223372036854775807, in minor units of a single currency. The request body limit is 4096 bytes; unknown fields and trailing JSON are rejected. Each top-level member may appear only once, including case variants and equivalent escaped names; duplicates return 400 before any key claim. Raw JSON must be valid UTF-8, and Unicode surrogate escapes must form valid high/low pairs. Malformed Unicode returns 400 before the service is called or a key is reserved. Valid surrogate pairs and literal U+FFFD are accepted; literal backslash-u text is not interpreted as a Unicode escape. No authentication is implemented: this exercise must run on a trusted development network.

## Results

A processed transfer returns `201`:

```json
{"transferId":"<UUID>","fromWalletId":"wallet_1","toWalletId":"wallet_2","amount":100,"status":"PROCESSED"}
```

A recorded business failure returns `404` for `wallet_not_found`, or `422` for `insufficient_funds` / `balance_overflow`:

```json
{"transferId":"<UUID>","status":"FAILED","error":{"code":"insufficient_funds","message":"source wallet has insufficient funds"}}
```

Other errors have the shape `{"error":{"code":"...","message":"..."}}`:

| HTTP | Code | Meaning |
|---|---|---|
| 400 | invalid_request | Invalid fields or JSON; key is not reserved |
| 409 | idempotency_conflict | Key was used with different transfer fields |
| 413 | request_too_large | Body exceeds limit |
| 415 | unsupported_media_type | Content-Type is not application/json |
| 500 | internal_error | Unexpected failure; outcome may be unknown |
| 503 | temporarily_unavailable | Timeout, cancellation, or recognized transient database error |

Same key and same validated fields return the original status and exact body, including recorded business failures. Same key with changed fields returns 409. JSON property order and whitespace do not change the identity. Malformed requests do not claim keys. Successful responses are emitted only after commit. An error or disconnected client does not prove that a transfer failed: retry the same payload with the same key to resolve an unknown outcome. Use a new key only for a new business attempt.

Errors and successes use application/json. Routes and methods outside the contract use standard Go HTTP routing responses (404/405). Request correlation is returned in `X-Request-ID`. The endpoint is synchronous; PENDING is internal and never committed.

## Invariants

One committed outcome per key, no negative wallet balances, no destination overflow, one matching debit and credit per processed transfer, no ledger records for failed transfers, and no terminal state mutation. Opening balances are explicit seed funding; wallet balance equals opening balance plus net transfer ledger movement. No soft deletion is used.
