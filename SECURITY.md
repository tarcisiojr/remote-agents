# Política de segurança

Obrigado por ajudar a manter o Remote Agents seguro.

## Versões atendidas

O projeto está em `0.x`: correções de segurança saem na próxima versão a partir da **última versão menor publicada**. Versões anteriores não recebem correção — atualize para a mais recente. O que muda em cada versão está no [CHANGELOG](CHANGELOG.md); como atualizar, em [versões](docs/operations/versoes.md).

| Versão | Atendida |
|---|---|
| Última versão menor (`0.N`) | sim |
| Anteriores | não |

## Como relatar uma falha

**Não abra uma issue pública para uma vulnerabilidade.** Uma issue é visível a todos e exporia o problema antes da correção.

Use o **aviso privado de vulnerabilidade** do GitHub, em **Security → Report a vulnerability** no repositório ([Security Advisories](https://docs.github.com/pt/code-security/security-advisories/guidance-on-reporting-and-writing-information-about-vulnerabilities/privately-reporting-a-security-vulnerability)). Ele abre um canal privado entre você e quem mantém o projeto.

No relato, ajuda ter:

- o que a falha permite e quem consegue explorá-la (de fora, uma pessoa com conta, um agente dentro da sandbox);
- os passos para reproduzir, de preferência numa plataforma descartável (`make e2e` sobe uma);
- a versão ou o commit;
- o impacto que você vê.

## O que esperar

Este é um projeto mantido por voluntários, sem equipe de plantão: não há prazo de resposta prometido. O relato é lido e respondido pelo canal privado. Uma correção confirmada entra numa versão nova, e o aviso é publicado junto, creditando quem relatou, se você quiser.

## Escopo

Entram, por exemplo: fuga da sandbox, uma pessoa alcançar dados de outra pessoa ou time, roubo de credenciais, push em branch protegido por um caminho não previsto, SSRF por um endereço informado, injeção, e segredos em log, resposta ou auditoria. O [modelo de ameaças](docs/architecture/04-seguranca.md) descreve o que a plataforma pretende impedir.

Ficam **fora** do escopo deste canal:

- as **imagens dos agentes** (Claude Code, OpenCode e outros): são software de terceiros, que o projeto não redistribui; relate ao autor de cada um;
- relatos gerados só por varredura automática, sem um cenário de exploração;
- ataques que dependem de uma configuração insegura feita por quem instala, contra o que a documentação orienta;
- negação de serviço por volume.

## O que o próprio projeto já faz

- As dependências e as imagens são varridas a cada versão e toda semana ([versões](docs/operations/versoes.md)); o Dependabot propõe atualizações.
- O código Go do control plane passa por análise estática de segurança (gosec) no CI.
- O chart e as imagens são assinados, com SBOM e proveniência ([conferir a assinatura](docs/operations/versoes.md#conferir-a-assinatura)).
- As decisões de segurança e os riscos aceitos ficam no [modelo de ameaças](docs/architecture/04-seguranca.md).
