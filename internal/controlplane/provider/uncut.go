package provider

import (
	"context"
	"time"
)

// writeLimit é quanto um pedido que não se corta ainda tem depois de a operação ser cancelada.
const writeLimit = time.Minute

// helperTarget é o rótulo do auxiliar com o volume que ele preenche.
const helperTarget = labelPrefix + "helper-to"

// uncut é o contexto de um pedido que cria ou muda algo. O pedido que já saiu vai até o fim mesmo
// que a operação seja cancelada: cortado, ele poderia ter efeito do outro lado sem que ninguém
// soubesse o que desfazer. O que ainda não saiu não sai. O prazo da operação continua valendo, e
// writeLimit só conta a partir do cancelamento: criar um volume num disco lento pode passar dele.
func uncut(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Err() != nil {
		return ctx, func() {}
	}
	free, cancel := context.WithCancel(context.WithoutCancel(ctx))
	if until, ok := ctx.Deadline(); ok {
		cancel()
		free, cancel = context.WithDeadline(context.WithoutCancel(ctx), until)
	}
	stop := context.AfterFunc(ctx, func() {
		select {
		case <-free.Done():
		case <-time.After(writeLimit):
			cancel()
		}
	})
	return free, func() { stop(); cancel() }
}
