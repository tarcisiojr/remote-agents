package controlplane_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
)

func TestEtapaApareceEnquantoASandboxLiga(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Prov.Stage = provider.StageNode
	seen := map[string]provider.Stage{}
	e.Prov.Hook = func(call string) {
		word, _, _ := strings.Cut(call, " ")
		if word != "create" && word != "start" && word != "stop" && word != "logins" {
			return
		}
		list, err := e.Svc.List(ctx, e.Ana)
		if err != nil || len(list) != 1 {
			t.Errorf("%s: %v %v", call, list, err)
			return
		}
		seen[word] = list[0].Stage
	}
	stage := func(id string) provider.Stage {
		t.Helper()
		v, err := e.Svc.View(ctx, e.Ana, id)
		if err != nil {
			t.Fatal(err)
		}
		return v.Stage
	}
	sb := cptest.RunningSandbox(t, e)
	if got := stage(sb.ID); got != "" {
		t.Errorf("ligada, não falta nada: %q", got)
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	e.Prov.Stage = provider.StageDisks
	e.Prov.Fail["start"] = errSlow
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateFailed)
	if got := stage(sb.ID); got != "" {
		t.Errorf("a que falhou diz o motivo no erro: %q", got)
	}
	e.Svc.Wait()
	if seen["create"] != provider.StageNode || seen["start"] != provider.StageDisks || seen["stop"] != "" || seen["logins"] != provider.StageLogin {
		t.Errorf("etapas: %v", seen)
	}
}

// Só o que liga uma sandbox ganha o prazo que o provider pede.
func TestPrazoDeLigarSegueOProvider(t *testing.T) {
	for name, c := range map[string]struct{ budget, took, extra time.Duration }{
		"o provider não diz":   {0, cp.OperationTimeout, 0},
		"cabe no de sempre":    {time.Minute, cp.OperationTimeout, 0},
		"espera mais, no teto": {17 * time.Minute, 22 * time.Minute, 11 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, e := context.Background(), cptest.Setup(t, nil, nil)
				cfg := cptest.Config()
				cfg.StartBudget = c.budget
				e.Build(cfg, e.Store, e.Prov, nil, nil)
				if got := e.Svc.ExtraStart(); got != c.extra {
					t.Errorf("a mais: %v", got)
				}
				limits := map[string]time.Duration{}
				e.Prov.Deadline = func(call string, left time.Duration) { limits[call] = left }
				sb := cptest.RunningSandbox(t, e)
				if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
					t.Fatal(err)
				}
				cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
				if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
					t.Fatal(err)
				}
				cptest.WaitState(t, e, sb.ID, cp.StateRunning)
				e.Svc.Wait()
				if limits["create"] != c.took || limits["start"] != c.took || limits["stop"] != cp.OperationTimeout {
					t.Errorf("prazos: %v", limits)
				}
			})
		})
	}
}
