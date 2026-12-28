package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

// bornMeter guarda como nasceu cada sandbox.
type bornMeter struct {
	mu            sync.Mutex
	born          []string
	ready, wanted int
}

func (m *bornMeter) ReadySlots(ready, wanted int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ready, m.wanted = ready, wanted
}

func (m *bornMeter) SandboxBorn(slot string, _ time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.born = append(m.born, slot)
}

type slotEnv struct {
	cptest.Env
	t       *testing.T
	cluster *cptest.Slots
	db      *storetest.Faulty
	meter   *bornMeter
	now     time.Time
	max     int // sandboxes por pessoa
}

// setupReadySlots é uma plataforma que mantém want vagas, sem nenhuma ainda.
func setupReadySlots(t *testing.T, want int) *slotEnv {
	t.Helper()
	e := &slotEnv{Env: cptest.Setup(t, nil, nil), t: t, max: 20, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	e.cluster, e.db = cptest.NewSlots(e.Prov), storetest.NewFaulty(e.Store)
	e.restart(want)
	return e
}

// restart é a plataforma que volta depois de uma queda, com os mesmos dados.
func (e *slotEnv) restart(want int) {
	cfg := cptest.Config()
	cfg.MaxPerUser = e.max
	e.Build(cfg, e.db, e.cluster, nil, nil)
	e.meter = &bornMeter{}
	e.Svc.UseClock(func() time.Time { return e.now })
	e.Svc.UseReadySlots(e.cluster, want, e.meter)
}

func (e *slotEnv) keep() {
	e.t.Helper()
	if err := e.Svc.KeepReadySlots(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *slotEnv) slots() []cp.ReadySlot {
	e.t.Helper()
	list, err := e.Store.ReadySlots(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

// ready deixa uma vaga pronta em no-1 e devolve o id dela.
func (e *slotEnv) ready() string {
	e.t.Helper()
	e.keep()
	e.cluster.Settle("no-1")
	e.keep()
	for _, slot := range e.slots() {
		if slot.State == cp.SlotReady {
			return slot.ID
		}
	}
	e.t.Fatalf("nenhuma pronta: %+v", e.slots())
	return ""
}

func (e *slotEnv) create(req cp.CreateSandboxRequest) (cp.Sandbox, error) {
	if req.Blueprint == "" {
		req.Blueprint = "linux-claude"
	}
	sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, req)
	e.Svc.Wait()
	return sb, err
}

func (e *slotEnv) mustCreate() cp.Sandbox {
	e.t.Helper()
	sb, err := e.create(cp.CreateSandboxRequest{})
	if err != nil {
		e.t.Fatal(err)
	}
	sb, err = e.Store.GetSandbox(context.Background(), sb.ID)
	if err != nil || sb.State != cp.StateRunning {
		e.t.Fatalf("%+v %v", sb, err)
	}
	return sb
}

func (e *slotEnv) lastSpec() provider.Spec { return e.Prov.Specs[len(e.Prov.Specs)-1] }

// gone confere que não sobrou nada da vaga, no banco nem no cluster.
func (e *slotEnv) gone(step, id string) {
	e.t.Helper()
	if left := e.cluster.Left(id); len(left) > 0 {
		e.t.Errorf("%s: sobrou no cluster %v", step, left)
	}
	if slices.ContainsFunc(e.slots(), func(s cp.ReadySlot) bool { return s.ID == id }) {
		e.t.Errorf("%s: sobrou no banco", step)
	}
}

func TestSandboxNasceNaVagaPronta(t *testing.T) {
	e := setupReadySlots(t, 1)
	id := e.ready()
	if e.meter.ready != 1 || e.meter.wanted != 1 {
		t.Errorf("medida: %+v", e.meter)
	}
	sb := e.mustCreate()
	spec := e.lastSpec()
	if sb.ID != id || spec.SlotNode != "no-1" || spec.WorkspaceVolume != cp.WorkspaceVolume(id) || spec.HomeVolume != cp.HomeVolume(id) {
		t.Fatalf("a sandbox tem o id, o nó e os discos da vaga: %s %+v", sb.ID, spec)
	}
	if left := e.cluster.Left(id); slices.Contains(left, "vaga") || len(left) != 2 {
		t.Errorf("os pods saem, e os discos ficam com ela: %v", left)
	}
	if len(e.slots()) != 0 {
		t.Errorf("a vaga acabou: %+v", e.slots())
	}
	// A seguinte não espera a reposição.
	second := e.mustCreate()
	if second.ID == id || e.lastSpec().SlotNode != "" {
		t.Errorf("sem vaga, o caminho comum: %+v", e.lastSpec())
	}
	if !slices.Equal(e.meter.born, []string{cp.SlotUsed, cp.SlotNone}) {
		t.Errorf("como nasceram: %v", e.meter.born)
	}
	if next := e.ready(); next == id {
		t.Error("um disco usado nunca volta a ser de uma vaga")
	}
	if err := e.Svc.Delete(context.Background(), e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	e.gone("apagada", id)
}

func TestQuemNaoUsaAVagaPronta(t *testing.T) {
	e := setupReadySlots(t, 1)
	e.ready()
	ctx := context.Background()
	for _, bp := range []cp.Blueprint{
		{ID: "disco", Name: "Disco", SessionInit: "claude", Source: cp.BlueprintSnapshot, DiskGB: 50},
		{ID: "docker", Name: "Docker", SessionInit: "claude", Source: cp.BlueprintSnapshot, Docker: true},
		{ID: "pronto", Name: "Pronto", SessionInit: "claude", Source: cp.BlueprintSnapshot, TemplateVolume: "ra-tpl-1"},
	} {
		if err := e.Store.CreateBlueprint(ctx, bp); err != nil {
			t.Fatal(err)
		}
		if _, err := e.create(cp.CreateSandboxRequest{Blueprint: bp.ID}); err != nil {
			t.Fatalf("%s: %v", bp.ID, err)
		}
	}
	if list := e.slots(); len(list) != 1 || list[0].State != cp.SlotReady {
		t.Errorf("os discos da vaga não servem a eles: %+v", list)
	}
	// O login preso a outro nó: lá, a pessoa ficaria sem ele.
	e.cluster.Login = "no-2"
	if e.mustCreate(); e.lastSpec().SlotNode != "" {
		t.Error("a vaga está em outro nó que o login")
	}
	e.cluster.Login = "no-1"
	if e.mustCreate(); e.lastSpec().SlotNode != "no-1" {
		t.Error("a vaga está no nó do login")
	}
}

func TestVagaProntaEmFalhaNaoAtrapalhaACriacao(t *testing.T) {
	e := setupReadySlots(t, 1)
	e.ready()
	e.Prov.Fail["login-node"] = errors.New("cluster fora")
	e.mustCreate()
	delete(e.Prov.Fail, "login-node")
	e.db.Fail("TakeReadySlot")
	e.mustCreate()
	e.db.Fail()
	// Antes da primeira conferência, o banco pode ter vagas de outro cluster.
	e.restart(1)
	if e.mustCreate(); e.lastSpec().SlotNode != "" {
		t.Error("a vaga ainda não foi conferida")
	}
}

func TestCriacaoRecusadaDevolveAVaga(t *testing.T) {
	e := setupReadySlots(t, 1)
	e.max = 1
	e.restart(1)
	e.ready()
	e.mustCreate()
	id := e.ready()
	if _, err := e.create(cp.CreateSandboxRequest{}); !errors.Is(err, cp.ErrConflict) {
		t.Fatal(err)
	}
	if list := e.slots(); len(list) != 1 || list[0].ID != id || list[0].State != cp.SlotReady {
		t.Fatalf("a vaga volta: %+v", list)
	}
	e.max = 20
	e.restart(1)
	e.keep()
	// Com o banco fora, a sandbox pode ter sido gravada: a vaga espera, e depois é desfeita.
	e.db.Fail("CreateSandbox")
	if _, err := e.create(cp.CreateSandboxRequest{}); err == nil {
		t.Fatal("deveria falhar")
	}
	e.db.Fail()
	e.keep()
	if slot, err := e.Store.ReadySlot(context.Background(), id); err != nil || slot.State != cp.SlotTaken {
		t.Fatalf("a dúvida não a devolve: %+v %v", slot, err)
	}
	e.now = e.now.Add(6 * time.Minute)
	e.keep()
	e.gone("tomada sem sandbox", id)
}

func TestSandboxQueNaoCoubeNaVaga(t *testing.T) {
	e := setupReadySlots(t, 1)
	id := e.ready()
	e.cluster.Missed = true
	sb := e.mustCreate()
	if sb.ID != id || e.lastSpec().SlotNode != "" || !slices.Equal(e.meter.born, []string{cp.SlotMissed}) {
		t.Errorf("segue pelo caminho comum, sem erro: %+v %v", e.lastSpec(), e.meter.born)
	}
	if len(e.slots()) != 0 {
		t.Errorf("a vaga acabou: %+v", e.slots())
	}
}

// Uma queda em cada passo de quem toma a vaga: nada se perde, nada sobra, e o disco nunca é
// de outra sandbox.
func TestQuedaEmCadaPassoDaTomada(t *testing.T) {
	ctx := context.Background()
	t.Run("antes de gravar a sandbox", func(t *testing.T) {
		e := setupReadySlots(t, 1)
		id := e.ready()
		if _, err := e.Store.TakeReadySlot(ctx, "", e.now); err != nil {
			t.Fatal(err)
		}
		e.restart(1)
		e.keep()
		if len(e.cluster.Left(id)) == 0 {
			t.Fatal("outra réplica ainda pode estar gravando a sandbox")
		}
		e.now = e.now.Add(6 * time.Minute)
		e.keep()
		e.gone("desfeita", id)
	})
	for step, crash := range map[string]func(e *slotEnv, id string){
		"antes de pedir ao provider": func(*slotEnv, string) {},
		"com o lugar já solto": func(e *slotEnv, id string) {
			e.cluster.Change(func(live map[string]provider.Slot) { live[id] = provider.Slot{ID: id, Node: "no-1"} })
		},
		"com os dois pods soltos": func(e *slotEnv, id string) {
			e.cluster.Change(func(live map[string]provider.Slot) { delete(live, id) })
		},
	} {
		t.Run(step, func(t *testing.T) {
			e := setupReadySlots(t, 1)
			id := e.ready()
			slot, err := e.Store.TakeReadySlot(ctx, "", e.now)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.Store.CreateSandbox(ctx, cp.Sandbox{ID: slot.ID, OwnerID: e.Ana.ID, Blueprint: "linux-claude", State: cp.StateProvisioning}, cp.Quota{}); err != nil {
				t.Fatal(err)
			}
			crash(e, id)
			e.restart(1)
			if err := e.Svc.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			e.Svc.Wait()
			e.keep()
			if left := e.cluster.Left(id); slices.Contains(left, "vaga") || len(left) != 2 {
				t.Errorf("os pods da vaga saem, e os discos são da sandbox: %v", left)
			}
			if slices.ContainsFunc(e.slots(), func(s cp.ReadySlot) bool { return s.ID == id }) {
				t.Error("a vaga acabou")
			}
			if _, err := e.Svc.Resume(ctx, e.Ana, id); err != nil {
				t.Fatalf("a criação interrompida continua com quem a pediu: %v", err)
			}
			e.Svc.Wait()
			if sb, _ := e.Store.GetSandbox(ctx, id); sb.State != cp.StateRunning || e.lastSpec().WorkspaceVolume != cp.WorkspaceVolume(id) {
				t.Errorf("%+v", sb)
			}
		})
	}
}

// Entre a queda e a retomada, o blueprint passou a pedir outro disco.
func TestVagaDeUmBlueprintQueMudou(t *testing.T) {
	ctx := context.Background()
	e := setupReadySlots(t, 1)
	id := e.ready()
	if _, err := e.Store.TakeReadySlot(ctx, "", e.now); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(
		e.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "disco", Name: "Disco", SessionInit: "claude", Source: cp.BlueprintSnapshot, DiskGB: 50}),
		e.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: e.Ana.ID, Blueprint: "disco", State: cp.StateFailed}, cp.Quota{}),
	); err != nil {
		t.Fatal(err)
	}
	resume := func() cp.Sandbox {
		if _, err := e.Svc.Resume(ctx, e.Ana, id); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		sb, _ := e.Store.GetSandbox(ctx, id)
		return sb
	}
	e.Prov.Fail["drop"] = errors.New("cluster fora")
	if sb := resume(); sb.State != cp.StateFailed || len(e.Prov.Specs) != 0 {
		t.Fatalf("com os discos presos à vaga, nada é criado: %+v", sb)
	}
	delete(e.Prov.Fail, "drop")
	if sb := resume(); sb.State != cp.StateRunning || e.lastSpec().SlotNode != "" || e.lastSpec().DiskGB != 50 {
		t.Fatalf("%+v %+v", sb, e.lastSpec())
	}
}

// Soltar a vaga falhou depois de a sandbox nascer: a conferência a solta, sem tocar nos discos.
func TestVagaQueNaoFoiSolta(t *testing.T) {
	e := setupReadySlots(t, 1)
	id := e.ready()
	e.Prov.Fail["drop"] = errors.New("cluster fora")
	e.mustCreate()
	if e.slots()[0].State != cp.SlotTaken {
		t.Fatalf("%+v", e.slots())
	}
	delete(e.Prov.Fail, "drop")
	e.keep()
	if left := e.cluster.Left(id); slices.Contains(left, "vaga") || len(left) != 2 {
		t.Errorf("%v", left)
	}
}

func TestReposicaoDasVagasProntas(t *testing.T) {
	e := setupReadySlots(t, 2)
	e.keep()
	e.now = e.now.Add(time.Second)
	e.keep()
	if n := len(e.slots()); n != 1 {
		t.Fatalf("uma por vez: %d", n)
	}
	e.cluster.Settle("no-1")
	e.keep()
	if n := len(e.slots()); n != 2 {
		t.Fatalf("com a primeira pronta, vem a segunda: %d", n)
	}
	e.cluster.Settle("no-2")
	e.keep()
	e.keep()
	if list := e.slots(); len(list) != 2 || e.meter.ready != 2 {
		t.Fatalf("%+v %+v", list, e.meter)
	}

	// Uma imagem nova: as duas são refeitas, com outro id.
	old := e.slots()
	e.cluster.Config = "imagem nova"
	e.keep()
	for _, slot := range old {
		e.gone("configuração antiga", slot.ID)
	}
	e.now = e.now.Add(time.Second)
	first := e.ready()
	e.ready()

	// Menos vagas: sai a que ainda não está pronta, ou a mais nova.
	e.restart(1)
	e.keep()
	if list := e.slots(); len(list) != 1 || list[0].ID != first {
		t.Fatalf("de duas para uma: %+v", list)
	}
	e.restart(0)
	e.keep()
	e.gone("de uma para nenhuma", first)
	calls := len(e.Prov.Calls)
	e.keep()
	if len(e.Prov.Calls) != calls {
		t.Error("desligado e limpo, o cluster nem é consultado")
	}
}

func TestVagaQueNaoServeERefeita(t *testing.T) {
	for name, spoil := range map[string]func(e *slotEnv, id string){
		"o lugar foi cedido": func(e *slotEnv, id string) {
			e.cluster.Change(func(live map[string]provider.Slot) { live[id] = provider.Slot{ID: id, Node: "no-1"} })
		},
		"os pods sumiram": func(e *slotEnv, id string) {
			e.cluster.Change(func(live map[string]provider.Slot) { delete(live, id) })
		},
		"os discos mudaram de nó": func(e *slotEnv, id string) {
			e.cluster.Change(func(live map[string]provider.Slot) {
				live[id] = provider.Slot{ID: id, Node: "no-2", Whole: true, Ready: true, Unused: true}
			})
		},
	} {
		e := setupReadySlots(t, 1)
		id := e.ready()
		spoil(e, id)
		e.keep()
		e.gone(name, id)
		if len(e.slots()) != 0 {
			t.Errorf("%s: a próxima espera: %+v", name, e.slots())
		}
		e.now = e.now.Add(time.Minute)
		if next := e.ready(); next == id {
			t.Errorf("%s: a nova tem outro id", name)
		}
	}
}

func TestRecuoDasVagasProntas(t *testing.T) {
	e := setupReadySlots(t, 1)
	prepared := func() int {
		n := 0
		for _, call := range e.Prov.Calls {
			if strings.HasPrefix(call, "prepare ") {
				n++
			}
		}
		return n
	}
	e.keep()
	e.now = e.now.Add(14 * time.Minute)
	e.keep()
	if len(e.slots()) != 1 {
		t.Fatal("conectar os discos pode demorar")
	}
	e.now = e.now.Add(time.Minute)
	e.keep()
	if len(e.slots()) != 0 || prepared() != 1 {
		t.Fatalf("não ficou pronta a tempo: %+v", e.slots())
	}
	// 1, 2, 4… minutos, até uma hora.
	for i, wait := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
		e.now = e.now.Add(wait*time.Minute - time.Second)
		e.keep()
		if prepared() != i+1 {
			t.Fatalf("cedo demais depois de %d falhas", i+1)
		}
		e.now = e.now.Add(time.Second)
		e.keep()
		if prepared() != i+2 {
			t.Fatalf("deveria tentar de novo depois de %d min", wait)
		}
		e.now = e.now.Add(15 * time.Minute)
		e.keep()
	}
	// Uma que durou zera a conta.
	e.now = e.now.Add(time.Hour)
	id := e.ready()
	e.now = e.now.Add(10 * time.Minute)
	e.keep()
	e.cluster.Change(func(live map[string]provider.Slot) { delete(live, id) })
	e.keep()
	e.now = e.now.Add(time.Minute)
	e.keep()
	if len(e.slots()) != 1 {
		t.Error("a espera deveria recomeçar de um minuto")
	}
}

func TestVagaQueNaoChegouASerCriada(t *testing.T) {
	e := setupReadySlots(t, 1)
	e.Prov.Fail["prepare"] = errors.New("sem cota de discos")
	if err := e.Svc.KeepReadySlots(context.Background()); err == nil || !strings.Contains(err.Error(), "sem cota") {
		t.Fatal(err)
	}
	if len(e.slots()) != 0 || len(e.cluster.Disks) != 0 {
		t.Errorf("o que ela deixou no meio saiu: %+v %v", e.slots(), e.cluster.Disks)
	}
}

func TestVagasQueOBancoNaoConhece(t *testing.T) {
	e := setupReadySlots(t, 1)
	id := e.ready()
	ctx := context.Background()
	// O banco voltou de um backup: a vaga ficou no cluster.
	if err := e.Store.DeleteReadySlot(ctx, id); err != nil {
		t.Fatal(err)
	}
	e.keep()
	e.gone("esquecida", id)

	// Sem o lugar, uma sandbox a tomou: os discos podem ser dela.
	e.cluster.Change(func(live map[string]provider.Slot) { live["sbx-x"] = provider.Slot{ID: "sbx-x", Node: "no-1"} })
	e.cluster.Disks["ra-ws-sbx-x"] = true
	e.keep()
	if left := e.cluster.Left("sbx-x"); !slices.Equal(left, []string{"ra-ws-sbx-x"}) {
		t.Errorf("só os pods saem: %v", left)
	}

	// E a que parece intacta, mas já tem uma sandbox com o nome dela.
	e.cluster.Change(func(live map[string]provider.Slot) {
		live["sbx-y"] = provider.Slot{ID: "sbx-y", Node: "no-1", Whole: true, Ready: true, Unused: true}
	})
	e.cluster.Disks["ra-ws-sbx-y"], e.Prov.Named["sbx-y"] = true, "ref-sbx-y"
	e.keep()
	if left := e.cluster.Left("sbx-y"); !slices.Equal(left, []string{"ra-ws-sbx-y"}) {
		t.Errorf("os discos ficam: %v", left)
	}
}

// Sem saber como está o cluster ou o banco, nada é desfeito, e a rodada seguinte continua.
func TestFalhasDaConferenciaDasVagas(t *testing.T) {
	ctx := context.Background()
	for _, step := range []string{"slots", "find", "delvol", "drop"} {
		e := setupReadySlots(t, 1)
		id := e.ready()
		e.cluster.Config = "imagem nova"
		if e.Prov.Fail[step] = errors.New("cluster fora"); e.Svc.KeepReadySlots(ctx) == nil {
			t.Errorf("%s: a falha precisa aparecer", step)
		}
		delete(e.Prov.Fail, step)
		e.keep()
		e.gone(step, id)
	}
	for _, step := range []string{"ReadySlots", "DropReadySlot", "DeleteReadySlot", "AgentSettings", "AddReadySlot"} {
		e := setupReadySlots(t, 1)
		id := e.ready()
		e.cluster.Config = "imagem nova"
		if e.db.Fail(step); e.Svc.KeepReadySlots(ctx) == nil {
			t.Errorf("%s: a falha precisa aparecer", step)
		}
		e.db.Fail()
		e.keep()
		e.gone(step, id)
	}
	e := setupReadySlots(t, 1)
	e.keep()
	e.cluster.Settle("no-1")
	if e.db.Fail("FinishReadySlot"); e.Svc.KeepReadySlots(ctx) == nil {
		t.Error("a falha precisa aparecer")
	}
	e.db.Fail()
	e.ready()
	if _, err := e.Store.TakeReadySlot(ctx, "", e.now); err != nil {
		t.Fatal(err)
	}
	if e.db.Fail("GetSandbox"); e.Svc.KeepReadySlots(ctx) == nil {
		t.Error("a falha precisa aparecer")
	}
}

func TestQuemVeAsVagasProntas(t *testing.T) {
	e := setupReadySlots(t, 2)
	e.ready()
	ctx := context.Background()
	if _, err := e.Svc.ReadySlots(ctx, e.Ana); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("só quem administra: %v", err)
	}
	if view, err := e.Svc.ReadySlots(ctx, e.Admin); err != nil || view != (cp.ReadySlotsView{Wanted: 2, Ready: 1}) {
		t.Errorf("%+v %v", view, err)
	}
	e.restart(0)
	if view, err := e.Svc.ReadySlots(ctx, e.Admin); err != nil || view != (cp.ReadySlotsView{}) {
		t.Errorf("desligado: %+v %v", view, err)
	}
	e.Svc.UseReadySlots(nil, 0, nil)
	e.keep()
	// Sem quem as guarde, a rotina continua dando sinal de vida.
	m := &recorder{}
	e.Svc.UseMeter(m)
	soon, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	e.Svc.WatchReadySlots(soon, time.Hour)
	if got := m.take(); !slices.Equal(got, []string{cp.RoutineReadySlots}) {
		t.Errorf("rotina: %v", got)
	}
}

func TestVagaTomadaERepostaLogo(t *testing.T) {
	e := setupReadySlots(t, 1)
	id := e.ready()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); e.Svc.WatchReadySlots(ctx, time.Hour) }()
	e.mustCreate()
	deadline := time.Now().Add(5 * time.Second)
	for {
		list := e.slots()
		if len(list) == 1 && list[0].ID != id {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a reposição não veio: %+v", list)
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}
