# 0070 — Vagas prontas: lugar no nó e discos já conectados

- **Status:** Aceito
- **Data:** 2026-12-27

## Contexto

No Kubernetes, uma sandbox nova espera o cluster achar um nó, ou criar um, e conectar dois discos a ele. Em muitas nuvens isso leva minutos. O resto, iniciar o pod num nó que já tem tudo, leva segundos.

As reservas dos gatilhos ([02](../architecture/02-componentes.md)) já guardam sandboxes inteiras, mas são de uma pessoa, de um repositório e de um blueprint. Não servem a quem clica em **Nova sandbox**.

## Decisão

- **Uma vaga pronta é o que uma sandbox futura mais espera, e nada além:** o id que ela terá, os dois discos dela, novos e vazios, e um lugar num nó. Não há código, login, segredo nem dono. No código, `slot`.
- **São dois pods, porque o lugar e os discos saem em momentos diferentes.** O *lugar* reserva a CPU de uma sandbox e a memória que a instalação escolher. O *disco* é mínimo, fica no mesmo nó e mantém os discos conectados e as imagens dos agentes baixadas. Nenhum leva o rótulo de sandbox, por onde a rede e o proxy de saída reconhecem uma: não alcançam nada.
- **O lugar cede.** Ele tem prioridade -10 e não tira ninguém do nó: qualquer sandbox que precise do espaço o toma. Abaixo de -10, o autoscaler do cluster não criaria um nó para ele.
- **Tomar é uma transação** (`FOR UPDATE SKIP LOCKED`), e o id da vaga vira o da sandbox. O lugar é apagado, a sandbox é criada preferindo aquele nó, e o disco só é solto quando ela já está nele. Em nenhum instante os discos ficam sem uso, então o cluster não os desconecta.
- **Espera-se o lugar sair, por até 5 segundos.** Enquanto ele termina, o cluster ainda conta o espaço dele como ocupado e mandaria a sandbox para outro nó livre.
- **Só toma a vaga a sandbox que cabe na memória dela.** Uma maior, com o nó cheio, não caberia no lugar que a vaga deixa e perderia quase um minuto. O tamanho é um só, para todas, e o padrão é o da sandbox padrão.
- **Se ela não cair no nó da vaga em 25 segundos, ou se outro passo da vaga falhar, tudo é desfeito** e a criação recomeça pelo caminho comum, com discos novos. Os da vaga levariam minutos para se soltar.
- **Um disco usado nunca volta a ser de uma vaga.** Uma vaga tomada só volta a ficar pronta se a criação foi recusada antes de o cluster ser chamado. A que não serve mais é refeita com outro id.
- **A vaga tomada fica no banco até a sandbox existir no cluster.** Depois de uma queda, os pods são soltos, mas a linha diz que os discos nunca foram usados. Se o blueprint passou a pedir outros, só quem cria a sandbox os troca. A rotina não os apaga: a pessoa pode retomar no mesmo instante, e o disco sumiria debaixo dela.
- **Uma vaga cujo nó parou de responder não é oferecida** até ele voltar. Depois de 15 minutos, é refeita.
- **Uma rotina repõe as vagas, uma de cada vez**, e logo depois de uma ser tomada. Ela desfaz as que perderam o lugar, as que não ficaram prontas em 15 minutos e as de uma configuração antiga, e termina o que uma queda interrompeu. Depois de uma falha ou de uma perda, espera de 1 minuto a 1 hora, dobrando, porque cada tentativa cria discos. A conta só zera quando uma vaga é usada ou dura 1 hora: um autoscaler tira o nó ocioso depois de uns 10 minutos, e uma espera que zerasse antes disso criaria um nó atrás do outro.
- **Os pods da vaga deixam o autoscaler tirar o nó deles** (`safe-to-evict`). Eles não têm controlador, e sem isso o prenderiam.
- **A linha no banco vem antes dos recursos no cluster e sai depois deles.** O que uma queda deixa é sempre conhecido. Recursos sem linha, como os de depois de restaurar um backup, são desfeitos; os discos, só se o lugar ainda existe, porque ele é a primeira coisa a sair quando uma sandbox toma a vaga.
- **Qualquer falha leva ao caminho comum**, sem erro para a pessoa.
- **Usa uma vaga toda criação com os discos padrão que caiba nela:** de pessoas, tarefas e reservas. Ficam de fora os blueprints com disco próprio, Docker ou workspace salvo, que nascem com outros discos, e os testes de blueprint, que ninguém espera na tela.
- **Com uma vaga, o repositório é clonado de novo, mesmo que haja uma cópia instantânea dele.** Conectar o disco da cópia costuma levar mais que clonar. A cópia continua sendo usada quando não há vaga.
- **Com o login em `ReadWriteOnce`, só serve a vaga do nó em que a pessoa já tem uma sandbox ligada.** Em outra, o login não montaria. Para quem não tem nenhuma ligada, o volume ainda precisa ser conectado ao nó da vaga, e o ganho é menor.
- **Desligado de fábrica**, porque custa. O chart só cria a PriorityClass com o recurso ligado, e o control plane não ganha nenhuma permissão nova.

## Alternativas consideradas

- **Guardar sandboxes inteiras ligadas:** elas nascem com variáveis, conta de código e dono. Trocar isso depois exigiria um caminho novo, dentro da sandbox, para receber segredos.
- **Um pod só, com o lugar e os discos:** para a sandbox caber, ele teria de sair antes de ela chegar, e os discos começariam a se desconectar.
- **Só o lugar, sem os discos:** resolve a criação de um nó, mas não a conexão dos discos, que se repete em toda criação.
- **Exigir o nó da vaga:** com ele cheio, a sandbox não ligaria. E a exigência ficaria na definição dela para sempre.
- **Marcar o dono nos discos ao tomar a vaga:** pediria a permissão de alterar qualquer volume. Os discos levam o id da sandbox, e o dono está no StatefulSet.

## Consequências

- Cada vaga custa, o tempo todo, a memória escolhida e dois discos, e pode manter um nó ligado.
- A StorageClass precisa de `volumeBindingMode: WaitForFirstConsumer`. Com `Immediate`, o disco pode nascer numa zona em que o lugar não está.
- Se as sandboxes chegam mais rápido que a reposição, as seguintes seguem o caminho comum.
- Uma criação que perde a vaga pode levar até 50 segundos a mais que a comum. Por isso o prazo da operação inteira passou de 10 para 11 minutos.
- Os discos de uma sandbox que nasceu numa vaga não têm o rótulo `remote-agents.owner`.
- Retomar uma sandbox suspensa não usa vagas.
