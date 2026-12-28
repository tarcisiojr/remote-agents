# 0074 — O agente conhece a plataforma e vê o que a pessoa configurou

- **Status:** Aceito
- **Data:** 2026-12-28

## Contexto

A pessoa pergunta ao agente se dá para montar um fluxo ("uma etiqueta na issue abre um MR") e o que precisa configurar. O agente não sabia: respondia de memória, sobre outro produto ou outra versão, e inventava telas.

São duas perguntas. O que a plataforma faz é público e está nos guias. O que falta para esta pessoa depende da configuração dela, e o agente lê issues, páginas e repositórios escritos por terceiros: um texto desses pode convencê-lo a ler a configuração e mandá-la para fora.

## Decisão

**Os guias vão dentro do binário do control plane.** `docs/docs.go` embute `docs/operations` e os guias de tokens e webhooks, sem cópia, e `search_guides` e `read_guide` os servem pelo Platform MCP. Sem os arquivos, ele não compila; ele não sobe se um guia estiver sem título ou resumo, e um teste falha com link quebrado. A busca é por palavras, em memória, com peso para títulos.

**A configuração sai por uma ferramenta à parte, `get_platform_setup`, só de leitura.**

- **Passa pelos serviços da interface**, com a pessoa dona da sandbox. E mostra menos que ela: só o que é da pessoa e dos times dela, mesmo quando ela administra tudo.
- **Tem tipos próprios, campo a campo.** Segredos, instruções, valores de variáveis, nomes, e-mails e destinos de webhook não têm onde sair. Um campo novo na API não aparece aqui sozinho.
- **Só existe numa sandbox que a pessoa abriu.** Não existe em tarefa de gatilho ou agendamento, mesmo que a pessoa a tenha continuado, em parte de tarefa dividida, no revisor, onde uma sessão autônoma já rodou, nem onde outra pessoa já conduziu. Na dúvida, não existe. A conferência se repete a cada chamada.
- **`sandbox.platformSetup` a desliga**, na organização ou no time. Vem ligada: quem está à frente da sessão é quem pergunta, e nada do que sai é segredo.

**Cada seção de Configurações tem endereço** (`#/configuracoes/<seção>`), e as respostas trazem o da tela certa. O pacote `screens` guarda o mapa, e um teste o compara com as seções da interface.

**O agente não muda nada.** Ele diz o que fazer, e quem faz é a pessoa.

## Alternativas consideradas

- **Uma skill com os guias:** serve a um client, e envelhece na imagem da sandbox. O Platform MCP é igual para todos e muda com o control plane.
- **Pesquisar os guias na internet:** muitas instalações não têm saída, e o site mostraria outra versão. A internet fica para a documentação dos outros produtos.
- **Uma cópia dos guias para embutir:** as duas se afastariam.
- **Busca por significado:** pede um modelo e um índice para poucas dezenas de guias.
- **Dar a consulta também às tarefas automáticas:** é onde o texto de terceiros chega sem ninguém olhando, e nenhuma delas precisa saber o que falta configurar.
- **Reaproveitar as respostas da API:** elas trazem nomes, instruções e o último evento, e ganham campos novos.

## Consequências

- Um guia novo em `docs/operations` precisa de uma linha em `docs/README.md`, que é o índice, ou o control plane não sobe.
- Quem renomeia uma seção da interface muda também o pacote `screens`.
- O texto fixo que todo agente recebe cresce cerca de 530 caracteres.
- Resta o risco de um texto de terceiros, lido numa sandbox que a pessoa abriu, levar o agente a contar o que viu. O que há para contar são nomes de repositórios, gatilhos e times, e quais regras valem. Quem não aceita isso desliga a regra.
- O que o agente escreve na tela sobre a configuração fica na sessão. Quem a assiste e quem abre a gravação dela veem o mesmo que a pessoa.
