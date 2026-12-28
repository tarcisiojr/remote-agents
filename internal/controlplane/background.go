package controlplane

import (
	"context"
	"sync"
	"time"
)

// Background executa operações fora da requisição HTTP que as pediu, cada uma
// com um prazo. O valor zero está pronto para uso.
type Background struct{ wg sync.WaitGroup }

// Go executa fn por até limit.
func (b *Background) Go(limit time.Duration, fn func(ctx context.Context)) {
	b.GoFrom(context.Background(), limit, fn)
}

// GoFrom é Go para o que um pedido causou: o trabalho não acaba com ele, mas os
// registros continuam com o número dele.
func (b *Background) GoFrom(parent context.Context, limit time.Duration, fn func(ctx context.Context)) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), limit)
		defer cancel()
		fn(ctx)
	}()
}

// OperationTimeout é o prazo de uma operação de ciclo de vida inteira, como suspender ou apagar
// uma sandbox. As que ligam uma têm mais onde o provider precisa (startTimeout).
const OperationTimeout = 11 * time.Minute

// endingTimeout é o prazo para gravar como uma operação terminou.
const endingTimeout = 30 * time.Second

// Quanto se insiste em gravar como uma operação terminou, dentro de endingTimeout.
const (
	recordTimeout  = 5 * time.Second
	recordInterval = 500 * time.Millisecond
)

// finishing é o contexto do que não pode parar no meio, mesmo que a operação que o pediu seja
// cancelada ou vença. Tem o próprio prazo.
func finishing(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), OperationTimeout)
}

// ending é o contexto do fim de uma operação. O dela pode ter vencido, e é justamente aí que
// o desfecho precisa ser gravado: sem ele, a sandbox ficaria no meio do caminho, sem erro e
// sem poder ser apagada, até a plataforma reiniciar.
func ending(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), endingTimeout)
}

// Wait espera as operações em andamento (testes e desligamento).
func (b *Background) Wait() { b.wg.Wait() }
