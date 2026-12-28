package controlplane

import (
	"context"
	"sync"
	"time"

	"remote-agents/internal/controlplane/provider"
)

// Este arquivo cuida da espera por uma sandbox que liga: quanto ela pode durar e o que falta.

// startSlack é o que criar ou retomar faz além de esperar a sandbox, como copiar o workspace.
const startSlack = 5 * time.Minute

// startTimeout é o prazo de uma operação que liga uma sandbox. Só passa do das outras onde o
// provider espera mais.
func (s *Service) startTimeout() time.Duration {
	slow, ok := s.prov.(provider.StartBudgeter)
	if !ok || slow.StartBudget() == 0 {
		return OperationTimeout
	}
	return max(OperationTimeout, slow.StartBudget()+startSlack)
}

// ExtraStart é quanto uma sandbox pode levar para ligar além do que se supõe onde o provider não
// diz. Quem espera por uma com um prazo próprio o soma.
func (s *Service) ExtraStart() time.Duration { return s.startTimeout() - OperationTimeout }

// asyncStart é async para o que liga uma sandbox.
func (s *Service) asyncStart(from context.Context, fn func(ctx context.Context)) {
	s.GoFrom(from, s.startTimeout(), fn)
}

// startStages é a etapa de cada sandbox que está ligando. Fica só em memória: uma queda interrompe
// a operação, e a etapa deixa de valer com ela.
type startStages struct {
	mu   sync.Mutex
	byID map[string]*provider.Stage
}

// watch guarda a etapa que se disser com o contexto devolvido, até done. Cada operação tem a dela:
// o que uma já terminada disser, por um trabalho em segundo plano, não aparece na seguinte.
func (w *startStages) watch(ctx context.Context, id string) (watched context.Context, done func()) {
	own := new(provider.Stage)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.byID == nil {
		w.byID = map[string]*provider.Stage{}
	}
	w.byID[id] = own
	watched = provider.WithStages(ctx, func(stage provider.Stage) {
		w.mu.Lock()
		defer w.mu.Unlock()
		*own = stage
	})
	return watched, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.byID[id] == own {
			delete(w.byID, id)
		}
	}
}

// of é o que falta para sb ligar; vazio se ela não está ligando ou se não se sabe.
func (w *startStages) of(sb Sandbox) provider.Stage {
	w.mu.Lock()
	defer w.mu.Unlock()
	if stage := w.byID[sb.ID]; stage != nil && (sb.State == StateProvisioning || sb.State == StateResuming) {
		return *stage
	}
	return provider.StageUnknown
}
