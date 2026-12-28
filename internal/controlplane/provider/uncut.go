package provider

import (
	"context"
	"time"
)

// writeLimit é o prazo de um pedido que não se corta.
const writeLimit = time.Minute

// helperTarget é o rótulo do auxiliar com o volume que ele preenche.
const helperTarget = labelPrefix + "helper-to"

// uncut é o contexto de um pedido que cria ou muda algo. O pedido que já saiu vai até o fim mesmo
// que a operação seja cancelada: cortado, ele poderia ter efeito do outro lado sem que ninguém
// soubesse o que desfazer. O que ainda não saiu não sai.
func uncut(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Err() != nil {
		return ctx, func() {}
	}
	return context.WithTimeout(context.WithoutCancel(ctx), writeLimit)
}
