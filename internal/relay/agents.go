package relay

import (
	"encoding/json"
	"net/http"

	"remote-agents/internal/protocol"
)

// maxAgentsBody limita a pergunta: cada agente cabe com folga em 512 bytes.
const maxAgentsBody = protocol.MaxAgentProbes * 512

// handleAgents pergunta à sandbox quais dos agentes estão nela. Responde
// {"present": [...]}, na ordem da pergunta.
func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Agents []protocol.AgentProbe `json:"agents"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAgentsBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "corpo JSON inválido")
		return
	}
	if err := protocol.ValidAgentProbes(req.Agents); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
		return
	}
	if !s.requires(w, r.PathValue("id"), protocol.FeatureAgents) {
		return
	}
	reply, ok := s.sessionCommand(w, r, func(requestID string) protocol.ControlMessage {
		return protocol.NewAgents(requestID, req.Agents)
	})
	if !ok {
		return
	}
	var present []bool
	if err := json.Unmarshal(reply.Data, &present); err != nil || len(present) != len(req.Agents) {
		writeError(w, http.StatusBadGateway, codeAgentError, "a sandbox respondeu sem os agentes")
		return
	}
	writeJSON(w, http.StatusOK, map[string][]bool{"present": present})
}
