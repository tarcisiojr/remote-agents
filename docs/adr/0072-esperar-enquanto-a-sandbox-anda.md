# 0072 — Esperar uma sandbox iniciar enquanto o cluster anda

- **Status:** Aceito
- **Data:** 2026-12-28

## Contexto

Num cluster que cria nós sob demanda, uma sandbox pode levar mais que o prazo de início e ligar logo depois. A plataforma já a tinha dado como falha, com um texto que não dizia o motivo, e a pessoa precisava descobrir que Retomar bastava. Um prazo só, maior, esconderia por mais tempo o que nunca vai ligar.

## Decisão

- **Dois prazos.** `startTimeout` conta só o tempo sem nada andar. `startLimit`, novo, limita a espera inteira.
- **Andar é um fato que o cluster mostra, e cada fato conta uma vez:** o pod criado, o nó escolhido, um nó novo pedido, os discos conectados, uma imagem baixada, a conferência do login terminada, o contêiner ligado. Um contêiner que cai e volta repete os mesmos fatos e não ganha tempo.
- **Com o nó escolhido, conectar os discos só tem o teto.** Já se viu levar mais de 6 minutos sem outro sinal além de falhas repetidas, iguais às de um problema de verdade. Um disco que não vai existir segura a escolha do nó, e por isso continua no prazo sem nada andar.
- **Um volume em uso em outro nó espera 8 minutos**, contados de quando o cluster o diz. Se o outro pod está saindo, ele se solta em instantes; se o nó caiu, o Kubernetes o solta à força depois de 6 minutos, e ainda falta conectá-lo. Passado isso, só uma pessoa resolve. Solto, volta a valer o teto.
- **O que não se resolve sozinho falha na hora**, como antes: imagem inexistente, contêiner que cai ao ligar, política de admissão que nega.
- **A falha continua final.** Uma sandbox em falha não volta sozinha: a [conferência do login](0071-conferir-o-login-no-pod-da-sandbox.md) exige a palavra da plataforma antes de a sandbox ser dada como ligada, e o que a pessoa vê não muda sem um pedido dela. Retomar tenta de novo e aproveita o que o cluster já preparou, mas não promete seguir do mesmo ponto: com a conferência do login, o pod é outro e pode cair em outro nó.
- **A etapa é uma lista fechada** (`node`, `disks`, `image`, `login`, `starting`), igual para todos os providers. Quem não administra não vê nome de nó, volume, imagem ou registry: o texto do cluster fica no log.
- **A etapa fica em memória, na réplica que faz a operação.** Uma queda interrompe a operação, e a etapa deixa de valer com ela.
- **Falhas passageiras da API** (5xx, 429, sem resposta) não encerram o início enquanto o prazo dele não acaba. As outras esperas, como a de apagar, aguentam um minuto seguido delas. Uma recusa (403, 404 do StatefulSet, 422) falha na hora, com um texto fixo para a pessoa.
- **Quem espera por uma sandbox acompanha o teto.** O prazo de criar, retomar e trocar, o de uma tarefa, o de uma parte de tarefa dividida e o do teste de um blueprint crescem com `startLimit`. Suspender e apagar ficam como estavam.

## Alternativas consideradas

- **Voltar a falha para ligada se o pod ligar depois:** uma segunda porta para o estado `running`, a ser mantida igual à primeira, conferência do login inclusive.
- **Só aumentar o prazo:** quem tem um problema de verdade esperaria 15 minutos para saber.
- **Guardar a etapa no banco:** uma escrita a cada passo, para uma informação que morre com a operação.
- **Contar qualquer evento do pod como andar:** um contêiner em ciclo de erro gera eventos para sempre.

## Consequências

- Uma criação pode ficar em andamento por mais tempo, e a vaga dela no limite de ligadas também.
- Um disco que nunca se conecta, com o nó escolhido, só vira falha no teto.
- Um download longo não mostra passos no meio: a imagem precisa chegar dentro de `startTimeout`.
- Uma sandbox só pode ser apagada depois que a criação termina ou falha, o que agora pode levar até `startLimit`. Cancelar no meio ficou para a [ADR 0073](0073-cancelar-o-que-ainda-liga.md).
