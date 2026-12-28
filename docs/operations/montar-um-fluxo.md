# Montar um fluxo

O que dá para automatizar com a plataforma, o que configurar em cada lado e o que não dá. Comece pela tabela e siga o guia da linha.

Você também pode perguntar ao agente, numa sandbox que você abriu: "quero que uma etiqueta na issue abra um MR, o que falta?". Ele lê estes guias, vê o que você já configurou e responde com os passos que faltam e quem pode fazer cada um. [O que ele vê](#o-que-o-agente-vê).

## Quero que…

| Quero que… | Recurso | Na plataforma | No GitLab ou no GitHub | Guia |
|---|---|---|---|---|
| uma issue com etiqueta (label) vire um MR ou PR | Gatilho de repositório | Conta de código e um gatilho com a label, em **Automação** | O webhook do repositório, com issues, comentários e MRs ou PRs | [Uma etiqueta abre um MR](#uma-etiqueta-na-issue-abre-um-mr) |
| mover um cartão no quadro acione o agente, e ele mova o cartão | Gatilho com quadro | O mesmo gatilho, com **Acompanhar pelo quadro** | O mesmo webhook, e um quadro de issues do projeto ou um GitHub Project com o campo **Status** | [Trabalhar pelo quadro](trabalhar-pelo-quadro.md) |
| um agente revise cada MR ou PR | Revisor de código | Num gatilho do repositório, **Revisar MRs e PRs** | O webhook, com MRs ou PRs e comentários | [Revisor de código](revisor-de-codigo.md) |
| o agente corrija o CI que falhou no MR ou PR dele | Correção do CI | Num gatilho do repositório, **Corrigir o CI** | O webhook, também com o evento de pipelines (*Workflow runs*, no GitHub). O token precisa ler o CI | [Correção do CI](correcao-do-ci.md) |
| uma tarefa rode toda noite, todo dia de manhã ou toda semana | Tarefa agendada | Conta de código e **Nova tarefa agendada**, em **Automação** | Nada | [Uma tarefa toda noite](#uma-tarefa-toda-noite) |
| um alerta do Grafana, do Datadog ou de outra ferramenta chame o agente | Gatilho de ferramenta | **Novo gatilho**, escolhendo quem envia os eventos | Nada. Na ferramenta, a URL e o token que a tela mostra | [Um alerta chama o agente](#um-alerta-chama-o-agente) |
| o agente me avise no chat | Aviso no Google Chat | O webhook de um espaço seu, em **Avisos**. Não depende da administração | Nada. No Google Chat, crie o webhook no espaço | [Avisos e respostas no chat](#avisos-e-respostas-no-chat) |
| eu responda ao agente pelo chat | Conversa pelo chat | O canal e a regra **Deixar conversar pelo chat**, que a administração liga; a sua conta, em **Avisos** | Nada. No Slack ou no Google Chat, o app da organização | [Conversar pelo chat](conversa-pelo-chat.md) |
| um sistema meu saiba quando algo acontece | Webhook de saída | A administração liga os webhooks; depois, **Webhooks** | Nada. O seu sistema recebe um `POST` assinado | [Webhooks](../development/webhooks.md) |
| uma tarefa grande seja feita em partes, ao mesmo tempo | Tarefa dividida | Criar a divisão, ou aceitar a que o agente propõe | Nada | [Tarefas divididas](tarefas-divididas.md) |
| um pedido repetido saia sempre igual | Playbook | O playbook, em **Perfis e skills**, usado numa sandbox, num gatilho ou numa tarefa agendada | Nada | [Playbooks](playbooks.md) |

## Antes de qualquer fluxo de repositório

1. **Uma conta de código** que alcance o repositório, em **Configurações → Contas de código**, ou a [conta do time](contas-de-time.md). Quem não quer colar um token pode [autorizar a aplicação](conectar-por-oauth.md), se a administração a cadastrou.
2. **O repositório liberado.** A organização, o time e a própria conta podem [limitar os repositórios](repositorios.md).
3. **O agente com o login feito.** Abra uma sandbox com ele e entre na sua conta. Numa tarefa automática ninguém está olhando para fazer isso.
4. **O webhook do repositório** com a URL e o segredo do gatilho. Quem o cadastra precisa administrar o repositório: maintainer ou owner no GitLab, administrador no GitHub. O servidor de código precisa alcançar a plataforma no endereço da URL.

O agente age com a conta do dono do gatilho ou com a do time. Só acionam o gatilho o dono e as contas que ele puser em **Quem aciona**. A exceção é o quadro: se a organização e o gatilho permitirem, [quem move os cartões também comanda o agente](trabalhar-pelo-quadro.md#quem-comanda).

## Uma etiqueta na issue abre um MR

1. Em **Configurações → Automação**, escolha **Novo gatilho** e informe o repositório e a label. Sem outra escolha, ela é `agent`.
2. Nas instruções, diga o que o agente faz com a issue. Peça o MR ou PR, se é o que você espera: ele tem a ferramenta para abrir um, sempre como rascunho.
3. Copie a URL e o segredo e cadastre o webhook no repositório:
   - GitLab: eventos de issues, comentários e merge requests;
   - GitHub: *Issues*, *Issue comments*, *Pull requests* e *Pull request review comments*.
4. Ponha a label numa issue. Um comentário nela, ou no MR ou PR, continua o trabalho.

O último evento aparece no gatilho, com o motivo quando ele é ignorado. Se a tarefa não começa, veja [tarefas em espera](tarefas-em-espera.md).

## Uma tarefa toda noite

1. Em **Configurações → Automação**, escolha **Nova tarefa agendada**.
2. Informe o nome, o repositório, o horário com o fuso (diário, de hora em hora, só nos dias úteis) e o que o agente deve fazer. Se quer um MR ou PR no fim, peça nas instruções.

O menor intervalo é de 15 minutos. Se a execução anterior ainda está trabalhando quando chega a hora, a nova não começa. Cada execução usa uma vaga do limite de sandboxes de quem criou a tarefa.

## Um alerta chama o agente

1. Em **Configurações → Automação**, escolha **Novo gatilho** e quem envia os eventos: Grafana, Datadog ou **Outra ferramenta**.
2. Diga nas instruções o que o agente faz com cada evento. Em **Outra ferramenta**, elas são obrigatórias.
3. Cole na ferramenta a URL e o token que a tela mostra.

Qualquer sistema que faça um `POST` com esse token serve. O mesmo evento não abre outra tarefa por 24 horas, e há um limite de eventos por hora, em **Tempos e limites**.

## Avisos e respostas no chat

São duas coisas, e a primeira não precisa da segunda:

- **Só receber o aviso.** Em **Configurações → Avisos**, cole o webhook de um espaço do Google Chat, que pode ser só seu. O aviso traz o link da sessão, e a resposta é nela.
- **Responder pelo chat**, no Slack ou no Google Chat. Precisa de tudo isto:
  1. o canal ligado por quem administra, em **Configurações → Chat**;
  2. a regra **Deixar conversar pelo chat** ligada por quem administra, em **Configurações → Times**. Ela vem desligada, e o time pode recusá-la. Sem ela, só o aviso chega;
  3. a sua conta ligada, em **Configurações → Avisos**;
  4. um agente que informe quando está pronto para receber texto. [Hoje, só o Claude Code informa](conversa-pelo-chat.md#quando-a-mensagem-não-chega).

## Quem faz o quê

| Passo | Quem |
|---|---|
| Conta de código, gatilho, tarefa agendada, revisor, correção do CI, aviso no Google Chat e a sua conta no chat, no que é seu | Você, se o seu papel usa agentes |
| Conta de código do time | Maintainer do time, se a organização permite |
| Liberar um destino de rede, o canal do chat e a regra para conversar por ele, os webhooks de saída, a aplicação do servidor de código, os limites e as regras de segurança | Quem administra a plataforma |
| O webhook do repositório | Quem administra o repositório no GitLab ou no GitHub |

## O que não dá

- **Aprovar ou mesclar um MR ou PR.** Nem o revisor nem a correção do CI fazem isso.
- **Começar pela etiqueta de um MR ou PR.** A label vale na issue. Num MR ou PR, comente para continuar a tarefa ou pedir uma revisão.
- **Reagir a um push**, fora do revisor ligado com **Também a cada push**. Para o resto, uma pipeline sua pode chamar um gatilho de **Outra ferramenta**.
- **Corrigir o CI de um MR ou PR que não foi aberto pela tarefa.**
- **Trabalhar em mais de um repositório** na mesma sandbox com a sua conta: o git dela só publica no repositório dela.
- **Abrir uma sessão ou aprovar um pedido pelo chat.** Pelo chat, só se responde a uma sessão que já existe.
- **Conversar pelo Microsoft Teams.** O chat é o Slack ou o Google Chat.
- **O agente mudar a configuração por você.** Ele diz o que falta e onde; quem muda é a pessoa.

## O que o agente vê

Todo agente lê os guias, na versão que está instalada, mesmo sem acesso à internet.

Numa sandbox que **você** abriu, ele também vê um resumo do que você vê na interface: as suas contas de código e se precisam de atenção, os seus times, os gatilhos e as tarefas agendadas, os agentes homologados, os recursos ligados e as regras que limitam o fluxo. Ele **não** recebe segredos, tokens, valores de variáveis, as instruções dos gatilhos, os destinos dos webhooks nem o nome ou o e-mail de outras pessoas.

Uma tarefa automática, uma parte de tarefa dividida e o revisor não têm essa consulta: ninguém está olhando, e o texto de uma issue poderia convencer o agente a contar o que viu. Pelo mesmo motivo, ela some numa sandbox em que outra pessoa já teve o controle.

A organização desliga a consulta, e o time também, em **Configurações → Segurança → O agente vê a configuração** ([regra `sandbox.platformSetup`](politicas-de-seguranca.md#as-regras)). Os guias continuam.
