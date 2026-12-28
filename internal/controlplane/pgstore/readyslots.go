package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const readySlotCols = "id, state, node, config, created_at, ready_at, taken_at"

func (s *Store) ReadySlots(ctx context.Context) ([]cp.ReadySlot, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+readySlotCols+" FROM ready_slots ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.ReadySlot])
}

func (s *Store) ReadySlot(ctx context.Context, id string) (cp.ReadySlot, error) {
	return s.oneReadySlot(ctx, "SELECT "+readySlotCols+" FROM ready_slots WHERE id = $1", id)
}

func (s *Store) AddReadySlot(ctx context.Context, slot cp.ReadySlot) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO ready_slots ("+readySlotCols+") VALUES ($1, $2, $3, $4, $5, $6, $7)",
		slot.ID, slot.State, slot.Node, slot.Config, slot.CreatedAt, slot.ReadyAt, slot.TakenAt)
	return mapErr(err)
}

func (s *Store) FinishReadySlot(ctx context.Context, id, node string, at time.Time) error {
	return s.changeOne(ctx, "UPDATE ready_slots SET state = 'ready', node = $2, ready_at = $3 WHERE id = $1 AND state IN ('preparing', 'away')", id, node, at)
}

func (s *Store) PauseReadySlot(ctx context.Context, id string, at time.Time) error {
	return s.changeOne(ctx, "UPDATE ready_slots SET state = 'away', ready_at = $2 WHERE id = $1 AND state = 'ready'", id, at)
}

func (s *Store) TakeReadySlot(ctx context.Context, node string, at time.Time) (cp.ReadySlot, error) {
	// SKIP LOCKED: duas criações ao mesmo tempo pegam vagas diferentes, também de réplicas
	// diferentes.
	return s.oneReadySlot(ctx, `UPDATE ready_slots SET state = 'taken', taken_at = $2 WHERE id = (
			SELECT id FROM ready_slots WHERE state = 'ready' AND ($1 = '' OR node = $1)
			ORDER BY created_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+readySlotCols, node, at)
}

func (s *Store) ReturnReadySlot(ctx context.Context, id string) error {
	return s.changeOne(ctx, `UPDATE ready_slots SET state = 'ready', taken_at = NULL WHERE id = $1 AND state = 'taken'
		AND NOT EXISTS (SELECT 1 FROM sandboxes WHERE sandboxes.id = ready_slots.id)`, id)
}

func (s *Store) DropReadySlot(ctx context.Context, id string, from cp.ReadySlotState) error {
	return s.changeOne(ctx, `UPDATE ready_slots SET state = 'dropping' WHERE id = $1 AND state = $2
		AND NOT EXISTS (SELECT 1 FROM sandboxes WHERE sandboxes.id = ready_slots.id)`, id, from)
}

func (s *Store) DeleteReadySlot(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM ready_slots WHERE id = $1", id)
	return err
}

func (s *Store) oneReadySlot(ctx context.Context, sql string, args ...any) (cp.ReadySlot, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return cp.ReadySlot{}, err
	}
	slot, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[cp.ReadySlot])
	return slot, mapErr(err)
}
