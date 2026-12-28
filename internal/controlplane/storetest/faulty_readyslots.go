package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) ReadySlots(ctx context.Context) ([]cp.ReadySlot, error) {
	return query(f, "ReadySlots", func() ([]cp.ReadySlot, error) { return f.Store.ReadySlots(ctx) })
}

func (f *Faulty) ReadySlot(ctx context.Context, id string) (cp.ReadySlot, error) {
	return query(f, "ReadySlot", func() (cp.ReadySlot, error) { return f.Store.ReadySlot(ctx, id) })
}

func (f *Faulty) AddReadySlot(ctx context.Context, slot cp.ReadySlot) error {
	return run(f, "AddReadySlot", func() error { return f.Store.AddReadySlot(ctx, slot) })
}

func (f *Faulty) FinishReadySlot(ctx context.Context, id, node string, at time.Time) error {
	return run(f, "FinishReadySlot", func() error { return f.Store.FinishReadySlot(ctx, id, node, at) })
}

func (f *Faulty) PauseReadySlot(ctx context.Context, id string, at time.Time) error {
	return run(f, "PauseReadySlot", func() error { return f.Store.PauseReadySlot(ctx, id, at) })
}

func (f *Faulty) TakeReadySlot(ctx context.Context, node string, at time.Time) (cp.ReadySlot, error) {
	return query(f, "TakeReadySlot", func() (cp.ReadySlot, error) { return f.Store.TakeReadySlot(ctx, node, at) })
}

func (f *Faulty) ReturnReadySlot(ctx context.Context, id string) error {
	return run(f, "ReturnReadySlot", func() error { return f.Store.ReturnReadySlot(ctx, id) })
}

func (f *Faulty) DropReadySlot(ctx context.Context, id string, from cp.ReadySlotState) error {
	return run(f, "DropReadySlot", func() error { return f.Store.DropReadySlot(ctx, id, from) })
}

func (f *Faulty) DeleteReadySlot(ctx context.Context, id string) error {
	return run(f, "DeleteReadySlot", func() error { return f.Store.DeleteReadySlot(ctx, id) })
}
