package controlplane_test

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

// lines é um registro que se pode ler enquanto outros escrevem.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// failures são as linhas de erro.
func (l *lines) failures() (out []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for line := range strings.Lines(l.buf.String()) {
		if strings.Contains(line, "level=ERROR") {
			out = append(out, line)
		}
	}
	return out
}

// trigger roda algo uma vez, no meio da próxima chamada que começa como se pediu.
type trigger struct {
	mu   sync.Mutex
	call string
	do   func()
}

func (g *trigger) set(call string, do func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.call, g.do = call, do
}

func (g *trigger) fire(call string) {
	g.mu.Lock()
	do := g.do
	if do == nil || !strings.HasPrefix(call, g.call) {
		g.mu.Unlock()
		return
	}
	g.do = nil
	g.mu.Unlock()
	do()
}

// cancelEnv é uma plataforma em que se para no meio de uma chamada ao provider ou ao banco.
type cancelEnv struct {
	cptest.Env
	t     *testing.T
	log   *lines
	meter *recorder
	db    *storetest.Faulty
	at    trigger // no provider
	query trigger // no banco
}

func setupCancel(t *testing.T) *cancelEnv {
	t.Helper()
	e := &cancelEnv{Env: cptest.Setup(t, nil, nil), t: t, log: &lines{}, meter: &recorder{}}
	e.Log = slog.New(slog.NewTextHandler(e.log, nil))
	e.db = storetest.NewFaulty(e.Store)
	e.db.Before, e.Prov.Hook = e.query.fire, e.at.fire
	e.restart()
	withBigger(t, e.Env)
	return e
}

// restart é a plataforma que volta depois de uma queda, com os mesmos dados.
func (e *cancelEnv) restart() {
	e.Build(cptest.Config(), e.db, e.Prov, nil, nil)
	e.Svc.UseMeter(e.meter)
}

func (e *cancelEnv) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *cancelEnv) state(id string) cp.SandboxState {
	e.t.Helper()
	sb, err := e.Store.GetSandbox(context.Background(), id)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		e.t.Fatal(err)
	}
	return sb.State
}

// gone confere que não sobrou nada da sandbox.
func (e *cancelEnv) gone(what, id string) {
	e.t.Helper()
	if state := e.state(id); state != "" {
		e.t.Errorf("%s: ainda no banco, %s", what, state)
	}
	if ref, err := e.Prov.Find(context.Background(), id); !errors.Is(err, provider.ErrNotFound) {
		e.t.Errorf("%s: sobrou o container %s (%v)", what, ref, err)
	}
	for _, call := range []string{"leftovers " + id, "delvol " + cp.WorkspaceVolume(id), "delvol " + cp.HomeVolume(id)} {
		if !slices.Contains(e.Prov.Calls, call) {
			e.t.Errorf("%s: faltou %q", what, call)
		}
	}
}

// quiet confere que cancelar não passou por falha.
func (e *cancelEnv) quiet(what string) {
	e.t.Helper()
	if got := e.log.failures(); len(got) != 0 {
		e.t.Errorf("%s: no registro: %v", what, got)
	}
	for _, call := range e.meter.take() {
		if strings.Contains(call, "err") || strings.Contains(call, "falh") {
			e.t.Errorf("%s: nas medidas: %s", what, call)
		}
	}
}

func (e *cancelEnv) audited(id string) (out []string) {
	e.t.Helper()
	entries, err := e.Store.TargetAudit(context.Background(), []string{id}, 100)
	e.must(err)
	for _, a := range entries {
		out = append(out, a.Action+": "+a.Detail)
	}
	return out
}

func (e *cancelEnv) suspended() cp.Sandbox {
	e.t.Helper()
	sb := cptest.RunningSandbox(e.t, e.Env)
	_, err := e.Svc.Suspend(context.Background(), e.Ana, sb.ID)
	e.must(err)
	return cptest.WaitState(e.t, e.Env, sb.ID, cp.StateSuspended)
}

func (e *cancelEnv) starting() (cp.Sandbox, error) {
	return e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
}

func TestCancelarACriacaoEmCadaEtapa(t *testing.T) {
	ctx := context.Background()
	for _, step := range []string{"logins", "create"} {
		t.Run(step, func(t *testing.T) {
			e := setupCancel(t)
			var during cp.SandboxState
			var touched bool
			e.at.set(step, func() {
				list, err := e.Store.ListSandboxes(ctx, cp.Everything)
				e.must(err)
				id := list[0].ID
				e.must(e.Svc.Delete(ctx, e.Ana, id))
				during = e.state(id)
				touched = slices.Contains(e.Prov.Calls, "delvol "+cp.WorkspaceVolume(id))
				// Quem não a vê mais ligando não pode ligá-la, e apagar de novo não é aceito.
				if _, err := e.Svc.Resume(ctx, e.Ana, id); !errors.Is(err, cp.ErrInvalidTransition) {
					t.Errorf("retomar: %v", err)
				}
				if err := e.Svc.Delete(ctx, e.Ana, id); !errors.Is(err, cp.ErrInvalidTransition) {
					t.Errorf("apagar duas vezes: %v", err)
				}
			})
			sb, err := e.starting()
			e.must(err)
			e.Svc.Wait()
			if during != cp.StateDeleting || touched {
				t.Errorf("nada se apaga antes de a criação parar: %s %v", during, touched)
			}
			e.gone(step, sb.ID)
			e.quiet(step)
			if got := e.audited(sb.ID); !slices.Contains(got, "sandbox.delete: enquanto era criada") {
				t.Errorf("auditoria: %v", got)
			}
		})
	}
}

// Cancelada antes de a criação começar, ela nem chega ao provider.
func TestCancelarLogoDepoisDeCriar(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	// O último passo de CreateSandbox: a operação está registrada e ainda não começou.
	e.query.set("GetSandbox", func() {
		list, err := e.Store.ListSandboxes(ctx, cp.Everything)
		e.must(err)
		e.must(e.Svc.Delete(ctx, e.Ana, list[0].ID))
	})
	sb, err := e.starting()
	e.must(err)
	e.Svc.Wait()
	e.gone("logo depois", sb.ID)
	e.quiet("logo depois")
	for _, call := range e.Prov.Calls {
		if strings.HasPrefix(call, "create ") {
			t.Errorf("criou a cancelada: %v", e.Prov.Calls)
		}
	}
}

func isRunningLimit(err error) bool {
	_, ok := errors.AsType[*cp.RunningLimitError](err)
	return ok
}

func TestCancelarLiberaAsLigadasNaHora(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	limits, err := e.Svc.Limits(ctx)
	e.must(err)
	limits.RunningPerUser = 1
	e.must(e.Svc.SetLimits(ctx, e.Admin, &limits, ""))
	entered, release := make(chan struct{}), make(chan struct{})
	e.at.set("create", func() { close(entered); <-release })
	first, err := e.starting()
	e.must(err)
	<-entered
	if _, err := e.starting(); !isRunningLimit(err) {
		t.Fatalf("a que nasce ocupa a vaga: %v", err)
	}
	e.must(e.Svc.Delete(ctx, e.Ana, first.ID))
	second, err := e.starting() // a primeira ainda não parou
	close(release)
	e.must(err)
	cptest.WaitState(t, e.Env, second.ID, cp.StateRunning)
	e.gone("primeira", first.ID)
}

// A criação que não para não deixa nada ser apagado: ela ainda poderia criar o que sobraria.
func TestCancelarACriacaoQueNaoPara(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		e := setupCancel(t)
		release := make(chan struct{})
		e.at.set("create", func() { <-release })
		sb, err := e.starting()
		e.must(err)
		synctest.Wait()
		e.must(e.Svc.Delete(ctx, e.Ana, sb.ID))
		time.Sleep(5 * time.Minute)
		now, err := e.Store.GetSandbox(ctx, sb.ID)
		e.must(err)
		if now.State != cp.StateFailed || !strings.Contains(now.LastError, "ainda não parou") || slices.Contains(e.Prov.Calls, "delvol "+cp.WorkspaceVolume(sb.ID)) {
			t.Errorf("%s %q %v", now.State, now.LastError, e.Prov.Calls)
		}
		if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); !errors.Is(err, cp.ErrConflict) || e.state(sb.ID) != cp.StateFailed {
			t.Errorf("retomar ligaria a mesma sandbox duas vezes: %v", err)
		}
		e.must(e.Svc.Delete(ctx, e.Ana, sb.ID)) // espera pela mesma operação
		time.Sleep(time.Second)
		if got := e.state(sb.ID); got != cp.StateDeleting {
			t.Errorf("apagar de novo volta a esperar: %s", got)
		}
		close(release)
		e.Svc.Wait()
		e.gone("depois de parar", sb.ID)
	})
}

// Se ela ligou entre ler e gravar, o pedido era de cancelar, e uma ligada pode ter trabalho: apagar é
// recusado. Suspender não perde nada, e segue.
func TestCancelarAQueAcabouDeLigar(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct{ resumed, suspend bool }{
		"apagar a criada":      {},
		"apagar a retomada":    {resumed: true},
		"suspender a retomada": {resumed: true, suspend: true},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupCancel(t)
			release := make(chan struct{})
			var sb cp.Sandbox
			var err error
			if c.resumed {
				sb = e.suspended()
				e.at.set("start", func() { <-release })
				_, err = e.Svc.Resume(ctx, e.Ana, sb.ID)
			} else {
				e.at.set("create", func() { <-release })
				sb, err = e.starting()
			}
			e.must(err)
			e.query.set("InterruptSandbox", func() {
				close(release)
				e.Svc.Wait()
			})
			if c.suspend {
				_, err = e.Svc.Suspend(ctx, e.Ana, sb.ID)
				e.must(err)
				cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
				if got := e.audited(sb.ID); slices.Contains(got, "sandbox.suspend: enquanto era retomada") {
					t.Errorf("ela já estava ligada: %v", got)
				}
			} else {
				err = e.Svc.Delete(ctx, e.Ana, sb.ID)
				e.Svc.Wait()
				if changed, ok := errors.AsType[*cp.StateChangedError](err); !ok || changed.Now != cp.StateRunning || !strings.Contains(err.Error(), "agora está ligada") {
					t.Errorf("%v", err)
				}
				if got := e.audited(sb.ID); e.state(sb.ID) != cp.StateRunning || slices.ContainsFunc(got, func(a string) bool { return strings.HasPrefix(a, "sandbox.delete") }) {
					t.Errorf("%s %v", e.state(sb.ID), got)
				}
				// Quem pede de novo já sabe que ela está ligada.
				e.must(e.Svc.Delete(ctx, e.Ana, sb.ID))
				e.Svc.Wait()
				e.gone("de novo", sb.ID)
			}
			e.quiet("ligou antes")
		})
	}
}

// Quem diz em que estado viu a sandbox só age se ela ainda está nele.
func TestPedidoComOEstadoQueAPessoaViu(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	sb := cptest.RunningSandbox(t, e.Env)
	changed := func(what string, err error) {
		t.Helper()
		if _, ok := errors.AsType[*cp.StateChangedError](err); !ok || e.state(sb.ID) != cp.StateRunning {
			t.Errorf("%s: %v, %s", what, err, e.state(sb.ID))
		}
	}
	changed("apagar", e.Svc.DeleteSeen(ctx, e.Ana, sb.ID, cp.StateProvisioning))
	_, err := e.Svc.SuspendSeen(ctx, e.Ana, sb.ID, cp.StateResuming)
	changed("suspender", err)
	if err := e.Svc.DeleteSeen(ctx, e.Person(t, "vera", cp.RoleDev), sb.ID, cp.StateProvisioning); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("quem não a vê não descobre o estado dela: %v", err)
	}
	_, err = e.Svc.SuspendSeen(ctx, e.Ana, sb.ID, cp.StateRunning)
	e.must(err)
	cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
	e.must(e.Svc.DeleteSeen(ctx, e.Ana, sb.ID, cp.StateSuspended))
	e.Svc.Wait()
	e.gone("como foi vista", sb.ID)
}

func TestCancelarARetomada(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	sb := e.suspended()
	for _, step := range []string{"logins", "start"} {
		e.at.set(step, func() {
			got, err := e.Svc.Suspend(ctx, e.Ana, sb.ID)
			e.must(err)
			if got.State != cp.StateSuspending {
				t.Errorf("%s: %s", step, got.State)
			}
		})
		_, err := e.Svc.Resume(ctx, e.Ana, sb.ID)
		e.must(err)
		now := cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
		if stopped, err := e.Prov.Stopped(ctx, now.ProviderRef); err != nil || !stopped || now.ProviderRef != sb.ProviderRef || now.LastError != "" {
			t.Errorf("%s: parada %v %v, %+v", step, stopped, err, now)
		}
	}
	e.quiet("cancelar a retomada")
	if got := e.audited(sb.ID); !slices.Contains(got, "sandbox.suspend: enquanto era retomada") {
		t.Errorf("auditoria: %v", got)
	}
	for _, call := range e.Prov.Calls {
		if strings.HasPrefix(call, "delvol") || strings.HasPrefix(call, "delete ") {
			t.Errorf("cancelar a retomada apagou algo: %s", call)
		}
	}
	_, err := e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.must(err)
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)

	// Apagar também cancela.
	_, err = e.Svc.Suspend(ctx, e.Ana, sb.ID)
	e.must(err)
	cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
	e.at.set("start", func() { e.must(e.Svc.Delete(ctx, e.Ana, sb.ID)) })
	_, err = e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.must(err)
	e.Svc.Wait()
	e.gone("apagar retomando", sb.ID)
	if got := e.audited(sb.ID); !slices.Contains(got, "sandbox.delete: enquanto era retomada") {
		t.Errorf("auditoria: %v", got)
	}
}

// A que refazia o ambiente guarda o que se perdeu e a referência do que chegou a nascer.
func TestCancelarARecriacaoGuardaAPerda(t *testing.T) {
	ctx := context.Background()
	for _, step := range []string{"volume", "recreate"} {
		l := setupLost(t)
		l.lose(t, cp.HomeVolume(l.sb.ID))
		done := false
		l.Prov.Hook = func(call string) {
			if !done && strings.HasPrefix(call, step) {
				done = true
				if _, err := l.Svc.Suspend(ctx, l.Ana, l.sb.ID); err != nil {
					t.Error(err)
				}
			}
		}
		if _, err := l.Svc.Resume(ctx, l.Ana, l.sb.ID); err != nil {
			t.Fatal(err)
		}
		sb := cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
		if !strings.Contains(sb.LastError, "conversas") {
			t.Errorf("%s: esqueceu o que se perdeu: %q", step, sb.LastError)
		}
		if step == "recreate" && sb.ProviderRef != "ref2-"+sb.ID {
			t.Errorf("a referência nova: %q", sb.ProviderRef)
		}
		if sb := l.resume(t, cp.StateRunning); !strings.Contains(sb.LastError, "conversas") {
			t.Errorf("%s: retomar conta o que se perdeu: %q", step, sb.LastError)
		}
	}
}

// Cancelar a retomada da que nunca existiu a devolve a "falhou", sem aviso de falha.
func TestCancelarARetomadaDaQueNuncaExistiu(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	e.Prov.Fail["create"] = errors.New("sem espaço")
	sb, err := e.starting()
	e.must(err)
	cptest.WaitState(t, e.Env, sb.ID, cp.StateFailed)
	delete(e.Prov.Fail, "create")
	e.log.buf.Reset()
	e.meter.take()
	e.at.set("logins", func() {
		_, err := e.Svc.Suspend(ctx, e.Ana, sb.ID)
		e.must(err)
	})
	_, err = e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.must(err)
	now := cptest.WaitState(t, e.Env, sb.ID, cp.StateFailed)
	if !strings.HasPrefix(now.LastError, "Retomada cancelada") {
		t.Errorf("%q", now.LastError)
	}
	e.quiet("nunca existiu")

	// O ambiente que nasceu antes de a operação parar fica com ela, desligado.
	e.at.set("create", func() {
		_, err := e.Svc.Suspend(ctx, e.Ana, sb.ID)
		e.must(err)
	})
	_, err = e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.must(err)
	if now := cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended); now.ProviderRef == "" || now.LastError != "" {
		t.Errorf("%+v", now)
	}
	_, err = e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.must(err)
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
}

// Apagar a nova de uma troca nunca leva a anterior, em nenhuma etapa.
func TestCancelarATrocaGuardaAAnterior(t *testing.T) {
	ctx := context.Background()
	for _, step := range []string{"logins", "stop", "copy", "create"} {
		t.Run(step, func(t *testing.T) {
			e := setupCancel(t)
			old := cptest.RunningSandbox(t, e.Env)
			var r result
			var moved cp.Sandbox
			e.at.set(step, func() {
				list, err := e.Store.ListSandboxes(ctx, cp.Everything)
				e.must(err)
				for _, sb := range list {
					if sb.State == cp.StateProvisioning {
						if v, err := e.Svc.View(ctx, e.Ana, sb.ID); err != nil || v.MovedFrom != old.ID {
							t.Errorf("a tela precisa saber que é uma troca: %q %v", v.MovedFrom, err)
						}
						e.must(e.Svc.Delete(ctx, e.Ana, sb.ID))
					}
				}
			})
			moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, r.done)
			e.must(err)
			e.Svc.Wait()
			e.gone(step, moved.ID)
			e.quiet(step)
			want := cp.StateSuspended
			if step == "logins" { // nem chegou a parar a anterior
				want = cp.StateRunning
			}
			if got := e.state(old.ID); got != want {
				t.Errorf("a anterior: %s", got)
			}
			if r.calls != 1 || r.err == nil {
				t.Errorf("quem pediu a troca precisa saber que ela falhou: %d %v", r.calls, r.err)
			}
			if slices.Contains(e.Prov.Calls, "delvol "+cp.WorkspaceVolume(old.ID)) {
				t.Error("apagou o workspace da anterior")
			}
		})
	}
}

// A corrida no fim da troca: a nova é apagada quando já ligou, antes ou depois de isso ser gravado.
// E, se nem dá para gravar que ela ligou, a anterior também fica.
func TestFimDaTrocaNuncaPerdeAsDuas(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		method string
		fail   bool
	}{
		"ao gravar que ligou":       {method: "UpdateSandbox"},
		"ao passar o trabalho":      {method: "ReplaceSandbox"},
		"o banco não grava":         {method: "UpdateSandbox", fail: true},
		"o banco não passa o resto": {method: "ReplaceSandbox", fail: true},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupCancel(t)
			old := e.suspended()
			var r result
			var moved cp.Sandbox
			ready := make(chan struct{})
			e.at.set("create", func() {
				<-ready
				e.query.set(c.method, func() {
					if c.fail {
						e.db.Fail(c.method)
						return
					}
					e.must(e.Svc.Delete(ctx, e.Ana, moved.ID))
				})
			})
			moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, r.done)
			e.must(err)
			close(ready)
			e.Svc.Wait()
			if got := e.state(old.ID); got != cp.StateSuspended || slices.Contains(e.Prov.Calls, "delvol "+cp.WorkspaceVolume(old.ID)) {
				t.Errorf("a anterior: %q", got)
			}
			if !c.fail {
				e.gone(name, moved.ID)
			}
			if gotErr := r.err != nil; gotErr != (c.method == "UpdateSandbox" || !c.fail) {
				t.Errorf("o resultado: %v", r.err)
			}
		})
	}
}

// Quem pediu para cancelar viu a nova ligando. Se a troca termina antes de o pedido valer, o trabalho
// já é só da nova, e ela fica.
func TestCancelarDepoisDaTrocaNaoApagaANova(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	old := e.suspended()
	release := make(chan struct{})
	e.at.set("create", func() { <-release })
	var r result
	moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, r.done)
	e.must(err)
	e.query.set("InterruptSandbox", func() {
		close(release)
		e.Svc.Wait()
	})
	err = e.Svc.Delete(ctx, e.Ana, moved.ID)
	e.Svc.Wait()
	if !errors.Is(err, cp.ErrInvalidTransition) {
		t.Errorf("%v", err)
	}
	if got := e.state(moved.ID); r.err != nil || got != cp.StateRunning || e.state(old.ID) != "" {
		t.Errorf("a nova %q, a anterior %q, %v", got, e.state(old.ID), r.err)
	}
	if slices.Contains(e.Prov.Calls, "delvol "+cp.WorkspaceVolume(moved.ID)) {
		t.Error("apagou o único workspace que restava")
	}
}

// strict é um provider que, como os de verdade, recusa o pedido de uma operação cancelada.
type strict struct{ *cptest.Provider }

func (p strict) Stop(ctx context.Context, ref string) error {
	return cmp.Or(ctx.Err(), p.Provider.Stop(ctx, ref))
}

func (p strict) Delete(ctx context.Context, ref string) error {
	return cmp.Or(ctx.Err(), p.Provider.Delete(ctx, ref))
}

func (p strict) DeleteVolume(ctx context.Context, name string) error {
	return cmp.Or(ctx.Err(), p.Provider.DeleteVolume(ctx, name))
}

// Suspender a nova no fim da troca, como faz a plataforma se o acesso dela foi cortado, não interrompe
// a exclusão da anterior.
func TestSuspenderANovaNoFimDaTroca(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	e.Build(cptest.Config(), e.db, strict{e.Prov}, nil, nil)
	old := e.suspended()
	ready := make(chan struct{})
	var moved cp.Sandbox
	e.at.set("create", func() {
		<-ready
		e.must(e.Store.UpdateAgentCredential(ctx, moved.ID, func(c cp.AgentCredential) cp.AgentCredential { c.Revoked = true; return c }))
	})
	var r result
	moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, r.done)
	e.must(err)
	close(ready)
	e.Svc.Wait()
	before, _ := e.Store.GetSandbox(ctx, old.ID)
	if r.err != nil || before.State != "" || e.state(moved.ID) != cp.StateSuspended {
		t.Errorf("a anterior %q %q, a nova %q, %v", before.State, before.LastError, e.state(moved.ID), r.err)
	}
}

// Se o banco não grava que a nova ligou, a plataforma insiste. Se ele não volta, a nova para antes de
// a anterior religar.
func TestTrocaQueOBancoNaoGrava(t *testing.T) {
	for name, back := range map[string]bool{"volta logo": true, "não volta": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				e := setupCancel(t)
				old := e.suspended()
				ready := make(chan struct{})
				e.at.set("create", func() {
					<-ready
					e.query.set("UpdateSandbox", func() {
						e.db.Fail("UpdateSandbox")
						if back {
							time.AfterFunc(2*time.Second, func() { e.db.Fail() })
						}
					})
				})
				var moved cp.Sandbox
				var got error
				up := true
				moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, func(ctx context.Context, _ cp.Sandbox, err error) {
					stopped, stopErr := e.Prov.Stopped(ctx, "ref-"+moved.ID)
					got, up = err, stopErr == nil && !stopped
				})
				e.must(err)
				close(ready)
				e.Svc.Wait()
				if back {
					if got != nil || !up || e.state(moved.ID) != cp.StateRunning || e.state(old.ID) != "" {
						t.Errorf("%v %v, a nova %q, a anterior %q", got, up, e.state(moved.ID), e.state(old.ID))
					}
					return
				}
				if got == nil || up || e.state(old.ID) != cp.StateSuspended {
					t.Errorf("%v, a nova de pé: %v, a anterior %q", got, up, e.state(old.ID))
				}
				e.db.Fail()
				e.restart()
				e.must(e.Svc.Reconcile(ctx))
				if state := e.state(moved.ID); state != cp.StateFailed {
					t.Errorf("depois de reiniciar: %s", state)
				}
			})
		})
	}
}

// lostReply grava que a sandbox ligou, mas a resposta não chega na primeira vez.
type lostReply struct {
	cp.Store
	once sync.Once
	// blind é quanto a leitura também falha depois disso.
	blind time.Duration
	until time.Time
}

func (l *lostReply) GetSandbox(ctx context.Context, id string) (cp.Sandbox, error) {
	if time.Now().Before(l.until) {
		return cp.Sandbox{}, errors.New("a conexão caiu")
	}
	return l.Store.GetSandbox(ctx, id)
}

func (l *lostReply) UpdateSandbox(ctx context.Context, id string, from, to cp.SandboxState, ref, msg string) error {
	err := l.Store.UpdateSandbox(ctx, id, from, to, ref, msg)
	if to == cp.StateRunning {
		l.once.Do(func() { err, l.until = errors.New("a conexão caiu"), time.Now().Add(l.blind) })
	}
	return err
}

// A gravação que valeu sem que a resposta chegasse não é um cancelamento.
func TestRespostaPerdidaAoGravarQueLigou(t *testing.T) {
	for name, blind := range map[string]time.Duration{"e a leitura volta": 0, "e a leitura demora a voltar": 2 * time.Second} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				e := setupCancel(t)
				old := e.suspended()
				e.db.Store = &lostReply{Store: e.Store, blind: blind}
				var r result
				moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, r.done)
				e.must(err)
				e.Svc.Wait()
				stopped, err := e.Prov.Stopped(ctx, "ref-"+moved.ID)
				if r.err != nil || err != nil || stopped || e.state(moved.ID) != cp.StateRunning || e.state(old.ID) != "" {
					t.Errorf("%v %v, a nova %q (parada: %v), a anterior %q", r.err, err, e.state(moved.ID), stopped, e.state(old.ID))
				}
			})
		})
	}
}

// Cancelar não prova que a base do repositório é ruim.
func TestCancelarNaoApagaABase(t *testing.T) {
	ctx := context.Background()
	e := setupBases(t)
	cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	before := bases(t, e)
	var id string
	ready := make(chan struct{})
	done := false
	e.Prov.Hook = func(call string) {
		if !done && strings.HasPrefix(call, "create") {
			done = true
			<-ready
			if err := e.Svc.Delete(ctx, e.Ana, id); err != nil {
				t.Error(err)
			}
		}
	}
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: cp.AutoBlueprint, RepoURL: autoRepo})
	if err != nil {
		t.Fatal(err)
	}
	id = sb.ID
	close(ready)
	if after := bases(t, e); len(before) != 1 || len(after) != 1 || after[0].Volume != before[0].Volume {
		t.Errorf("antes %+v, depois %+v", before, after)
	}
}

// A vaga tomada por uma criação cancelada some com ela.
func TestCancelarSoltaAVagaPronta(t *testing.T) {
	ctx := context.Background()
	e := setupReadySlots(t, 1)
	id := e.ready()
	done := false
	e.Prov.Hook = func(call string) {
		if !done && strings.HasPrefix(call, "create "+id) {
			done = true
			if err := e.Svc.Delete(ctx, e.Ana, id); err != nil {
				t.Error(err)
			}
		}
	}
	if sb, err := e.create(cp.CreateSandboxRequest{}); err != nil || sb.ID != id {
		t.Fatalf("%+v %v", sb, err)
	}
	if _, err := e.Store.GetSandbox(ctx, id); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("%v", err)
	}
	if left := e.cluster.Left(id); len(left) != 0 {
		t.Errorf("sobrou no cluster: %v", left)
	}
	for _, slot := range e.slots() {
		if slot.ID == id {
			t.Errorf("sobrou no banco: %+v", slot)
		}
	}
}

// Um reinício termina o que se pediu, sem confundir com a sandbox de um backup restaurado.
func TestReinicioTerminaOCancelamento(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		resume bool
		cancel func(e *cancelEnv, id string) error
		want   cp.SandboxState
	}{
		"apagar criando": {false, func(e *cancelEnv, id string) error { return e.Svc.Delete(ctx, e.Ana, id) }, ""},
		"apagar ligando": {true, func(e *cancelEnv, id string) error { return e.Svc.Delete(ctx, e.Ana, id) }, ""},
		"cancelar ligando": {true, func(e *cancelEnv, id string) error {
			_, err := e.Svc.Suspend(ctx, e.Ana, id)
			return err
		}, cp.StateSuspended},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupCancel(t)
			var sb cp.Sandbox
			entered, hold := make(chan struct{}), make(chan struct{})
			stay := func() { close(entered); <-hold }
			var err error
			if c.resume {
				sb = e.suspended()
				e.at.set("start", stay)
				_, err = e.Svc.Resume(ctx, e.Ana, sb.ID)
			} else {
				e.at.set("create", stay)
				sb, err = e.starting()
			}
			e.must(err)
			<-entered
			e.must(c.cancel(e, sb.ID))
			// A réplica morre com a operação no meio: outra sobe com o mesmo banco.
			before := e.Svc
			e.restart()
			e.must(e.Svc.Reconcile(ctx))
			if c.want == "" {
				if got := e.state(sb.ID); got != "" {
					t.Errorf("%s", got)
				}
			} else {
				now := cptest.WaitState(t, e.Env, sb.ID, c.want)
				if stopped, err := e.Prov.Stopped(ctx, now.ProviderRef); err != nil || !stopped || now.LastError != "" {
					t.Errorf("%v %v %q", stopped, err, now.LastError)
				}
			}
			close(hold)
			before.Wait()
		})
	}
}

// Os volumes só saem depois do que os prende: se a limpeza falha, apagar de novo a termina.
func TestLimpezaQueFalhaNaoApagaOsVolumes(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	sb := e.suspended()
	down := errors.New("fora do ar")
	e.Prov.Fail["leftovers"] = down
	e.must(e.Svc.Delete(ctx, e.Ana, sb.ID))
	e.Svc.Wait()
	if state := e.state(sb.ID); state != cp.StateFailed || slices.Contains(e.Prov.Calls, "delvol "+cp.WorkspaceVolume(sb.ID)) {
		t.Errorf("%s %v", state, e.Prov.Calls)
	}
	delete(e.Prov.Fail, "leftovers")
	e.must(e.Svc.Delete(ctx, e.Ana, sb.ID))
	e.Svc.Wait()
	e.gone("de novo", sb.ID)
}

// Sem saber do ambiente, a plataforma não a dá por suspensa: ela poderia estar ligada.
func TestReinicioSemSaberDoAmbienteNaoDizSuspensa(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	sb := e.suspended()
	entered, hold := make(chan struct{}), make(chan struct{})
	e.at.set("start", func() { close(entered); <-hold })
	_, err := e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.must(err)
	<-entered
	_, err = e.Svc.Suspend(ctx, e.Ana, sb.ID)
	e.must(err)
	before := e.Svc
	e.Prov.Fail["find"] = errors.New("fora do ar")
	e.restart()
	e.must(e.Svc.Reconcile(ctx))
	if state := e.state(sb.ID); state != cp.StateFailed {
		t.Errorf("%s", state)
	}
	delete(e.Prov.Fail, "find")
	close(hold)
	before.Wait()
	_, err = e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.must(err)
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
}

// A parte que ligou entre a divisão lê-la e cancelá-la tem trabalho: é desligada, e não apagada.
func TestCancelarAParteQueAcabouDeLigar(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	sb, err := e.starting()
	e.must(err)
	e.Svc.Wait()
	if state := e.state(sb.ID); sb.State != cp.StateProvisioning || state != cp.StateRunning {
		t.Fatalf("%s %s", sb.State, state)
	}
	e.must(e.Svc.CancelForSplit(ctx, sb))
	e.Svc.Wait()
	if state := e.state(sb.ID); state != cp.StateSuspended {
		t.Errorf("%s", state)
	}
}

// Quem não pode apagar nem suspender uma ligada também não a cancela.
func TestQuemNaoPodeNaoCancela(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember})
	viewer := e.Person(t, "vera", cp.RoleDev)
	release := make(chan struct{})
	e.at.set("create", func() { <-release })
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	e.must(err)
	try := func(user cp.User) [2]string {
		_, suspend := e.Svc.Suspend(ctx, user, sb.ID)
		text := func(err error) string {
			switch {
			case errors.Is(err, cp.ErrNotFound):
				return "não acha"
			case errors.Is(err, cp.ErrForbidden):
				return "não pode"
			}
			t.Errorf("%s: %v", user.Name, err)
			return ""
		}
		return [2]string{text(e.Svc.Delete(ctx, user, sb.ID)), text(suspend)}
	}
	bia, other := try(e.Bia), try(viewer)
	if got := e.state(sb.ID); got != cp.StateProvisioning {
		t.Fatalf("alguém a cancelou: %s", got)
	}
	// Suspender não vale para a que está sendo criada, nem para quem é dono dela.
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); !errors.Is(err, cp.ErrInvalidTransition) {
		t.Errorf("suspender criando: %v", err)
	}
	close(release)
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
	if try(e.Bia) != bia || try(viewer) != other {
		t.Error("a recusa mudou com o estado")
	}
}

// As rotinas da plataforma não interrompem quem está ligando.
func TestRotinasNaoCancelam(t *testing.T) {
	ctx := context.Background()
	e := setupCancel(t)
	sb := e.suspended()
	e.at.set("start", func() {
		for what, err := range map[string]error{
			"descartar": e.Svc.Discard(ctx, e.Ana, sb.ID),
			"divisão":   e.Svc.SuspendForSplit(ctx, sb.ID),
		} {
			if !errors.Is(err, cp.ErrInvalidTransition) {
				t.Errorf("%s: %v", what, err)
			}
		}
	})
	_, err := e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.must(err)
	cptest.WaitState(t, e.Env, sb.ID, cp.StateRunning)
}

func TestCancelamentosAoMesmoTempo(t *testing.T) {
	ctx := context.Background()
	for round := range 20 {
		e := setupCancel(t)
		sb := e.suspended()
		e.at.set("start", func() { time.Sleep(time.Duration(round%4) * 100 * time.Microsecond) })
		_, err := e.Svc.Resume(ctx, e.Ana, sb.ID)
		e.must(err)
		var wg sync.WaitGroup
		var deleted, suspended error
		again := make([]error, 2)
		wg.Go(func() { _, suspended = e.Svc.Suspend(ctx, e.Ana, sb.ID) })
		for i := range again {
			wg.Go(func() { again[i] = e.Svc.Delete(ctx, e.Ana, sb.ID) })
		}
		wg.Wait()
		e.Svc.Wait()
		if again[0] == nil && again[1] == nil {
			t.Error("dois pedidos de apagar aceitos")
		}
		deleted = again[0]
		if deleted != nil {
			deleted = again[1]
		}
		for _, err := range append(again, suspended) {
			if err != nil && !errors.Is(err, cp.ErrConflict) && !errors.Is(err, cp.ErrInvalidTransition) && !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("recusa: %v", err)
			}
		}
		if deleted == nil {
			e.gone("juntos", sb.ID)
		} else {
			cptest.WaitState(t, e.Env, sb.ID, cp.StateSuspended)
		}
		if got := e.log.failures(); len(got) != 0 {
			t.Errorf("%v", got)
		}

		// Apagar contra o fim da criação.
		fresh, err := e.starting()
		e.must(err)
		err = e.Svc.Delete(ctx, e.Ana, fresh.ID)
		e.Svc.Wait()
		if _, late := errors.AsType[*cp.StateChangedError](err); late { // ligou antes: fica
			if got := e.state(fresh.ID); got != cp.StateRunning {
				t.Errorf("recusou apagar a que ligou, e ela ficou %q", got)
			}
			continue
		}
		e.must(err)
		e.gone("contra o fim", fresh.ID)
	}
}
