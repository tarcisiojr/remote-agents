package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
)

func TestAgenteLeAPropriaIssueSabendoQuemInstrui(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if _, err := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, "Comecei"); err != nil {
		t.Fatal(err)
	}
	ticket, err := a.Auto.ReadIssue(ctx, task.SandboxID)
	if err != nil || ticket.Project != "grupo/api" || ticket.Number != 7 || ticket.Title != "Bug" {
		t.Fatalf("issue: %+v %v", ticket, err)
	}
	if ticket.AuthorInstructs || ticket.Author != "visitante" {
		t.Error("quem não é o dono nem foi liberado não instrui o agente")
	}
	if len(ticket.Comments) != 1 || !ticket.Comments[0].Instructs || ticket.Comments[0].Author != "ana" {
		t.Fatalf("comentários: %+v", ticket.Comments)
	}
	if !strings.HasSuffix(ticket.Body, "o texto completo está na issue]") || len([]rune(ticket.Body)) > 20100 {
		t.Errorf("texto longo precisa ser cortado: %d", len([]rune(ticket.Body)))
	}

	a.Commenter.Err = scm.ErrUnauthorized
	if _, err := a.Auto.ReadIssue(ctx, task.SandboxID); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "permissão Issues") {
		t.Errorf("sem permissão: %v", err)
	}
	a.Commenter.Err = errors.New("fora do ar")
	if _, err := a.Auto.ReadIssue(ctx, task.SandboxID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("servidor fora: %v", err)
	}
	if _, err := a.Auto.ReadIssue(ctx, "sbx-nada"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox sem issue: %v", err)
	}
}

// O agente lê a issue sem as runas invisíveis que alguém tenha posto nela.
func TestAgenteLeAIssueSemRunaInvisivel(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	a.Commenter.Edit = func(_ int, issue *scm.Issue) error {
		issue.Title, issue.Body = "Corrige\u200b login", "faça\u202e isto\nção"
		issue.Comments = []scm.IssueComment{{Author: "visitante", Body: "\ufeffe aquilo\u200b"}}
		return nil
	}
	ticket, err := a.Auto.ReadIssue(ctx, task.SandboxID)
	if err != nil || ticket.Title != "Corrige login" || ticket.Body != "faça isto\nção" || len(ticket.Comments) != 1 || ticket.Comments[0].Body != "e aquilo" {
		t.Fatalf("issue: %+v %v", ticket, err)
	}
}

// Também o que não é de controle nem de formatação, e em todo campo livre.
func TestAgenteLeOsCamposDaIssueLimpos(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	a.Commenter.Edit = func(_ int, issue *scm.Issue) error {
		issue.Title, issue.Body = "Corrige\u2028o login\u3164", "❤\ufe0f faça\U000e0100\u2029isto\ufe0f"
		issue.Labels, issue.Author = []string{"bug\u115f", "a\u2028b"}, "visi\u200btante"
		issue.Comments = []scm.IssueComment{{Author: "outra\u2800", Body: "e\ue000 aquilo"}}
		return nil
	}
	got, err := a.Auto.ReadIssue(ctx, task.SandboxID)
	if err != nil || got.Title != "Corrige o login" || got.Body != "❤\ufe0f faça\nisto" || strings.Join(got.Labels, "|") != "bug|a b" ||
		got.Author != "visitante" || got.Comments[0].Author != "outra" || got.Comments[0].Body != "e aquilo" {
		t.Fatalf("issue: %+v %v", got, err)
	}
}

// Numa conta conectada sem token não há token a trocar: a mensagem diz o que é, e a
// conta que para durante o pedido fala por si, também no gatilho.
func TestContaSemTokenNaoMandaTrocarOToken(t *testing.T) {
	for auth, parada := range map[string]string{cp.AuthOAuth: "conectada de novo", cp.AuthInstallation: "suspensa"} {
		t.Run(auth, func(t *testing.T) { semToken(t, auth, parada) })
	}
}

func semToken(t *testing.T, auth, parada string) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana", Auth: auth})
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	for want, err := range map[string]error{
		"App":  scm.ErrUnauthorized,
		parada: cp.ReconnectNeeded(cp.Connection{BaseURL: "https://gitlab.com", Auth: auth, Reconnect: map[string]string{cp.AuthOAuth: cp.ReconnectRefused, cp.AuthInstallation: cp.ReconnectSuspended}[auth]}),
	} {
		a.Commenter.Err = err
		_, read := a.Auto.ReadIssue(ctx, task.SandboxID)
		_, comment := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, "x")
		if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "e aí?"}); err != nil {
			t.Fatal(err)
		}
		a.Auto.Wait()
		trigger, _ := a.Store.GetTrigger(ctx, tr.ID)
		for where, got := range map[string]string{"ler": errText(read), "comentar": errText(comment), "no gatilho": trigger.LastEvent} {
			if !strings.Contains(got, want) || strings.Contains(got, "token") {
				t.Errorf("%s: %q", where, got)
			}
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
