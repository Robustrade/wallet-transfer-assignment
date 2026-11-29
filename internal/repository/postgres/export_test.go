package postgres

import "context"

// Exec runs raw SQL inside the unit of work. Test-only: production code
// goes through the typed repository methods.
func (t *Tx) Exec(ctx context.Context, sql string, args ...any) error {
	_, err := t.tx.Exec(ctx, sql, args...)
	return err
}
