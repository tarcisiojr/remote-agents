package splits_test

import (
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// A parte espera a sandbox pelo tempo que o provider pode levar.
func TestAParteEsperaOQueOProviderPrecisa(t *testing.T) {
	for budget, limit := range map[time.Duration]time.Duration{0: 15 * time.Minute, 17 * time.Minute: 26 * time.Minute} {
		h := newScene(t)
		h.Prov.Budget = budget
		id := h.create(request("api", "tela"))
		h.round()
		h.relay.silent = true
		h.now = h.now.Add(limit - time.Second)
		h.round()
		if p := h.part(id, "p1"); p.State != cp.PartStarting {
			t.Errorf("%v: desistiu antes: %+v", budget, p)
		}
		h.now = h.now.Add(2 * time.Second)
		h.round()
		if p := h.part(id, "p1"); p.State != cp.PartFailed {
			t.Errorf("%v: deveria desistir: %+v", budget, p)
		}
	}
}
