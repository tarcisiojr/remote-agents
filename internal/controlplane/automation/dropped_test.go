package automation_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// duringCall roda do uma vez, no meio da próxima chamada ao provider que começa com call.
func duringCall(a cptest.AutoEnv, call string, do func()) {
	var once sync.Once
	a.Prov.Hook = func(got string) {
		if strings.HasPrefix(got, call) {
			once.Do(do)
		}
	}
}

// deleteStarting é a Ana cancelando a sandbox que está sendo criada.
func deleteStarting(t *testing.T, a cptest.AutoEnv) func() {
	return func() {
		list, err := a.Store.ListSandboxes(context.Background(), cp.Everything)
		if err != nil {
			t.Error(err)
		}
		for _, sb := range list {
			if sb.State.Starting() {
				if err := a.Svc.Delete(context.Background(), a.Ana, sb.ID); err != nil {
					t.Error(err)
				}
			}
		}
	}
}

func created(a cptest.AutoEnv) (n int) {
	for _, call := range a.Prov.Calls {
		if strings.HasPrefix(call, "create ") {
			n++
		}
	}
	return n
}

// dropped confere que a tarefa terminou como cancelada, sem nenhum aviso de falha.
func dropped(t *testing.T, a cptest.AutoEnv, told *notices, trigger string, iid int, reason string) cp.Task {
	t.Helper()
	a.Auto.Wait()
	a.Svc.Wait()
	task, err := a.Store.FindTaskByIssue(context.Background(), trigger, iid)
	if err != nil || task.State != cp.TaskCanceled || !strings.Contains(task.Detail, reason) {
		t.Errorf("a tarefa: %+v %v", task, err)
	}
	if len(told.got) != 0 {
		t.Errorf("avisou de uma falha que não houve: %v", told.got)
	}
	return task
}

// Cancelar a sandbox de uma tarefa cancela a tarefa: a plataforma não abre outra nem fala em falha.
func TestCancelarASandboxCancelaATarefa(t *testing.T) {
	ctx := context.Background()
	for _, blueprint := range []string{"linux-claude", cp.AutoBlueprint} {
		t.Run(blueprint, func(t *testing.T) {
			a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
			told := &notices{}
			a.Svc.UseNotifier(told, "")
			const repo = "https://gitlab.com/g/api.git"
			tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: repo, Blueprint: blueprint})
			ok(t, err)
			sb := cptest.RunningSandboxOn(t, a.Env, a.Ana, repo)
			// O automático começa neste, e não no padrão: haveria outro para tentar.
			_, err = a.Blueprints.AgentCreate(ctx, sb.ID, blueprints.SaveRequest{Name: "Do agente"})
			ok(t, err)
			before := created(a)
			duringCall(a, "create ", deleteStarting(t, a))
			_, err = a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "g/api", IID: 1, Author: "ana", Title: "x"})
			ok(t, err)
			dropped(t, a, told, tr.ID, 1, "apagada antes de o agente começar")
			if n := created(a) - before; n != 1 || len(a.Sessions.Created) != 0 {
				t.Errorf("abriu %d sandboxes e as sessões %v", n, a.Sessions.Created)
			}
			// Pedir de novo recomeça.
			_, err = a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "g/api", IID: 1, Author: "ana", Title: "x"})
			ok(t, err)
			a.Auto.Wait()
			if task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 1); task.State != cp.TaskRunning {
				t.Errorf("de novo: %+v", task)
			}
		})
	}
}

// Apagada enquanto a sessão abria, também foi cancelada.
func TestApagarASandboxAoAbrirASessao(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	a.Sessions.CreateErr = errors.New("relay fora")
	a.Sessions.Answer = func() {
		list, _ := a.Store.ListSandboxes(context.Background(), cp.Everything)
		ok(t, a.Svc.Delete(context.Background(), a.Ana, list[0].ID))
	}
	tr := cptest.StartedTask(t, a)
	dropped(t, a, told, tr.ID, 7, "apagada")
}

func TestCancelarAReservaDaTarefaNaoAbreOutra(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	for range 2 { // a primeira cria, e a segunda desliga a que ficou pronta
		ok(t, a.Auto.KeepWarm(ctx))
		pooled(t, a, tr.ID)
	}
	before := created(a)
	duringCall(a, "start ", deleteStarting(t, a))
	tr, err := a.Store.GetTrigger(ctx, tr.ID)
	ok(t, err)
	_, err = a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 8, Author: "ana"})
	ok(t, err)
	dropped(t, a, told, tr.ID, 8, "apagada")
	if created(a) != before {
		t.Error("abriu outra sandbox")
	}
}

// Quem comenta fica sabendo que o agente não leu, e o comentário seguinte retoma o trabalho.
func TestCancelarARetomadaDaTarefa(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	tr, task := runningTask(t, a)
	suspend(t, a, task.SandboxID)
	a.Sessions.InputErrs = 1
	duringCall(a, "start ", func() {
		if _, err := a.Svc.Suspend(ctx, a.Ana, task.SandboxID); err != nil {
			t.Error(err)
		}
	})
	note := func(body string) {
		ok(t, a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: body}))
	}
	note("continue")
	if got := dropped(t, a, told, tr.ID, 7, "suspensa antes de o agente continuar"); got.SandboxID != task.SandboxID {
		t.Errorf("a sandbox continua sendo a dela: %+v", got)
	}
	if last := a.Commenter.Comments[len(a.Commenter.Comments)-1]; !strings.Contains(last, "O agente não recebeu este comentário") || strings.Contains(last, "Não consegui") {
		t.Errorf("a resposta: %s", last)
	}
	a.Sessions.InputErrs = 1
	note("agora sim")
	a.Auto.Wait()
	if got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7); got.State != cp.TaskRunning || got.SandboxID != task.SandboxID {
		t.Errorf("de novo: %+v", got)
	}
}

// A plataforma suspende a sandbox, e o comentário chega antes de ela parar: ninguém cancelou nada, e
// ele chega ao agente assim que ela volta.
func TestComentarioEnquantoASandboxPara(t *testing.T) {
	ctx := context.Background()
	for name, listen := range map[string]automation.TriggerPatch{
		"quem menciona": {},
		"todos":         {Listen: new(cp.ListenAll)},
	} {
		t.Run(name, func(t *testing.T) {
			a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
			told := &notices{}
			a.Svc.UseNotifier(told, "")
			tr, task := runningTask(t, a)
			if listen.Listen != nil {
				var err error
				tr, err = a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, listen)
				ok(t, err)
			}
			stop := make(chan struct{})
			duringCall(a, "stop ", func() { <-stop })
			ok(t, a.Svc.SuspendForSplit(ctx, task.SandboxID))
			opened := len(a.Sessions.Created)
			a.Sessions.InputErrs = 1
			ok(t, a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "continue"}))
			time.Sleep(50 * time.Millisecond) // a entrega já espera a sandbox
			if sb, _ := a.Store.GetSandbox(ctx, task.SandboxID); sb.State != cp.StateSuspending || len(a.Sessions.Created) != opened {
				t.Fatalf("ainda parando: %s, sessões %v", sb.State, a.Sessions.Created)
			}
			close(stop)
			a.Auto.Wait()
			a.Svc.Wait()
			got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
			sb, _ := a.Store.GetSandbox(ctx, task.SandboxID)
			if got.State != cp.TaskRunning || got.SandboxID != task.SandboxID || sb.State != cp.StateRunning {
				t.Errorf("a tarefa %+v, a sandbox %s", got, sb.State)
			}
			if len(a.Sessions.Created) != opened+1 || len(told.got) != 0 {
				t.Errorf("sessões %v, avisos %v", a.Sessions.Created, told.got)
			}
		})
	}
}

func TestCancelarASandboxContaNoQuadro(t *testing.T) {
	both(t, func(t *testing.T, f *flowEnv) {
		duringCall(f.AutoEnv, "create ", deleteStarting(t, f.AutoEnv))
		f.drag(7, colQueue, "ana")
		f.at(7, colFailed, cp.TaskCanceled)
		if got := f.Commenter.Comments; len(got) != 1 || !strings.Contains(got[0], "Esta tarefa foi cancelada") || !strings.Contains(got[0], colQueue) || strings.Contains(got[0], "falha") {
			t.Errorf("comentários: %v", got)
		}
		f.Prov.Hook = nil
		f.drag(7, colQueue, "ana")
		f.at(7, colWorking, cp.TaskRunning)
	})
}

func TestCancelarASandboxDoAgendamento(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	s := cptest.NewSchedule(t, a)
	duringCall(a, "create ", deleteStarting(t, a))
	ok(t, a.Auto.RunSchedule(ctx, a.Ana, s.ID))
	a.Auto.Wait()
	a.Svc.Wait()
	if got := lastEvent(t, a, s.ID); !strings.HasPrefix(got, "cancelada: ") || len(told.got) != 0 {
		t.Errorf("%q %v", got, told.got)
	}
}

// A anterior que não religou depois de uma troca não foi suspensa por ninguém: é uma falha.
func TestTrocaQueNaoReligaAAnteriorEhFalha(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	db := storetest.NewFaulty(a.Store)
	a.Build(cptest.Config(), db, a.Prov, cptest.LiveAll{Store: a.Store}, nil)
	a.BuildAuto(db, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	tr, task := runningTask(t, a)
	a.Prov.Fail["copy"] = errors.New("disco cheio")
	duringCall(a, "copy ", func() { db.Fail("Limits") }) // é o que Resume lê primeiro
	_, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", "maior", "preciso de Docker")
	ok(t, err)
	a.Svc.Wait()
	a.Auto.Wait()
	got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "disco cheio") {
		t.Errorf("%+v", got)
	}
	if !slices.Contains(a.Prov.Calls, "stop ref-"+task.SandboxID) {
		t.Errorf("%v", a.Prov.Calls)
	}
}
