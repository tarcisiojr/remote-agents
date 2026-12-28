package controlplane_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

func TestAdministradorAjustaOsLimites(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	admin := cp.User{ID: "adm", Role: cp.RoleAdmin}
	l, err := e.Svc.Limits(ctx)
	if err != nil || !reflect.DeepEqual(l, e.Svc.DefaultLimits()) || l.SandboxesPerUser != 2 {
		t.Fatalf("padrões: %+v %v", l, err)
	}
	l.SandboxesPerUser, l.IdleSuspend, l.DoneKeep = 1, 0, 0 // 0 desliga
	if err := e.Svc.SetLimits(ctx, e.Ana, &l, ""); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("só o administrador: %v", err)
	}
	if err := e.Svc.SetLimits(ctx, admin, &l, ""); err != nil {
		t.Fatal(err)
	}
	cptest.RunningSandbox(t, e)
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("o limite novo vale na hora: %v", err)
	}
	for name, change := range map[string]func(*cp.Limits){
		"nenhuma sandbox":      func(l *cp.Limits) { l.SandboxesPerUser = 0 },
		"inatividade curta":    func(l *cp.Limits) { l.IdleSuspend = 10 },
		"apagar em uma hora":   func(l *cp.Limits) { l.DoneKeep = 3600 },
		"tempo negativo":       func(l *cp.Limits) { l.DoneSuspend = -1 },
		"comentários sem fim":  func(l *cp.Limits) { l.NotesPerHour = 1e6 },
		"nenhum evento aceito": func(l *cp.Limits) { l.EventsPerHour = 0 },
	} {
		bad := l
		change(&bad)
		if err := e.Svc.SetLimits(ctx, admin, &bad, ""); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := e.Svc.SetLimits(ctx, admin, nil, ""); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.Svc.Limits(ctx); !reflect.DeepEqual(l, e.Svc.DefaultLimits()) {
		t.Fatalf("deveria voltar ao padrão: %+v", l)
	}
}

// Os limites guardados antes de haver a validade do acesso seguem a da instalação.
func TestLimitesDeAntesDaValidadeDoAcesso(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	saved := e.Svc.DefaultLimits()
	saved.AgentTokenTTL, saved.NotesPerHour = 0, 7
	if err := e.Store.SetLimits(ctx, &saved, ""); err != nil {
		t.Fatal(err)
	}
	want := e.Svc.DefaultLimits().AgentTokenTTL
	l, err := e.Svc.Limits(ctx)
	p, policyErr := e.Svc.PolicyFor(ctx, "")
	if err != nil || policyErr != nil || l.AgentTokenTTL != want || l.NotesPerHour != 7 || p.AgentTokenTTL.Value != want {
		t.Errorf("%+v %+v %v %v", l, p.AgentTokenTTL, err, policyErr)
	}
}

// Quem viu limites que outra pessoa já mudou não os troca, nem com parte dos campos, nem
// volta ao padrão; sem revisão, a parte enviada entra sobre os de agora.
func TestLimitesComRevisao(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	_, first, err := e.Svc.LimitsRevision(ctx)
	if err != nil || first == "" {
		t.Fatalf("sem ajustes também há revisão: %q %v", first, err)
	}
	set := func(seen string, change func(*cp.Limits)) error {
		return e.Svc.MergeLimits(ctx, e.Admin, seen, func(l *cp.Limits) error { change(l); return nil })
	}
	if err := set(first, func(l *cp.Limits) { l.NotesPerHour = 7 }); err != nil {
		t.Fatal(err)
	}
	auditLog := func() int {
		log, err := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		return len(log)
	}
	audited := auditLog()
	for name, err := range map[string]error{
		"mudar":            set(first, func(l *cp.Limits) { l.EventsPerHour = 3 }),
		"trocar tudo":      e.Svc.SetLimits(ctx, e.Admin, new(e.Svc.DefaultLimits()), first),
		"voltar ao padrão": e.Svc.SetLimits(ctx, e.Admin, nil, first),
	} {
		if !errors.Is(err, cp.ErrRevisionChanged) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := e.Svc.MergeLimits(ctx, e.Ana, first, nil); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("quem não pode mudar não sabe da revisão: %v", err)
	}
	l, _, _ := e.Svc.LimitsRevision(ctx)
	if l.NotesPerHour != 7 || l.EventsPerHour != 10 || auditLog() != audited {
		t.Errorf("a recusa mudou algo: %+v", l)
	}

	// Outra gravação entre a leitura e a do pedido sem revisão: valem as duas.
	calls := 0
	err = set("", func(l *cp.Limits) {
		if calls++; calls == 1 {
			if err := set("", func(l *cp.Limits) { l.NotesPerHour = 8 }); err != nil {
				t.Error(err)
			}
		}
		l.EventsPerHour = 4
	})
	if l, _ := e.Svc.Limits(ctx); err != nil || calls != 2 || l.NotesPerHour != 8 || l.EventsPerHour != 4 {
		t.Errorf("mescla: %d vezes, %+v %v", calls, l, err)
	}
	// Com ela, é recusado.
	_, seen, _ := e.Svc.LimitsRevision(ctx)
	err = set(seen, func(l *cp.Limits) {
		_ = set("", func(l *cp.Limits) { l.NotesPerHour = 9 })
		l.EventsPerHour = 5
	})
	if l, _ := e.Svc.Limits(ctx); !errors.Is(err, cp.ErrRevisionChanged) || l.NotesPerHour != 9 || l.EventsPerHour != 4 {
		t.Errorf("com a revisão de antes: %+v %v", l, err)
	}
}
