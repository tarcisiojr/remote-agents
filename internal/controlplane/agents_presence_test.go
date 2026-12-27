package controlplane_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

const (
	oldSandbox  = "Esta sandbox foi criada antes de o agente ser instalado. Crie uma nova."
	unavailable = "Este agente não está disponível nesta instalação. Fale com quem administra a plataforma."
)

// presenceStub responde como a sandbox: tem só os executáveis de has.
type presenceStub struct {
	has   []string
	err   error
	short bool // responde de menos
	asked []protocol.AgentProbe
}

func (p *presenceStub) AgentsPresent(ctx context.Context, _ string, agents []protocol.AgentProbe) ([]bool, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("sem prazo")
	}
	p.asked = agents
	if p.err != nil || p.short {
		return nil, p.err
	}
	out := make([]bool, len(agents))
	for i, a := range agents {
		out[i] = slices.Contains(p.has, a.Binary)
	}
	return out, nil
}

func states(a cp.SandboxAgents) string {
	var out []string
	for _, i := range a.Items {
		out = append(out, i.ID+"="+i.State)
	}
	return strings.Join(out, " ")
}

// withImages monta um control plane em que só o Claude Code tem imagem na instalação.
func withImages(t *testing.T) cptest.Env {
	t.Helper()
	e := cptest.Setup(t, nil, nil)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, AgentImages: map[string]string{"claude": "r/agent-claude:v1"}}, e.Store, e.Prov, nil, nil)
	return e
}

func TestAgentesDaSandbox(t *testing.T) {
	ctx := context.Background()
	e := withImages(t)
	sb := cptest.RunningSandbox(t, e)
	const unknown = "claude=unknown opencode=unknown"
	if got, err := e.Svc.SandboxAgents(ctx, e.Ana, sb.ID); err != nil || states(got) != unknown || got.Default != "claude" {
		t.Fatalf("sem o Relay ligado: %+v %v", got, err)
	}

	stub := &presenceStub{has: []string{"opencode"}}
	e.Svc.UseAgentPresence(stub)
	got, err := e.Svc.SandboxAgents(ctx, e.Ana, sb.ID)
	if err != nil || states(got) != "claude=missing opencode=present" {
		t.Fatalf("agentes: %+v %v", got, err)
	}
	if got.Items[0].Reason != oldSandbox || got.Items[1].Reason != "" {
		t.Errorf("a instalação tem a imagem, e a sandbox, não: %+v", got.Items)
	}
	if !slices.Equal(stub.asked, []protocol.AgentProbe{{ID: "claude", Binary: "claude"}, {ID: "opencode", Binary: "opencode"}}) {
		t.Errorf("vai só o que decide a presença: %+v", stub.asked)
	}
	stub.has = nil
	if got, _ := e.Svc.SandboxAgents(ctx, e.Ana, sb.ID); got.Items[1].Reason != unavailable {
		t.Errorf("a instalação não tem a imagem: %+v", got.Items)
	}

	stub.asked = nil
	if _, err := e.Svc.SandboxAgents(ctx, e.Bia, sb.ID); !errors.Is(err, cp.ErrNotFound) || stub.asked != nil {
		t.Errorf("de outra pessoa: %v, perguntou %v", err, stub.asked)
	}
	for name, stub := range map[string]*presenceStub{"agentd antigo ou sem resposta": {err: cp.ErrSandboxOutdated}, "resposta de menos": {short: true}} {
		e.Svc.UseAgentPresence(stub)
		if got, err := e.Svc.SandboxAgents(ctx, e.Ana, sb.ID); err != nil || states(got) != unknown {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}

	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	off := &presenceStub{}
	e.Svc.UseAgentPresence(off)
	if got, err := e.Svc.SandboxAgents(ctx, e.Ana, sb.ID); err != nil || states(got) != unknown || off.asked != nil {
		t.Errorf("desligada: %+v %v", got, err)
	}
}

// O cadastrado é procurado na instalação dele, e a entrada de login segue o agente dela.
func TestAgenteCadastradoNaSandbox(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	acme := acmeLauncher("")
	acme.Login = []string{"acme", "login"}
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acme, true); err != nil {
		t.Fatal(err)
	}
	sb := cptest.RunningSandbox(t, e)
	installed := customAgent(t, e, "acme") // a instalação terminou depois de a sandbox nascer
	installed.Install, installed.Image, installed.Build = "RUN true", "r/acme:1", cp.AgentReady
	if err := e.Store.SaveCustomAgent(ctx, installed); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"acme"}, Default: "acme"}); err != nil {
		t.Fatal(err)
	}
	stub := &presenceStub{}
	e.Svc.UseAgentPresence(stub)
	got, err := e.Svc.SandboxAgents(ctx, e.Ana, sb.ID)
	if err != nil || states(got) != "acme=missing acme-login=missing" || got.Items[0].Reason != oldSandbox || got.Items[1].Reason != oldSandbox {
		t.Fatalf("agentes: %+v %v", got, err)
	}
	own := protocol.AgentProbe{ID: "acme", Binary: "acme", Installed: true}
	if !slices.Equal(stub.asked, []protocol.AgentProbe{own, own}) {
		t.Errorf("perguntou por %+v", stub.asked)
	}
}

// Acima do limite da pergunta, os últimos ficam sem resposta, e nunca como ausentes.
func TestAgentesAlemDoLimiteFicamDesconhecidos(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	settings := cp.AgentSettings{Default: "a-000"}
	for i := range protocol.MaxAgentProbes + 1 {
		id := fmt.Sprintf("a-%03d", i)
		if err := e.Store.SaveCustomAgent(ctx, cp.Agent{ID: id, Name: id, Args: []string{id}, Command: id, Prompt: cp.PromptArgument, Custom: true}); err != nil {
			t.Fatal(err)
		}
		settings.Enabled = append(settings.Enabled, id)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &settings); err != nil {
		t.Fatal(err)
	}
	sb := cptest.RunningSandbox(t, e)
	e.Svc.UseAgentPresence(&presenceStub{})
	got, err := e.Svc.SandboxAgents(ctx, e.Ana, sb.ID)
	if err != nil || len(got.Items) != protocol.MaxAgentProbes+1 {
		t.Fatalf("%d agentes, %v", len(got.Items), err)
	}
	if last := got.Items[protocol.MaxAgentProbes]; last.State != cp.AgentUnknown || got.Items[0].State != cp.AgentMissing {
		t.Errorf("primeiro %+v, último %+v", got.Items[0], last)
	}
}

// Quem abre sem tela recebe o mesmo texto da Nova sessão, e não o que o Relay disse.
func TestSessaoSemOAgenteDizOQueFazer(t *testing.T) {
	ctx := context.Background()
	e := withImages(t)
	sb := cptest.RunningSandbox(t, e)
	relay := &cptest.Sessions{CreateErr: cp.ErrAgentMissing}
	for agent, want := range map[string]string{"claude": oldSandbox, "opencode": unavailable} {
		launch, err := e.Svc.SessionCommand(ctx, sb, "", agent)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.Svc.OpenSession(ctx, relay, sb, cp.SessionRequest{Launch: launch})
		if err == nil || err.Error() != want || !errors.Is(err, cp.ErrAgentMissing) || !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s: %v", agent, err)
		}
	}
	launch, _ := e.Svc.SessionCommand(ctx, sb, "", "claude")
	relay.CreateErr = errors.New("relay fora")
	if _, err := e.Svc.OpenSession(ctx, relay, sb, cp.SessionRequest{Launch: launch}); err != relay.CreateErr {
		t.Errorf("as outras falhas não mudam: %v", err)
	}
}

func TestAgentesDaSandboxComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	db := &storetest.Faulty{Store: e.Store}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, AgentImages: map[string]string{"claude": "r/agent-claude:v1"}}, db, e.Prov, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	db.Fail("CustomAgents")
	if _, err := e.Svc.SandboxAgents(ctx, e.Ana, sb.ID); err == nil {
		t.Error("sem o catálogo não há o que listar")
	}
	db.Fail()
	launch, err := e.Svc.SessionCommand(ctx, sb, "", "claude")
	if err != nil {
		t.Fatal(err)
	}
	db.Fail("CustomAgents")
	_, err = e.Svc.OpenSession(ctx, &cptest.Sessions{CreateErr: cp.ErrAgentMissing}, sb, cp.SessionRequest{Launch: launch})
	if err == nil || err.Error() != oldSandbox {
		t.Errorf("sem o catálogo, vale o que a sessão já sabia do agente: %v", err)
	}
}
