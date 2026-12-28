package api

import (
	"bytes"
	"encoding/json"
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// limitRoutes expõe ao administrador os tempos e limites da plataforma e, a quem
// a usa, a política que resulta deles.
func (s *Server) limitRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{pattern: "GET /api/v1/limits", summary: "Mostra os tempos e limites", handler: s.handleLimits, action: cp.ManageLimits, out: limitsView{}},
		route{
			pattern: "POST /api/v1/limits/preview", summary: "Diz o efeito dos limites antes de salvá-los", handler: s.handlePreviewLimits, action: cp.ManageLimits,
			body: cp.Limits{}, status: http.StatusOK, out: cp.LimitsEffect{},
		},
		route{
			pattern: "GET /api/v1/policy", summary: "Mostra a política em vigor, com a origem de cada valor", handler: s.handlePolicy,
			query: []param{{name: "teamId", about: "Time de que se quer a política; sem ele, a dos recursos pessoais"}}, out: cp.PolicyView{},
		},
		route{
			pattern: "GET /api/v1/policy/docker", summary: "Conta as sandboxes com Docker, que o mantêm se a regra o proibir", handler: s.handleDockerInUse, action: cp.ManageOrganization,
			query: []param{{name: "teamId", about: "Só as deste time; sem ele, todas"}}, out: cp.DockerUse{},
		},
		route{pattern: "PUT /api/v1/limits", summary: "Troca os tempos e limites", note: "Campo ausente fica como está. " + revisionNote, handler: s.handleSetLimits, action: cp.ManageLimits, body: limitsBody{}},
		route{
			pattern: "DELETE /api/v1/limits", summary: "Volta aos limites da instalação", handler: s.handleResetLimits, action: cp.ManageLimits,
			query: []param{{name: "revision", about: "A revisão lida; se outra pessoa mudou os limites desde então, a resposta é 409 `revision_changed`"}},
		},
	)
}

// revisionNote é a nota das rotas que trocam uma política inteira.
const revisionNote = "Mande em `revision` a que você leu: se outra pessoa mudou as regras desde então, a resposta é 409 `revision_changed`, e nada muda. Sem ela, grava sem conferir."

// limitsBody são os limites enviados, com a revisão que a pessoa viu.
type limitsBody struct {
	cp.Limits
	Revision string `json:"revision,omitempty"`
}

type limitsView struct {
	Limits   cp.Limits `json:"limits"`
	Defaults cp.Limits `json:"defaults"`
	Usage    cp.Usage  `json:"usage"`
	Revision string    `json:"revision"`
}

func (s *Server) handleLimits(w http.ResponseWriter, r *http.Request) {
	limits, revision, err := s.svc.LimitsRevision(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	usage, err := s.svc.LimitsUsage(r.Context(), UserFrom(r))
	respond(w, http.StatusOK)(limitsView{limits, s.svc.DefaultLimits(), usage, revision}, err)
}

func (s *Server) handlePreviewLimits(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !DecodeJSON(w, r, &raw) {
		return
	}
	l, err := s.svc.Limits(r.Context())
	if err == nil {
		err = mergeLimits(raw, &l, &l)
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	respond(w, http.StatusOK)(s.svc.PreviewLimits(r.Context(), UserFrom(r), l))
}

// mergeLimits põe em l o que o pedido diz, lido em into, que contém l. O que ele não diz
// fica como está: um cliente de antes de um campo não pode zerá-lo, e zero às vezes proíbe.
func mergeLimits(raw json.RawMessage, l *cp.Limits, into any) error {
	sizes := l.Sizes
	l.Sizes = nil // o JSON reaproveitaria os itens de agora nos novos
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return bodyError(err)
	}
	if l.Sizes == nil {
		l.Sizes = sizes
	}
	return nil
}

func (s *Server) handlePolicy(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.ViewPolicy(r.Context(), UserFrom(r), r.URL.Query().Get("teamId")))
}

func (s *Server) handleDockerInUse(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.DockerInUse(r.Context(), UserFrom(r), r.URL.Query().Get("teamId")))
}

func (s *Server) handleSetLimits(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !DecodeJSON(w, r, &raw) {
		return
	}
	var sent limitsBody
	if err := mergeLimits(raw, &sent.Limits, &sent); err != nil {
		writeDomainError(w, err)
		return
	}
	respondEmpty(w, s.svc.MergeLimits(r.Context(), UserFrom(r), sent.Revision, func(l *cp.Limits) error {
		body := limitsBody{Limits: *l}
		err := mergeLimits(raw, &body.Limits, &body)
		*l = body.Limits
		return err
	}))
}

func (s *Server) handleResetLimits(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.svc.SetLimits(r.Context(), UserFrom(r), nil, r.URL.Query().Get("revision")))
}
