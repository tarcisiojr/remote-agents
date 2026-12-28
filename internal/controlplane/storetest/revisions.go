package storetest

import (
	"errors"
	"reflect"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// revised é uma política que se grava com a revisão que se viu.
type revised struct {
	// read devolve o que está guardado e a revisão.
	read func() (any, string, error)
	// write grava a variante n; as variantes são diferentes entre si e da de fábrica.
	write func(n int, seen string) error
}

func revisedPolicies(s cp.Store) map[string]revised {
	return map[string]revised{
		"limites": {
			func() (any, string, error) { l, err := s.Limits(ctx); return l, l.Revision(), err },
			func(n int, seen string) error { return s.SetLimits(ctx, &cp.Limits{SandboxesPerUser: n}, seen) },
		},
		"tokens": {
			func() (any, string, error) { p, err := s.APITokenPolicy(ctx); return p, p.Revision(), err },
			func(n int, seen string) error {
				return s.SetAPITokenPolicy(ctx, cp.APITokenPolicy{Enabled: true, MaxDays: n}, seen)
			},
		},
		"webhooks": {
			func() (any, string, error) { p, err := s.WebhookPolicy(ctx); return p, p.Revision(), err },
			func(n int, seen string) error {
				_, err := s.SetWebhookPolicy(ctx, cp.WebhookPolicy{Enabled: true, Hosts: make([]string, n)}, seen, cp.AuditEntry{Action: "webhook.policy", Detail: "revisão"})
				return err
			},
		},
		"perfis": {
			func() (any, string, error) { p, err := s.ProfilePolicy(ctx); return p, p.Revision(), err },
			func(n int, seen string) error { return s.SetProfilePolicy(ctx, cp.ProfilePolicy{MaxFiles: n}, seen) },
		},
		"perfis do time": {
			func() (any, string, error) {
				p, err := s.TeamProfilePolicy(ctx, "team-r")
				return p, p.Revision(), err
			},
			func(n int, seen string) error {
				return s.SetTeamProfilePolicy(ctx, "team-r", cp.TeamProfilePolicy{Commands: n&1 != 0, PersonalMCP: n&2 != 0, MCPLogins: n&4 != 0}, seen)
			},
		},
	}
}

// testRevisions: quem viu uma política que não é mais a guardada não a troca, e a
// recusa não muda nada. Sem revisão, grava.
func testRevisions(t *testing.T, s cp.Store) {
	if err := s.CreateTeam(ctx, cp.Team{ID: "team-r", Name: "Revisões"}); err != nil {
		t.Fatal(err)
	}
	for name, p := range revisedPolicies(s) {
		t.Run(name, func(t *testing.T) {
			read := func() (any, string) {
				t.Helper()
				v, revision, err := p.read()
				if err != nil || revision == "" {
					t.Fatalf("leitura: %q %v", revision, err)
				}
				return v, revision
			}
			// Duas primeiras gravações ao mesmo tempo, e outra rodada sobre o que já existe.
			_, first := read()
			for round := range 2 {
				_, seen := read()
				if won := atOnce(t, func(n int) error { return p.write(round*4+n+1, seen) }); won != 1 {
					t.Errorf("rodada %d: %d gravações simultâneas venceram", round, won)
				}
			}
			now, revision := read()
			if err := p.write(1, first); !errors.Is(err, cp.ErrRevisionChanged) || !errors.Is(err, cp.ErrConflict) {
				t.Errorf("quem viu a de fábrica: %v", err)
			}
			if after, same := read(); !reflect.DeepEqual(after, now) || same != revision {
				t.Errorf("a recusa mudou %+v para %+v", now, after)
			}
			if err := p.write(1, ""); err != nil {
				t.Errorf("sem revisão: %v", err)
			}
			if _, revision = read(); revision == first {
				t.Error("a mudança não mudou a revisão")
			}
			if err := p.write(2, revision); err != nil {
				t.Errorf("com a revisão de agora: %v", err)
			}
		})
	}

	// Voltar ao padrão também confere, e a de fábrica volta a ser a de antes.
	saved, _ := s.Limits(ctx)
	if err := s.SetLimits(ctx, nil, (*cp.Limits)(nil).Revision()); !errors.Is(err, cp.ErrRevisionChanged) {
		t.Errorf("voltar ao padrão sem ter visto a mudança: %v", err)
	}
	if err := s.SetLimits(ctx, nil, saved.Revision()); err != nil {
		t.Errorf("voltar ao padrão: %v", err)
	}
	if err := s.SetLimits(ctx, &cp.Limits{}, saved.Revision()); !errors.Is(err, cp.ErrRevisionChanged) {
		t.Errorf("quem viu os limites de antes de voltarem ao padrão: %v", err)
	}
	if err := s.SetTeamProfilePolicy(ctx, "nao", cp.DefaultTeamProfilePolicy, "outra"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("time que não existe, com revisão: %v", err)
	}

	// A recusa também não deixa registro: ficam as duas que venceram, a sem revisão e a última.
	log, err := s.PageAudit(ctx, cp.PageQuery{Limit: 200})
	written := 0
	for _, a := range log {
		if a.Detail == "revisão" {
			written++
		}
	}
	if err != nil || written != 4 {
		t.Errorf("%d registros na auditoria, e não 4: %v", written, err)
	}
}

// atOnce faz três gravações ao mesmo tempo e conta as que venceram; as outras só podem
// perder por causa da revisão.
func atOnce(t *testing.T, write func(n int) error) int {
	t.Helper()
	start, results := make(chan struct{}), make(chan error, 3)
	for n := range cap(results) {
		go func() {
			<-start
			results <- write(n)
		}()
	}
	close(start)
	won := 0
	for range cap(results) {
		if err := <-results; err == nil {
			won++
		} else if !errors.Is(err, cp.ErrRevisionChanged) {
			t.Error(err)
		}
	}
	return won
}
