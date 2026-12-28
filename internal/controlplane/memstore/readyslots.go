package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) ReadySlots(context.Context) ([]cp.ReadySlot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedSlots(), nil
}

// sortedSlots são as vagas prontas da mais antiga para a mais nova; quem chama tem a trava.
func (s *Store) sortedSlots() []cp.ReadySlot {
	return slices.SortedFunc(slices.Values(s.readySlots), func(a, b cp.ReadySlot) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
}

func (s *Store) ReadySlot(_ context.Context, id string) (cp.ReadySlot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.slotIndex(id); i >= 0 {
		return s.readySlots[i], nil
	}
	return cp.ReadySlot{}, cp.ErrNotFound
}

func (s *Store) slotIndex(id string) int {
	return slices.IndexFunc(s.readySlots, func(x cp.ReadySlot) bool { return x.ID == id })
}

func (s *Store) AddReadySlot(_ context.Context, slot cp.ReadySlot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.slotIndex(slot.ID) >= 0 {
		return cp.ErrConflict
	}
	s.readySlots = append(s.readySlots, slot)
	return nil
}

func (s *Store) FinishReadySlot(_ context.Context, id, node string, at time.Time) error {
	return s.changeSlot(id, false, func(slot *cp.ReadySlot) {
		slot.State, slot.Node, slot.ReadyAt = cp.SlotReady, node, &at
	}, cp.SlotPreparing, cp.SlotAway)
}

func (s *Store) PauseReadySlot(_ context.Context, id string, at time.Time) error {
	return s.changeSlot(id, false, func(slot *cp.ReadySlot) { slot.State, slot.ReadyAt = cp.SlotAway, &at }, cp.SlotReady)
}

func (s *Store) TakeReadySlot(_ context.Context, node string, at time.Time) (cp.ReadySlot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, slot := range s.sortedSlots() {
		if slot.State == cp.SlotReady && (node == "" || slot.Node == node) {
			slot.State, slot.TakenAt = cp.SlotTaken, &at
			s.readySlots[s.slotIndex(slot.ID)] = slot
			return slot, nil
		}
	}
	return cp.ReadySlot{}, cp.ErrNotFound
}

func (s *Store) ReturnReadySlot(_ context.Context, id string) error {
	return s.changeSlot(id, true, func(slot *cp.ReadySlot) { slot.State, slot.TakenAt = cp.SlotReady, nil }, cp.SlotTaken)
}

func (s *Store) DropReadySlot(_ context.Context, id string, from cp.ReadySlotState) error {
	return s.changeSlot(id, true, func(slot *cp.ReadySlot) { slot.State = cp.SlotDropping }, from)
}

// changeSlot muda a vaga que está em um dos estados from; com free, só se nenhuma sandbox tem o id dela.
func (s *Store) changeSlot(id string, free bool, change func(*cp.ReadySlot), from ...cp.ReadySlotState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.slotIndex(id)
	if _, used := s.sandboxes[id]; i < 0 || !slices.Contains(from, s.readySlots[i].State) || free && used {
		return cp.ErrNotFound
	}
	change(&s.readySlots[i])
	return nil
}

func (s *Store) DeleteReadySlot(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readySlots = slices.DeleteFunc(s.readySlots, func(x cp.ReadySlot) bool { return x.ID == id })
	return nil
}
