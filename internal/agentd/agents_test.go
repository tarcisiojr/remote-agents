package agentd

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// O que a sandbox diz ter é o que abre: se a pergunta e a sessão passarem a procurar o
// executável de jeitos diferentes, este teste falha.
func TestOAgentePresenteEOQueAbre(t *testing.T) {
	_, tmux := newFakeTmux()
	tmux.LookPath = exec.LookPath
	mountAgents(t, "acme", "acme", "acme-homolog")
	for name, c := range map[string]struct {
		probe protocol.AgentProbe
		want  bool
	}{
		"na instalação dele":                {protocol.AgentProbe{ID: "acme", Binary: "acme", Installed: true}, true},
		"na de homologação":                 {protocol.AgentProbe{ID: "acme-homolog", Binary: "acme", Installed: true}, true},
		"no PATH da imagem":                 {protocol.AgentProbe{ID: "leve", Binary: "acme"}, true},
		"instalado depois da sandbox":       {protocol.AgentProbe{ID: "acme-novo", Binary: "acme", Installed: true}, false},
		"em lugar nenhum":                   {protocol.AgentProbe{ID: "outro", Binary: "agente-que-nao-existe"}, false},
		"na instalação, mas com outro nome": {protocol.AgentProbe{ID: "acme", Binary: "agente-que-nao-existe", Installed: true}, false},
	} {
		if got := tmux.HasAgent(c.probe); got != c.want {
			t.Errorf("%s: HasAgent = %v", name, got)
		}
		agent := &protocol.SessionAgent{ID: c.probe.ID, Installed: c.probe.Installed}
		_, err := tmux.Create(context.Background(), "", c.probe.Binary+" --modo x", agent)
		if opened := !errors.Is(err, ErrAgentMissing); opened != c.want || c.want && err != nil {
			t.Errorf("%s: a sessão respondeu %v, e a pergunta, %v", name, err, c.want)
		}
	}
}

// Sem LookPath a sessão abre sem conferir, e a resposta acompanha.
func TestSemConferenciaTodoAgenteEstaPresente(t *testing.T) {
	_, tmux := newFakeTmux()
	tmux.LookPath = nil
	if !tmux.HasAgent(protocol.AgentProbe{ID: "acme", Binary: "agente-que-nao-existe"}) {
		t.Error("sem LookPath, nada falta")
	}
}

func TestSandboxDizQueAgentesTem(t *testing.T) {
	fake, tmux := newFakeTmux()
	tmux.LookPath = exec.LookPath
	mountAgents(t, "acme", "acme")
	before := len(fake.calls)
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.HasAgent = tmux.HasAgent
	startAgentWith(t, srv, cfg, newFakeSessions(), newFakeSpawner())
	url := ts.URL + "/v1/sandboxes/sbx-1/agents"
	status, body := postJSON(t, url, `{"agents":[{"id":"acme","binary":"acme","installed":true},{"id":"beta","binary":"beta-que-nao-existe"}]}`)
	if status != http.StatusOK || strings.TrimSpace(body) != `{"present":[true,false]}` {
		t.Fatalf("agentes: %d %s", status, body)
	}
	if len(fake.calls) != before {
		t.Errorf("perguntar não roda nada: %v", fake.calls[before:])
	}
	if status, body := postJSON(t, url, `{"agents":[{"id":"acme","binary":"`+filepath.Join(agentsDir, "acme/bin/acme")+`"}]}`); status != http.StatusBadRequest {
		t.Errorf("caminho: %d %s", status, body)
	}
}

func TestAmbienteQueNaoInformaOsAgentes(t *testing.T) {
	srv, ts := startRelay(t)
	startAgent(t, srv, ts, newFakeSpawner())
	status, body := postJSON(t, ts.URL+"/v1/sandboxes/sbx-1/agents", `{"agents":[{"id":"acme","binary":"acme"}]}`)
	if status != http.StatusConflict || !strings.Contains(body, "sandbox_outdated") {
		t.Fatalf("sem HasAgent, o recurso não é declarado: %d %s", status, body)
	}
}
