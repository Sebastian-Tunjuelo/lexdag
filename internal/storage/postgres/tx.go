package postgres

import (
	"context"
	"fmt"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WithTenantTx abre una transacción multi-tenant con alcance estricto app.org_id
// mediante SELECT set_config('app.org_id', $1, true) (nunca SET LOCAL ... = $1).
func WithTenantTx(ctx context.Context, pool *pgxpool.Pool, orgID uuid.UUID, fn func(ctx context.Context, q *db.Queries) error) error {
	if pool == nil {
		return fmt.Errorf("%w: pool nulo", ErrInvalidOrgID)
	}
	if orgID == uuid.Nil {
		return ErrInvalidOrgID
	}
	if fn == nil {
		return nil
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: error al iniciar transacción tenant: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if _, err := tx.Exec(ctx, `SELECT set_config('app.org_id', $1, true)`, orgID.String()); err != nil {
		return fmt.Errorf("postgres: error al fijar app.org_id: %w", err)
	}

	if err := fn(ctx, db.New(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: error al confirmar transacción tenant: %w", err)
	}
	return nil
}
