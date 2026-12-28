package controlplane

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/controlplane/provider"
)

// O que uma operação já terminada diz, por um trabalho em segundo plano, não muda a seguinte.
func TestEtapaEDaOperacaoDeAgora(t *testing.T) {
	var w starts
	begin := func(from string) (*startOp, context.Context) {
		op, err := w.begin(t.Context(), "sbx-1", from)
		if err != nil {
			t.Fatal(err)
		}
		return op, op.watch(t.Context())
	}
	starting := Sandbox{ID: "sbx-1", State: StateResuming}
	first, old := begin("sbx-0")
	provider.ReportStage(old, provider.StageNode)
	if got, from := w.of(starting); got != provider.StageNode || from != "sbx-0" {
		t.Fatalf("%q %q", got, from)
	}
	if got, from := w.of(Sandbox{ID: "sbx-1", State: StateRunning}); got != "" || from != "" {
		t.Errorf("ligada: %q %q", got, from)
	}
	first.end()
	second, current := begin("")
	provider.ReportStage(current, provider.StageDisks)
	provider.ReportStage(old, provider.StageImage)
	first.end()
	if got, _ := w.of(starting); got != provider.StageDisks {
		t.Errorf("a de antes mudou a de agora: %q", got)
	}
	second.end()
	provider.ReportStage(current, provider.StageImage)
	if got, _ := w.of(starting); got != "" || len(w.byID) != 0 {
		t.Errorf("sobrou %q", got)
	}
}

// Duas operações nunca ligam a mesma sandbox, e quem cancela espera a que está viva, com limite.
func TestOperacaoCanceladaPrecisaSair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var w starts
		ctx := t.Context()
		op, err := w.begin(ctx, "sbx-1", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.begin(ctx, "sbx-1", ""); !errors.Is(err, ErrConflict) {
			t.Errorf("duas ao mesmo tempo: %v", err)
		}
		gone, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := w.begin(gone, "sbx-1", ""); !errors.Is(err, context.Canceled) {
			t.Errorf("quem pedia desistiu: %v", err)
		}
		if err := w.interrupt("sbx-2")(ctx); err != nil {
			t.Errorf("sem operação, não há o que esperar: %v", err)
		}
		stopped := w.interrupt("sbx-1")
		if err := stopped(ctx); !errors.Is(err, errStillStarting) {
			t.Errorf("ela não saiu: %v", err)
		}
		again := w.interrupt("sbx-1") // cancelar de novo volta a esperar pela mesma
		time.AfterFunc(time.Minute, op.end)
		if err := again(ctx); err != nil {
			t.Errorf("ela saiu: %v", err)
		}
		if next, err := w.begin(ctx, "sbx-1", ""); err != nil {
			t.Error(err)
		} else {
			time.AfterFunc(time.Second, next.end)
			if next, err = w.begin(ctx, "sbx-1", ""); err != nil {
				t.Errorf("a que está saindo dá lugar: %v", err)
			} else {
				next.end()
			}
		}
	})
}
