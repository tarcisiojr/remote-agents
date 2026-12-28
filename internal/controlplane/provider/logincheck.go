package provider

import (
	"context"
	"errors"

	"remote-agents/internal/protocol"
)

// LoginCheck pede que a conta do login seja conferida no próprio pod da sandbox, antes de o
// contêiner do agente ligar (ADR 0071).
type LoginCheck struct {
	// Image é a da plataforma, nunca a de um blueprint.
	Image string
	// Known são as contas aceitas (agentlogin.Trusts.Encode). Só pode ficar num Secret.
	Known string
	// stamp marca o pod que nasceu desta conferência: o que um anterior disse não vale.
	stamp string
}

// ErrLoginUnread é a conferência que não terminou com uma resposta legível. A sandbox não ligou.
var ErrLoginUnread = errors.New("a conferência do login no pod da sandbox não deu uma resposta")

// ErrPodDenied é a política do cluster que não deixou o pod nascer.
var ErrPodDenied = errors.New("o cluster recusou o pod da sandbox. Se a plataforma está sendo atualizada, tente de novo em alguns minutos; " +
	"se continuar, quem administra precisa ver a política que o recusou")

// LoginRefusedError é o login que não é de uma conta aceita. O agente não ligou, e os volumes
// ficaram. O texto não diz as contas: quem o lê pode não ser a pessoa.
type LoginRefusedError struct{ Logins []protocol.SavedLogin }

func (*LoginRefusedError) Error() string {
	return "a conferência no pod da sandbox recusou o login guardado"
}

// LoginChecker é implementado pelos providers que conferem o login no pod da sandbox. Create e
// Recreate o fazem com Spec.LoginCheck. Uma recusa, ou ErrLoginUnread, já vem com a sandbox parada
// e a referência dela: StartChecked a liga.
type LoginChecker interface {
	// ChecksLogins diz se o provider confere. Sem isso, os outros métodos não valem.
	ChecksLogins() bool
	// StartChecked é Start com a conferência. A sandbox sem volume de login não é conferida.
	StartChecked(ctx context.Context, ref string, size Size, check LoginCheck) error
	// CheckedLogins é o que a conferência do pod de agora leu, com LoginRefusedError se ela
	// recusou. checked é falso se ele nasceu sem uma.
	CheckedLogins(ctx context.Context, ref string) (logins []protocol.SavedLogin, checked bool, err error)
	// Withdraw para a sandbox na hora, sem esperar o agente. Ela pode ser religada.
	Withdraw(ctx context.Context, ref string) error
}

var _ LoginChecker = (*Kubernetes)(nil)
