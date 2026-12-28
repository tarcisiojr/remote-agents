package controlplane_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

// punctual recusa o contexto vencido, como o banco de verdade; o memstore o ignora.
type punctual struct{ cp.Store }

func (p punctual) UpdateSandbox(ctx context.Context, id string, from, to cp.SandboxState, ref, msg string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.Store.UpdateSandbox(ctx, id, from, to, ref, msg)
}

func (p punctual) DeleteSandbox(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.Store.DeleteSandbox(ctx, id)
}

func (p punctual) GetSandbox(ctx context.Context, id string) (cp.Sandbox, error) {
	if err := ctx.Err(); err != nil {
		return cp.Sandbox{}, err
	}
	return p.Store.GetSandbox(ctx, id)
}

func (p punctual) AgentCredential(ctx context.Context, id string) (cp.AgentCredential, error) {
	if err := ctx.Err(); err != nil {
		return cp.AgentCredential{}, err
	}
	return p.Store.AgentCredential(ctx, id)
}

func (p punctual) ReplaceSandbox(ctx context.Context, from, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.Store.ReplaceSandbox(ctx, from, to)
}

func (p punctual) DeleteRepoBase(ctx context.Context, volume string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.Store.DeleteRepoBase(ctx, volume)
}

var errSlow = errors.New("o cluster demorou demais")

// setupPunctual roda test num ambiente em que o tempo só anda quando todos esperam. late faz
// a próxima chamada ao provider que começa assim passar do prazo da operação e, com err, falhar.
func setupPunctual(t *testing.T, test func(t *testing.T, e cptest.Env, late func(call string, err error))) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		e := cptest.Setup(t, nil, nil)
		e.Build(cptest.Config(), punctual{e.Store}, e.Prov, nil, nil)
		withBigger(t, e)
		test(t, e, func(call string, err error) {
			word, _, _ := strings.Cut(call, " ")
			if err != nil {
				e.Prov.Fail[word] = err
			}
			slept := false
			e.Prov.Hook = func(got string) {
				if !slept && strings.HasPrefix(got, call) {
					slept = true
					time.Sleep(cp.OperationTimeout + time.Second)
				}
			}
		})
	})
}

func TestOperacaoQuePassaDoPrazoFalhaEPodeSerApagada(t *testing.T) {
	ctx := context.Background()
	suspended := func(t *testing.T, e cptest.Env) cp.Sandbox {
		sb := cptest.RunningSandbox(t, e)
		if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
			t.Fatal(err)
		}
		return cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	}
	for name, c := range map[string]struct {
		before func(*testing.T, cptest.Env) cp.Sandbox
		call   string
		op     func(e cptest.Env, id string) (string, error)
	}{
		"criar": {call: "create", op: func(e cptest.Env, _ string) (string, error) {
			sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
			return sb.ID, err
		}},
		"retomar": {before: suspended, call: "start", op: func(e cptest.Env, id string) (string, error) {
			_, err := e.Svc.Resume(ctx, e.Ana, id)
			return id, err
		}},
		"suspender": {before: cptest.RunningSandbox, call: "stop", op: func(e cptest.Env, id string) (string, error) {
			_, err := e.Svc.Suspend(ctx, e.Ana, id)
			return id, err
		}},
		"apagar": {before: suspended, call: "delete", op: func(e cptest.Env, id string) (string, error) {
			return id, e.Svc.Delete(ctx, e.Ana, id)
		}},
		"trocar": {before: suspended, call: "copy", op: func(e cptest.Env, id string) (string, error) {
			sb, err := e.Svc.MoveSandbox(ctx, e.Ana, id, "maior", true, nil)
			return sb.ID, err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			setupPunctual(t, func(t *testing.T, e cptest.Env, late func(string, error)) {
				id := ""
				if c.before != nil {
					id = c.before(t, e).ID
				}
				late(c.call, fmt.Errorf("%w: %w", errSlow, context.DeadlineExceeded))
				id, err := c.op(e, id)
				if err != nil {
					t.Fatal(err)
				}
				if sb := cptest.WaitState(t, e, id, cp.StateFailed); !strings.Contains(sb.LastError, errSlow.Error()) {
					t.Errorf("sem o motivo: %q", sb.LastError)
				}
				clear(e.Prov.Fail)
				if err := e.Svc.Delete(ctx, e.Ana, id); err != nil {
					t.Fatal(err)
				}
				e.Svc.Wait()
				if _, err := e.Store.GetSandbox(ctx, id); !errors.Is(err, cp.ErrNotFound) {
					t.Errorf("deveria ter sido apagada: %v", err)
				}
			})
		})
	}
}

// O que terminou, mesmo depois do prazo, termina também no registro.
func TestExclusaoQueTerminaDepoisDoPrazoTiraORegistro(t *testing.T) {
	ctx := context.Background()
	setupPunctual(t, func(t *testing.T, e cptest.Env, late func(string, error)) {
		sb := cptest.RunningSandbox(t, e)
		late("delvol "+cp.HomeVolume(sb.ID), nil)
		if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
		if got, err := e.Store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("ficou em %q: %v", got.State, err)
		}
	})
}

func TestTrocaQueTerminaDepoisDoPrazoApagaAAnterior(t *testing.T) {
	ctx := context.Background()
	for name, call := range map[string]string{"ao criar a nova": "create", "ao apagar a anterior": "delvol ra-cfg-"} {
		t.Run(name, func(t *testing.T) {
			setupPunctual(t, func(t *testing.T, e cptest.Env, late func(string, error)) {
				old := cptest.RunningSandbox(t, e)
				late(call, nil)
				var expired error
				moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, func(ctx context.Context, _ cp.Sandbox, _ error) { expired = ctx.Err() })
				if err != nil {
					t.Fatal(err)
				}
				cptest.WaitState(t, e, moved.ID, cp.StateRunning)
				if got, err := e.Store.GetSandbox(ctx, old.ID); !errors.Is(err, cp.ErrNotFound) {
					t.Errorf("a anterior ficou em %q: %v", got.State, err)
				}
				if expired != nil {
					t.Errorf("quem continua o trabalho recebeu um prazo vencido: %v", expired)
				}
			})
		})
	}
}

// A base que fez a criação falhar sai também depois do prazo: senão a próxima falharia igual.
func TestBaseQueFalhouSaiMesmoDepoisDoPrazo(t *testing.T) {
	ctx := context.Background()
	setupPunctual(t, func(t *testing.T, e cptest.Env, late func(string, error)) {
		e.Prov.Instant = true
		now := time.Now()
		base := cp.RepoBase{Volume: "ra-base-1", OwnerID: e.Ana.ID, Repo: cp.RepoKey(autoRepo), BlueprintID: "linux-claude", CreatedAt: now, UsedAt: now}
		if err := e.Store.SaveRepoBase(ctx, base); err != nil {
			t.Fatal(err)
		}
		late("create", errSlow)
		sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: autoRepo})
		if err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, e, sb.ID, cp.StateFailed)
		if left := bases(t, e); len(left) != 0 {
			t.Errorf("a base ficou: %+v", left)
		}
	})
}

// O corte do acesso não pode se perder porque a sandbox demorou a ligar.
func TestAcessoCortadoSuspendeMesmoDepoisDoPrazo(t *testing.T) {
	ctx := context.Background()
	setupPunctual(t, func(t *testing.T, e cptest.Env, late func(string, error)) {
		cuts := &relayCuts{}
		e.Svc.UseAgentAccess(cuts)
		late("create", nil)
		sleep := e.Prov.Hook
		e.Prov.Hook = func(call string) {
			sleep(call)
			if id, ok := strings.CutPrefix(call, "create "); ok {
				if err := e.Store.UpdateAgentCredential(ctx, id, func(c cp.AgentCredential) cp.AgentCredential { c.Revoked = true; return c }); err != nil {
					t.Error(err)
				}
			}
		}
		sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		if err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
		if cuts.count(sb.ID) == 0 {
			t.Error("o Relay não soube do corte")
		}
	})
}
