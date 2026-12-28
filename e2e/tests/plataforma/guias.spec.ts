import { randomUUID } from "node:crypto"

import type { Api } from "../../support/api.ts"
import { platform } from "../../support/platform.ts"
import { expect, test } from "../../support/test.ts"
import { openSession, signIn } from "../../support/ui.ts"

/** Muda a regra da organização: se o agente vê o que a pessoa configurou. */
async function letAgentSee(admin: Api, platformSetup: boolean) {
  const { name, policy } = await admin.send<{ name: string; policy: { sandbox?: object } }>("GET", "/api/v1/organization")
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, sandbox: { ...policy.sandbox, platformSetup } } })
}

test("o agente lê os guias, vê o que a pessoa configurou e aponta a tela certa", async ({ app, person, admin, newPerson, browser }) => {
  test.setTimeout(150_000)
  const title = `Fluxo ${randomUUID().slice(0, 6)}`
  const other = await newPerson("Bia")
  // Gatilhos de ferramenta não pedem conta de código.
  const alert = (name: string) => ({ source: "custom", name, instructions: "SEGREDO-DA-INSTRUCAO", blueprint: "linux-claude" })
  await person.api.send("POST", "/api/v1/triggers", alert("Alertas-da-Ana"))
  await other.api.send("POST", "/api/v1/triggers", alert("Alertas-da-Bia"))
  await person.createSandbox({ title })
  const terminal = await openSession(app, title, "duvida")
  const section = (page = app) => page.getByRole("navigation", { name: "Seções das configurações" }).locator("[aria-current=page]")

  await test.step("procura e lê um guia", async () => {
    await terminal.type('achar montar-um-flux. search_guides {"query":"etiqueta na issue abre MR"}')
    await terminal.expectText("montar-um-fluxo")
    await terminal.type('achar Gatilho.de.reposit read_guide {"id":"montar-um-fluxo","section":"quero-que"}')
    await terminal.expectText("Gatilho de reposit")
    await terminal.type('usar read_guide {"id":"../../go.mod"}')
    await terminal.expectText('"isError":true')
  })

  await test.step("vê o gatilho da pessoa e a conta que falta, e nada além disso", async () => {
    await terminal.type("achar Alertas-da-[A-Z][a-z]+|SEGREDO[A-Z-]+|Conectar.uma.conta get_platform_setup {}")
    await terminal.expectText("Conectar uma conta")
    const seen = await terminal.text()
    expect(seen).toContain("Alertas-da-Ana")
    expect(seen).not.toMatch(/Alertas-da-Bia|SEGREDO-DA/)
  })

  // O que se digita também aparece na tela: o padrão nunca é igual ao que se espera.
  const link = `${platform.url}/#/configuracoes/connections`
  await test.step("o endereço que ele dá abre a seção, também depois de recarregar e de voltar", async () => {
    await terminal.type("achar http[^\"]*configuracoes/connections get_platform_setup {}")
    await terminal.expectText(link)
    await app.goto(link)
    await expect(section()).toHaveText("Contas de código")
    await app.reload()
    await expect(section()).toHaveText("Contas de código")
    await app.getByRole("button", { name: "Avisos", exact: true }).click()
    await expect(app).toHaveURL(/#\/configuracoes\/notifications$/)
    await app.goBack()
    await expect(section()).toHaveText("Contas de código")
  })

  await test.step("quem ainda não entrou cai na seção depois do login", async () => {
    const context = await browser.newContext({ ignoreHTTPSErrors: true })
    const page = await context.newPage()
    await signIn(page, person, "/#/configuracoes/automation")
    await expect(section(page)).toHaveText("Automação")
    await context.close()
  })

  await test.step("com a regra desligada, a consulta some, e os guias ficam", async () => {
    await letAgentSee(admin, false)
    try {
      await app.goto(platform.url)
      const again = await openSession(app, title, "sem-consulta")
      await again.type("usar get_platform_setup {}")
      await again.expectText("unknown tool")
      await again.type('achar montar-um-flux. search_guides {}')
      await again.expectText("montar-um-fluxo")
    } finally {
      await letAgentSee(admin, true)
    }
  })
})
