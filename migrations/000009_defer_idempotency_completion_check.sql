CREATE CONSTRAINT TRIGGER idempotency_record_completion_required
AFTER INSERT OR UPDATE ON idempotency_records
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW
EXECUTE FUNCTION ensure_idempotency_record_completed();
