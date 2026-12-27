package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"remote-agents/internal/protocol"
)

// Nem todo agente homologado está em toda sandbox: ele vem de uma imagem montada
// quando ela nasce, ou da imagem do blueprint. Só a própria sandbox sabe.

// AgentPresence pergunta à sandbox ligada quais agentes têm o executável nela (o
// Relay). A resposta vem na ordem da pergunta.
type AgentPresence interface {
	AgentsPresent(ctx context.Context, sandboxID string, agents []protocol.AgentProbe) ([]bool, error)
}

// UseAgentPresence liga a consulta. Sem ela, nada se sabe dos agentes de uma sandbox.
func (s *Service) UseAgentPresence(p AgentPresence) { s.presence = p }

// agentPresenceWait é quanto se espera pela sandbox: a pessoa está com a Nova sessão aberta.
const agentPresenceWait = 3 * time.Second

// O que se sabe de um agente numa sandbox.
const (
	AgentPresent = "present"
	AgentMissing = "missing"
	// AgentUnknown: a sandbox está desligada, não respondeu ou é de antes da consulta.
	AgentUnknown = "unknown"
)

// SandboxAgent é um agente homologado e se ele está na sandbox.
type SandboxAgent struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Reason diz, do que falta, por que e o que fazer.
	Reason string `json:"reason,omitempty"`
}

// SandboxAgents são os agentes homologados numa sandbox.
type SandboxAgents struct {
	// Default é o da sessão aberta sem escolha; vazio se nenhum serve.
	Default string         `json:"default,omitempty"`
	Items   []SandboxAgent `json:"items"`
}

// ErrAgentMissing é a recusa da sandbox que não tem o agente da sessão. OpenSession a
// troca por AgentMissingError, que diz o que fazer.
var ErrAgentMissing = fmt.Errorf("%w: o agente não está nesta sandbox", ErrConflict)

// AgentMissingError é o agente que a sandbox não tem. O texto é o mesmo na tela, na API
// e nas tarefas.
type AgentMissingError struct {
	// Installable diz que uma sandbox nova o teria.
	Installable bool
}

func (e *AgentMissingError) Error() string {
	if e.Installable {
		return "Esta sandbox foi criada antes de o agente ser instalado. Crie uma nova."
	}
	return "Este agente não está disponível nesta instalação. Fale com quem administra a plataforma."
}

func (e *AgentMissingError) Unwrap() error { return ErrAgentMissing }

// SandboxAgents diz quais agentes homologados a sandbox tem. Pode ver quem pode abrir
// uma sessão nela.
func (s *Service) SandboxAgents(ctx context.Context, user User, sandboxID string) (SandboxAgents, error) {
	sb, err := s.Get(ctx, user, OpenSandbox, sandboxID)
	if err != nil {
		return SandboxAgents{}, err
	}
	catalog, err := s.Agents(ctx)
	if err != nil {
		return SandboxAgents{}, err
	}
	out := SandboxAgents{Items: []SandboxAgent{}}
	launch, err := s.AgentCommand(ctx, sb)
	switch {
	case err == nil:
		out.Default = launch.agent.ID
	case !errors.Is(err, ErrInvalidInput) && !errors.Is(err, ErrNotFound): // sem um padrão, a pessoa escolhe
		return SandboxAgents{}, err
	}
	var enabled []Agent
	for _, a := range catalog {
		if a.Enabled {
			enabled = append(enabled, a)
		}
	}
	present := s.agentsPresent(ctx, sb, catalog, enabled)
	reasons := s.missingReasons(ctx, catalog)
	for _, a := range enabled {
		item := SandboxAgent{ID: a.ID, State: AgentUnknown}
		if has, known := present[a.ID]; has {
			item.State = AgentPresent
		} else if known {
			item.State, item.Reason = AgentMissing, reasons(a).Error()
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// agentsPresent pergunta à sandbox pelos agentes e responde pelo id; vazio se não der
// para saber. Fica sem resposta o que passa do limite da pergunta ou que ela não aceita:
// um agente assim não impede de saber dos outros.
func (s *Service) agentsPresent(ctx context.Context, sb Sandbox, catalog, agents []Agent) map[string]bool {
	if s.presence == nil || sb.State != StateRunning {
		return nil
	}
	var ids []string
	var probes []protocol.AgentProbe
	for _, a := range agents {
		run := s.sessionAgent(catalog, a)
		probe := protocol.AgentProbe{ID: run.ID, Binary: a.binary(), Installed: run.Installed}
		if len(probes) < protocol.MaxAgentProbes && probe.Valid() {
			ids, probes = append(ids, a.ID), append(probes, probe)
		}
	}
	if len(probes) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, agentPresenceWait)
	defer cancel()
	present, err := s.presence.AgentsPresent(ctx, sb.ID, probes)
	if err != nil || len(present) != len(probes) {
		s.log.DebugContext(ctx, "sem saber que agentes a sandbox tem", "sandbox", sb.ID, "erro", err)
		return nil
	}
	out := make(map[string]bool, len(ids))
	for i, id := range ids {
		out[id] = present[i]
	}
	return out
}

// missingReasons devolve a função que diz por que um agente falta: a instalação não o
// oferece às sandboxes novas, ou a sandbox é de antes dele. O agente sem imagem própria
// usa o executável que achar no PATH, que tem o de todos os homologados.
func (s *Service) missingReasons(ctx context.Context, catalog []Agent) func(Agent) *AgentMissingError {
	blocked, err := s.BlockedAgents(ctx, catalog)
	if err != nil {
		s.log.WarnContext(ctx, "sem saber que agentes as regras impedem", "erro", err)
	}
	return func(a Agent) *AgentMissingError {
		if a.LoginOf != "" {
			a = catalogAgent(catalog, a.LoginOf)
		}
		if a.Image != "" {
			return &AgentMissingError{Installable: blocked[a.ID] == ""}
		}
		return &AgentMissingError{Installable: slices.ContainsFunc(catalog, func(b Agent) bool {
			return b.Enabled && b.Image != "" && blocked[b.ID] == "" && b.binary() == a.binary()
		})}
	}
}

// explainMissing troca a recusa da sandbox pelo motivo e o que fazer; os outros erros
// passam como vieram.
func (s *Service) explainMissing(ctx context.Context, a Agent, err error) error {
	if !errors.Is(err, ErrAgentMissing) {
		return err
	}
	catalog, catalogErr := s.Agents(ctx)
	if catalogErr != nil {
		s.log.WarnContext(ctx, "sem o catálogo para explicar o agente que falta", "erro", catalogErr)
		catalog = []Agent{a}
	}
	return s.missingReasons(ctx, catalog)(a)
}
