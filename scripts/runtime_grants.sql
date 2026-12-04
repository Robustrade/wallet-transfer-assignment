-- Apply as the schema owner, passing psql variables schema and runtime_role.
-- The target role must be a fresh non-owner, non-superuser role with no broader
-- inherited privileges. Do not grant it membership of the migration owner.
BEGIN;
GRANT USAGE ON SCHEMA :"schema" TO :"runtime_role";
GRANT SELECT ON :"schema".wallets, :"schema".transfers,
 :"schema".ledger_entries, :"schema".idempotency_records TO :"runtime_role";
GRANT INSERT ON :"schema".transfers, :"schema".ledger_entries,
 :"schema".idempotency_records TO :"runtime_role";
GRANT UPDATE (balance) ON :"schema".wallets TO :"runtime_role";
GRANT UPDATE (status, failure_code) ON :"schema".transfers TO :"runtime_role";
GRANT UPDATE (transfer_id, response_status, response_body)
 ON :"schema".idempotency_records TO :"runtime_role";
GRANT USAGE ON SEQUENCE :"schema".ledger_entries_id_seq TO :"runtime_role";
COMMIT;
