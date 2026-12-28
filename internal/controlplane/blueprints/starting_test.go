package blueprints_test

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
)

// O teste do blueprint liga uma sandbox: o prazo dela, e o dele, seguem o provider.
func TestOTesteEsperaOQueOProviderPrecisa(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := savedSetup(t)
		e.Prov.Budget = 17 * time.Minute
		var limit time.Duration
		e.Prov.Deadline = func(call string, left time.Duration) {
			if call == "create" {
				limit = left
			}
		}
		e.err = errors.New("relay fora do ar")
		e.refreshNow(t)
		e.pass(t, 3)
		if limit != 22*time.Minute {
			t.Errorf("a sandbox de teste tem %v para ligar", limit)
		}
		time.Sleep(50 * time.Minute)
		if e.pass(t, 1); e.last(t).State != cp.RunTesting {
			t.Fatalf("desistiu antes: %+v", e.last(t))
		}
		time.Sleep(2 * time.Minute)
		if e.pass(t, 1); e.last(t).State != cp.RunFailed || !strings.Contains(e.last(t).Error, "passou de 51 minutos") {
			t.Fatalf("%+v", e.last(t))
		}
	})
}
