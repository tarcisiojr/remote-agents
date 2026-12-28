# 0069 — O volume de login e os nós do cluster

- **Status:** Aceito
- **Data:** 2026-12-27

## Contexto

O login dos agentes é um volume só, montado em todas as sandboxes da pessoa. Com `ReadWriteOnce`, ele se conecta a um nó por vez. Num cluster com mais de um nó, a segunda sandbox pode cair em outro e esperar até o prazo, sem explicação. O mesmo vale para o pod que confere a conta antes de cada sandbox ligar ([ADR 0067](0067-conta-do-login-dos-agentes.md)), que costuma travar primeiro.

A saída é um volume `ReadWriteMany`, mas a classe de armazenamento valia para todos os volumes: não dava para ter disco de bloco no workspace e arquivos em rede no login.

## Decisão

- **O login tem a própria classe**, opcional. Vazia, vale a geral, e nada muda. O disco do Docker, a home e o workspace continuam na geral.
- **O volume de login não leva a marca da cópia instantânea.** Ele nunca é copiado, e a classe dele pode não aceitar snapshots.
- **Com `ReadWriteOnce`, o pod prefere o nó em que a pessoa já tem sandboxes.** É preferência, não exigência. Vale para a sandbox e para o pod que confere ou apaga o login. Com `ReadWriteMany`, não há preferência.
- **Esgotado o prazo, a plataforma lê os eventos daquele pod** e, se o volume está preso a outro nó, diz isso e o que fazer. Quem o segura é dito como provável: pode ser outra sandbox da pessoa, um nó que caiu ou um disco que demora a soltar. A permissão nova é só a de listar eventos, no namespace das sandboxes. Sem ela, o erro é o de antes.
- **O prazo para iniciar é configurável**, de 1 a 5 minutos, com o padrão de 3. O que passar do padrão vale também para a conferência do login, que parte de 2. O teto existe porque a operação inteira tem 10 minutos: em 5, a conferência e o início somam 9. (O [ADR 0070](0070-vagas-prontas.md) a levou a 11.)

## Alternativas consideradas

- **Exigir o mesmo nó:** com ele cheio, a sandbox não ligaria nem quando o volume já estivesse livre.
- **Migrar o login para a classe nova:** a plataforma teria de copiar o token, que ela nunca guarda nem move.
- **Um login por sandbox:** já recusado no ADR 0067.

## Consequências

- A preferência pesa na escolha do nó, mas não garante nada: com o nó cheio, a sandbox ainda pode cair em outro e falhar, agora com o motivo. Quem tem mais de um nó deve usar `ReadWriteMany`.
- As sandboxes criadas antes não ganham a preferência ao retomar.
- Quem usa `ReadWriteMany` passa a ter um servidor com o login de todos: [o que ele precisa garantir](../operations/login-dos-agentes.md#o-login-num-armazenamento-de-rede).
