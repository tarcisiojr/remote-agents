package relayclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

func TestAgentesPresentes(t *testing.T) {
	var got []protocol.AgentProbe
	answer := `{"present":[true,false]}`
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Agents []protocol.AgentProbe }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if got = body.Agents; r.Method != http.MethodPost || r.URL.Path != "/v1/sandboxes/sbx-1/agents" {
			t.Errorf("pedido: %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	asked := []protocol.AgentProbe{{ID: "acme", Binary: "acme", Installed: true}, {ID: "b", Binary: "b"}}
	present, err := c.AgentsPresent(context.Background(), "sbx-1", asked)
	if err != nil || !slices.Equal(present, []bool{true, false}) || !slices.Equal(got, asked) {
		t.Fatalf("%v %v; o Relay recebeu %+v", present, err, got)
	}
	answer = `{}`
	if _, err := c.AgentsPresent(context.Background(), "sbx-1", asked); err == nil {
		t.Error("uma resposta de outro tamanho não diz de quem é cada uma")
	}
}

// O agentd das sandboxes já criadas recusa sem um código próprio; o texto o denuncia.
func TestAgenteQueFaltaNaSandbox(t *testing.T) {
	for name, c := range map[string]struct {
		status  int
		answer  string
		missing bool
	}{
		"agentd de agora": {http.StatusConflict, `{"error":{"code":"agent_missing","message":"x"}}`, true},
		"agentd antigo":   {http.StatusBadRequest, `{"error":{"code":"invalid_request","message":"o agente não está instalado nesta sandbox; crie uma sandbox nova para usá-lo: opencode"}}`, true},
		"outra recusa":    {http.StatusBadRequest, `{"error":{"code":"invalid_request","message":"nome de sessão inválido"}}`, false},
	} {
		relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.answer))
		}))
		client, _ := New(relay.URL, "tok", "")
		_, err := client.CreateSession(context.Background(), "sbx-1", "", cp.AgentLaunch{Command: "acme"}, nil)
		if err == nil || errors.Is(err, cp.ErrAgentMissing) != c.missing {
			t.Errorf("%s: %v", name, err)
		}
		relay.Close()
	}
}

func TestSessaoQueJaExiste(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"session_exists","message":"sessão já existe: bg"}}`))
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	if _, err := c.CreateSession(context.Background(), "sbx-1", "bg", cp.AgentLaunch{Command: "acme"}, nil); !errors.Is(err, cp.ErrSessionExists) || errors.Is(err, cp.ErrAgentMissing) {
		t.Error(err)
	}
}
