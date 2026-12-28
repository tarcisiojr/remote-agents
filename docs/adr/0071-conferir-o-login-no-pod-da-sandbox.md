# 0071 — Conferir a conta do login no pod da própria sandbox

- **Status:** Aceito
- **Data:** 2026-12-28

## Contexto

O [ADR 0067](0067-conta-do-login-dos-agentes.md) lê o login antes de cada sandbox ligar, num pod auxiliar. No Kubernetes com microVM, esse pod leva 8 a 9 dos 15 segundos entre pedir uma sandbox e ela ligar, mesmo numa [vaga pronta](0070-vagas-prontas.md). A conferência é uma proteção e não pode ficar mais fraca para ficar mais rápida.

## Decisão

- **No Kubernetes, ao criar e ao retomar, a leitura é o `initContainer` do pod da sandbox.** O cluster só liga o contêiner do agente depois que ele termina bem. É o mesmo código do auxiliar, com a imagem da plataforma, nunca a do blueprint, sem privilégio, só com o volume de login, só para leitura, e sem o ambiente, o workspace e a home. **A rede muda:** o auxiliar não tem nenhuma, e este contêiner tem a do pod em que está, que alcança o Relay e o proxy de saída. Ele não a usa nem recebe credencial da plataforma.
- **O contêiner aplica a regra, e a plataforma continua decidindo.** As contas aceitas vão num Secret só dele. Conta fora da lista termina com erro, e o agente não liga. A regra é uma só, em `internal/agentlogin`, usada pelos dois lados.
- **A sandbox só passa a ligada depois da palavra da plataforma.** Ela lê o que o contêiner escreveu ao terminar, registra a primeira conta, audita, avisa e pergunta, como antes. Se a pergunta aparece mesmo com o pod aprovado, a sandbox é desligada. É o caso de duas que nascem juntas, com contas diferentes. Uma queda da plataforma nesse intervalo refaz a conferência. Uma falha passageira do cluster é perguntada de novo por alguns segundos antes de a sandbox ser desligada.
- **Falta de resposta é falha.** Resultado ausente, cortado ou ilegível não liga a sandbox.
- **A recusada fica parada, ao criar e ao retomar.** O StatefulSet vai a zero réplicas, com o ambiente e os discos. Apagá-lo levaria o disco do Docker e, ao criar, obrigaria a copiar de novo o workspace do blueprint por cima do que já está lá, o que falha nos arquivos só de leitura do git. Retomar a liga como ela nasceu.
- **O prazo vencido não desliga.** Num cluster com discos lentos, o pod que continua conectando os discos é o que faz o próximo Retomar dar certo. Se ele liga depois, com a sandbox em falha, a conta passou pela lista, mas não pela palavra da plataforma. Por isso ele não recebe nada dela: nem acesso renovado, variáveis, perfil, ferramentas ou servidores MCP.
- **Cada vez que liga, a lista e o pod são novos.** Uma marca no pod diz de qual conferência ele nasceu, e um anterior não vale.
- **Um pod que o cluster refaz sozinho é conferido com a lista de quando a sandbox ligou.** Se ele é recusado, ela aparece suspensa, com o motivo, e Retomar a confere com a lista de agora. Se é aprovado, ninguém julga de novo: ver os limites.
- **O provider diz se sabe fazer isso** (`provider.LoginChecker`). O Docker, a troca de sandbox, as reservas dos gatilhos e a tela de logins continuam com o auxiliar: ali não há um pod nascendo, ou a leitura precisa vir antes de parar o que está ligado.

### A política de admissão

Com Docker nas sandboxes, a `ValidatingAdmissionPolicy` do [ADR 0008](0008-docker-dentro-da-microvm.md) recusava todo `initContainer`. Agora aceita **um**: com o nome `login`, a imagem `images.sandbox` comparada por inteiro, num pod de sandbox e sem `restartPolicy`, que o deixaria rodando ao lado do agente. As travas são as do contêiner do agente, escritas uma vez para as duas listas, e a exceção do `dockerd` não vale ali. Os pods auxiliares, os das vagas e o do editor continuam sem nenhum, e contêineres efêmeros continuam proibidos.

`images.previousSandbox` aceita a imagem anterior, como `previousDockerd`. Só faz falta a uma sandbox que ficou ligada durante a atualização e cujo pod o cluster refez: retomar já põe a imagem nova.

## Limites conhecidos

- **Duas primeiras contas ao mesmo tempo.** Se a pessoa ainda não tem conta conhecida e duas sandboxes nascem juntas com contas diferentes, os dois pods aprovam. A segunda a ser julgada é desligada, mas o agente dela pode já ter ligado e aplicado as configurações daquela conta.
- **O pod refeito de uma sandbox que ligou sem login.** A lista dela está vazia, e a primeira conta que o pod achar é aceita sem aviso, até alguém retomar ou criar outra. Antes, um pod refeito não era conferido de forma nenhuma. A plataforma não julga essa leitura na ronda porque o pod guarda o que leu ao nascer: julgar de novo uma leitura antiga perguntaria por uma conta que a pessoa já apagou e suspenderia uma sandbox boa.

## Alternativas consideradas

- **Ligar o agente e conferir em paralelo:** ele já teria aplicado as configurações da outra conta.
- **Guardar o resultado da última leitura:** qualquer sandbox ligada regrava o arquivo depois dela.
- **Um pod auxiliar sempre de pé, por pessoa:** ocupa memória o tempo todo e mantém o volume montado.
- **Uma lista de contas na definição do pod:** quem lista pods no cluster a veria.
- **Deixar a política aceitar qualquer `initContainer` sem privilégio:** abriria mais que o necessário a quem controlasse o control plane.

## Consequências

- Ligar uma sandbox não espera outro pod, e o intervalo entre conferir e montar o login ficou menor.
- Quem pode ler o status dos pods no namespace das sandboxes vê os ids das contas no resultado da conferência, como já via no pod auxiliar, e agora enquanto a sandbox existir. Nunca o token.
- Durante um `helm upgrade`, o control plane e a política podem ser de versões diferentes por instantes. A sandbox pedida ali falha na hora, com o motivo, e Retomar funciona depois.
- Uma sandbox parada não guarda a conferência, para funcionar depois de um rollback. Uma ligada guarda, e por isso é preciso suspender todas antes de voltar a uma versão anterior.
