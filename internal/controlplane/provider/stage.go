package provider

import (
	"context"
	"errors"
	"time"
)

// Stage é o que falta para uma sandbox ligar. É uma lista fechada: ela aparece para quem não
// administra, e o texto do cluster pode ter nome de nó, de volume ou de registry.
type Stage string

const (
	StageUnknown  Stage = ""         // não se sabe o que falta
	StageNode     Stage = "node"     // um nó com espaço para ela
	StageDisks    Stage = "disks"    // conectar os discos ao nó
	StageImage    Stage = "image"    // baixar a imagem
	StageLogin    Stage = "login"    // conferir o login dos agentes
	StageStarting Stage = "starting" // o contêiner ligar e responder
)

// Stages são as etapas que se conhecem, na ordem em que costumam vir.
var Stages = []Stage{StageNode, StageDisks, StageImage, StageLogin, StageStarting}

type stageKey struct{}

// StartBudgeter é o provider que diz o máximo que uma sandbox leva para ligar.
type StartBudgeter interface{ StartBudget() time.Duration }

// WithStages faz o provider dizer a report cada etapa da sandbox que se liga com ctx. Vai no
// contexto, como em net/http/httptrace, porque é só para acompanhar: não muda o que é feito.
func WithStages(ctx context.Context, report func(Stage)) context.Context {
	return context.WithValue(ctx, stageKey{}, report)
}

// ReportStage diz a etapa de agora a quem acompanha ctx.
func ReportStage(ctx context.Context, stage Stage) {
	if report, ok := ctx.Value(stageKey{}).(func(Stage)); ok {
		report(stage)
	}
}

// keepsStarting não promete seguir do mesmo ponto: com a conferência do login, Retomar troca o
// pod, e o novo pode cair em outro nó.
const keepsStarting = " Retomar tenta de novo e costuma ser mais rápido, porque o cluster aproveita o que já preparou."

// stalled diz, por etapa, o que faltou e o que quem administra precisa ver.
var stalled = map[Stage]string{
	StageUnknown:  "ela não ficou pronta, e o cluster não disse o que falta." + keepsStarting + " Se acontecer de novo, quem administra precisa ver o pod dela no cluster.",
	StageNode:     "o cluster ainda não tem espaço para a sandbox num nó." + keepsStarting + " Se acontecer de novo, quem administra precisa ver se há nós livres ou se o cluster consegue criar mais.",
	StageDisks:    "os discos dela ainda não foram conectados." + keepsStarting + " Se acontecer de novo, quem administra precisa ver os discos no cluster.",
	StageImage:    "a imagem dela ainda não terminou de baixar." + keepsStarting + " Se acontecer de novo, quem administra precisa ver o acesso do cluster à imagem.",
	StageLogin:    "a conferência do login dos agentes não terminou." + keepsStarting + " Se acontecer de novo, quem administra precisa ver o pod dela no cluster.",
	StageStarting: "o ambiente dela foi criado, mas não respondeu." + keepsStarting + " Se acontecer de novo, quem administra precisa ver os registros dela no cluster.",
}

// StartTimeoutError é a sandbox que não ligou no prazo. O texto é para a pessoa: diz o que
// faltava, sem o que o cluster escreveu, que vai para o registro.
type StartTimeoutError struct {
	Stage Stage
	// reason é um motivo mais certo que a etapa; nil, vale a etapa.
	reason error
}

func (e *StartTimeoutError) Error() string {
	why := stalled[e.Stage]
	if e.reason != nil {
		why = e.reason.Error()
	}
	return "a sandbox não ligou a tempo: " + why
}

func (e *StartTimeoutError) Unwrap() error { return e.reason }

// Is faz dela um prazo vencido, para quem só pergunta isso.
func (e *StartTimeoutError) Is(target error) bool { return target == context.DeadlineExceeded }

// waitOverError é a espera que acabou com o contexto. O texto não leva o do Go.
type waitOverError struct {
	what  string
	cause error
}

func (e *waitOverError) Error() string {
	if errors.Is(e.cause, context.DeadlineExceeded) {
		return "o prazo acabou esperando " + e.what
	}
	return "a espera por " + e.what + " foi interrompida"
}

func (e *waitOverError) Unwrap() error { return e.cause }
