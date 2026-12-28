import { useImperativeHandle, useRef } from "react"
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { App } from "@/App"
import { ThemeProvider } from "@/components/theme-provider"
import { AuthGate } from "@/features/auth/auth-gate"
import type { FocusViewProps } from "@/features/terminal/focus-view"
import { ApiError, type SandboxInfo } from "@/lib/api"
import { rememberLink } from "@/lib/session-link"
import { OWNER_CAN, renderWithQuery } from "@/test/render"

const { api } = vi.hoisted(() => ({ api: {} as Record<string, unknown> }))
vi.mock("@/lib/api", async (importOriginal) => {
  const original = await importOriginal<typeof import("@/lib/api")>()
  const { createDemoApi } = await import("@/lib/api/demo-api")
  return { ...original, isDemo: true, api: Object.assign(api, createDemoApi({ activityRate: 0 })) }
})

// O xterm não roda no jsdom: basta algo que receba o foco como ele.
vi.mock("@/features/terminal/focus-view", () => ({
  default: function FakeFocusView({ session, ref }: FocusViewProps) {
    const area = useRef<HTMLTextAreaElement>(null)
    useImperativeHandle(ref, () => ({ attach: () => {}, focusTerminal: () => area.current?.focus() }))
    return <textarea key={session?.key} ref={area} autoFocus aria-label={`terminal ${session?.name}`} />
  },
}))

vi.mock("@/features/sharing/watch-view", () => ({
  default: ({ shareId, onLeave }: { shareId: string; onLeave: () => void }) => (
    <p>
      tela de {shareId}
      <button onClick={onLeave}>sair</button>
    </p>
  ),
}))

const at = new Date().toISOString()
const session = (name: string, background = false) => ({
  name,
  background,
  createdAt: at,
  lastActivity: at,
  attached: 0,
  preview: [],
})
const sandboxes: SandboxInfo[] = [
  {
    id: "sbx-1",
    title: "Login",
    state: "running",
    can: OWNER_CAN.sandbox,
    sessions: [session("fix"), session("tarefa", true)],
  },
]

beforeEach(() => {
  window.history.replaceState(null, "", "/")
  api.listSandboxes = vi.fn().mockResolvedValue(sandboxes)
})

const goTo = (init = {}) =>
  fireEvent.keyDown(document.activeElement!, { key: "K", ctrlKey: true, shiftKey: true, ...init })
const palette = () => screen.queryByRole("dialog", { name: "Ir para" })

async function openTerminal() {
  renderWithQuery(
    <ThemeProvider>
      <AuthGate>
        <App />
      </AuthGate>
    </ThemeProvider>
  )
  await userEvent.click((await screen.findAllByRole("button", { name: /fix/ }))[0])
  const terminal = await screen.findByRole("textbox", { name: "terminal fix" })
  await waitFor(() => expect(terminal).toHaveFocus())
  return terminal
}

/** A linha da sessão na lateral, que não é a única com o nome dela na tela. */
const row = (name: string) =>
  document.querySelector<HTMLElement>(`[data-session-key="sbx-1/${name}"] [data-search-row]`)
const listed = (...names: string[]) => [
  { ...sandboxes[0], sessions: sandboxes[0].sessions!.filter((s) => names.includes(s.name)) },
]
async function confirmEnd(name: string) {
  const dialog = await screen.findByRole("alertdialog", { name: `Encerrar ${name}?` })
  await userEvent.click(within(dialog).getByRole("button", { name: "Encerrar sessão" }))
}

async function openPalette() {
  goTo()
  await waitFor(() => expect(screen.getByRole("combobox")).toHaveFocus())
}

it("fechar a paleta pelo atalho devolve o foco, mesmo depois de escolher um destino", async () => {
  const terminal = await openTerminal()
  await openPalette()
  await userEvent.keyboard("fix{Enter}")
  await waitFor(() => expect(palette()).toBeNull())
  expect(terminal).toHaveFocus()

  await openPalette()
  goTo()
  await waitFor(() => expect(palette()).toBeNull())
  expect(terminal).toHaveFocus()
})

it("segurar o atalho não alterna a paleta", async () => {
  await openTerminal()
  await openPalette()
  goTo({ repeat: true })
  expect(palette()).toBeTruthy()
  // Trocar de sessão continua valendo com a tecla segurada.
  goTo()
  await waitFor(() => expect(palette()).toBeNull())
  api.createSession = vi.fn().mockResolvedValue({ name: "tarefa" })
  goTo({ key: "ArrowDown", repeat: true })
  expect(await screen.findByRole("textbox", { name: "terminal tarefa" })).toBeTruthy()
})

it("com a paleta aberta, os outros atalhos não mexem na tela", async () => {
  const terminal = await openTerminal()
  await openPalette()
  goTo({ key: "O" })
  expect(terminal).toBeInTheDocument()
})

it("sessão em segundo plano que não abre devolve o foco ao terminal", async () => {
  api.createSession = vi.fn().mockRejectedValue(new ApiError(502, "unavailable", "sem conexão"))
  const terminal = await openTerminal()
  await openPalette()
  await userEvent.keyboard("tarefa{Enter}")
  await waitFor(() => expect(palette()).toBeNull())
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", "tarefa")
  await waitFor(() => expect(terminal).toHaveFocus())
})

it("mostra na lateral a sandbox sem sessão escolhida na paleta", async () => {
  api.listSandboxes = vi
    .fn()
    .mockResolvedValue([
      ...sandboxes,
      { id: "sbx-2", title: "Cobrança", state: "suspended", can: OWNER_CAN.sandbox, sessions: [] },
    ])
  await openTerminal()
  await openPalette()
  await userEvent.keyboard("cobranca{Enter}")
  await waitFor(() => expect(screen.getByRole("button", { name: /^Cobrança/ })).toHaveFocus())
})

it("encerrar pela lateral uma sessão fora de foco não mexe na que está aberta", async () => {
  api.killSession = vi.fn().mockResolvedValue(undefined)
  const terminal = await openTerminal()
  await userEvent.click(screen.getByRole("button", { name: "Encerrar tarefa" }))
  api.listSandboxes = vi.fn().mockResolvedValue(listed("fix"))
  await confirmEnd("tarefa")
  await waitFor(() => expect(row("tarefa")).toBeNull())
  // Em segundo plano, o agente também é encerrado: o pedido é o mesmo.
  expect(api.killSession).toHaveBeenCalledWith("sbx-1", "tarefa")
  expect(terminal).toBeInTheDocument()
  await waitFor(() => expect(row("fix")).toHaveFocus())
})

it.each(["Encerrar fix", "Encerrar sessão"])("%s, com ela em foco, volta à visão geral", async (button) => {
  api.killSession = vi.fn().mockResolvedValue(undefined)
  const terminal = await openTerminal()
  await userEvent.click(screen.getByRole("button", { name: button }))
  api.listSandboxes = vi.fn().mockResolvedValue(listed("tarefa"))
  await confirmEnd("fix")
  await waitFor(() => expect(terminal).not.toBeInTheDocument())
  expect(screen.getByRole("heading", { name: "Visão geral" })).toBeTruthy()
  expect(window.location.hash).not.toContain("fix")
  await waitFor(() => expect(row("tarefa")).toHaveFocus())
})

it("quem abriu outra sessão enquanto a primeira encerrava continua nela", async () => {
  let finish = () => {}
  api.killSession = vi.fn(() => new Promise<void>((resolve) => (finish = resolve)))
  api.createSession = vi.fn().mockResolvedValue({ name: "tarefa" })
  await openTerminal()
  await userEvent.click(screen.getByRole("button", { name: "Encerrar fix" }))
  await confirmEnd("fix")
  // A barra do terminal também mostra o pedido feito pela lateral.
  expect(await screen.findByRole("button", { name: "Encerrando a sessão" })).toHaveAttribute("aria-disabled", "true")
  await userEvent.click(row("tarefa")!)
  const other = await screen.findByRole("textbox", { name: "terminal tarefa" })
  await waitFor(() => expect(other).toHaveFocus())
  api.listSandboxes = vi.fn().mockResolvedValue(listed("tarefa"))
  finish()
  await waitFor(() => expect(row("fix")).toBeNull())
  expect(other).toHaveFocus()
})

it("com a barra recolhida, encerrar não leva o foco para fora da tela", async () => {
  api.killSession = vi.fn().mockResolvedValue(undefined)
  const terminal = await openTerminal()
  await userEvent.click(screen.getByRole("button", { name: "Mostrar ou esconder a barra lateral" }))
  await userEvent.click(screen.getByRole("button", { name: "Encerrar sessão" }))
  api.listSandboxes = vi.fn().mockResolvedValue(listed("tarefa"))
  await confirmEnd("fix")
  await waitFor(() => expect(terminal).not.toBeInTheDocument())
  expect(row("tarefa")).not.toHaveFocus()
})

it("não oferece encerrar enquanto a sandbox está sem conexão", async () => {
  api.listSandboxes = vi.fn().mockResolvedValue([{ ...sandboxes[0], connected: false }])
  await openTerminal()
  expect(screen.queryByRole("button", { name: /^Encerrar/ })).toBeNull()
})

it("abre a sessão compartilhada pela barra lateral e pelo endereço", async () => {
  await openTerminal()
  await userEvent.click(screen.getByRole("button", { name: /Relatório mensal em CSV.*Digite até .*, Bia Campos/ }))
  expect(await screen.findByText("tela de shrdemo")).toBeTruthy()
  expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Sessão compartilhada")
  await waitFor(() => expect(window.location.hash).toBe("#/compartilhada/shrdemo"))
  await userEvent.click(screen.getByRole("button", { name: "sair" }))
  await waitFor(() => expect(window.location.hash).toBe(""))
})

it("abre o trabalho recebido por cima da tela, com endereço próprio", async () => {
  const terminal = await openTerminal()
  await userEvent.click(screen.getByRole("button", { name: /Exportar o relatório em planilha/ }))
  expect(await screen.findByRole("dialog", { name: /Bia Campos quer passar este trabalho/ })).toBeTruthy()
  await waitFor(() => expect(window.location.hash).toBe("#/recebida/hof-demo"))
  await userEvent.keyboard("{Escape}")
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(window.location.hash).toMatch(/^#\/sandbox\//)
  expect(terminal).toBeInTheDocument()
})

it("de volta do servidor de código, abre as contas com o resultado", async () => {
  window.history.replaceState(null, "", "/?connection_error=other")
  renderWithQuery(
    <ThemeProvider>
      <AuthGate>
        <App />
      </AuthGate>
    </ThemeProvider>
  )
  expect(await screen.findByText("A conta não foi conectada")).toBeInTheDocument()
  expect(window.location.search).toBe("")
})

it("de volta do login num servidor MCP, abre os perfis com o resultado", async () => {
  window.history.replaceState(null, "", "/?mcp_login_error=other")
  renderWithQuery(
    <ThemeProvider>
      <AuthGate>
        <App />
      </AuthGate>
    </ThemeProvider>
  )
  expect(await screen.findByText("O login não foi concluído")).toBeInTheDocument()
  expect(screen.getByText(/começou em outra sessão/)).toBeInTheDocument()
  expect(window.location.search).toBe("")
})

/** Os limites com uma mudança que ninguém salvou. */
async function changeLimits() {
  await openTerminal()
  await userEvent.click(screen.getByRole("button", { name: /^Configurações/ }))
  await userEvent.click(await screen.findByRole("button", { name: "Tempos e limites" }))
  return changeCount()
}
async function changeCount() {
  const count = await screen.findByLabelText("Sandboxes por pessoa")
  await userEvent.clear(count)
  await userEvent.type(count, "7")
  return count
}
const asked = () => screen.findByRole("alertdialog", { name: "Descartar as mudanças?" })
const answer = async (name: string) => {
  await userEvent.click(within(await asked()).getByRole("button", { name }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
}

it("trocar de seção com mudança não salva pergunta antes, e deixa ficar", async () => {
  const count = await changeLimits()
  await userEvent.click(screen.getByRole("button", { name: "Retenção de dados" }))
  await answer("Cancelar")
  expect(count).toBeInTheDocument()
  expect(count).toHaveValue(7)
  await userEvent.click(screen.getByRole("button", { name: "Retenção de dados" }))
  await answer("Descartar")
  expect(await screen.findByRole("heading", { name: "Retenção de dados" })).toBeInTheDocument()
  expect(count).not.toBeInTheDocument()
})

it("sair das configurações com mudança não salva também pergunta", async () => {
  const count = await changeLimits()
  await userEvent.click(row("fix")!)
  await answer("Cancelar")
  expect(count).toHaveValue(7)
  goTo({ key: "O" })
  await answer("Cancelar")
  expect(count).toHaveValue(7)
  await userEvent.click(row("fix")!)
  await answer("Descartar")
  expect(await screen.findByRole("textbox", { name: "terminal fix" })).toBeInTheDocument()
})

it("ir para a seção em que já se está não pergunta nem perde nada", async () => {
  const count = await changeLimits()
  await userEvent.click(screen.getByRole("button", { name: "Tempos e limites" }))
  expect(screen.queryByRole("alertdialog")).toBeNull()
  expect(count).toHaveValue(7)
})

it("desistir de sair pelo endereço devolve o da tela em que se ficou", async () => {
  const count = await changeLimits()
  const visit = () =>
    act(() => {
      window.history.replaceState(null, "", "#/sandbox/sbx-1/fix")
      window.dispatchEvent(new HashChangeEvent("hashchange"))
    })
  visit()
  await answer("Cancelar")
  expect(window.location.hash).toBe("#/configuracoes/limits")
  expect(count).toHaveValue(7)
  visit()
  await answer("Descartar")
  expect(await screen.findByRole("textbox", { name: "terminal fix" })).toBeInTheDocument()
  await waitFor(() => expect(window.location.hash).toBe("#/sandbox/sbx-1/fix"))
})

async function arrive(hash: string) {
  window.history.replaceState(null, "", `/${hash}`)
  rememberLink(hash) // como o main.tsx
  renderWithQuery(
    <ThemeProvider>
      <AuthGate>
        <App />
      </AuthGate>
    </ThemeProvider>
  )
  await screen.findByRole("navigation", { name: "Seções das configurações" })
}
const section = (name: string) => screen.getByRole("button", { name, current: "page" })
// A tela de uma seção pode ter um botão com o nome de outra.
const pick = (name: string) =>
  userEvent.click(
    within(screen.getByRole("navigation", { name: "Seções das configurações" })).getByRole("button", { name })
  )

it("abre a seção do endereço, e o Voltar do navegador passa pelas anteriores", async () => {
  await arrive("#/configuracoes/security")
  expect(section("Segurança")).toBeInTheDocument()
  expect(window.location.hash).toBe("#/configuracoes/security")
  await pick("Tempos e limites")
  await pick("Avisos")
  expect(window.location.hash).toBe("#/configuracoes/notifications")
  act(() => window.history.back())
  await waitFor(() => expect(section("Tempos e limites")).toBeInTheDocument())
  expect(window.location.hash).toBe("#/configuracoes/limits")
  act(() => window.history.back())
  await waitFor(() => expect(section("Segurança")).toBeInTheDocument())
  act(() => window.history.forward())
  await waitFor(() => expect(section("Tempos e limites")).toBeInTheDocument())
})

it("quem cancela o Voltar não perde a tela anterior", async () => {
  await arrive("#/configuracoes/notifications")
  await pick("Tempos e limites")
  const count = await changeCount()
  act(() => window.history.back())
  await answer("Cancelar")
  await waitFor(() => expect(window.location.hash).toBe("#/configuracoes/limits"))
  expect(count).toHaveValue(7)
  await pick("Segurança")
  await answer("Descartar")
  await waitFor(() => expect(window.location.hash).toBe("#/configuracoes/security"))
  act(() => window.history.back())
  await waitFor(() => expect(section("Tempos e limites")).toBeInTheDocument())
  act(() => window.history.back())
  await waitFor(() => expect(section("Avisos")).toBeInTheDocument())
  expect(window.location.hash).toBe("#/configuracoes/notifications")
})

it("um endereço que cai na seção aberta não atrapalha o Voltar seguinte", async () => {
  await arrive("#/configuracoes/connections")
  act(() => {
    window.history.pushState(null, "", "#/configuracoes/nao-existe")
    window.dispatchEvent(new HashChangeEvent("hashchange"))
  })
  await waitFor(() => expect(window.location.hash).toBe("#/configuracoes/connections"))
  const length = window.history.length
  await pick("Avisos")
  expect(window.location.hash).toBe("#/configuracoes/notifications")
  expect(window.history.length).toBe(length + 1)
})

it("voltar das configurações para o começo leva à visão geral", async () => {
  await openTerminal()
  goTo({ key: "O" })
  await waitFor(() => expect(window.location.hash).toBe(""))
  await userEvent.click(screen.getByRole("button", { name: /^Configurações/ }))
  await waitFor(() => expect(window.location.hash).toMatch(/^#\/configuracoes\//))
  act(() => window.history.back())
  await waitFor(() => expect(screen.queryByRole("navigation", { name: "Seções das configurações" })).toBeNull())
  expect(window.location.hash).toBe("")
})

it.each(["password", "nao-existe"])("a seção %s, que a pessoa não vê, cai na primeira", async (id) => {
  const me = await (api.me as () => Promise<object>)()
  api.me = vi.fn().mockResolvedValue({ ...me, local: false })
  await arrive(`#/configuracoes/${id}`)
  expect(section("Contas de código")).toBeInTheDocument()
  await waitFor(() => expect(window.location.hash).toBe("#/configuracoes/connections"))
})

it("sair da conta pergunta antes de encerrar o login", async () => {
  const logout = vi.fn(() => new Promise(() => {}))
  api.logout = logout
  const count = await changeLimits()
  await userEvent.click(screen.getByRole("button", { name: "Sair" }))
  await answer("Cancelar")
  expect(logout).not.toHaveBeenCalled()
  expect(count).toHaveValue(7)
  await userEvent.click(screen.getByRole("button", { name: "Sair" }))
  await answer("Descartar")
  expect(logout).toHaveBeenCalledOnce()
})
