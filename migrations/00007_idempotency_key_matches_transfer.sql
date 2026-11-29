-- An idempotency record points at the transfer its request produced, and
-- that transfer was created under the same key. Only the test invariants
-- checked this: the database would accept a record for key k1 that points
-- at a transfer created under k2, so a retry of k1 would replay someone
-- else's transfer.
--
-- A composite foreign key now ties (transfer_id, key) to the transfer's
-- (id, idempotency_key). MATCH SIMPLE (the default) skips the check when
-- transfer_id is NULL, which is how outcomes without a transfer, such as a
-- currency mismatch, are stored. The single-column FK and the UNIQUE on
-- transfer_id from 00001 stay as they are.
--
-- On a database that already holds a mismatched record, this migration
-- fails and goose stops here; that row is exactly the corruption being
-- ruled out, so it needs fixing by hand first. The service always creates
-- a transfer under its request's own key, so it never writes such a row.
-- On a large live table one would add the constraints with NOT VALID /
-- VALIDATE and CREATE UNIQUE INDEX CONCURRENTLY to avoid a long lock; at
-- this project's size a plain ALTER is fine.

-- +goose Up
-- The composite FK needs a unique target. id alone is already unique, so
-- this adds no rule of its own; it costs one more index entry per transfer.
ALTER TABLE transfers
    ADD CONSTRAINT transfers_id_idempotency_key_key UNIQUE (id, idempotency_key);

ALTER TABLE idempotency_records
    ADD CONSTRAINT idempotency_records_transfer_key_fk
    FOREIGN KEY (transfer_id, key) REFERENCES transfers (id, idempotency_key) ON DELETE RESTRICT;

-- +goose Down
ALTER TABLE idempotency_records DROP CONSTRAINT idempotency_records_transfer_key_fk;
ALTER TABLE transfers DROP CONSTRAINT transfers_id_idempotency_key_key;
