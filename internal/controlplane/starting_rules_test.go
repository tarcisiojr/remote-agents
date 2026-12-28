package controlplane

import (
	"context"
	"testing"

	"remote-agents/internal/controlplane/provider"
)

// O que uma operação já terminada diz, por um trabalho em segundo plano, não muda a seguinte.
func TestEtapaEDaOperacaoDeAgora(t *testing.T) {
	var stages startStages
	starting := Sandbox{ID: "sbx-1", State: StateResuming}
	old, endOld := stages.watch(context.Background(), "sbx-1")
	provider.ReportStage(old, provider.StageNode)
	if got := stages.of(starting); got != provider.StageNode {
		t.Fatalf("%q", got)
	}
	if got := stages.of(Sandbox{ID: "sbx-1", State: StateRunning}); got != "" {
		t.Errorf("ligada: %q", got)
	}
	current, end := stages.watch(context.Background(), "sbx-1")
	provider.ReportStage(current, provider.StageDisks)
	provider.ReportStage(old, provider.StageImage)
	endOld()
	if got := stages.of(starting); got != provider.StageDisks {
		t.Errorf("a de antes mudou a de agora: %q", got)
	}
	end()
	provider.ReportStage(current, provider.StageImage)
	if got := stages.of(starting); got != "" || len(stages.byID) != 0 {
		t.Errorf("sobrou %q", got)
	}
}
