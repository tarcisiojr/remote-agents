import { expect, test } from "../../support/test.ts"
import { expectConnected, openSection, openSession, signIn } from "../../support/ui.ts"

const PRODUCTION = { agent: "Acme", prompt: "acme>" }
const STAGING = { agent: "Acme homologação", prompt: "acme>" }

/** O mesmo comando nas duas instalações: só a versão que ele mostra muda. */
function install(version: string): string {
  const script = `#!/bin/bash
echo "acme \${1:-sem perfil} ${version}, login em \$ACME_HOME"
while IFS= read -r -p 'acme> ' line; do echo "acme: \$line"; done
`
  return `RUN echo ${Buffer.from(script).toString("base64")} | base64 -d > $AGENT_HOME/bin/acme && chmod 755 $AGENT_HOME/bin/acme`
}

test.afterEach(async ({ admin }) => {
  await admin.send("PUT", "/api/v1/agents", { enabled: ["eco"], default: "eco" })
  const { items } = await admin.send<{ items: { id: string; custom: boolean; loginOf?: string }[] }>("GET", "/api/v1/agents")
  for (const { id, custom, loginOf } of items) {
    if (custom && !loginOf && id !== "eco") await admin.send("DELETE", `/api/v1/agents/custom/${id}`)
  }
})

// O e2e não tem imagem de agente nenhum da plataforma, como uma instalação sem images.agents.
test("a Nova sessão não deixa escolher o agente que a sandbox não tem", async ({ page, admin, newPerson }) => {
  test.setTimeout(180_000)
  await admin.send("PUT", "/api/v1/agents", { enabled: ["eco", "opencode"], default: "opencode" })
  const boss = await newPerson("Lia", "admin")
  const { id } = await boss.createSandbox({ title: "Sem OpenCode" })
  await signIn(page, boss)
  await expectConnected(page, "Sem OpenCode")
  const reason = "Este agente não está disponível nesta instalação. Fale com quem administra a plataforma."

  await test.step("o que falta aparece desabilitado, com o motivo, e o presente já vem escolhido", async () => {
    await page.getByRole("button", { name: "Nova sessão em Sem OpenCode" }).click()
    const field = page.getByRole("combobox", { name: "Agente" })
    await expect(field).toHaveText(/^Eco/)
    await expect(field).toHaveAccessibleDescription(`OpenCode: ${reason}`)
    await field.click()
    await expect(page.getByRole("option", { name: "OpenCode (indisponível)" })).toBeDisabled()
    await expect(page.getByRole("option", { name: "Eco", exact: true })).toBeEnabled()
    await page.keyboard.press("Escape")
    await page.keyboard.press("Escape")
    await expect(page.getByRole("dialog", { name: "Nova sessão" })).toBeHidden()
  })

  await test.step("o presente abre", async () => {
    await openSession(page, "Sem OpenCode", "com-eco")
  })

  await test.step("pela API, a recusa diz o mesmo", async () => {
    await expect(boss.api.send("POST", `/api/v1/sandboxes/${id}/sessions`, { agent: "opencode" })).rejects.toThrow(reason)
  })

  await test.step("sem nenhum agente, a tela diz a quem recorrer", async () => {
    await admin.send("PUT", "/api/v1/agents", { enabled: ["opencode"], default: "opencode" })
    await page.reload()
    await expectConnected(page, "Sem OpenCode")
    await page.getByRole("button", { name: "Nova sessão em Sem OpenCode" }).click()
    const panel = page.getByRole("dialog", { name: "Nova sessão" })
    await expect(panel.getByRole("group", { name: /^Nenhum agente em/ })).toContainText(reason)
    await expect(panel.getByRole("button", { name: "Criar sessão" })).toBeHidden()
    await page.keyboard.press("Escape")
  })

  await test.step("e quem administra vê que falta a imagem", async () => {
    await openSection(page, "Agentes homologados")
    const row = page.getByRole("listitem").filter({ has: page.getByRole("switch", { name: "Homologar OpenCode", exact: true }) })
    await expect(row).toContainText("sem imagem")
    await expect(row.getByRole("link", { name: "Como construir a imagem" })).toBeVisible()
  })
})

test("a cópia de um agente roda a própria instalação, ao lado do original", async ({ page, admin, newPerson }) => {
  test.setTimeout(300_000)
  await admin.send("POST", "/api/v1/agents/custom", {
    id: "acme",
    name: PRODUCTION.agent,
    args: ["acme", "time"],
    prompt: "none",
    hosts: [],
    env: [],
    install: install("de produção"),
    stateEnv: "ACME_HOME",
  })
  const boss = await newPerson("Rui", "admin")
  await signIn(page, boss)
  await page.getByRole("button", { name: "Configurações" }).click()
  await page.getByRole("button", { name: "Agentes homologados" }).click()

  await test.step("duplica pela lista e muda só o nome e a instalação", async () => {
    await page.getByRole("button", { name: "Mais ações de Acme", exact: true }).click()
    await page.getByRole("menuitem", { name: "Duplicar" }).click()
    await expect(page.getByLabel("Nome", { exact: true })).toBeFocused()
    await page.getByLabel("Nome", { exact: true }).fill(STAGING.agent)
    await page.getByLabel("Instalação", { exact: true }).fill(install("de homologação"))
    await page.getByRole("button", { name: "Cadastrar agente" }).click()
    await expect(page.getByRole("button", { name: `Mais ações de ${STAGING.agent}` })).toBeVisible()
  })

  await test.step("homologa os dois, que nascem desligados", async () => {
    for (const { agent } of [PRODUCTION, STAGING]) {
      const enabled = page.getByRole("switch", { name: `Homologar ${agent}`, exact: true })
      await expect(enabled).not.toBeChecked()
      await expect(enabled).toBeEnabled({ timeout: 120_000 })
      const saving = page.waitForResponse((r) => r.request().method() === "PUT" && r.url().endsWith("/api/v1/agents"))
      await enabled.click()
      const saved = await saving
      expect(saved.ok(), await saved.text().catch(() => "")).toBe(true)
      await expect(enabled).toBeChecked()
    }
  })

  await boss.createSandbox({ title: "Dois acmes" })
  await expectConnected(page, "Dois acmes")
  await test.step("cada sessão abre o seu, com o login em outra pasta", async () => {
    const production = await openSession(page, "Dois acmes", "producao", PRODUCTION)
    await production.expectText("acme time de produção, login em")
    await production.expectText("/acmeacme>")
    const staging = await openSession(page, "Dois acmes", "homologacao", STAGING)
    await staging.expectText("acme time de homologação, login em")
    await staging.expectText("/acme-homologacaoacme>")
  })
})
