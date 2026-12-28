import { expect, type Locator, type Page, type Request, type Response } from "@playwright/test"

import type { Person } from "./test.ts"

/** Entra pela tela de login, aberta em path. */
export async function signIn(page: Page, person: Pick<Person, "email" | "password">, path = "/") {
  await page.goto(path)
  await page.getByLabel("E-mail").fill(person.email)
  await page.getByLabel("Senha", { exact: true }).fill(person.password)
  await page.getByRole("button", { name: "Entrar", exact: true }).click()
}

/** Faz o que envia um POST ao caminho e cobra uma resposta boa: a recusa diz mais do que uma tela parada. */
export async function posting(page: Page, path: RegExp, act: () => Promise<void>) {
  const ours = (r: Request) => r.method() === "POST" && path.test(new URL(r.url()).pathname)
  let seen = "a ação não terminou, e nenhum pedido saiu"
  const onRequest = (r: Request) => ours(r) && (seen = "o pedido saiu e ficou sem resposta")
  const onFailed = (r: Request) => ours(r) && (seen = `o pedido saiu e falhou: ${r.failure()?.errorText}`)
  const onResponse = (r: Response) => ours(r.request()) && (seen = `o pedido teve a resposta ${r.status()}, e a ação falhou depois dele`)
  page.on("response", onResponse).on("request", onRequest).on("requestfailed", onFailed)
  const answer = page.waitForResponse((r) => ours(r.request()))
  const acted = act().then(() => {
    if (seen.startsWith("a ação")) seen = "a ação terminou, e nenhum pedido saiu"
  })
  const [response] = await Promise.all([answer, acted])
    .catch((cause) => {
      throw new Error(`POST em ${path}: ${seen}`, { cause })
    })
    .finally(() => page.off("response", onResponse).off("request", onRequest).off("requestfailed", onFailed))
  expect(response.ok(), response.ok() ? "" : `${response.status()} ${await response.text()}`).toBe(true)
}

/** Abre uma seção das configurações. */
export async function openSection(page: Page, name: string) {
  await page.getByRole("button", { name: "Configurações" }).click()
  await page
    .getByRole("navigation", { name: "Seções das configurações" })
    .getByRole("button", { name, exact: true })
    .click()
}

/** O grupo da sandbox na barra lateral; o contador de sessões só aparece com ela conectada. */
export function sandboxHeading(page: Page, title: string): Locator {
  return page.getByRole("button", { name: new RegExp(`^${title}`) })
}

export async function expectConnected(page: Page, title: string) {
  await expect(sandboxHeading(page, title)).toHaveText(/\d+$/, { timeout: 60_000 })
}

/** Cria uma sandbox pela interface e espera ela conectar. */
export async function createSandbox(page: Page, title: string) {
  await page.getByRole("button", { name: "Nova sandbox" }).click()
  await page.getByLabel("Do que se trata").fill(title)
  await posting(page, /\/sandboxes$/, () => page.getByRole("button", { name: "Criar sandbox" }).click())
  await expectConnected(page, title)
}

/** Escolhe uma ação no menu da sandbox. */
export async function sandboxAction(page: Page, title: string, action: string) {
  await page.getByRole("button", { name: `Ações de ${title}` }).click()
  await page.getByRole("menuitem", { name: action }).click()
}

/** Abre uma sessão pela interface e espera o agente eco responder. */
export async function openSession(
  page: Page,
  sandboxTitle: string,
  name: string,
  /** Outro agente homologado, pelo nome dele e pelo que ele mostra ao esperar a pessoa. */
  other?: { agent: string; prompt: string }
): Promise<TerminalPage> {
  await page.getByRole("button", { name: `Nova sessão em ${sandboxTitle}` }).click()
  await page.getByRole("dialog", { name: "Nova sessão" }).getByRole("textbox").fill(name)
  if (other) {
    await page.getByRole("combobox", { name: "Agente" }).click()
    await page.getByRole("option", { name: other.agent, exact: true }).click()
  }
  await posting(page, /\/sessions$/, () => page.getByRole("button", { name: "Criar sessão" }).click())
  const terminal = new TerminalPage(page)
  await terminal.expectText(other?.prompt ?? "eco>")
  return terminal
}

/** O terminal da sessão em foco. */
export class TerminalPage {
  readonly page: Page
  readonly screen: Locator

  constructor(page: Page) {
    this.page = page
    this.screen = page.locator(".xterm-rows")
  }

  /**
   * Digita uma linha e tecla Enter, como a pessoa: depois de ver o prompt.
   */
  async type(line: string) {
    // Cada agente simulado tem o seu: "eco>", "claude>".
    await expect.poll(() => this.text(), { message: "o terminal mostra o prompt" }).toMatch(/[a-z]+>\s*$/)
    await this.page.getByRole("textbox", { name: "Terminal input" }).focus()
    await this.page.keyboard.type(line)
    await this.page.keyboard.press("Enter")
  }

  /** Espera o texto aparecer, mesmo quebrado entre linhas da tela. */
  async expectText(text: string) {
    try {
      await expect.poll(() => this.text(), { message: `o terminal mostra "${text}"`, timeout: 30_000 }).toContain(text)
    } catch (err) {
      const notices = await this.page.locator("[role=status], [role=alert], [data-sonner-toast]").allTextContents()
      const focused = await this.page.evaluate(() => {
        const element = document.activeElement
        return `${element?.tagName} ${element?.getAttribute("aria-label") ?? ""}`.trim()
      })
      const seen = `terminais na tela: ${await this.screen.count()}; foco: ${focused}; avisos: ${JSON.stringify(notices)}`
      throw new Error(seen, { cause: err })
    }
  }

  /** O que está na tela, sem as quebras do fim de cada linha. */
  async text(): Promise<string> {
    const rows = await this.screen.locator("> div").allTextContents()
    return rows.map((row) => row.replaceAll("\u00a0", " ")).join("")
  }
}
