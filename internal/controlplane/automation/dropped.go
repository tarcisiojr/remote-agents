package automation

import (
	"context"
	"errors"

	cp "remote-agents/internal/controlplane"
)

// Este arquivo cuida da tarefa cuja sandbox alguém cancelou antes de o agente começar. Não é uma
// falha: a plataforma não tenta outra sandbox nem avisa a pessoa do que ela mesma fez.

// droppedError é a sandbox que uma pessoa apagou, ou cuja retomada cancelou, enquanto a tarefa a
// esperava. A apagada também é cp.ErrNotFound.
type droppedError struct {
	reason string
	gone   bool
}

func (e *droppedError) Error() string { return e.reason }

func (e *droppedError) Is(target error) bool { return e.gone && target == cp.ErrNotFound }

func isDropped(err error) bool {
	_, ok := errors.AsType[*droppedError](err)
	return ok
}

// stoppedError é a sandbox que parou, ou não ligou, enquanto se esperava por ela.
type stoppedError struct{ sb cp.Sandbox }

func (e *stoppedError) Error() string {
	switch {
	case e.sb.State == cp.StateFailed:
		return "a sandbox falhou: " + e.sb.LastError
	case e.sb.LastError == "":
		return "a sandbox foi suspensa antes de ficar pronta"
	}
	return "a sandbox não ligou: " + e.sb.LastError
}

// goneBy é o droppedError da sandbox lida com err, se alguém a apagou.
func goneBy(sb cp.Sandbox, err error) error {
	if errors.Is(err, cp.ErrNotFound) || err == nil && sb.State == cp.StateDeleting {
		return &droppedError{reason: "a sandbox foi apagada antes de o agente começar", gone: true}
	}
	return nil
}

// errResumeDropped é a retomada que alguém cancelou.
var errResumeDropped = &droppedError{reason: "a sandbox foi suspensa antes de o agente continuar"}

// droppedBy é o droppedError da sandbox lida com err; nil, ninguém a cancelou.
// Vale para a que a tarefa acabou de pedir: noutra, a suspensa pode ter sido a plataforma.
func droppedBy(sb cp.Sandbox, err error) error {
	if err == nil && sb.ResumeCanceled() {
		return errResumeDropped
	}
	return goneBy(sb, err)
}

// waitNew é waitReady para a sandbox que a tarefa acabou de pedir: se ela parou sem ter falhado,
// alguém a cancelou.
func (a *Service) waitNew(ctx context.Context, sandboxID string) error {
	err := a.waitReady(ctx, sandboxID)
	if stopped, ok := errors.AsType[*stoppedError](err); ok && stopped.sb.ResumeCanceled() {
		return errResumeDropped
	}
	return err
}

// orDropped é err ou, se alguém apagou a sandbox, o droppedError que o explica.
func (a *Service) orDropped(ctx context.Context, sandboxID string, err error) error {
	if gone := droppedBy(a.store.GetSandbox(ctx, sandboxID)); gone != nil {
		return gone
	}
	return err
}

// endDropped termina como cancelada a tarefa cuja sandbox alguém cancelou.
func (a *Service) endDropped(ctx context.Context, task cp.Task, sandboxID string, dropped *droppedError) {
	a.log.Info("a sandbox da tarefa foi cancelada", "tarefa", task.ID, "sandbox", sandboxID, "motivo", dropped.reason)
	if a.endAsked(ctx, task) { // a pessoa já a tinha dado por concluída
		return
	}
	if err := a.store.UpdateTask(ctx, task.ID, sandboxID, "", cp.TaskCanceled, dropped.reason); err != nil {
		if !errors.Is(err, cp.ErrNotFound) {
			a.log.ErrorContext(ctx, "não foi possível encerrar a tarefa cancelada", "tarefa", task.ID, "erro", err)
		}
		return
	}
	now, err := a.store.GetTask(ctx, task.ID)
	if err != nil {
		a.log.ErrorContext(ctx, "não foi possível reler a tarefa cancelada", "tarefa", task.ID, "erro", err)
		return
	}
	if _, board := a.flowOf(ctx, now); board {
		a.settleCard(ctx, now, leaving{})
		a.tellIssue(ctx, now, func(t cp.Trigger) string {
			return "Esta tarefa foi cancelada: " + dropped.reason + ". " + askAgain(t)
		})
	}
}
