# 0073 — Cancelar a criação e a retomada de uma sandbox

- **Status:** Aceito
- **Data:** 2026-12-28

## Contexto

Enquanto era criada ou retomada, uma sandbox não aceitava nenhuma ação. Num cluster que cria nós sob demanda, isso pode levar até `startLimit` ([ADR 0072](0072-esperar-enquanto-a-sandbox-anda.md)): quem errou o repositório esperava, com uma vaga do limite de ligadas ocupada.

Apagar no meio é arriscado porque duas operações passam a mexer na mesma sandbox. Se a exclusão corre enquanto a criação ainda pede recursos, o que nasce depois fica para trás, sem dono. E uma troca apaga a sandbox anterior quando a nova liga: se a nova é apagada nesse instante, as duas podem sumir.

## Decisão

**A ordem é sempre a mesma: gravar, cancelar, esperar e só então apagar ou parar.**

1. **Gravar o estado novo**, com a troca condicionada ao estado lido. Só um pedido ganha, e a operação antiga, que também grava assim, não consegue mais dar a sandbox como ligada. A cota já é liberada aqui.
2. **Cancelar o contexto da operação**, na mesma chamada: quando o pedido responde, ela já não começa um passo novo.
3. **Esperar que ela termine**, por até 3 minutos.
4. **Apagar ou parar no provider**, com tudo o que ela criou já criado.

Se a espera vence, nada é apagado: a sandbox vai para `failed` com o motivo, e apagar de novo volta a esperar pela mesma operação.

- **Sem estado novo.** `provisioning` e `resuming` vão para `deleting`, e `resuming` também para `suspending`. Uma criação não suspende: não há o que guardar.
- **Quem pede para cancelar nunca apaga uma sandbox ligada.** Ela pode terminar de ligar entre a tela mostrá-la e o pedido chegar, e aí já pode ter trabalho, ou ser a única que resta de uma troca. O pedido diz em que estado a pessoa a viu (`state`), e o servidor responde `409`, com o código `state_changed`, se ela já não está nele. A tela sempre o manda e, nesse caso, mostra de novo a confirmação, com o que se perde agora. Sem `state`, a mesma recusa vale se ela termina de ligar enquanto o servidor atende o pedido. Suspender é reversível: sem `state`, segue.
- **Um pedido de escrita que já saiu para o Docker ou o cluster vai até o fim**, dentro do prazo da operação e por até 1 minuto depois do cancelamento. Cortado no caminho, ele poderia ter efeito depois, sem que ninguém soubesse o que desfazer. O que ainda não saiu não sai.
- **O que nasce ao lado da sandbox tem rótulo.** O auxiliar que copia volumes leva o nome do volume de destino, e a exclusão o procura por ele. Assim uma queda do control plane no meio também não deixa sobras.
- **A troca passa o trabalho numa transação só**, que confere se a nova ainda está ligada e se a anterior ainda existe. Se a nova foi cancelada, a anterior fica como está. Depois dela, apagar a anterior não se interrompe mais.
- **Cancelar a retomada devolve a sandbox suspensa**, com os volumes intactos. Se o ambiente era refeito, a referência nova e o aviso do que se perdeu ficam guardados. Se nunca houve ambiente, ela volta a `failed`.
- **Só uma decisão de alguém cancela.** As rotinas de ociosidade, retenção e corte pulam a que está ligando. A exceção é a tarefa dividida que a pessoa cancelou, que leva as sandboxes das partes.
- **Cancelar não é uma falha:** não gera aviso nem erro no log. A tarefa autônoma que esperava a sandbox termina como cancelada, sem tentar outra, e a parte de uma tarefa dividida espera que a refaçam ou a dispensem. As permissões são as de suspender e apagar, e a auditoria diz se ela era criada ou retomada.
- **O volume de login é da pessoa** e nunca é apagado com a sandbox.

## Alternativas consideradas

- **Apagar logo e limpar as sobras depois**, com uma rotina: a rotina precisaria decidir sozinha que um volume não é de ninguém, e um erro dela apaga trabalho.
- **Marcar para apagar quando a criação terminar:** a vaga e os recursos continuariam presos pelo tempo que a pessoa quer evitar.
- **Nunca recusar, e tratar a que acabou de ligar como uma exclusão comum:** a pessoa confirmou o cancelamento de algo vazio, e não a perda do que uma ligada já tem.
- **Um estado `canceling`:** exigiria migração e um caso a mais em cada tela e integração, para dizer o mesmo que `deleting` e `suspending`.
- **Cancelar o pedido em andamento junto com a operação:** mais rápido, mas o servidor pode concluí-lo depois da limpeza.

## Consequências

- A exclusão de uma sandbox que ainda liga pode demorar alguns segundos a mais, enquanto a operação para.
- A operação e quem a cancela precisam estar no mesmo processo. É assim porque só uma réplica do control plane trabalha por vez ([ADR 0058](0058-reserva-do-control-plane.md)). Se ele reinicia no meio, termina o que foi pedido ao voltar.
- Quem escreve um provider novo precisa parar quando o contexto é cancelado, não cortar uma escrita e rotular o que cria ao lado.
