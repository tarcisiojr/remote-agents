# Login dos agentes

Você entra na conta do agente uma vez, e o login vale em todas as suas sandboxes. Por isso, uma sandbox comprometida poderia trocá-lo pelo de outra conta, e a próxima trabalharia para quem o trocou: em alguns agentes, a organização da conta distribui configurações que rodam comandos.

**Antes de ligar uma sandbox, a plataforma confere de que conta é o login.** Se mudou, nenhuma sandbox sua liga até você dizer se foi você.

## Quando a plataforma pergunta

Uma faixa no alto da tela diz qual login mudou, e um aviso chega pelo canal que você configurou em **Configurações → Avisos**, se houver um. Clique em **Conferir**, ou abra **Configurações → Login dos agentes**. A tela mostra o id da conta de antes e o da de agora, e como achar o seu no agente.

- **Fui eu: usar esta conta.** A conta passa a ser conhecida. As que você já confirmou continuam valendo: alternar entre elas não pergunta de novo.
- **Não fui eu: apagar o login.** O login é apagado, e você entra de novo na próxima sandbox. A plataforma confere a conta na hora de apagar: se o login guardado já for outro, nada sai, e a tela mostra a conta de agora. Antes, suspenda as sandboxes ligadas que não reconhece: elas já têm o login e podem gravá-lo outra vez. Se a conta trocada não é sua, encerre também as sessões da sua conta no site do agente.

Depois de responder, crie ou retome de novo a sandbox que não ligou. A resposta só pode ser dada no navegador: um token de API, que pode estar com um agente, é recusado.

| Situação | O que acontece |
|---|---|
| Primeiro login de todos | É registrado sem perguntar: não há com o que comparar |
| Login novo depois de você apagar o anterior | A plataforma pergunta, a não ser que a conta seja uma já confirmada |
| Mesma conta, ou uma já confirmada | A sandbox liga |
| Login que nunca disse de que conta é | A sandbox liga, e a tela diz que não dá para conferir |
| Outra conta, também de outra pessoa na mesma organização | A plataforma pergunta |
| A mesma organização, quando o login passa a dizer a pessoa ou deixa de dizer | A sandbox liga: é a mesma conta, com mais ou menos detalhe |
| Login que deixou de dizer de que conta é, ou que se contradiz | A plataforma pergunta. Se você aceitar, qualquer outro que não diga a conta passa, até você apagar o login |
| No lugar do login há um link, um arquivo sem permissão de leitura ou outra coisa que nenhum agente grava | A sandbox não liga, e só dá para apagar. No Kubernetes, uma pasta que o Docker da sandbox gravou como root pode não sair: a tela diz qual é e o que fazer |
| Sem login | A sandbox liga, e você entra no agente |
| Não deu para ler o login | A sandbox não liga, e diz por quê |

## Quando não há ninguém olhando

Um gatilho, um agendamento, o [revisor de código](revisor-de-codigo.md) ou a [correção do CI](correcao-do-ci.md) não esperam: a execução termina na hora e diz que o login mudou, sem dizer as contas. O dono recebe um aviso só, quando a mudança aparece. Depois de ele responder, peça de novo.

Se um agente pede uma [sandbox maior](../architecture/06-blueprints.md) e o login mudou, a troca não começa: a sandbox atual continua ligada, e o agente lê o motivo na mesma sessão. Se o aviso não chega a ele, a tarefa termina com o motivo; fora de uma tarefa, o dono é avisado. A conferência se repete com a sandbox parada, antes de a nova ligar. Se o login mudou nesse meio-tempo, nenhuma das duas liga, e a tarefa termina com o motivo.

Quem responde é o dono do gatilho, também num gatilho de time: o login é o dele, e ninguém mais do time pode responder. A conta de código de um robô não muda isso.

## O que cada agente permite

| Agente | O login passa de uma sandbox para outra | Dá para conferir a conta |
|---|---|---|
| Claude Code | Sim | Sim, pelos ids da organização e da conta |
| OpenCode | Não: você entra em cada sandbox | Não é preciso |
| Cadastrado com pasta de estado (`stateEnv`) | Sim | **Não.** A tela diz isso |

## Várias sandboxes renovando o login

O agente renova o login de tempos em tempos e regrava o arquivo. Se duas sandboxes fizerem isso ao mesmo tempo, a segunda pode usar um token que já não vale, e a pessoa precisa entrar de novo. Quem evita isso é a trava do próprio agente, e nem toda trava passa de uma sandbox para outra.

- **Medido**, em NFS 4.1, entre uma microVM e outro nó: `flock` não vale, e criar uma pasta (`mkdir`) vale.
- **Esperado, sem medição:** o mesmo com `fcntl` e com disco de bloco no mesmo nó. A trava fica dentro do kernel de cada microVM, porque o virtiofs, que leva a pasta até ela, não a repassa.

| Agente | Como ele trava a renovação | Entre sandboxes |
|---|---|---|
| Claude Code | Cria a pasta `.oauth_refresh.lock` ao lado do arquivo do login. Observado na versão 2.1.352, com um login fictício; o fabricante não documenta | A pasta fica no volume comum, então a trava deve alcançar todas. Não foi testada com duas sandboxes renovando ao mesmo tempo |
| OpenCode | Cria uma pasta de trava por credencial, no estado de cada sandbox ([código](https://github.com/anomalyco/opencode/blob/fa6ce14252e33fdc12d48fc4dfc40dd6a1eae35b/packages/util/src/flock.ts)) | Não é preciso: o login não é dividido |
| Cadastrado com pasta de estado (`stateEnv`) | Depende dele: confira antes de cadastrar | Se usa `flock` ou `fcntl`, ou não trava, duas sandboxes podem renovar em dobro |

Se um agente pede para entrar de novo com frequência em quem usa várias sandboxes, desconfie disso.

## O login num armazenamento de rede

No Kubernetes com mais de um nó, o volume do login precisa ser `ReadWriteMany` ([como configurar](../architecture/08-implantacao.md#provider-kubernetes-implementado)), o que costuma ser um servidor de arquivos. Cada pessoa continua com o próprio volume, e uma sandbox só monta o do dono. Mas **o servidor passa a guardar o login de todos**:

- **Só os nós do cluster podem alcançá-lo.** Bloqueie o resto na rede e na lista de clientes dele. As sandboxes não precisam de acesso: quem monta é o nó.
- **Cifre o caminho.** O NFS puro leva o login em claro. Use TLS com certificado dos dois lados, ou o que o armazenamento oferecer, e cifre também o disco e as cópias de segurança.
- **Não conte com o tamanho pedido.** Muitos servidores de arquivos não o impõem: uma sandbox poderia encher o espaço de todos, e ninguém mais renovaria o login. Use cota por volume, se houver, ou um alerta de espaço.
- **O dono dos arquivos precisa ser o usuário 1000**, o da sandbox. Confira se o armazenamento respeita o `fsGroup` ou cria a pasta já com ele.

Num cluster de dois nós com NFS 4.1, com microVM num e contêiner comum no outro, a leitura, a gravação e a troca do arquivo inteiro apareceram no outro lado na hora. Uma queda do servidor parou as gravações por 17 segundos, sem erro nem perda.

### Trocar a classe de quem já tem login

A mudança vale só para os volumes criados depois. A plataforma não copia o login de um volume para o outro. Até trocar o volume, quem ainda tem um `ReadWriteOnce` não ganha a preferência de nó se a configuração já é `ReadWriteMany`: passe todos logo depois de mudar. Para passar uma pessoa:

1. Ela suspende todas as sandboxes.
2. Quem administra o cluster apaga o volume dela, no namespace das sandboxes. O id da pessoa sai do de qualquer sandbox dela:

   ```bash
   kubectl -n ra-exec get statefulset -l remote-agents.sandbox=<id da sandbox> -L remote-agents.owner
   kubectl -n ra-exec get pvc -l remote-agents.owner=<id da pessoa>
   kubectl -n ra-exec delete pvc ra-home-<id da pessoa, sem hifens>
   ```

   Apague só o `ra-home-`: os `ra-ws-` e `ra-cfg-` guardam o trabalho e as conversas de cada sandbox.
3. Ela **cria uma sandbox nova**, o que cria o volume na classe nova, e entra de novo no agente. Só então retoma as outras: retomar não cria o volume, e a sandbox não iniciaria.
4. Ao retomar, a plataforma pode [perguntar da conta](#quando-a-plataforma-pergunta) se ela entrou com outra.

Apagar o login em **Configurações → Login dos agentes** não basta: tira o arquivo, e o volume continua na classe antiga.

## Onde a conferência acontece

No Docker, um container auxiliar lê o login antes de a sandbox ligar. No Kubernetes, ao criar e ao retomar, quem lê é um contêiner que roda antes do agente, no pod da própria sandbox (`login`, em `initContainers`): o agente só liga se ele aprovar ([ADR 0071](../adr/0071-conferir-o-login-no-pod-da-sandbox.md)). Para quem usa, nada muda.

Se o cluster refaz o pod de uma sandbox ligada, por exemplo ao trocar um nó, ela é conferida com as contas aceitas de quando ligou. Se o login já é de outra, **a sandbox aparece suspensa, com o motivo: retome-a**, e a plataforma confere com as contas de agora ou pergunta. A exceção é a sandbox que ligou quando você ainda não tinha login: o pod refeito aceita a conta que achar, e a plataforma só a confere quando você criar ou retomar uma sandbox.

## O que a plataforma guarda

Só os ids das contas, quando cada login foi conferido e a pergunta em aberto. **O token e a senha nunca são guardados nem registrados.** Quem lê o arquivo é um container da plataforma, com o volume só para leitura, e o que sai dele é o id. O auxiliar não tem rede; o que roda no pod da sandbox está na rede dela, mas não a usa. No Kubernetes, quem pode ler o status dos pods no namespace das sandboxes também vê esse id; as contas aceitas ficam num Secret por sandbox.

A [auditoria](auditoria.md) registra a primeira conta (`agent_login.first`), a troca (`agent_login.changed`) e a resposta (`agent_login.confirm` ou `agent_login.erase`).

## A regra

**Conta do login dos agentes** (`sandbox.confirmLogin`), em **Configurações → Segurança**, vem ligada. A organização pode desligar, e um time pode ligar para as sandboxes dele. Desligada, nada é lido. Ver [políticas de segurança](politicas-de-seguranca.md).

## O que isto não impede

- **Um token de outra conta com o id da sua.** A plataforma lê o id que o agente guardou, e não o confere com o provedor. Quem troca só o token, e mantém o id, passa sem aviso.
- **Um login de outra pessoa da mesma organização que não diz a pessoa.** Ele passa pela conta que você já usa. Quem escreve o arquivo já poderia copiar o seu id, e as configurações que a organização distribui são as mesmas.
- **Uma troca com a sandbox já ligada.** A conferência é feita ao ligar. As sandboxes ligadas usam o mesmo arquivo, e uma troca vale para elas na hora.
- **O uso do seu login.** Uma sandbox comprometida continua podendo usá-lo enquanto ele valer.
- **Uma pergunta a mais.** Se uma versão do agente deixar de guardar o id, a plataforma pergunta, mesmo sem troca.
