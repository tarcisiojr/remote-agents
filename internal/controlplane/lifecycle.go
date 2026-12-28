package controlplane

import "fmt"

// SandboxState é o estado do ciclo de vida de uma sandbox.
type SandboxState string

const (
	StateProvisioning SandboxState = "provisioning"
	StateRunning      SandboxState = "running"
	StateSuspending   SandboxState = "suspending"
	StateSuspended    SandboxState = "suspended"
	StateResuming     SandboxState = "resuming"
	StateDeleting     SandboxState = "deleting"
	StateFailed       SandboxState = "failed"
)

// Event é o que faz uma sandbox mudar de estado.
type Event string

const (
	EventSucceeded Event = "succeeded" // a operação em andamento terminou bem
	EventFailed    Event = "failed"    // a operação em andamento falhou
	EventRefused   Event = "refused"   // nada foi mexido: dá para tentar de novo
	EventSuspend   Event = "suspend"
	EventResume    Event = "resume"
	EventDelete    Event = "delete"
	EventLost      Event = "lost" // o container foi removido por fora
)

// transitions define a máquina de estados:
//
//	provisioning ─ok→ running ─suspend→ suspending ─ok→ suspended ─resume→ resuming ─ok→ running
//	running | suspended | failed ─delete→ deleting
//	provisioning | resuming ─delete→ deleting (cancela o que a ligava)
//	resuming ─suspend→ suspending (cancela a retomada)
//	provisioning | suspending | resuming ─falha→ failed
//	resuming ─refused→ suspended
//	running ─lost→ failed
var transitions = map[SandboxState]map[Event]SandboxState{
	StateProvisioning: {EventSucceeded: StateRunning, EventFailed: StateFailed, EventDelete: StateDeleting},
	StateRunning:      {EventSuspend: StateSuspending, EventDelete: StateDeleting, EventLost: StateFailed},
	StateSuspending:   {EventSucceeded: StateSuspended, EventFailed: StateFailed},
	StateSuspended:    {EventResume: StateResuming, EventDelete: StateDeleting},
	StateResuming:     {EventSucceeded: StateRunning, EventFailed: StateFailed, EventRefused: StateSuspended, EventSuspend: StateSuspending, EventDelete: StateDeleting},
	StateFailed:       {EventDelete: StateDeleting, EventResume: StateResuming},
	StateDeleting:     {EventFailed: StateFailed},
}

// Transition devolve o próximo estado, ou ErrInvalidTransition.
func Transition(from SandboxState, ev Event) (SandboxState, error) {
	if next, ok := transitions[from][ev]; ok {
		return next, nil
	}
	return "", fmt.Errorf("%w: %s não aceita %s", ErrInvalidTransition, from, ev)
}

// On informa se a sandbox ocupa memória e processador, ou está para ocupar: são
// as que contam em RunningPerUser. A que está suspendendo já cedeu a vaga.
func (s SandboxState) On() bool {
	switch s {
	case StateProvisioning, StateRunning, StateResuming:
		return true
	}
	return false
}

// Starting informa se uma operação está ligando a sandbox. Sair daqui a pedido de alguém é
// cancelar essa operação (ver starting.go).
func (s SandboxState) Starting() bool { return s == StateProvisioning || s == StateResuming }

// Replaces informa se a sandbox nova de uma troca já guarda o trabalho e a anterior pode sair.
func (s SandboxState) Replaces() bool {
	return s == StateRunning || s == StateSuspending || s == StateSuspended
}

// Busy informa se a sandbox está no meio de uma operação.
func (s SandboxState) Busy() bool {
	switch s {
	case StateProvisioning, StateSuspending, StateResuming, StateDeleting:
		return true
	}
	return false
}

// StaleStateError é a recusa de uma mudança que partia de um estado que já passou.
func StaleStateError(from SandboxState) error {
	return fmt.Errorf("%w: a sandbox não está mais em %s; outra operação chegou antes", ErrConflict, from)
}

// StateChangedError é a recusa de um pedido feito para uma sandbox noutro estado: quem o fez decide de
// novo, com o que ela é agora. É um ErrInvalidTransition.
type StateChangedError struct{ Seen, Now SandboxState }

func (e *StateChangedError) Error() string {
	return fmt.Sprintf("a sandbox %s, e agora %s. Nada foi feito: confira e peça de novo", stateWas[e.Seen], stateIs[e.Now])
}

func (e *StateChangedError) Unwrap() error { return ErrInvalidTransition }

// Como se conta a uma pessoa o estado que ela viu e o de agora.
var (
	stateWas = map[SandboxState]string{
		StateProvisioning: "estava sendo criada", StateRunning: "estava ligada", StateSuspending: "estava sendo suspensa", StateSuspended: "estava suspensa",
		StateResuming: "estava sendo retomada", StateDeleting: "estava sendo apagada", StateFailed: "estava com falha",
	}
	stateIs = map[SandboxState]string{
		StateProvisioning: "está sendo criada", StateRunning: "está ligada", StateSuspending: "está sendo suspensa", StateSuspended: "está suspensa",
		StateResuming: "está sendo retomada", StateDeleting: "está sendo apagada", StateFailed: "está com falha",
	}
)

// Known informa se o estado existe.
func (s SandboxState) Known() bool { return stateIs[s] != "" }

// SandboxLimitError é a recusa de criar além do limite da pessoa. É um
// ErrConflict.
type SandboxLimitError struct{ Limit int }

func (e *SandboxLimitError) Error() string {
	return fmt.Sprintf("%s: limite de %d sandboxes por usuário; remova uma antes", ErrConflict, e.Limit)
}

func (e *SandboxLimitError) Unwrap() error { return ErrConflict }
