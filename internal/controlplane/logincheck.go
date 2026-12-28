package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"remote-agents/internal/adapter"
	"remote-agents/internal/agentlogin"
	"remote-agents/internal/controlplane/provider"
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
// recusada. A que não pode ficar é desligada: com keep, religar a traz de volta. A referência
// vem vazia se ela não existe mais.
func (s *Service) loginVerdict(ctx context.Context, sb Sandbox, ref string, keep bool, err error) (string, error) {
	if refused, ok := errors.AsType[*provider.LoginRefusedError](err); ok {
		if judged := s.judgeLogins(ctx, sb, refused.Logins); judged != nil {
			return ref, judged
		}
		return ref, errLoginListOld
	}
	if errors.Is(err, provider.ErrLoginUnread) {
		return ref, fmt.Errorf("%w: %w", errLoginUnread, err)
	}
	if err != nil {
		return ref, err
	}
	// O pod aprovou com a lista que recebeu. Outra sandbox pode ter ligado junto e mudado o que
	// se sabe da pessoa.
	checker := s.loginChecker()
	logins, checked, err := checker.CheckedLogins(ctx, ref)
	switch {
	case err != nil:
		err = fmt.Errorf("%w: %w", errLoginUnread, err)
	case checked:
		err = s.judgeLogins(ctx, sb, logins)
	}
	if err == nil {
		return ref, nil
	}
	if undo := checker.Withdraw(ctx, ref, keep); undo != nil {
		// Sem desligá-la, ao menos ela não alcança mais a plataforma.
		s.log.ErrorContext(ctx, "a sandbox recusada pelo login não foi desligada", "sandbox", sb.ID, "erro", undo)
		s.cutOff(ctx, sb.ID)
		return ref, err
	}
	if !keep {
		ref = ""
	}
	return ref, err
}

// createChecked cria a sandbox e, se spec pede a conferência, só a entrega aprovada.
func (s *Service) createChecked(ctx context.Context, sb Sandbox, spec provider.Spec) (string, error) {
	ref, err := s.create(ctx, spec)
	if spec.LoginCheck == nil {
		return ref, err
	}
	return s.loginVerdict(ctx, sb, ref, false, err)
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
		if err := checker.Withdraw(ctx, ref, true); err != nil && !errors.Is(err, provider.ErrNotFound) {
			s.log.WarnContext(ctx, "a sandbox interrompida não foi desligada; retomar a confere de novo", "sandbox", sb.ID, "erro", err)
		}
		return false, nil
	}
	_, err = s.loginVerdict(ctx, sb, ref, true, nil)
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
