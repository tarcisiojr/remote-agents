package protocol

import (
	"fmt"
	"regexp"
)

// TypeAgents pergunta quais agentes têm o executável na sandbox. A resposta vem em
// Data: uma lista de booleanos, na ordem de Agents. O agentd diz que o atende com
// FeatureAgents.
const TypeAgents = "agents"

// FeatureAgents: atende TypeAgents. Uma sandbox criada antes nunca o declara.
const FeatureAgents = "agents"

// MaxAgentProbes é de quantos agentes se pergunta por vez.
const MaxAgentProbes = 100

// AgentProbe é um agente de que se quer saber se está na sandbox. Leva só o que
// decide isso: o executável, sem as opções, e se ele vem da instalação do agente.
type AgentProbe struct {
	ID        string `json:"id"`
	Binary    string `json:"binary"`
	Installed bool   `json:"installed,omitempty"`
}

var agentBinary = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

// ValidAgentBinary diz se o executável de um agente é só um nome, nunca um caminho. Vale
// para o cadastro e para a pergunta, que não serve para procurar arquivos.
func ValidAgentBinary(binary string) bool {
	return agentBinary.MatchString(binary) && binary != "." && binary != ".."
}

// Valid diz se dá para perguntar pelo agente.
func (a AgentProbe) Valid() bool { return ValidID(a.ID) && ValidAgentBinary(a.Binary) }

// NewAgents pergunta pelos agentes.
func NewAgents(requestID string, agents []AgentProbe) ControlMessage {
	return ControlMessage{Type: TypeAgents, RequestID: requestID, Agents: agents}
}

// ValidAgentProbes confere a quantidade e o formato de uma pergunta.
func ValidAgentProbes(agents []AgentProbe) error {
	if len(agents) == 0 || len(agents) > MaxAgentProbes {
		return fmt.Errorf("%w: pergunta por %d agentes", ErrInvalidMessage, len(agents))
	}
	for _, a := range agents {
		if !a.Valid() {
			return fmt.Errorf("%w: agente %q", ErrInvalidMessage, a.ID)
		}
	}
	return nil
}
