import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { NewSessionPopover } from "./new-session-popover"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listAgents: vi.fn(),
    listSandboxAgents: vi.fn(),
    createSession: vi.fn(),
    getSandboxBrief: vi.fn(),
    getSandboxPrompt: vi.fn(),
    listPlaybooks: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const OLD = "Esta sandbox foi criada antes de o agente ser instalado. Crie uma nova."
const UNAVAILABLE = "Este agente não está disponível nesta instalação. Fale com quem administra a plataforma."

const agent = (id: string, more = {}) => ({ id, name: id, prompt: "argument", enabled: true, default: false, ...more })
const claude = agent("claude", { default: true })
const present = (id: string) => ({ id, state: "present" })
const missing = (id: string, reason = UNAVAILABLE) => ({ id, state: "missing", reason })
const unknown = (id: string) => ({ id, state: "unknown" })

beforeEach(() => {
  vi.resetAllMocks()
  api.listAgents.mockResolvedValue([claude, agent("opencode"), agent("acme")])
  api.createSession.mockResolvedValue({ name: "s1" })
  api.getSandboxBrief.mockResolvedValue(null)
  api.getSandboxPrompt.mockResolvedValue(null)
  api.listPlaybooks.mockResolvedValue([])
})

async function open() {
  renderWithQuery(<NewSessionPopover sandboxId="sbx-1" trigger={<button>Nova</button>} onCreated={vi.fn()} />)
  await userEvent.click(screen.getByRole("button", { name: "Nova" }))
  await waitFor(() => expect(api.listSandboxAgents).toHaveBeenCalledWith("sbx-1"))
  return within(await screen.findByRole("dialog", { name: "Nova sessão" }))
}
const create = (panel: ReturnType<typeof within>) =>
  userEvent.click(panel.getByRole("button", { name: "Criar sessão" }))
const options = async (panel: ReturnType<typeof within>) => {
  await userEvent.click(await panel.findByLabelText("Agente"))
  return (await screen.findAllByRole("option")).map((o) => `${o.textContent}${o.ariaDisabled === "true" ? " x" : ""}`)
}

it("o agente que falta aparece desabilitado, com o motivo ligado ao campo", async () => {
  api.listSandboxAgents.mockResolvedValue({
    default: "claude",
    items: [present("claude"), missing("opencode"), missing("acme", OLD)],
  })
  const panel = await open()
  expect(await panel.findByText(UNAVAILABLE)).toBeVisible()
  expect(panel.getByLabelText("Agente")).toHaveAccessibleDescription(`opencode: ${UNAVAILABLE} acme: ${OLD}`)
  expect(await options(panel)).toEqual([
    "O do ambiente",
    "claude",
    "opencode (indisponível) x",
    "acme (indisponível) x",
  ])
  await userEvent.keyboard("{Escape}")
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, undefined, {})
})

it("sem o padrão, já vem escolhido o primeiro que a sandbox tem e as regras deixam", async () => {
  const blocked = agent("impedido", { blocked: "A imagem foi impedida." })
  const login = agent("acme-login", { loginOf: "acme" })
  api.listAgents.mockResolvedValue([claude, blocked, login, agent("acme")])
  api.listSandboxAgents.mockResolvedValue({
    default: "claude",
    items: [missing("claude"), present("impedido"), present("acme-login"), present("acme")],
  })
  const panel = await open()
  await waitFor(() => expect(panel.getByLabelText("Agente")).toHaveTextContent("acme"))
  expect((await options(panel))[0]).toBe("O do ambiente (indisponível) x")
  await userEvent.keyboard("{Escape}")
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, "acme", {})
})

it("sem nenhum, diz a quem recorrer no lugar do formulário", async () => {
  api.listAgents.mockResolvedValue([claude, agent("acme"), agent("acme-login", { loginOf: "acme" })])
  api.listSandboxAgents.mockResolvedValue({
    default: "claude",
    items: [missing("claude"), missing("acme"), missing("acme-login")],
  })
  const panel = await open()
  const empty = await panel.findByRole("group", { name: "Nenhum agente em sbx-1" })
  expect(empty).toHaveAccessibleDescription(`claude, acme: ${UNAVAILABLE}`)
  await waitFor(() => expect(empty).toHaveFocus())
  expect(panel.queryByRole("button", { name: "Criar sessão" })).toBeNull()
})

it("um agente só, e ele falta: também não há o que abrir", async () => {
  api.listAgents.mockResolvedValue([claude])
  api.listSandboxAgents.mockResolvedValue({ default: "claude", items: [missing("claude", OLD)] })
  expect(await (await open()).findByText(OLD)).toBeVisible()
})

it.each([
  ["desconhecido", () => Promise.resolve({ default: "claude", items: ["claude", "opencode", "acme"].map(unknown) })],
  ["sem resposta", () => Promise.reject(new Error("fora do ar"))],
])("%s: nada muda na tela", async (_, answer) => {
  api.listSandboxAgents.mockImplementation(answer)
  const panel = await open()
  expect(await options(panel)).toEqual(["O do ambiente", "claude", "opencode", "acme"])
  expect(panel.getByLabelText("Agente")).toHaveTextContent("O do ambiente")
  expect(panel.getByLabelText("Agente")).not.toHaveAccessibleDescription()
})

it("a recusa ao abrir diz o motivo e atualiza a oferta", async () => {
  api.listSandboxAgents.mockResolvedValueOnce({ items: [unknown("claude"), unknown("opencode"), unknown("acme")] })
  api.listSandboxAgents.mockResolvedValue({
    default: "claude",
    items: [missing("claude"), present("opencode"), present("acme")],
  })
  api.createSession.mockRejectedValue(new ApiError(409, "agent_missing", UNAVAILABLE))
  const panel = await open()
  await create(panel)
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível criar a sessão", { description: UNAVAILABLE })
  )
  await waitFor(() => expect(panel.getByLabelText("Agente")).toHaveTextContent("opencode"))
})

it("a escolha feita antes da resposta não vale se a sandbox não tem o agente", async () => {
  let answer: (value: unknown) => void = () => {}
  api.listSandboxAgents.mockReturnValue(new Promise((resolve) => (answer = resolve)))
  const panel = await open()
  await options(panel)
  await userEvent.click(screen.getByRole("option", { name: "opencode" }))
  expect(panel.getByLabelText("Agente")).toHaveTextContent("opencode")
  answer({ default: "claude", items: [present("claude"), missing("opencode"), present("acme")] })
  await waitFor(() => expect(panel.getByLabelText("Agente")).toHaveTextContent("O do ambiente"))
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, undefined, {})
})

it("o agente sugerido pelo pedido guardado só entra se está na sandbox", async () => {
  api.getSandboxPrompt.mockResolvedValue({ text: "Atualize tudo", agent: "opencode" })
  api.listSandboxAgents.mockResolvedValue({
    default: "claude",
    items: [present("claude"), missing("opencode"), present("acme")],
  })
  renderWithQuery(<NewSessionPopover first sandboxId="sbx-1" trigger={<button>Nova</button>} onCreated={vi.fn()} />)
  await userEvent.click(screen.getByRole("button", { name: "Nova" }))
  const panel = within(await screen.findByRole("dialog", { name: "Nova sessão" }))
  expect(await panel.findByText(UNAVAILABLE)).toBeVisible()
  await panel.findByText("Atualize tudo")
  expect(panel.getByLabelText("Agente")).toHaveTextContent("O do ambiente")
})
