package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"remote-agents/internal/adapter"
	"remote-agents/internal/agentlogin"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

// Este arquivo cuida da conferência do login feita no pod da própria sandbox (ADR 0071). Lá, o
// agente só liga se a conta está na lista que a plataforma mandou. A autoridade continua aqui: a
// sandbox só passa a ligada depois de o que foi lido passar por judgeLogins.

// loginChecker é o provider que confere no pod; nil, quem confere é um container auxiliar.
func (s *Service) loginChecker() provider.LoginChecker {
	if c, ok := s.prov.(provider.LoginChecker); ok && c.ChecksLogins() {
		return c
	}
	return nil
}

// guardLogins prepara a conferência da sandbox que vai ligar. Onde o provider não confere no pod,
// ela é feita agora. nil sem erro é não haver mais o que conferir.
func (s *Service) guardLogins(ctx context.Context, sb Sandbox) (*provider.LoginCheck, error) {
	if s.loginChecker() == nil {
		return nil, s.checkLogins(ctx, sb)
	}
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil || !policy.Sandbox.ConfirmLogin.Value {
		return nil, err
	}
	list, err := s.store.AgentLogins(ctx, sb.OwnerID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoginUnread, err)
	}
	trusts := agentlogin.Trusts{}
	for _, a := range adapter.All() {
		if a.LoginFile() == "" {
			continue
		}
		var l AgentLogin
		if i := slices.IndexFunc(list, func(l AgentLogin) bool { return l.Agent == a.ID() }); i >= 0 {
			l = list[i]
		}
		trusts[a.ID()] = l.trust()
	}
	return &provider.LoginCheck{Image: s.cfg.SandboxImage, Known: trusts.Encode()}, nil
}

// errLoginListOld é a recusa de uma conta que a pessoa aceitou depois de a lista sair daqui.
var errLoginListOld = fmt.Errorf("%w: as contas aceitas do login dos agentes mudaram enquanto a sandbox ligava. Tente de novo", ErrConflict)

// loginVerdict dá a última palavra sobre a sandbox que acabou de ligar, com err, ou de ser
// recusada. A que não pode ficar ligada é parada, e retomar confere de novo.
func (s *Service) loginVerdict(ctx context.Context, sb Sandbox, ref string, err error) error {
	if refused, ok := errors.AsType[*provider.LoginRefusedError](err); ok {
		return cmp.Or(s.judgeLogins(ctx, sb, refused.Logins), errLoginListOld)
	}
	if errors.Is(err, provider.ErrLoginUnread) {
		return fmt.Errorf("%w: %w", errLoginUnread, err)
	}
	if err != nil {
		return err
	}
	// O pod aprovou com a lista que recebeu. Outra sandbox pode ter ligado junto e mudado o que
	// se sabe da pessoa.
	checker := s.loginChecker()
	var logins []protocol.SavedLogin
	var checked bool
	err = s.insist(ctx, func() (final bool, err error) {
		logins, checked, err = checker.CheckedLogins(ctx, ref)
		_, refused := errors.AsType[*provider.LoginRefusedError](err)
		return refused || errors.Is(err, provider.ErrLoginUnread), err
	})
	switch {
	case err != nil:
		err = fmt.Errorf("%w: %w", errLoginUnread, err)
	case checked:
		err = s.judgeLogins(ctx, sb, logins)
	}
	if err == nil {
		return nil
	}
	if undo := checker.Withdraw(ctx, ref); undo != nil {
		// Sem desligá-la, ao menos ela não alcança mais a plataforma.
		s.log.ErrorContext(ctx, "a sandbox recusada pelo login não foi desligada", "sandbox", sb.ID, "erro", undo)
		s.cutOff(ctx, sb.ID)
	}
	return err
}

// asks é quantas vezes insist pergunta.
const asks = 4

// insist repete a pergunta ao provider que falhou, por alguns segundos: uma falha passageira não
// pode desligar uma sandbox boa. final diz que perguntar de novo não muda a resposta.
func (s *Service) insist(ctx context.Context, ask func() (final bool, err error)) error {
	for i := 1; ; i++ {
		final, err := ask()
		if err == nil || final || i == asks {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(s.cfg.LivePoll):
		}
	}
}

// running pergunta se o container está de pé. Sem resposta, vale que não: ninguém o conferiu.
func (s *Service) running(ctx context.Context, ref string) (up bool) {
	err := s.insist(ctx, func() (_ bool, err error) {
		up, err = s.prov.Running(ctx, ref)
		return errors.Is(err, provider.ErrNotFound), err
	})
	return err == nil && up
}

// createChecked cria a sandbox e, se spec pede a conferência, só a entrega aprovada.
func (s *Service) createChecked(ctx context.Context, sb Sandbox, spec provider.Spec) (string, error) {
	ref, err := s.create(ctx, spec)
	if spec.LoginCheck != nil {
		err = s.loginVerdict(ctx, sb, ref, err)
	}
	if ref != "" && (refusedByLogin(err) || errors.Is(err, provider.ErrPodDenied)) {
		s.neverRan(ctx, sb.ID)
	}
	return ref, err
}

// neverRan guarda que a sandbox espera a primeira vez. A pessoa pode responder depois de o token do
// ambiente vencer, e lostAccess a tomaria por uma de agentd antigo e a refaria sem o que o primeiro
// início precisa, como a cópia do repositório. O agentd entra com a credencial, que não vence.
func (s *Service) neverRan(ctx context.Context, sandboxID string) {
	ctx, cancel := ending(ctx)
	defer cancel()
	err := s.store.UpdateAgentCredential(ctx, sandboxID, func(c AgentCredential) AgentCredential {
		c.BootExpires = time.Time{}
		return c
	})
	if err != nil {
		s.log.WarnContext(ctx, "a sandbox recusada será refeita se só for retomada depois de o token do ambiente vencer", "sandbox", sandboxID, "erro", err)
	}
}

// settleInterrupted decide sobre a sandbox que uma queda da plataforma deixou no meio de ligar. Só
// fica de pé a que já está rodando e com o login conferido: a outra é desligada, para não ligar
// depois sem ninguém conferir. Retomar confere de novo.
func (s *Service) settleInterrupted(ctx context.Context, sb Sandbox, ref string, running bool) (bool, error) {
	checker := s.loginChecker()
	if checker == nil {
		return running, nil // onde a conferência vem antes, ela já foi feita
	}
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return false, err
	}
	if !policy.Sandbox.ConfirmLogin.Value {
		return running, nil
	}
	if !running {
		if err := checker.Withdraw(ctx, ref); err != nil && !errors.Is(err, provider.ErrNotFound) {
			s.log.WarnContext(ctx, "a sandbox interrompida não foi desligada; retomar a confere de novo", "sandbox", sb.ID, "erro", err)
		}
		return false, nil
	}
	err = s.loginVerdict(ctx, sb, ref, nil)
	return err == nil, err
}

// refusedByLogin diz se a sandbox não ligou por causa da conferência do login.
func refusedByLogin(err error) bool {
	_, changed := errors.AsType[*LoginChangedError](err)
	return changed || errors.Is(err, errLoginUnread) || errors.Is(err, errLoginListOld)
}

// recreatedNote é a da sandbox cujo pod o cluster refez, por exemplo num nó novo, com um login
// que não estava na lista de quando ela ligou.
const recreatedNote = "O cluster precisou refazer o ambiente desta sandbox, e o login dos agentes já era de outra conta. O trabalho está guardado: retome-a para conferir de novo."

// refusedOutside diz se o pod que o cluster refez foi recusado pela conferência do login.
func (s *Service) refusedOutside(ctx context.Context, sb Sandbox) (bool, error) {
	checker := s.loginChecker()
	if checker == nil {
		return false, nil
	}
	_, _, err := checker.CheckedLogins(ctx, sb.ProviderRef)
	if _, refused := errors.AsType[*provider.LoginRefusedError](err); refused {
		return true, nil
	}
	if errors.Is(err, provider.ErrNotFound) || errors.Is(err, provider.ErrLoginUnread) {
		return false, nil // o cluster ainda tenta
	}
	return false, err
}
