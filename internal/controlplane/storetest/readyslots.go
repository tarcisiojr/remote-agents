package storetest

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testReadySlots(t *testing.T, s cp.Store) {
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	check := func(what string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("%s: %v, esperado %v", what, err, want)
		}
	}
	stateOf := func(id string) cp.ReadySlotState {
		t.Helper()
		slot, err := s.ReadySlot(ctx, id)
		check("lendo "+id, err, nil)
		return slot.State
	}
	for i, id := range []string{"sbx-a", "sbx-b", "sbx-c"} {
		check("criar", s.AddReadySlot(ctx, cp.ReadySlot{ID: id, State: cp.SlotPreparing, Config: "x", CreatedAt: at.Add(time.Duration(i) * time.Minute)}), nil)
	}
	check("o id é único", s.AddReadySlot(ctx, cp.ReadySlot{ID: "sbx-a", State: cp.SlotPreparing, CreatedAt: at}), cp.ErrConflict)
	_, err := s.TakeReadySlot(ctx, "", at)
	check("a que ainda se prepara não é tomada", err, cp.ErrNotFound)
	check("pronta", s.FinishReadySlot(ctx, "sbx-b", "no-1", at), nil)
	check("pronta", s.FinishReadySlot(ctx, "sbx-a", "no-2", at), nil)
	check("só uma vez", s.FinishReadySlot(ctx, "sbx-a", "no-9", at), cp.ErrNotFound)

	check("parou de responder", s.PauseReadySlot(ctx, "sbx-a", at), nil)
	check("já não estava pronta", s.PauseReadySlot(ctx, "sbx-a", at), cp.ErrNotFound)
	_, err = s.TakeReadySlot(ctx, "no-2", at)
	check("a que não responde não é tomada", err, cp.ErrNotFound)
	check("voltou", s.FinishReadySlot(ctx, "sbx-a", "no-2", at), nil)

	_, err = s.TakeReadySlot(ctx, "no-3", at)
	check("nenhuma no nó", err, cp.ErrNotFound)
	onNode, err := s.TakeReadySlot(ctx, "no-1", at)
	if err != nil || onNode.ID != "sbx-b" || onNode.State != cp.SlotTaken || onNode.TakenAt == nil || !onNode.TakenAt.Equal(at) {
		t.Fatalf("a do nó pedido: %+v %v", onNode, err)
	}
	oldest, err := s.TakeReadySlot(ctx, "", at)
	if err != nil || oldest.ID != "sbx-a" || oldest.Node != "no-2" || oldest.Config != "x" || oldest.ReadyAt == nil {
		t.Fatalf("a mais antiga: %+v %v", oldest, err)
	}

	// A criação recusada devolve a vaga; com a sandbox no banco, os discos são dela.
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "vagas|ana", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	check("pessoa", err, nil)
	check("sandbox", s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-a", OwnerID: ana.ID, Blueprint: "linux", State: cp.StateProvisioning}, cp.Quota{}), nil)
	check("a que já é de uma sandbox não volta", s.ReturnReadySlot(ctx, "sbx-a"), cp.ErrNotFound)
	check("nem é desfeita", s.DropReadySlot(ctx, "sbx-a", cp.SlotTaken), cp.ErrNotFound)
	check("a recusada volta", s.ReturnReadySlot(ctx, "sbx-b"), nil)
	if slot, err := s.ReadySlot(ctx, "sbx-b"); err != nil || slot.State != cp.SlotReady || slot.TakenAt != nil {
		t.Fatalf("devolvida: %+v %v", slot, err)
	}
	check("devolver duas vezes", s.ReturnReadySlot(ctx, "sbx-b"), cp.ErrNotFound)

	check("quem a desfaz diz como a viu", s.DropReadySlot(ctx, "sbx-b", cp.SlotPreparing), cp.ErrNotFound)
	check("desfazer", s.DropReadySlot(ctx, "sbx-b", cp.SlotReady), nil)
	if stateOf("sbx-b") != cp.SlotDropping {
		t.Fatal("deveria estar sendo desfeita")
	}
	_, err = s.TakeReadySlot(ctx, "", at)
	check("a que é desfeita não é tomada", err, cp.ErrNotFound)
	for range 2 {
		check("apagar", s.DeleteReadySlot(ctx, "sbx-b"), nil)
	}
	_, err = s.ReadySlot(ctx, "sbx-b")
	check("apagada", err, cp.ErrNotFound)
	if list, err := s.ReadySlots(ctx); err != nil || len(list) != 2 || list[0].ID != "sbx-a" || list[1].ID != "sbx-c" || !list[1].CreatedAt.Equal(at.Add(2*time.Minute)) {
		t.Fatalf("da mais antiga para a mais nova: %+v %v", list, err)
	}
}

// Muitas criações ao mesmo tempo, em duas réplicas: cada vaga vai para uma só.
func testReadySlotRace(t *testing.T, replicas ...cp.Store) {
	const slots, takers = 5, 24
	at := time.Now().UTC()
	for i := range slots {
		id := fmt.Sprintf("sbx-%d", i)
		if err := errors.Join(replicas[0].AddReadySlot(ctx, cp.ReadySlot{ID: id, State: cp.SlotPreparing, CreatedAt: at}), replicas[0].FinishReadySlot(ctx, id, "no", at)); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	taken := map[string]int{}
	for i := range takers {
		wg.Go(func() {
			slot, err := replicas[i%len(replicas)].TakeReadySlot(ctx, "", at)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				taken[slot.ID]++
			case !errors.Is(err, cp.ErrNotFound):
				t.Errorf("tomando: %v", err)
			}
		})
	}
	wg.Wait()
	for id, n := range taken {
		if n != 1 {
			t.Errorf("%s foi tomada %d vezes", id, n)
		}
	}
	// SKIP LOCKED pode deixar uma para depois, mas nunca perdê-la.
	for {
		slot, err := replicas[0].TakeReadySlot(ctx, "", at)
		if errors.Is(err, cp.ErrNotFound) {
			break
		}
		if err != nil || taken[slot.ID] != 0 {
			t.Fatalf("%+v %v", slot, err)
		}
		taken[slot.ID]++
	}
	if len(taken) != slots {
		t.Errorf("tomadas %d de %d", len(taken), slots)
	}
}

// RunReadySlotRace é testReadySlotRace com duas réplicas do mesmo banco.
func RunReadySlotRace(t *testing.T, one, other cp.Store) { testReadySlotRace(t, one, other) }
