import type { Page } from "@playwright/test"

import { browserOf, makeTeam } from "../support/sharing.ts"
import { expect, test } from "../support/test.ts"
import { openSection } from "../support/ui.ts"

const question = (page: Page) => page.getByRole("alertdialog", { name: "Descartar as mudanças?" })

async function stay(page: Page) {
  await question(page).getByRole("button", { name: "Cancelar" }).click()
  await expect(question(page)).toHaveCount(0)
}

test("uma nota comprida não some ao trocar de seção, voltar nem fechar a aba", async ({ app }) => {
  await app.setViewportSize({ width: 1280, height: 480 })
  await openSection(app, "Memória")
  await app.getByRole("button", { name: "Nova nota" }).click()
  const form = app.getByRole("form", { name: "Nova nota" })
  const written = Array.from({ length: 30 }, (_, i) => `Linha ${i + 1} do que aprendi.`).join("\n")
  await form.getByLabel("Título").fill("Publicar")
  await form.getByLabel("Resumo").fill("Como publicar")
  const content = form.getByLabel("Conteúdo")
  await content.fill(written)
  const top = await content.evaluate((el) => el.getBoundingClientRect().top)

  await test.step("trocar de seção pergunta, e ficar devolve o campo como estava", async () => {
    const sections = app.getByRole("navigation", { name: "Seções das configurações" })
    await sections.getByRole("button", { name: "Webhooks", exact: true }).click()
    await stay(app)
    await expect(content).toHaveValue(written)
    await expect(content).toBeFocused()
    expect(await content.evaluate((el) => el.getBoundingClientRect().top)).toBeCloseTo(top, 0)
  })

  await test.step("fechar a aba leva a pergunta do navegador", async () => {
    const asked = app.waitForEvent("dialog")
    await app.close({ runBeforeUnload: true })
    const dialog = await asked
    expect(dialog.type()).toBe("beforeunload")
    await dialog.dismiss()
    await expect(content).toHaveValue(written)
  })

  await test.step("voltar no navegador também", async () => {
    const asked = app.waitForEvent("dialog")
    // O goBack do Playwright espera uma navegação, e a pessoa vai ficar.
    await app.evaluate(() => setTimeout(() => history.back()))
    const dialog = await asked
    expect(dialog.type()).toBe("beforeunload")
    await dialog.dismiss()
    await expect(content).toHaveValue(written)
  })

  await test.step("salva, ninguém pergunta mais", async () => {
    await form.getByRole("button", { name: "Criar nota" }).click()
    await expect(app.getByRole("button", { name: /^Publicar/ })).toBeVisible()
    app.on("dialog", (dialog) => expect(dialog.type(), "nenhuma pergunta do navegador").toBe(""))
    await app.reload()
    await expect(app.getByRole("button", { name: "Configurações" })).toBeVisible()
  })
})

test("quem salva por cima da regra que outra pessoa mudou é recusado e vê o que vale", async ({ admin, browser, newPerson }) => {
  const [ana, bia] = [await newPerson("Ana", "admin"), await newPerson("Bia", "admin")]
  const team = await makeTeam(admin, [ana, bia])
  const path = `/api/v1/teams/${team.id}/profile-policy`
  const page = await browserOf(browser, ana)
  await openSection(page, "Perfis e skills")
  await page.getByRole("combobox", { name: "Perfil", exact: true }).click()
  await page.getByRole("option", { name: new RegExp(team.name) }).click()
  const rules = page.getByRole("form", { name: "Regras do time" })
  const playbooks = rules.getByRole("switch", { name: "Playbooks pessoais" })
  const skills = rules.getByRole("switch", { name: "Skills pessoais" })
  await expect(playbooks).toBeChecked()

  // A outra pessoa salva enquanto a tela da primeira mostra o que valia antes.
  const before = await bia.api.send<{ personalPlaybooks: boolean; revision: string }>("GET", path)
  await bia.api.send("PUT", path, { ...before, personalPlaybooks: false })

  await skills.click()
  const refused = page.waitForResponse((r) => r.request().method() === "PUT" && r.url().endsWith("/profile-policy"))
  await rules.getByRole("button", { name: "Salvar" }).click()
  const response = await refused
  expect(response.status()).toBe(409)
  expect(await response.json()).toMatchObject({ error: { code: "revision_changed" } })
  await expect(rules.getByText(/Outra pessoa salvou estas opções enquanto você mudava as suas/)).toBeVisible()
  await expect(playbooks).not.toBeChecked()
  await expect(skills).toBeChecked()
  expect(await bia.api.send("GET", path)).toMatchObject({ personalPlaybooks: false, personalSkills: true })

  // Vista a regra que vale, a mudança dela passa sem desfazer a da outra pessoa.
  await skills.click()
  await rules.getByRole("button", { name: "Salvar" }).click()
  await expect(page.getByText("Regras do time salvas")).toBeVisible()
  expect(await bia.api.send("GET", path)).toMatchObject({ personalPlaybooks: false, personalSkills: false })
  await page.context().close()
})
