# Vagas prontas (Kubernetes)

Criar uma sandbox num cluster pode levar minutos: ele precisa achar um nó, ou criar um, e conectar os discos. Uma **vaga pronta** faz isso antes. O cluster guarda um lugar num nó e os discos, novos, vazios e já conectados, da próxima sandbox. Quando alguém a cria, ela nasce ali. A [conta do login](login-dos-agentes.md#onde-a-conferência-acontece) é conferida no pod da própria sandbox, sem esperar outro.

As vagas vêm desligadas, porque custam. No Docker, não existem.

## Ligar

```yaml
sandboxes:
  readySlots: 2 # de 0 a 10
  readySlotMemoryMB: 4096 # a memória de cada vaga; o padrão é 2048
```

**Escolha a memória da sandbox mais usada na sua instalação.** Uma sandbox maior que a vaga não a usa: com o nó cheio, não caberia no lugar dela. Uma menor usa. Conta o que ela vai receber, já com o tamanho escolhido pela pessoa, o do blueprint e as regras do time. Mudar o valor refaz as vagas.

Depois do `helm upgrade`, a plataforma prepara uma vaga de cada vez. A primeira leva o que uma sandbox levaria hoje, ou mais. Quem administra vê quantas estão prontas em **Configurações → Uso**.

Para desligar, volte a `0`: a plataforma desfaz as vagas que ninguém usou, com os discos delas. As sandboxes não mudam.

**Desligue antes de voltar a uma versão que não tem vagas.** Ela não as conhece, e os pods e discos ficariam no cluster.

**Comece com uma ou duas.** Se várias pessoas costumam criar sandboxes no mesmo minuto, aumente. A vaga usada é reposta logo em seguida, e quem chega antes disso cria a sandbox do jeito comum.

## O que o cluster precisa ter

- **Uma StorageClass com `volumeBindingMode: WaitForFirstConsumer`.** Com `Immediate`, o disco pode nascer numa zona em que a vaga não tem lugar, e ela nunca fica pronta.
- **Espaço para mais uma sandbox por vaga.** Se o cluster cria nós sob demanda, ele pode criar um só para guardar a vaga.
- **O login dos agentes em `ReadWriteMany`, com mais de um nó** ([login dos agentes](login-dos-agentes.md)). Com `ReadWriteOnce`, a vaga ajuda menos:
  - quem já tem uma sandbox ligada só usa a vaga que estiver no mesmo nó;
  - para os outros, o volume de login ainda precisa ser conectado ao nó da vaga, e essa espera continua;
  - com nós em várias zonas, o volume de login só se conecta na zona dele. Se a vaga está em outra, a sandbox não cabe nela, e a criação leva até 50 segundos a mais, toda vez.

## Quanto custa

Cada vaga, o tempo todo:

| Recurso | Quanto |
|---|---|
| Memória | `readySlotMemoryMB`: tudo com microVM, metade sem |
| CPU | 0,25 vCPU reservada |
| Disco | Um `workspaceSize` e um `homeSize` (20 GB e 5 GB de fábrica) |

O lugar é o primeiro a ceder: se uma sandbox não acha espaço, o cluster tira a vaga e dá o lugar a ela. A plataforma tenta refazer a vaga depois, com esperas que crescem de 1 minuto a 1 hora.

**Sem vaga, a sandbox nasce do jeito comum**, e a tela diz o que falta: espaço no cluster, os discos, a imagem. A plataforma espera enquanto algo anda, até 15 minutos ([os dois prazos](../architecture/08-implantacao.md)).

**Cada vaga pode manter um nó ligado.** Se o cluster cria nós sob demanda, ele cria um para a vaga que não cabe nos outros, e esse nó só sai se ela couber noutro lugar. Os pods da vaga deixam o autoscaler tirá-los (`cluster-autoscaler.kubernetes.io/safe-to-evict`). Se ele tirar o nó logo depois de cada vaga, a plataforma espera cada vez mais para refazê-la, até 1 hora.

**Para esvaziar um nó à mão**, use `kubectl drain --force`: os pods da vaga não têm um controlador, e o `drain` os recusa sem isso. A plataforma refaz a vaga em outro nó.

As vagas não contam nos limites das pessoas nem no [painel de uso](uso.md). Elas aparecem na conta do cluster.

## Quem usa

Toda sandbox nova com os discos padrão, com até `readySlotMemoryMB` de memória e qualquer CPU: as de pessoas, as de tarefas e as [reservas](../architecture/02-componentes.md) dos gatilhos. Não usam:

- os blueprints com disco de outro tamanho, com Docker ou com um workspace salvo;
- os testes de blueprint;
- a sandbox que nasce ao trocar de blueprint, que copia o workspace da anterior;
- retomar uma sandbox suspensa.

Com uma vaga, o repositório é clonado, mesmo que haja uma cópia instantânea dele.

## Segurança

A vaga não tem código, login, segredo nem dono. Os pods dela rodam a imagem da plataforma no mesmo isolamento das sandboxes (`runtimeClass`), sem rede e sem token do cluster. Um disco que já foi de uma sandbox nunca volta a ser de uma vaga.

## Acompanhar

| O que olhar | O que diz |
|---|---|
| `remote_agents_ready_slots` e `remote_agents_ready_slots_wanted` | Quantas há e quantas deveria haver |
| `remote_agents_sandbox_create_duration_seconds`, por `slot` | Quanto levou criar numa vaga (`used`), sem uma (`none`) ou tomando uma que não serviu (`missed`) |
| `kubectl -n ra-exec get pods -l remote-agents.slot` | Os dois pods de cada vaga: `ra-slot-place-…`, o lugar, e `ra-slot-disk-…`, os discos |

Se nenhuma fica pronta, os registros do control plane dizem o motivo em "a vaga não ficou pronta a tempo", como a falta de memória no cluster. Muitas criações `missed` indicam que outros pods tomam o espaço do nó entre a vaga sair e a sandbox chegar, ou que o volume de login está em outra zona. Uma vaga cujo nó parou de responder deixa de contar como pronta até ele voltar.

Por que é assim: [ADR 0070](../adr/0070-vagas-prontas.md).
