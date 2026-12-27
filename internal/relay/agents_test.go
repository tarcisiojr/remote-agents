package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

func TestPerguntaPelosAgentesDaSandbox(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv, ts := newTestServer(t, 0)
	conn, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/connect"), authHeader(tok("sbx-1")))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, protocol.NewHello("sbx-1", "teste", protocol.FeatureAgents)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return srv.Hub().Has("sbx-1") })
	go func() {
		for {
			var msg protocol.ControlMessage
			if wsjson.Read(ctx, conn, &msg) != nil {
				return
			}
			reply := protocol.NewReply(msg.RequestID, "", "")
			switch {
			case msg.Type == protocol.TypeCreateSession:
				reply.Error, reply.ErrorCode = "o agente não está instalado nesta sandbox: acme", protocol.ErrCodeAgentMissing
			case msg.Type != protocol.TypeAgents:
				reply.Error = "pedido inesperado"
			case msg.Agents[0].ID == "mente":
				reply.Data = json.RawMessage(`[true,true,true]`)
			case msg.Agents[0].ID == "mudo":
			default:
				reply.Data, _ = json.Marshal([]bool{msg.Agents[0].Installed, false})
			}
			_ = wsjson.Write(ctx, conn, reply)
		}
	}()
	connectAgent(t, ctx, srv, ts, "sbx-velha")

	many := strings.Repeat(`{"id":"a","binary":"a"},`, protocol.MaxAgentProbes) + `{"id":"a","binary":"a"}`
	for name, c := range map[string]struct {
		sandbox, body string
		status        int
		want          string
	}{
		"na ordem da pergunta":      {"sbx-1", `{"agents":[{"id":"acme","binary":"acme","installed":true},{"id":"b","binary":"b"}]}`, http.StatusOK, `{"present":[true,false]}`},
		"resposta de outro tamanho": {"sbx-1", `{"agents":[{"id":"mente","binary":"a"}]}`, http.StatusBadGateway, codeAgentError},
		"resposta vazia":            {"sbx-1", `{"agents":[{"id":"mudo","binary":"a"}]}`, http.StatusBadGateway, codeAgentError},
		"nenhum agente":             {"sbx-1", `{"agents":[]}`, http.StatusBadRequest, codeInvalidRequest},
		"agentes demais":            {"sbx-1", `{"agents":[` + many + `]}`, http.StatusBadRequest, codeInvalidRequest},
		"um caminho":                {"sbx-1", `{"agents":[{"id":"a","binary":"/etc/passwd"}]}`, http.StatusBadRequest, codeInvalidRequest},
		"não é JSON":                {"sbx-1", `{`, http.StatusBadRequest, codeInvalidRequest},
		"grande demais":             {"sbx-1", `{"agents":[{"id":"` + strings.Repeat("a", maxAgentsBody) + `"}]}`, http.StatusBadRequest, codeInvalidRequest},
		"sandbox antiga":            {"sbx-velha", `{"agents":[{"id":"a","binary":"a"}]}`, http.StatusConflict, codeSandboxOutdated},
		"sandbox desligada":         {"sbx-2", `{"agents":[{"id":"a","binary":"a"}]}`, http.StatusNotFound, codeSandboxNotFound},
	} {
		resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/"+c.sandbox+"/agents", strings.NewReader(c.body))
		if resp.StatusCode != c.status || !strings.Contains(string(body), c.want) {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
	}
	resp, body := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/sessions", strings.NewReader(`{"command":"acme"}`))
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), protocol.ErrCodeAgentMissing) {
		t.Errorf("sessão com o agente que falta: %d %s", resp.StatusCode, body)
	}
}
