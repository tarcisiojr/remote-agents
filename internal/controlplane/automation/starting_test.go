package automation_test

import (
	"testing"
	"time"

	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

// A tarefa espera a sandbox pelo tempo que o provider pode levar.
func TestATarefaEsperaOQueOProviderPrecisa(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	for budget, want := range map[time.Duration]time.Duration{0: 15 * time.Minute, 17 * time.Minute: 26 * time.Minute} {
		e.Prov.Budget = budget
		if got := automation.New(automation.Deps{Sandboxes: e.Svc}).ReadyTimeout; got != want {
			t.Errorf("%v: %v, esperado %v", budget, got, want)
		}
	}
}
