package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Limits devolve nil quando o administrador não mudou nada.
func (s *Store) Limits(ctx context.Context) (*cp.Limits, error) {
	return readLimits(ctx, s.pool)
}

func readLimits(ctx context.Context, db querier) (*cp.Limits, error) {
	var l cp.Limits
	err := db.QueryRow(ctx, "SELECT limits FROM platform_limits").Scan(&l)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

// SetLimits guarda os valores; nil volta aos padrões.
func (s *Store) SetLimits(ctx context.Context, l *cp.Limits, seen string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A linha pode não existir: só a trava da tabela impede que outro pedido a crie
		// entre a conferência e a gravação.
		if _, err := tx.Exec(ctx, "LOCK TABLE platform_limits IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		now, err := readLimits(ctx, tx)
		if err != nil {
			return err
		}
		if err := cp.CheckRevision(seen, now); err != nil {
			return err
		}
		if l == nil {
			_, err := tx.Exec(ctx, "DELETE FROM platform_limits")
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO platform_limits (limits) VALUES ($1)
			ON CONFLICT (id) DO UPDATE SET limits = $1, updated_at = now()`, l)
		return err
	})
}
