package api

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"remote-agents/docs"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/chat"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/guides"
	"remote-agents/internal/controlplane/platformsetup"
	"remote-agents/internal/controlplane/screens"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/webhooks"
)

// noAutomation é uma pessoa sem gatilhos nem chat: o que a consulta traz é testado em platformsetup.
type noAutomation struct{}

func (noAutomation) ListTriggers(context.Context, cp.User) ([]cp.Trigger, error)  { return nil, nil }
func (noAutomation) ListSchedules(context.Context, cp.User) ([]cp.Trigger, error) { return nil, nil }
func (noAutomation) States(context.Context, ...cp.Trigger) ([]cp.TriggerState, error) {
	return nil, nil
}
func (noAutomation) Accounts(context.Context, cp.User) (chat.AccountList, error) {
	return chat.AccountList{}, nil
}

func testGuideTools(t *testing.T, svc *cp.Service, hooks *webhooks.Service, store cp.Store, log *slog.Logger) GuideTools {
	t.Helper()
	links := screens.Links{PublicURL: "https://agentes.example.com"}
	library, err := guides.New(docs.Files, links, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	accounts := connections.New(store, secrets.NewStore(secrets.NewMemory()), cptest.SCM(nil), svc, log)
	return GuideTools{Guides: library, Setup: platformsetup.New(platformsetup.Deps{
		Platform: svc, Accounts: accounts, Automation: noAutomation{}, Chat: noAutomation{}, Webhooks: hooks, Links: links, Version: "1.2.3", Log: log,
	})}
}

func toolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	list, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestAgenteLeOsGuias(t *testing.T) {
	h := newHarness(t)
	tools := connectTools(t, h.ts.URL, newSandbox(t, h, h.login(t, ana)).ID)
	if out, failed := callTool(t, tools, "search_guides", map[string]any{"query": "etiqueta na issue abre MR"}); failed || !strings.Contains(out, "montar-um-fluxo") || !strings.Contains(out, "1.2.3") {
		t.Errorf("buscar: %s", out)
	}
	if out, failed := callTool(t, tools, "search_guides", map[string]any{}); failed || !strings.Contains(out, "montar-um-fluxo") {
		t.Errorf("índice: %s", out)
	}
	if out, failed := callTool(t, tools, "read_guide", map[string]any{"id": "montar-um-fluxo"}); failed || !strings.Contains(out, "Montar um fluxo") {
		t.Errorf("ler: %s", out)
	}
	for _, id := range []string{"../../go.mod", "/etc/passwd", "nao-existe", ""} {
		if out, failed := callTool(t, tools, "read_guide", map[string]any{"id": id}); !failed || strings.Contains(out, "erro interno") {
			t.Errorf("%q: %s", id, out)
		}
	}
}

func TestQuemVeAConfiguracao(t *testing.T) {
	ctx, h := context.Background(), newHarness(t)
	sb := newSandbox(t, h, h.login(t, ana))
	tools := connectTools(t, h.ts.URL, sb.ID)
	instructions := tools.InitializeResult().Instructions
	if !slices.Contains(toolNames(t, tools), "get_platform_setup") || !strings.Contains(instructions, "get_platform_setup") {
		t.Fatal("a sandbox que a pessoa abriu vê a configuração")
	}
	if out, failed := callTool(t, tools, "get_platform_setup", map[string]any{}); failed || !strings.Contains(out, "agentes.example.com/#/configuracoes/connections") {
		t.Errorf("consultar: %s", out)
	}

	// gone confere que os guias ficam e a consulta some, também pelo nome.
	gone := func(what, sandbox string) {
		t.Helper()
		tools := connectTools(t, h.ts.URL, sandbox)
		names := toolNames(t, tools)
		if slices.Contains(names, "get_platform_setup") || !slices.Contains(names, "read_guide") || strings.Contains(tools.InitializeResult().Instructions, "get_platform_setup") {
			t.Errorf("%s: %v", what, names)
		}
		if res, err := tools.CallTool(ctx, &mcp.CallToolParams{Name: "get_platform_setup", Arguments: map[string]any{}}); err == nil && !res.IsError {
			t.Errorf("%s: respondeu pelo nome", what)
		}
	}
	for id, change := range map[string]func(*cp.Sandbox){
		"sbx-tarefa": func(s *cp.Sandbox) { s.OriginTask = "tsk-1" },
		"sbx-parte":  func(s *cp.Sandbox) { s.OriginTask = cp.PartRef{Split: "spl-0123456789ab", Key: "a", Attempt: 1}.Task() },
	} {
		other := cp.Sandbox{ID: id, OwnerID: sb.OwnerID, Blueprint: "linux-claude", State: cp.StateRunning}
		change(&other)
		if err := h.store.CreateSandbox(ctx, other, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
		gone(id, id)
	}
	if err := h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{PlatformSetup: new(false)}}}); err != nil {
		t.Fatal(err)
	}
	gone("regra desligada", sb.ID)
	if err := h.store.SetOrganization(ctx, cp.Organization{Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	// Uma tarefa que passou a rodar na sandbox da pessoa fecha a consulta para as duas sessões.
	if err := h.store.PutSessionMark(ctx, cp.SessionMark{SandboxID: sb.ID, Session: "tarefa", Mark: authorship.Mark{Mode: authorship.Autonomous}}); err != nil {
		t.Fatal(err)
	}
	gone("com uma tarefa", sb.ID)
}

func TestInstrucaoDosGuiasECurta(t *testing.T) {
	size := utf8.RuneCountInString(strings.TrimSpace(guideInstructions(true)))
	t.Logf("%d caracteres, sobre os %d de antes", size, utf8.RuneCountInString(agentInstructions))
	if size > 650 {
		t.Errorf("a instrução dos guias tem %d caracteres", size)
	}
}

func TestSemGuiasAsFerramentasSomem(t *testing.T) {
	mux, s := http.NewServeMux(), &Server{}
	GuideTools{}.Register(mux, s)
	if s.guides != nil || s.setup != nil {
		t.Error("sem guias, nada é oferecido")
	}
}
