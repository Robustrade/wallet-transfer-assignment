-- Demo data: 10 customers, their INR wallets and bank accounts, and 10 PROCESSED
-- transfers with their ledger. `make seed` applies this file once, in one transaction.

-- Customers
INSERT INTO customers (customer_id, name, email, phone) VALUES
    ('01a23da9-a8be-7235-b909-9c517895f323', 'Arjun Sharma', 'arjun.sharma@example.com', '+919876540001'),
    ('01a23da9-a8be-7a94-bab8-e8c2dc7a158e', 'Priya Nair', 'priya.nair@example.com', '+919876540002'),
    ('01a23da9-a8be-7383-96ca-c05364bc6639', 'Rahul Menon', 'rahul.menon@example.com', '+919876540003'),
    ('01a23da9-a8be-7701-b352-431a744e6023', 'Sneha Iyer', 'sneha.iyer@example.com', '+919876540004'),
    ('01a23da9-a8bf-70a4-a595-7b864f2147f4', 'Vikram Reddy', 'vikram.reddy@example.com', '+919876540005'),
    ('01a23da9-a8bf-742b-ac1b-e2475fa9ac36', 'Ananya Gupta', 'ananya.gupta@example.com', '+919876540006'),
    ('01a23da9-a8bf-7ca7-afb8-623503a7ae1a', 'Karthik Subramanian', 'karthik.subramanian@example.com', '+919876540007'),
    ('01a23da9-a8bf-7e00-a601-dd8af15bd346', 'Meera Krishnan', 'meera.krishnan@example.com', '+919876540008'),
    ('01a23da9-a8bf-7972-a13f-1dc0eb8fd045', 'Aditya Verma', 'aditya.verma@example.com', '+919876540009'),
    ('01a23da9-a8bf-7592-9d3a-7c1a691f285a', 'Divya Patel', 'divya.patel@example.com', '+919876540010');

-- Wallets: every wallet started at 5,000,000 paise (Rs 50,000); balances below
-- are after the 10 transfers
INSERT INTO accounts (account_id, customer_id, balance, currency, status) VALUES
    ('01a23da9-a8bf-724e-b3ba-30a3392bc201', '01a23da9-a8be-7235-b909-9c517895f323', 4900000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-7962-ab07-ce39d866ac3c', '01a23da9-a8be-7a94-bab8-e8c2dc7a158e', 5125000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-7ddb-a750-1a4b9186a11f', '01a23da9-a8be-7383-96ca-c05364bc6639', 4625000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-795a-ae6e-3c15e9b536be', '01a23da9-a8be-7701-b352-431a744e6023', 5425000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-7bb2-b425-312a213a7bf2', '01a23da9-a8bf-70a4-a595-7b864f2147f4', 4755000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-770f-a4d8-49c3e325051a', '01a23da9-a8bf-742b-ac1b-e2475fa9ac36', 5140000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-7574-a0c7-4e57735f11d9', '01a23da9-a8bf-7ca7-afb8-623503a7ae1a', 5085000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-76ea-90f2-3a463a9bf5ca', '01a23da9-a8bf-7e00-a601-dd8af15bd346', 4685000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-751d-a429-11408a25a370', '01a23da9-a8bf-7972-a13f-1dc0eb8fd045', 5190000, 'INR', 'ACTIVE'),
    ('01a23da9-a8bf-7cb1-94a8-442dc80e8d3b', '01a23da9-a8bf-7592-9d3a-7c1a691f285a', 5070000, 'INR', 'ACTIVE');

-- Customer bank accounts (fictional account numbers)
INSERT INTO customer_bank_accounts (bank_account_id, customer_id, bank_name, account_number_last4) VALUES
    ('01a23da9-a8bf-71d1-84df-0cc0f8931a9a', '01a23da9-a8be-7235-b909-9c517895f323', 'HDFC Bank', '1001'),
    ('01a23da9-a8bf-7819-9429-e580dfa61b46', '01a23da9-a8be-7a94-bab8-e8c2dc7a158e', 'ICICI Bank', '2002'),
    ('01a23da9-a8bf-7e30-946c-06c70c7a55e8', '01a23da9-a8be-7383-96ca-c05364bc6639', 'State Bank of India', '3003'),
    ('01a23da9-a8bf-726a-9516-565b122ddfdf', '01a23da9-a8be-7701-b352-431a744e6023', 'Axis Bank', '4004'),
    ('01a23da9-a8bf-7bad-9ecf-f6d9e0015188', '01a23da9-a8bf-70a4-a595-7b864f2147f4', 'Kotak Mahindra Bank', '5005'),
    ('01a23da9-a8bf-7a66-8add-6e0f622afb72', '01a23da9-a8bf-742b-ac1b-e2475fa9ac36', 'IndusInd Bank', '6006'),
    ('01a23da9-a8bf-7301-8a0c-db0c8082eb2a', '01a23da9-a8bf-7ca7-afb8-623503a7ae1a', 'IDFC FIRST Bank', '7007'),
    ('01a23da9-a8bf-7600-88d8-84860d89a5b8', '01a23da9-a8bf-7e00-a601-dd8af15bd346', 'Federal Bank', '8008'),
    ('01a23da9-a8bf-7c8a-9fe5-00eaf3632057', '01a23da9-a8bf-7972-a13f-1dc0eb8fd045', 'Canara Bank', '9009'),
    ('01a23da9-a8bf-78da-be53-f88352c913c8', '01a23da9-a8bf-7592-9d3a-7c1a691f285a', 'Bank of Baroda', '1010');

-- Transfers: each customer pays the next one, amounts in paise. They are created
-- PENDING and marked PROCESSED at the end, once their ledger entries exist
INSERT INTO transactions (transaction_id, source_account_id, destination_account_id, amount, currency, status, idempotency_key) VALUES
    ('01a23da9-a8bf-7fd3-b273-32263aba11fb', '01a23da9-a8bf-724e-b3ba-30a3392bc201', '01a23da9-a8bf-7962-ab07-ce39d866ac3c', 250000, 'INR', 'PENDING', 'idem-wallet-001'),
    ('01a23da9-a8bf-7a79-aa1a-9dd12c73f263', '01a23da9-a8bf-7962-ab07-ce39d866ac3c', '01a23da9-a8bf-7ddb-a750-1a4b9186a11f', 125000, 'INR', 'PENDING', 'idem-wallet-002'),
    ('01a23da9-a8bf-767b-99a2-57eab9e061ea', '01a23da9-a8bf-7ddb-a750-1a4b9186a11f', '01a23da9-a8bf-795a-ae6e-3c15e9b536be', 500000, 'INR', 'PENDING', 'idem-wallet-003'),
    ('01a23da9-a8bf-7fa7-a5cd-2bb8eb97128b', '01a23da9-a8bf-795a-ae6e-3c15e9b536be', '01a23da9-a8bf-7bb2-b425-312a213a7bf2', 75000, 'INR', 'PENDING', 'idem-wallet-004'),
    ('01a23da9-a8bf-77b3-8974-98b734140620', '01a23da9-a8bf-7bb2-b425-312a213a7bf2', '01a23da9-a8bf-770f-a4d8-49c3e325051a', 320000, 'INR', 'PENDING', 'idem-wallet-005'),
    ('01a23da9-a8bf-7e80-9031-73efa55cee34', '01a23da9-a8bf-770f-a4d8-49c3e325051a', '01a23da9-a8bf-7574-a0c7-4e57735f11d9', 180000, 'INR', 'PENDING', 'idem-wallet-006'),
    ('01a23da9-a8bf-7a98-94e4-498b0f9416dc', '01a23da9-a8bf-7574-a0c7-4e57735f11d9', '01a23da9-a8bf-76ea-90f2-3a463a9bf5ca', 95000, 'INR', 'PENDING', 'idem-wallet-007'),
    ('01a23da9-a8bf-78e4-97b6-db47be357f78', '01a23da9-a8bf-76ea-90f2-3a463a9bf5ca', '01a23da9-a8bf-751d-a429-11408a25a370', 410000, 'INR', 'PENDING', 'idem-wallet-008'),
    ('01a23da9-a8bf-772b-9d13-5235626bbe1b', '01a23da9-a8bf-751d-a429-11408a25a370', '01a23da9-a8bf-7cb1-94a8-442dc80e8d3b', 220000, 'INR', 'PENDING', 'idem-wallet-009'),
    ('01a23da9-a8bf-79ba-9cb1-2162882f408b', '01a23da9-a8bf-7cb1-94a8-442dc80e8d3b', '01a23da9-a8bf-724e-b3ba-30a3392bc201', 150000, 'INR', 'PENDING', 'idem-wallet-010');

-- Ledger headers, one per transfer
INSERT INTO ledger_transactions (ledger_transaction_id, transaction_id) VALUES
    ('01a23da9-a8bf-7ee9-8488-03c86218e944', '01a23da9-a8bf-7fd3-b273-32263aba11fb'),
    ('01a23da9-a8bf-7b24-8298-4500e2c2e4fe', '01a23da9-a8bf-7a79-aa1a-9dd12c73f263'),
    ('01a23da9-a8bf-7013-ab52-b3dc377dd380', '01a23da9-a8bf-767b-99a2-57eab9e061ea'),
    ('01a23da9-a8bf-7364-a3a8-23da68911a33', '01a23da9-a8bf-7fa7-a5cd-2bb8eb97128b'),
    ('01a23da9-a8bf-7d71-a8b2-e323df94927f', '01a23da9-a8bf-77b3-8974-98b734140620'),
    ('01a23da9-a8bf-7137-9076-e5dbefabcce1', '01a23da9-a8bf-7e80-9031-73efa55cee34'),
    ('01a23da9-a8bf-7a7f-a2e5-45dc750603fc', '01a23da9-a8bf-7a98-94e4-498b0f9416dc'),
    ('01a23da9-a8bf-736c-84b7-0f629da40783', '01a23da9-a8bf-78e4-97b6-db47be357f78'),
    ('01a23da9-a8bf-7bb5-a76d-51f632a477a7', '01a23da9-a8bf-772b-9d13-5235626bbe1b'),
    ('01a23da9-a8bf-748e-9ea1-3b3540deb2f6', '01a23da9-a8bf-79ba-9cb1-2162882f408b');

-- Ledger entries: a DEBIT of the source and a CREDIT of the destination per transfer
INSERT INTO ledger_entries (ledger_entry_id, ledger_transaction_id, account_id, entry_type, amount, currency) VALUES
    ('01a23da9-a8bf-75c7-9f7c-7fb91608cda8', '01a23da9-a8bf-7ee9-8488-03c86218e944', '01a23da9-a8bf-724e-b3ba-30a3392bc201', 'DEBIT', 250000, 'INR'),
    ('01a23da9-a8bf-764c-9deb-b850716997d6', '01a23da9-a8bf-7ee9-8488-03c86218e944', '01a23da9-a8bf-7962-ab07-ce39d866ac3c', 'CREDIT', 250000, 'INR'),
    ('01a23da9-a8bf-74a2-ba8e-c5ee4b9613c7', '01a23da9-a8bf-7b24-8298-4500e2c2e4fe', '01a23da9-a8bf-7962-ab07-ce39d866ac3c', 'DEBIT', 125000, 'INR'),
    ('01a23da9-a8bf-7713-8009-5277df80c7ab', '01a23da9-a8bf-7b24-8298-4500e2c2e4fe', '01a23da9-a8bf-7ddb-a750-1a4b9186a11f', 'CREDIT', 125000, 'INR'),
    ('01a23da9-a8bf-79bd-a5b1-6083c89852ef', '01a23da9-a8bf-7013-ab52-b3dc377dd380', '01a23da9-a8bf-7ddb-a750-1a4b9186a11f', 'DEBIT', 500000, 'INR'),
    ('01a23da9-a8bf-791d-84eb-574faa243561', '01a23da9-a8bf-7013-ab52-b3dc377dd380', '01a23da9-a8bf-795a-ae6e-3c15e9b536be', 'CREDIT', 500000, 'INR'),
    ('01a23da9-a8bf-7265-9f74-c3c7b683f59e', '01a23da9-a8bf-7364-a3a8-23da68911a33', '01a23da9-a8bf-795a-ae6e-3c15e9b536be', 'DEBIT', 75000, 'INR'),
    ('01a23da9-a8bf-7d51-994e-53cdd28a99d1', '01a23da9-a8bf-7364-a3a8-23da68911a33', '01a23da9-a8bf-7bb2-b425-312a213a7bf2', 'CREDIT', 75000, 'INR'),
    ('01a23da9-a8bf-74af-8410-756b6ccb83d6', '01a23da9-a8bf-7d71-a8b2-e323df94927f', '01a23da9-a8bf-7bb2-b425-312a213a7bf2', 'DEBIT', 320000, 'INR'),
    ('01a23da9-a8bf-7b3d-a5f9-9e16fe45eca6', '01a23da9-a8bf-7d71-a8b2-e323df94927f', '01a23da9-a8bf-770f-a4d8-49c3e325051a', 'CREDIT', 320000, 'INR'),
    ('01a23da9-a8bf-7783-afc4-2545e4d09b36', '01a23da9-a8bf-7137-9076-e5dbefabcce1', '01a23da9-a8bf-770f-a4d8-49c3e325051a', 'DEBIT', 180000, 'INR'),
    ('01a23da9-a8bf-725b-aa43-fa82952c7e43', '01a23da9-a8bf-7137-9076-e5dbefabcce1', '01a23da9-a8bf-7574-a0c7-4e57735f11d9', 'CREDIT', 180000, 'INR'),
    ('01a23da9-a8bf-7540-8110-e1182758165c', '01a23da9-a8bf-7a7f-a2e5-45dc750603fc', '01a23da9-a8bf-7574-a0c7-4e57735f11d9', 'DEBIT', 95000, 'INR'),
    ('01a23da9-a8bf-727e-9388-0ec9dab22850', '01a23da9-a8bf-7a7f-a2e5-45dc750603fc', '01a23da9-a8bf-76ea-90f2-3a463a9bf5ca', 'CREDIT', 95000, 'INR'),
    ('01a23da9-a8bf-73e8-a2d6-9a643c64bed9', '01a23da9-a8bf-736c-84b7-0f629da40783', '01a23da9-a8bf-76ea-90f2-3a463a9bf5ca', 'DEBIT', 410000, 'INR'),
    ('01a23da9-a8bf-764c-a4cb-4fecc52b86ed', '01a23da9-a8bf-736c-84b7-0f629da40783', '01a23da9-a8bf-751d-a429-11408a25a370', 'CREDIT', 410000, 'INR'),
    ('01a23da9-a8bf-7387-9b61-6f9d7b048050', '01a23da9-a8bf-7bb5-a76d-51f632a477a7', '01a23da9-a8bf-751d-a429-11408a25a370', 'DEBIT', 220000, 'INR'),
    ('01a23da9-a8bf-7718-9cba-23c2ca43650c', '01a23da9-a8bf-7bb5-a76d-51f632a477a7', '01a23da9-a8bf-7cb1-94a8-442dc80e8d3b', 'CREDIT', 220000, 'INR'),
    ('01a23da9-a8bf-73e0-a88d-fd7e310f49ed', '01a23da9-a8bf-748e-9ea1-3b3540deb2f6', '01a23da9-a8bf-7cb1-94a8-442dc80e8d3b', 'DEBIT', 150000, 'INR'),
    ('01a23da9-a8bf-7149-ab5e-532e047d501f', '01a23da9-a8bf-748e-9ea1-3b3540deb2f6', '01a23da9-a8bf-724e-b3ba-30a3392bc201', 'CREDIT', 150000, 'INR');

-- Idempotency keys of the requests that made the transfers
INSERT INTO idempotency_keys (idempotency_id, customer_id, idempotency_key, request_hash, transaction_id, response_status, response_body) VALUES
    ('01a23da9-a8bf-7bbd-9645-7720381851f8', '01a23da9-a8be-7235-b909-9c517895f323', 'idem-wallet-001', repeat(md5('request-001'), 2), '01a23da9-a8bf-7fd3-b273-32263aba11fb', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-72b3-a896-87b1e33e84b8', '01a23da9-a8be-7a94-bab8-e8c2dc7a158e', 'idem-wallet-002', repeat(md5('request-002'), 2), '01a23da9-a8bf-7a79-aa1a-9dd12c73f263', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-7b65-8dfe-27bfe74efc21', '01a23da9-a8be-7383-96ca-c05364bc6639', 'idem-wallet-003', repeat(md5('request-003'), 2), '01a23da9-a8bf-767b-99a2-57eab9e061ea', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-7257-a83a-2e2447b55a61', '01a23da9-a8be-7701-b352-431a744e6023', 'idem-wallet-004', repeat(md5('request-004'), 2), '01a23da9-a8bf-7fa7-a5cd-2bb8eb97128b', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-75ed-bc72-791e8942b708', '01a23da9-a8bf-70a4-a595-7b864f2147f4', 'idem-wallet-005', repeat(md5('request-005'), 2), '01a23da9-a8bf-77b3-8974-98b734140620', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-72a9-8fc8-5d8584101034', '01a23da9-a8bf-742b-ac1b-e2475fa9ac36', 'idem-wallet-006', repeat(md5('request-006'), 2), '01a23da9-a8bf-7e80-9031-73efa55cee34', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-78f0-be3a-388550fb6290', '01a23da9-a8bf-7ca7-afb8-623503a7ae1a', 'idem-wallet-007', repeat(md5('request-007'), 2), '01a23da9-a8bf-7a98-94e4-498b0f9416dc', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-73a6-9d0e-9e64c426a1ec', '01a23da9-a8bf-7e00-a601-dd8af15bd346', 'idem-wallet-008', repeat(md5('request-008'), 2), '01a23da9-a8bf-78e4-97b6-db47be357f78', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-7e76-9a7e-6bdf11947096', '01a23da9-a8bf-7972-a13f-1dc0eb8fd045', 'idem-wallet-009', repeat(md5('request-009'), 2), '01a23da9-a8bf-772b-9d13-5235626bbe1b', 200, '{"status":"PROCESSED","message":"Transfer successful"}'),
    ('01a23da9-a8bf-7a48-9f49-7d0e8483eb3d', '01a23da9-a8bf-7592-9d3a-7c1a691f285a', 'idem-wallet-010', repeat(md5('request-010'), 2), '01a23da9-a8bf-79ba-9cb1-2162882f408b', 200, '{"status":"PROCESSED","message":"Transfer successful"}');

-- Every transfer now has its ledger: the commit-time check in
-- transactions_check_ledger verifies each one.
UPDATE transactions SET status = 'PROCESSED' WHERE idempotency_key LIKE 'idem-wallet-%';
