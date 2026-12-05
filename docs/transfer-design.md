We need to design a Wallet Transfer Service that allows money to be transferred between two wallets. It should support retries. If the same idempotencyKey comes again with the same request data, return the original result without moving money again. If the same key comes with different request data, return a conflict. The service should handle concurrent requests on the same wallets and prevent double spending. A new transfer starts as PENDING inside the database transaction and can finish as PROCESSED or FAILED. For a successful transfer, update both wallet balances and create two ledger entries, one debit and one credit, in the same transaction. For insufficient funds, save the transfer as FAILED without changing balances or adding ledger entries. If a database write fails, roll back the whole transaction so the client can retry with the same key.

System Constraint:
Wallet Balance : cannot be -ve, always >=0
Ledger-Entry : 2 entries for sucess, and each pair sums to zero, each credit must be mapping to only 1 debit record in table


DBSchema

Wallet
id - primary
name - string
balance - double - (>=0)

Transfer
id - primay key
sender_w_id - foriegn key refer from wallet id column
reciever_w_id - foriegn key refer from wallet id column
amount >0
Status (1- pending, 2- processed 3- failed) - pending default

Ledger_entry
id
w_id - foriegn key refer from wallet id column
amount >0
type (1-credit, 2- debit)


idempotency_record
id - isempotency-key primary key
t_id
t_hash - (hash of sender_w_id+reciever_w_id+amount) - this column is to directly detect if pair idemp-key + data means same request sent, handle 200/409 case

Status codes
201 - when transfer records are created/updated with status "Processed" & debit and credit in balance of wallets done
200 - when transfer record already present no new record created only bought the ex one, this is for duplicate request with same data and transfer status is "success" / "Failure"
400 - bad request error - validation failed including invalid wallet id given in request
422 - unprocessable input - Insufficient balance
409 - conflict - retry request with same indempotency-key but different payload data
425 - user hit with same request data & idempotency-key but transfer status is in - pending


Scenario 1 — Two concurrent requests with the same key, first succeeds and second replays
1. Say request 1 and request 2 both want to transfer ₹100 from W1 to W2. Both send the same idempotency key K1 and the same payload.
2. Request 1 claims K1 by inserting it in the idempotency table. Request 2 tries to insert K1 and waits for request 1’s transaction to finish.
3. Request 1 locks both wallets, checks if W1 has enough balance, debits ₹100 from W1, and credits ₹100 to W2. It adds two ledger entries, one debit and one credit, marks the transfer PROCESSED, and commits everything together.
4. Request 2 resumes after the commit. Its insert adds zero rows because K1 already exists. It reads the existing record, checks that the request signature matches, and returns the original transfer ID and 201 PROCESSED. The balances change once and only two ledger entries are created.
   
Scenario 2 — Two concurrent requests with the same key, first rolls back and second succeeds
1. Same setup. Request 1 claims K1 and request 2 waits.
2. Say request 1 updates both wallet balances, but the ledger insert fails. The whole transaction rolls back. Both balances go back to their original values, and the transfer record, ledger entries, and K1 claim from request 1 are removed by the rollback.
3. Request 2 resumes. Since request 1 rolled back, request 2’s insert can now claim K1. It checks the balances, applies the transfer, adds one debit and one credit, marks its transfer PROCESSED, and commits.
4. Request 2 gets 201 PROCESSED. Any later retry with K1 and the same payload gets request 2’s committed transfer ID.

#
Scenario
Expected result
1
First valid transfer. W1 has ₹100 and sends all ₹100 to W2 using K1.
201, one PROCESSED transfer, W1 ends at zero, W2 gains ₹100, and exactly two ledger entries reference the same transfer ID. This is to tests that spending the exact balance is allowed.

2
Sequential duplicate. The client sends K1 again with the same sender, receiver, and amount.
200, Return the original transfer ID and outcome. No wallet balance or ledger change.

3
Simultaneous duplicate. Two requests send K1 with identical data before either commits.
Only one claims the key and executes. If it commits, both callers can receive the same transfer ID. If it rolls back, the waiting request can claim the key.

4
Same key, changed payload. Reuse K1 with a different amount, sender, or receiver. Also test two conflicting payloads arriving simultaneously.
Once one payload commits under K1, the other gets 409. At most one payload can move money.

5
Different keys, identical payload. The client intentionally sends ₹100 to the same recipient twice using K1 and K2.
With sufficient funds, both succeed with different transfer IDs.

6
Insufficient funds, then top-up. W1 has ₹50, tries to send ₹100 with K1, then receives more funds and retries K1.
Under the proposed contract, persist FAILED / INSUFFICIENT_FUNDS and return 422, with zero posted ledger entries. Retrying K1 replays that failure. A new intentional attempt uses K2.

2. Different transfers running concurrently
#
Scenario
Expected result
7
Same sender, insufficient for both. W1 has ₹100. Concurrent requests send ₹80 to W2 and ₹80 to W3 with different keys.
Exactly one succeeds, W1 ends at ₹20, and only the successful recipient gains ₹80. This is your essential double-spend test.

8
Same sender, enough for both. Repeat scenario 7 with ₹160 in W1.
Both succeed. W1 ends at zero, each recipient gains ₹80, and there are four ledger entries across two transfers.

9
Same recipient. W1 sends ₹30 to W2 while W3 sends ₹50 to W2.
W2 gains ₹80, W1 loses ₹30, and W3 loses ₹50. In your scenario 3, the first transfer updates W1 and W2. W3 changes only when its own transfer executes.

10
Opposite directions. W1 sends to W2 while W2 sends to W1. Both have sufficient funds.
Both can complete. Acquire both wallet locks in the same wallet-ID order for every transfer. Request arrival time does not determine lock order. Ordinary reads can still see a committed version while a writer holds a row lock. www.postgresql.org

Your scenarios 4 and 5 are combinations of replay and shared-wallet concurrency. Keep one combined test if you want to verify that replaying a terminal transfer leaves an unrelated transfer unaffected. The replay can return the saved outcome without taking wallet balance locks.

3. Failures, retries, and validation
#
Scenario
Expected result
11
A write fails before commit. Force an error after the debit, after the credit, or after the first ledger insert.
Roll back the entire database transaction. Both wallets retain their prior balances, zero ledger entries survive, and the rolled-back key claim disappears. Retry with the same key.

12
Commit succeeds, but the HTTP response is lost. The service may even restart before the client retries.
Retrying the same key returns the durable transfer ID and outcome. No second debit.

13
Connection drops during COMMIT. The service cannot tell whether PostgreSQL committed.
Treat the outcome as unknown. Do not record a definitive failure or tell the client to generate a fresh key. A same-key retry safely resolves either outcome.

14
A lock wait times out or the database aborts the transaction.
A confirmed rollback leaves no partial transfer. Treat this as a retryable technical failure and preserve the key for the retry.

15
Invalid input or wallet. Cover missing key, zero or negative amount, amount outside the supported range, same sender and receiver, and nonexistent sender or receiver.
Return the documented error, with no balance or ledger changes. Define whether each rejection consumes the key. For malformed input, I’d validate before claiming it.