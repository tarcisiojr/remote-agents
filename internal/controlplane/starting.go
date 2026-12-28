package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/controlplane/provider"
)

// Este arquivo cuida da espera por uma sandbox que liga: quanto ela pode durar, o que falta e como
// cancelá-la (ADR 0073).

const (
	// startSlack é o que criar ou retomar faz além de esperar a sandbox, como copiar o workspace.
	startSlack = 5 * time.Minute
	// cancelWait é quanto se espera a operação cancelada parar. Ela só demora se já pediu algo que
	// não se corta, como suspender a sandbox anterior de uma troca.
	cancelWait = 3 * time.Minute
	// startHandover é quanto uma retomada espera a operação anterior sair, depois de ela gravar o
	// resultado.
	startHandover = 2 * time.Second
)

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

var (
	// errStartCanceled é o fim de uma operação que alguém cancelou. Não é uma falha: não vai para o
	// registro, para as medidas nem para os avisos.
	errStartCanceled = errors.New("a sandbox foi cancelada enquanto ligava")
	// errStillStarting é não ter conseguido parar a operação cancelada. Nada foi apagado: ela ainda
	// poderia criar o que ficaria para trás.
	errStillStarting = errors.New("a operação que ligava a sandbox ainda não parou, e por isso nada foi apagado nem desligado. Apague ou retome de novo em alguns minutos")
	// errStartLeaving é a retomada de uma sandbox cuja operação anterior ainda não parou.
	errStartLeaving = fmt.Errorf("%w: a operação anterior desta sandbox ainda está parando; tente de novo em alguns minutos", ErrConflict)
)

// starts são as operações que ligam uma sandbox agora. Ficam só em memória: uma réplica trabalha por
// vez (ADR 0058), e uma queda interrompe todas.
type starts struct {
	mu   sync.Mutex
	byID map[string]*startOp
}

// startOp é uma delas. Existe desde antes de a sandbox aparecer no banco como ligando até a operação
// não mexer mais no provider nem no estado dela.
type startOp struct {
	owner *starts
	id    string
	// from é a sandbox que esta substitui, numa troca.
	from     string
	stop     context.CancelCauseFunc // cancela o contexto dela; nil enquanto ela não começa
	canceled bool
	done     chan struct{} // fechado ao terminar
	stage    provider.Stage
}

// begin registra a operação que vai ligar id; from é a sandbox que ela substitui, se for uma troca.
// Se outra ainda não saiu, espera um instante e recusa: as duas mexeriam no mesmo ambiente.
func (w *starts) begin(ctx context.Context, id, from string) (*startOp, error) {
	limit := time.After(startHandover)
	for {
		w.mu.Lock()
		before := w.byID[id]
		if before == nil {
			op := &startOp{owner: w, id: id, from: from, done: make(chan struct{})}
			if w.byID == nil {
				w.byID = map[string]*startOp{}
			}
			w.byID[id] = op
			w.mu.Unlock()
			return op, nil
		}
		w.mu.Unlock()
		select {
		case <-before.done:
		case <-limit:
			return nil, errStartLeaving
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// interrupt cancela a operação que liga id e devolve como esperar que ela pare. Sem nenhuma, não há
// o que esperar. Chame depois de gravar o estado novo: até ali, ela ainda pode terminar bem.
func (w *starts) interrupt(id string) (stopped func(ctx context.Context) error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	op := w.byID[id]
	if op == nil {
		return func(context.Context) error { return nil }
	}
	op.canceled = true
	if op.stop != nil {
		op.stop(errStartCanceled) // já, e não daqui a pouco: ela não dá mais nenhum passo
	}
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, cancelWait)
		defer cancel()
		select {
		case <-op.done:
			return nil
		case <-ctx.Done():
			return errStillStarting
		}
	}
}

// start entrega como cancelar o contexto da operação, que pode já ter sido cancelada.
func (op *startOp) start(stop context.CancelCauseFunc) {
	op.owner.mu.Lock()
	defer op.owner.mu.Unlock()
	op.stop = stop
	if op.canceled {
		stop(errStartCanceled)
	}
}

// end diz que a operação não mexe em mais nada. Pode ser chamado mais de uma vez.
func (op *startOp) end() {
	op.owner.mu.Lock()
	defer op.owner.mu.Unlock()
	if op.owner.byID[op.id] == op {
		delete(op.owner.byID, op.id)
		close(op.done)
	}
}

// wasCanceled informa se alguém a cancelou, mesmo depois de ela terminar.
func (op *startOp) wasCanceled() bool {
	op.owner.mu.Lock()
	defer op.owner.mu.Unlock()
	return op.canceled
}

// watch guarda a etapa que o provider disser com o contexto devolvido. Cada operação tem a dela: o
// que uma já terminada disser não aparece na seguinte.
func (op *startOp) watch(ctx context.Context) context.Context {
	return provider.WithStages(ctx, func(stage provider.Stage) {
		op.owner.mu.Lock()
		defer op.owner.mu.Unlock()
		op.stage = stage
	})
}

// of é o que falta para sb ligar e, numa troca, a sandbox que ela substitui; vazios se ela não está
// ligando ou se não se sabe.
func (w *starts) of(sb Sandbox) (stage provider.Stage, from string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if op := w.byID[sb.ID]; op != nil && sb.State.Starting() {
		return op.stage, op.from
	}
	return provider.StageUnknown, ""
}

// asyncStart é async para o que liga uma sandbox: o contexto de fn também acaba, com
// errStartCanceled, se alguém cancelar op.
func (s *Service) asyncStart(from context.Context, op *startOp, fn func(ctx context.Context)) {
	s.GoFrom(from, s.startTimeout(), func(ctx context.Context) {
		defer op.end()
		ctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		op.start(cancel)
		fn(ctx)
	})
}

// canceled é errStartCanceled se a operação de ctx foi cancelada; nil, se ela continua.
func canceled(ctx context.Context) error {
	if errors.Is(context.Cause(ctx), errStartCanceled) {
		return errStartCanceled
	}
	return nil
}

// O que a auditoria diz de quem foi cancelada.
var canceledWhile = map[SandboxState]string{
	StateProvisioning: "enquanto era criada",
	StateResuming:     "enquanto era retomada",
}

// resumeCanceledMark fica no fim de LastError enquanto a retomada cancelada é desfeita. Sem ela, um
// reinício não a distinguiria da sandbox de um backup restaurado, que também volta em
// StateSuspending e segue ligada se já estava.
const resumeCanceledMark = " (retomada cancelada)"

// resumeCanceled diz se sb é uma retomada cancelada que uma queda não deixou desfazer, e a devolve
// sem a marca.
func resumeCanceled(sb Sandbox) (Sandbox, bool) {
	text, marked := strings.CutSuffix(sb.LastError, resumeCanceledMark)
	if sb.State != StateSuspending || !marked {
		return sb, false
	}
	sb.LastError = text
	return sb, true
}

// resumeCanceledNote é a da sandbox que nunca chegou a existir e cuja retomada foi cancelada.
const resumeCanceledNote = "Retomada cancelada. O ambiente desta sandbox ainda não foi criado: retome-a para tentar de novo."

// ResumeCanceled informa se a sandbox está parada sem que ligá-la tenha falhado: alguém cancelou a
// retomada, ou ela foi suspensa. Só diz que foi um cancelamento a quem acabou de pedir a sandbox; para
// uma retomada, prefira ResumeWatched.
func (sb Sandbox) ResumeCanceled() bool {
	return sb.State == StateSuspended && sb.LastError == "" || sb.State == StateFailed && sb.LastError == resumeCanceledNote
}

// settleCanceled deixa suspensa a sandbox cuja retomada foi cancelada. Procura o ambiente em vez de
// confiar na referência guardada: a operação pode ter criado outro sem chegar a gravá-lo. Os volumes
// não são tocados.
func (s *Service) settleCanceled(ctx context.Context, sb Sandbox) (outcome, error) {
	ref, err := s.prov.Find(ctx, sb.ID)
	switch {
	case errors.Is(err, provider.ErrNotFound) || errors.Is(err, provider.ErrNameTaken):
		if sb.ProviderRef == "" {
			return outcome{note: resumeCanceledNote, neverBorn: true}, nil
		}
		// Uma recriação interrompida: LastError diz o que se perdeu, e retomar a termina.
		s.cutOff(ctx, sb.ID)
		return outcome{note: keptNote(sb)}, nil
	case err != nil:
		return outcome{}, fmt.Errorf("procurando o ambiente da sandbox: %w", err)
	}
	found := sb
	found.ProviderRef = ref
	if err := s.stop(ctx, found); err != nil {
		return outcome{ref: ref}, err
	}
	if sb.ProviderRef == "" {
		s.neverRan(ctx, sb.ID)
	}
	return outcome{ref: ref, note: keptNote(sb)}, nil
}

// keptNote é o que LastError diz do que se perdeu de sb e a próxima retomada precisa saber. Uma
// falha comum de antes não importa mais.
func keptNote(sb Sandbox) string {
	if markedLoss(sb) != "" || VolumeInDoubt(sb) {
		return sb.LastError
	}
	return ""
}
