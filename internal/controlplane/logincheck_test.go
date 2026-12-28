package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

// setupChecks é uma plataforma cujo provider confere o login no pod da sandbox. Ler o login por
// um container auxiliar falha: quem ainda esperasse por ele não ligaria.
func setupChecks(t *testing.T) cptest.Env {
	t.Helper()
	e := cptest.Setup(t, nil, nil)
	e.Prov.Checks, e.Prov.Fail["logins"] = true, errors.New("ninguém deveria esperar o auxiliar")
	return e
}

func suspended(t *testing.T, e cptest.Env, id string) {
	t.Helper()
	if _, err := e.Svc.Suspend(context.Background(), e.Ana, id); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, id, cp.StateSuspended)
}

func resumed(t *testing.T, e cptest.Env, id string) cp.Sandbox {
	t.Helper()
	if _, err := e.Svc.Resume(context.Background(), e.Ana, id); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	sb, err := e.Store.GetSandbox(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return sb
}

func withdrawals(e cptest.Env) (list []string) {
	for _, call := range e.Prov.Calls {
		if strings.HasPrefix(call, "withdraw ") {
			list = append(list, call)
		}
	}
	return list
}

func TestCriarERetomarNaoEsperamOAuxiliar(t *testing.T) {
	e := setupChecks(t)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	sb := cptest.RunningSandbox(t, e)
	check := e.Prov.Specs[0].LoginCheck
	if check == nil || check.Image != cptest.Config().SandboxImage || !strings.Contains(check.Known, `"claude"`) || strings.Contains(check.Known, "org-a") {
		t.Errorf("a primeira conta ainda não está na lista: %+v", check)
	}
	if got := claudeState(t, e, e.Ana); got.State != cp.AgentLoginKnown || got.Account != "org-a" {
		t.Errorf("quem anota a primeira conta é a plataforma: %+v", got)
	}
	suspended(t, e, sb.ID)
	if got := resumed(t, e, sb.ID); got.State != cp.StateRunning || len(e.Prov.Started) != 2 {
		t.Errorf("retomar: %+v", got)
	}
	// Com a regra desligada, não há conferência em lugar nenhum.
	confirmLogin(t, e, false)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	suspended(t, e, sb.ID)
	if got := resumed(t, e, sb.ID); got.State != cp.StateRunning {
		t.Errorf("sem a regra: %+v", got)
	}
	if got := openSandbox(t, e, e.Ana); got.State != cp.StateRunning || e.Prov.Specs[1].LoginCheck != nil {
		t.Errorf("sem a regra, criar: %+v", got)
	}
}

func TestContaTrocadaNaoLigaOAgente(t *testing.T) {
	e := setupChecks(t)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	sb := cptest.RunningSandbox(t, e)
	suspended(t, e, sb.ID)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	started := len(e.Prov.Started)

	created, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	refused := cptest.WaitState(t, e, created.ID, cp.StateFailed)
	back := resumed(t, e, sb.ID)
	if back.State != cp.StateSuspended || back.ProviderRef != sb.ProviderRef {
		t.Errorf("a que já existia continua suspensa: %+v", back)
	}
	for _, got := range []cp.Sandbox{refused, back} {
		if !strings.Contains(got.LastError, "mudou de conta") || strings.Contains(got.LastError, "org-") {
			t.Errorf("o motivo, sem as contas: %q", got.LastError)
		}
	}
	if len(e.Prov.Started) != started {
		t.Fatalf("o agente ligou: %v", e.Prov.Started)
	}
	if got := claudeState(t, e, e.Ana); got.State != cp.AgentLoginAsked || got.Account != "org-b" {
		t.Errorf("a pergunta vem do que o pod leu: %+v", got)
	}
	if err := e.Svc.ConfirmAgentLogin(context.Background(), e.Ana, "claude", "org-b"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{created.ID, sb.ID} {
		if got := resumed(t, e, id); got.State != cp.StateRunning || got.LastError != "" {
			t.Errorf("Retomar depois da resposta: %+v", got)
		}
	}
}

func TestConferenciaSemRespostaNaoLiga(t *testing.T) {
	// "check" é a que falha no pod, e "checked", a que não se consegue ler depois.
	for _, step := range []string{"check", "checked"} {
		e := setupChecks(t)
		sb := cptest.RunningSandbox(t, e)
		suspended(t, e, sb.ID)
		e.Prov.Fail[step] = errors.New("sem resposta")
		if got := openSandbox(t, e, e.Ana); got.State != cp.StateFailed || !strings.Contains(got.LastError, "não deu para conferir") {
			t.Errorf("%s, ao criar: %+v", step, got)
		}
		if got := resumed(t, e, sb.ID); got.State != cp.StateSuspended || !strings.Contains(got.LastError, "não deu para conferir") {
			t.Errorf("%s, ao retomar: %+v", step, got)
		}
		if up, _ := e.Prov.Running(context.Background(), sb.ProviderRef); up {
			t.Errorf("%s: o agente ficou ligado", step)
		}
		delete(e.Prov.Fail, step)
		if got := resumed(t, e, sb.ID); got.State != cp.StateRunning {
			t.Errorf("%s, depois: %+v", step, got)
		}
	}
}

// As duas nascem com a mesma lista, vazia: para o pod de cada uma, a conta dela é a primeira.
func TestDuasSandboxesDeContasDiferentesAoMesmoTempo(t *testing.T) {
	ctx := context.Background()
	e := setupChecks(t)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	var nested atomic.Bool
	var other cp.Sandbox
	e.Prov.Hook = func(call string) {
		if !strings.HasPrefix(call, "checked ") || !nested.CompareAndSwap(false, true) {
			return
		}
		// A primeira foi aprovada no pod; antes da palavra da plataforma, a segunda liga inteira
		e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
		var err error
		if other, err = e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); err != nil {
			t.Error(err)
		}
		for range 500 { // Svc.Wait esperaria também pela primeira
			if other, _ = e.Store.GetSandbox(ctx, other.ID); !other.State.Busy() {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if other.State != cp.StateRunning {
			t.Errorf("a segunda: %+v", other)
		}
	}
	first, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	got := cptest.WaitState(t, e, first.ID, cp.StateFailed)
	if !strings.Contains(got.LastError, "mudou de conta") {
		t.Errorf("a segunda conta pergunta: %+v", got)
	}
	if list := withdrawals(e); len(list) != 1 || list[0] != "withdraw ref-"+first.ID {
		t.Errorf("a que ligou é desfeita: %v", list)
	}
	if up, _ := e.Prov.Running(ctx, "ref-"+first.ID); up {
		t.Error("o agente ficou ligado")
	}
}

// A pessoa responde enquanto a sandbox é recusada pela lista de antes: basta tentar de novo.
func TestRespostaNoMeioDaRecusa(t *testing.T) {
	ctx := context.Background()
	e := setupChecks(t)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	sb := cptest.RunningSandbox(t, e)
	suspended(t, e, sb.ID)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	if got := resumed(t, e, sb.ID); got.State != cp.StateSuspended {
		t.Fatalf("%+v", got)
	}
	answered := stalePolicy{e.Prov, func() {
		if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", "org-b"); err != nil {
			t.Error(err)
		}
	}}
	e.Build(cptest.Config(), e.Store, answered, nil, nil)
	if got := resumed(t, e, sb.ID); got.State != cp.StateSuspended || !strings.Contains(got.LastError, "Tente de novo") {
		t.Errorf("%+v", got)
	}
	e.Build(cptest.Config(), e.Store, e.Prov, nil, nil)
	if got := resumed(t, e, sb.ID); got.State != cp.StateRunning {
		t.Errorf("%+v", got)
	}
}

// stalePolicy chama then logo depois de o pod recusar.
type stalePolicy struct {
	*cptest.Provider
	then func()
}

func (p stalePolicy) StartChecked(ctx context.Context, ref string, size provider.Size, check provider.LoginCheck) error {
	err := p.Provider.StartChecked(ctx, ref, size, check)
	p.then()
	return err
}

// Sem conseguir desligar a que ligou, ela perde o acesso, e o motivo continua sendo o login.
func TestRecusadaQueNaoDesligaPerdeOAcesso(t *testing.T) {
	a := setupAccess(t)
	a.Prov.Checks = true
	suspended(t, a.Env, a.sb.ID)
	cuts := a.cuts.count(a.sb.ID)
	a.Prov.Fail["checked"], a.Prov.Fail["withdraw"] = errors.New("ilegível"), errors.New("cluster fora")
	if got := resumed(t, a.Env, a.sb.ID); got.State != cp.StateSuspended || !strings.Contains(got.LastError, "não deu para conferir") {
		t.Errorf("%+v", got)
	}
	if a.cuts.count(a.sb.ID) <= cuts {
		t.Error("o acesso deveria ser cortado")
	}
}

// A plataforma caiu entre o pod aprovar e ela dar a palavra final.
func TestQuedaAntesDaPalavraFinal(t *testing.T) {
	ctx := context.Background()
	setup := func(state cp.SandboxState) (cptest.Env, cp.Sandbox) {
		e := setupChecks(t)
		e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
		sb := cptest.RunningSandbox(t, e)
		if err := e.Store.UpdateSandbox(ctx, sb.ID, cp.StateRunning, state, "", ""); err != nil {
			t.Fatal(err)
		}
		return e, sb
	}
	reconciled := func(e cptest.Env, id string) cp.Sandbox {
		if err := e.Svc.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		sb, err := e.Store.GetSandbox(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return sb
	}
	for _, state := range []cp.SandboxState{cp.StateProvisioning, cp.StateResuming} {
		e, sb := setup(state)
		if got := reconciled(e, sb.ID); got.State != cp.StateRunning {
			t.Errorf("%s: a conta conhecida segue: %+v", state, got)
		}

		e, sb = setup(state)
		e.Prov.Checked[sb.ProviderRef][0].Account = "org-b" // o que o pod leu, ainda sem lista
		if got := reconciled(e, sb.ID); got.State != cp.StateFailed || !strings.Contains(got.LastError, "mudou de conta") {
			t.Errorf("%s: a outra conta pergunta: %+v", state, got)
		}
		if up, _ := e.Prov.Running(ctx, sb.ProviderRef); up {
			t.Errorf("%s: ficou ligada", state)
		}

		// Ainda não estava pronta: ligaria depois, sem ninguém conferir.
		e, sb = setup(state)
		e.Prov.Up[sb.ProviderRef] = false
		if got := reconciled(e, sb.ID); got.State != cp.StateFailed || !slices.Contains(withdrawals(e), "withdraw "+sb.ProviderRef) {
			t.Errorf("%s: a que não terminou é desligada: %+v %v", state, got, withdrawals(e))
		}
		if got := resumed(t, e, sb.ID); got.State != cp.StateRunning {
			t.Errorf("%s: retomar: %+v", state, got)
		}

		e, sb = setup(state)
		confirmLogin(t, e, false)
		e.Prov.Fail["checked"] = errors.New("não deveria perguntar")
		if got := reconciled(e, sb.ID); got.State != cp.StateRunning {
			t.Errorf("%s: sem a regra: %+v", state, got)
		}
	}
}

// recreatedPod é um provider em que o cluster refez o pod, e a lista gravada recusou o login.
type recreatedPod struct {
	*cptest.Provider
	err error
}

func (p *recreatedPod) CheckedLogins(ctx context.Context, ref string) ([]protocol.SavedLogin, bool, error) {
	if p.err != nil {
		return nil, true, p.err
	}
	return p.Provider.CheckedLogins(ctx, ref)
}

func TestPodRefeitoComListaVelhaApareceSuspensa(t *testing.T) {
	l := setupLost(t)
	l.Prov.Checks = true
	pod := &recreatedPod{Provider: l.Prov}
	l.Build(cptest.Config(), l.Store, pod, l.live, nil)
	l.Svc.UseClock(l.clock.now)
	l.check = l.Svc.NewLostCheck()
	l.round(t)
	seen := func() cp.Sandbox {
		l.clock.add(3 * time.Minute)
		l.round(t)
		l.round(t)
		sb, err := l.Store.GetSandbox(context.Background(), l.sb.ID)
		if err != nil {
			t.Fatal(err)
		}
		return sb
	}
	for _, passing := range []error{nil, provider.ErrLoginUnread, provider.ErrNotFound} { // o cluster ainda tenta
		pod.err = passing
		if got := seen(); got.State != cp.StateRunning {
			t.Fatalf("%v: %+v", passing, got)
		}
	}
	pod.err = errors.New("cluster fora")
	if err := l.check.Round(context.Background()); err == nil {
		t.Error("sem saber, a ronda diz")
	}
	pod.err = &provider.LoginRefusedError{Logins: []protocol.SavedLogin{{Agent: "claude", Account: "org-b"}}}
	got := seen()
	if got.State != cp.StateSuspended || !strings.Contains(got.LastError, "retome-a") || strings.Contains(got.LastError, "org-") {
		t.Fatalf("suspensa, com o que fazer: %+v", got)
	}
	if list := withdrawals(l.Env); !slices.Contains(list, "withdraw "+l.sb.ProviderRef) {
		t.Errorf("o cluster continuaria tentando: %v", list)
	}
	pod.err = nil
	if got := resumed(t, l.Env, l.sb.ID); got.State != cp.StateRunning {
		t.Errorf("Retomar resolve: %+v", got)
	}
}

// O container sumiu, e o login mudou: a sandbox refeita também é conferida.
func TestSandboxRefeitaTambemConfere(t *testing.T) {
	ctx := context.Background()
	e := setupChecks(t)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	sb := cptest.RunningSandbox(t, e)
	suspended(t, e, sb.ID)
	e.Prov.Remove(sb.ProviderRef)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	started := len(e.Prov.Started)
	got := resumed(t, e, sb.ID)
	if got.State == cp.StateRunning || !strings.Contains(got.LastError, "mudou de conta") || len(e.Prov.Started) != started {
		t.Fatalf("%+v", got)
	}
	if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", "org-b"); err != nil {
		t.Fatal(err)
	}
	if got := resumed(t, e, sb.ID); got.State != cp.StateRunning {
		t.Errorf("depois da resposta: %+v", got)
	}
}

func TestRecusaNumaVagaProntaMantemOsDiscos(t *testing.T) {
	e := setupReadySlots(t, 1)
	e.Prov.Checks = true
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	e.mustCreate()
	id := e.ready()
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	started := len(e.Prov.Started)
	sb, err := e.create(cp.CreateSandboxRequest{})
	if err != nil || sb.ID != id {
		t.Fatalf("ela toma a vaga: %+v %v", sb, err)
	}
	got := cptest.WaitState(t, e.Env, id, cp.StateFailed)
	if !strings.Contains(got.LastError, "mudou de conta") || len(e.Prov.Started) != started {
		t.Errorf("não é uma vaga perdida, e não há segunda tentativa: %+v", got)
	}
	if err := e.Svc.ConfirmAgentLogin(context.Background(), e.Ana, "claude", "org-b"); err != nil {
		t.Fatal(err)
	}
	if got := e.resume(id); got.State != cp.StateRunning || e.lastSpec().WorkspaceVolume != cp.WorkspaceVolume(id) {
		t.Errorf("Retomar usa os discos dela: %+v", got)
	}
}

func TestSemSaberARegraOuAsContasNaoLiga(t *testing.T) {
	for _, method := range []string{"AgentLogins", "Organization"} {
		e := setupReadySlots(t, 0)
		e.Prov.Checks = true
		sb := e.mustCreate()
		suspended(t, e.Env, sb.ID)
		started := len(e.Prov.Started)
		e.db.Fail(method)
		_, err := e.Svc.Resume(context.Background(), e.Ana, sb.ID)
		e.Svc.Wait()
		if got, _ := e.Store.GetSandbox(context.Background(), sb.ID); got.State == cp.StateRunning || len(e.Prov.Started) != started {
			t.Errorf("%s: %+v %v", method, got, err)
		}
	}
}

func calls(e cptest.Env, prefix string) (n int) {
	for _, call := range e.Prov.Calls {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

// A recusada ao criar fica parada. Retomar a liga como ela nasceu: o workspace é copiado uma vez, e
// o primeiro início ainda sabe que ele veio da cópia do repositório. Vale também para quem só
// responde depois de o token do ambiente vencer.
func TestRecusadaAoCriarEsperaParada(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		fail string
		err  error
		says string
	}{
		"outra conta":   {says: "mudou de conta"},
		"sem resposta":  {"check", errors.New("sem resposta"), "não deu para conferir"},
		"pod negado":    {"denied", provider.ErrPodDenied, "está sendo atualizada"},
		"ilegível após": {"checked", errors.New("sem resposta"), "não deu para conferir"},
	} {
		for _, slot := range []bool{false, true} {
			want := 0
			if slot {
				want = 1
			}
			e := setupReadySlots(t, want)
			e.Prov.Checks, e.Prov.Instant = true, true
			e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
			e.mustCreate()
			base := cp.RepoBase{Volume: "ra-base-1", OwnerID: e.Ana.ID, Repo: cp.RepoKey(autoRepo), BlueprintID: "linux-claude", CreatedAt: e.now, UsedAt: e.now}
			if err := e.Store.SaveRepoBase(ctx, base); err != nil {
				t.Fatal(err)
			}
			if slot {
				e.ready()
			}
			if c.fail == "" {
				e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
			} else {
				e.Prov.Fail[c.fail] = c.err
			}
			sb, err := e.create(cp.CreateSandboxRequest{RepoURL: autoRepo})
			if err != nil {
				t.Fatal(err)
			}
			got := cptest.WaitState(t, e.Env, sb.ID, cp.StateFailed)
			up, _ := e.Prov.Running(ctx, got.ProviderRef)
			if got.ProviderRef == "" || up || !strings.Contains(got.LastError, c.says) {
				t.Fatalf("%s: ela fica, parada e com o motivo: %+v", name, got)
			}
			if (e.lastSpec().TemplateVolume == "") != slot || (e.lastSpec().Env["AGENTD_REPO_BASE"] == "") != slot {
				t.Errorf("%s: o cenário deveria copiar o repositório só sem vaga: %+v", name, e.lastSpec())
			}
			if bases, _ := e.Store.ListRepoBases(ctx); c.fail != "denied" && !slices.ContainsFunc(bases, func(b cp.RepoBase) bool { return b.Volume == base.Volume }) {
				t.Errorf("%s: a cópia do repositório não tem culpa", name)
			}
			if slot && slices.ContainsFunc(e.slots(), func(s cp.ReadySlot) bool { return s.ID == sb.ID }) {
				t.Errorf("%s: a vaga deveria ser solta", name)
			}

			if c.fail == "" {
				if err := e.Svc.ConfirmAgentLogin(ctx, e.Ana, "claude", "org-b"); err != nil {
					t.Fatal(err)
				}
			}
			delete(e.Prov.Fail, c.fail)
			e.now = e.now.Add(cp.DefaultBootTokenTTL + time.Hour)
			back := e.resume(sb.ID)
			if back.State != cp.StateRunning || back.LastError != "" || back.ProviderRef != got.ProviderRef {
				t.Errorf("%s, vaga=%v: retomar: %+v", name, slot, back)
			}
			if n, again := calls(e.Env, "create "+sb.ID), calls(e.Env, "recreate "); n != 1 || again != 0 {
				t.Errorf("%s, vaga=%v: criada %d vezes e refeita %d", name, slot, n, again)
			}
			credential := e.lastSpec().Env["AGENTD_CREDENTIAL"]
			if _, err := e.Svc.RenewAgent(ctx, sb.ID, credential); err != nil {
				t.Errorf("%s: a credencial do ambiente guardado ainda entra: %v", name, err)
			}
			if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
				t.Fatal(err)
			}
			e.Svc.Wait()
			if _, err := e.Store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) || !e.Prov.Gone[got.ProviderRef] {
				t.Errorf("%s: apagar: %v", name, err)
			}
		}
	}
}

// Cada caminho que liga uma sandbox leva a conferência: em nenhum o agente roda com a outra conta.
func TestTodoCaminhoQueLigaConfere(t *testing.T) {
	ctx := context.Background()
	swapAt := func(a *accessEnv, call string) {
		a.Prov.Hook = func(got string) {
			if strings.HasPrefix(got, call) {
				a.Prov.SetLogin(a.Ana.ID, "claude", "org-b")
			}
		}
	}
	for name, prepare := range map[string]func(t *testing.T, a *accessEnv){
		"religar":                 func(t *testing.T, a *accessEnv) { a.Prov.SetLogin(a.Ana.ID, "claude", "org-b") },
		"refazer o que não entra": func(t *testing.T, a *accessEnv) { a.revoke(t); swapAt(a, "recreate ") },
		"refazer o que sumiu":     func(t *testing.T, a *accessEnv) { a.Prov.Remove(a.sb.ProviderRef); swapAt(a, "recreate ") },
		"refazer sem a home": func(t *testing.T, a *accessEnv) {
			a.Prov.Remove(cp.HomeVolume(a.sb.ID))
			a.Prov.Fail["start"] = errors.New("o pod espera pelo disco")
			swapAt(a, "recreate ")
		},
		"criar a que nunca existiu": func(t *testing.T, a *accessEnv) {
			a.Prov.Fail["create"] = errors.New("sem imagem")
			sb, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
			if err != nil {
				t.Fatal(err)
			}
			a.sb = cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed)
			delete(a.Prov.Fail, "create")
			swapAt(a, "create ")
		},
	} {
		a := setupAccess(t)
		a.Prov.Checks = true
		a.Prov.SetLogin(a.Ana.ID, "claude", "org-a")
		a.suspend(t)
		if _, err := a.Svc.Resume(ctx, a.Ana, a.sb.ID); err != nil { // a primeira conta
			t.Fatal(err)
		}
		cptest.WaitState(t, a.Env, a.sb.ID, cp.StateRunning)
		a.suspend(t)
		prepare(t, a)
		got := resumed(t, a.Env, a.sb.ID)
		up := false
		for ref := range a.Prov.Up {
			up = up || strings.HasSuffix(ref, a.sb.ID) && a.Prov.Up[ref]
		}
		if got.State == cp.StateRunning || up || !strings.Contains(got.LastError, "mudou de conta") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// flaky falha nas primeiras vezes em que perguntam.
type flaky struct {
	*cptest.Provider
	running, checked int
}

func (p *flaky) Running(ctx context.Context, ref string) (bool, error) {
	if p.running--; p.running >= 0 {
		return false, errors.New("o cluster não respondeu")
	}
	return p.Provider.Running(ctx, ref)
}

func (p *flaky) CheckedLogins(ctx context.Context, ref string) ([]protocol.SavedLogin, bool, error) {
	if p.checked--; p.checked >= 0 {
		return nil, false, errors.New("o cluster não respondeu")
	}
	return p.Provider.CheckedLogins(ctx, ref)
}

func TestFalhaPassageiraNaoDesligaASandbox(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		running, checked int
		want             cp.SandboxState
	}{{1, 0, cp.StateRunning}, {0, 2, cp.StateRunning}, {2, 2, cp.StateRunning}, {0, 1000, cp.StateFailed}, {1000, 0, cp.StateFailed}} {
		e := setupChecks(t)
		e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
		p := &flaky{Provider: e.Prov, checked: c.checked}
		e.Build(cptest.Config(), e.Store, p, nil, nil)
		sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		if err != nil {
			t.Fatal(err)
		}
		if c.checked == 1000 {
			cptest.WaitState(t, e, sb.ID, cp.StateFailed)
			continue
		}
		cptest.WaitState(t, e, sb.ID, cp.StateRunning)
		if err := e.Store.UpdateSandbox(ctx, sb.ID, cp.StateRunning, cp.StateResuming, "", ""); err != nil {
			t.Fatal(err)
		}
		p.running, p.checked = c.running, c.checked
		if err := e.Svc.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		if cptest.WaitState(t, e, sb.ID, c.want); (len(withdrawals(e)) > 0) != (c.want == cp.StateFailed) {
			t.Errorf("%+v: %v", c, withdrawals(e))
		}
	}
}

// A que passou do prazo não é desligada, e o agente dela pode ligar depois, sem a palavra final
// sobre o login. Com ela em falha, a plataforma não lhe entrega nada. O perfil e os servidores MCP
// têm o teste deles.
func TestSandboxQueLigaDepoisDoPrazoNaoRecebeNada(t *testing.T) {
	ctx := context.Background()
	a := setupAccess(t)
	credential := a.env()["AGENTD_CREDENTIAL"]
	if err := a.Store.UpdateSandbox(ctx, a.sb.ID, cp.StateRunning, cp.StateFailed, "", "prazo"); err != nil {
		t.Fatal(err)
	}
	a.refused(t, "renovar o acesso", credential)
	_, _, starting := a.Svc.StartingSandbox(ctx, a.sb.ID)
	_, _, agent := a.Svc.AgentSandbox(ctx, a.sb.ID)
	_, vars := a.Svc.StartingVariables(ctx, a.sb.ID)
	for what, err := range map[string]error{"o que busca ao partir": starting, "as ferramentas": agent, "as variáveis": vars} {
		if !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s: %v", what, err)
		}
	}
}
