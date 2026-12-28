import { act, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Limits } from "@/lib/api"
import { held, revisionChanged, unlocked } from "@/test/drafts"
import { renderWithQuery } from "@/test/render"
import { LimitsSection } from "./limits-section"

const { api, toast } = vi.hoisted(() => ({
  api: { getLimits: vi.fn(), previewLimits: vi.fn(), setLimits: vi.fn(), resetLimits: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const defaults: Limits = {
  idleSuspend: 3600,
  doneSuspend: 300,
  doneKeep: 7 * 86400,
  keepSuspended: 0,
  keepOnMax: 8 * 3600,
  sandboxesPerUser: 5,
  runningPerUser: 0,
  pinnedPerUser: 3,
  sizes: [],
  notesPerHour: 30,
  eventsPerHour: 10,
  agentTokenTTL: 3600,
  printKeep: 7 * 86400,
}

const usage = { running: 4, suspended: 9, scheduled: 0, held: 0 }
const NO_EFFECT = { suspended: 0, deleted: 0, silent: 0, held: 0, overRunning: 0, resized: 0 }

beforeEach(() => {
  vi.clearAllMocks()
  api.getLimits.mockResolvedValue({ limits: { ...defaults, sandboxesPerUser: 8 }, defaults, usage })
  api.previewLimits.mockResolvedValue(NO_EFFECT)
  api.setLimits.mockResolvedValue(undefined)
  api.resetLimits.mockResolvedValue(undefined)
})

it("salva os tempos e limites alterados", async () => {
  renderWithQuery(<LimitsSection />)
  const count = await screen.findByLabelText("Sandboxes por pessoa")
  expect(screen.queryByRole("button", { name: "Salvar" })).toBeNull()
  await userEvent.clear(count)
  await userEvent.type(count, "12")
  await userEvent.click(screen.getByRole("combobox", { name: "Suspender quando ficar inativa" }))
  await userEvent.click(await screen.findByRole("option", { name: "Nunca suspender" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.setLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 12, idleSuspend: 0 }))
  expect(toast.success).toHaveBeenCalledWith("Tempos e limites salvos")
})

it("muda a validade do acesso das sandboxes", async () => {
  renderWithQuery(<LimitsSection />)
  await userEvent.click(await screen.findByRole("combobox", { name: "Validade do acesso da sandbox à plataforma" }))
  expect(await screen.findByRole("option", { name: "1 hora (padrão)" })).toBeTruthy()
  await userEvent.click(screen.getByRole("option", { name: "15 minutos" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.setLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 8, agentTokenTTL: 900 })
  )
})

it("descarta mudanças e volta aos padrões", async () => {
  renderWithQuery(<LimitsSection />)
  const count = await screen.findByLabelText("Comentários por hora, em cada tarefa")
  await userEvent.type(count, "0")
  await userEvent.click(screen.getByRole("button", { name: "Descartar mudanças" }))
  expect((count as HTMLInputElement).value).toBe("30")
  await userEvent.click(screen.getByRole("button", { name: "Voltar aos padrões" }))
  await waitFor(() => expect(api.resetLimits).toHaveBeenCalled())
})

it("não oferece voltar aos padrões quando já está neles, e avisa erros", async () => {
  api.getLimits.mockResolvedValue({ limits: defaults, defaults, usage })
  api.setLimits.mockRejectedValue(new Error("falhou"))
  renderWithQuery(<LimitsSection />)
  const count = await screen.findByLabelText("Tarefas por hora, em cada gatilho de ferramenta")
  expect(screen.queryByRole("button", { name: "Voltar aos padrões" })).toBeNull()
  await userEvent.clear(count)
  await userEvent.type(count, "20")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("avisa quando não consegue ler os limites", async () => {
  api.getLimits.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<LimitsSection />)
  expect(await screen.findByText(/os tempos e limites/)).toBeTruthy()
})

it("mostra o que há hoje e o efeito da mudança antes de salvar", async () => {
  api.previewLimits.mockResolvedValue({ ...NO_EFFECT, deleted: 12 })
  renderWithQuery(<LimitsSection />)
  expect(await screen.findByText("Agora: 4 ligadas e 9 suspensas.")).toBeTruthy()
  expect(api.previewLimits).not.toHaveBeenCalled()

  await userEvent.click(screen.getByRole("combobox", { name: "Apagar a suspensa após" }))
  await userEvent.click(await screen.findByRole("option", { name: "30 dias" }))
  expect(await screen.findByText("12 sandboxes seriam apagadas em 7 dias, com aviso ao dono.")).toBeTruthy()
  expect(api.previewLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 8, keepSuspended: 30 * 86400 })
  expect(api.setLimits).not.toHaveBeenCalled()
})

it("diz quando a mudança não afeta nada, é recusada ou não pôde ser calculada", async () => {
  renderWithQuery(<LimitsSection />)
  const running = await screen.findByLabelText("Ligadas ao mesmo tempo, por pessoa")
  await userEvent.type(running, "3")
  expect(await screen.findByText("Salvar não muda nenhuma sandbox que existe hoje.")).toBeTruthy()

  api.previewLimits.mockRejectedValue(
    Object.assign(new Error("valor fora do intervalo"), { code: "validation_failed" })
  )
  await userEvent.type(running, "0")
  expect(await screen.findByText("Não dá para salvar assim: valor fora do intervalo.")).toBeTruthy()

  api.previewLimits.mockRejectedValue(new Error("fora do ar"))
  await userEvent.type(screen.getByLabelText("Fixadas por pessoa"), "1")
  expect(await screen.findByText(/Não foi possível calcular o efeito/)).toBeTruthy()
})

it("monta o catálogo de tamanhos", async () => {
  renderWithQuery(<LimitsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Adicionar tamanho" }))
  await userEvent.type(screen.getByLabelText("Nome do tamanho 1"), "Grande")
  await userEvent.click(screen.getByRole("combobox", { name: "CPUs de Grande" }))
  await userEvent.click(await screen.findByRole("option", { name: "4 CPUs" }))
  await userEvent.click(screen.getByRole("combobox", { name: "Memória de Grande" }))
  await userEvent.click(await screen.findByRole("option", { name: "8 GB" }))
  await userEvent.click(screen.getByRole("button", { name: "Adicionar tamanho" }))
  await userEvent.click(screen.getByRole("button", { name: "Remover tamanho 2" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.setLimits).toHaveBeenCalledWith({
      ...defaults,
      sandboxesPerUser: 8,
      sizes: [{ name: "Grande", cpus: 4, memoryMb: 8192 }],
    })
  )
})

it("muda os outros tempos e limites das sandboxes", async () => {
  renderWithQuery(<LimitsSection />)
  await userEvent.click(await screen.findByRole("combobox", { name: "Manter ligada sem uso, no máximo" }))
  await userEvent.click(await screen.findByRole("option", { name: "Não permitir" }))
  await userEvent.clear(screen.getByLabelText("Fixadas por pessoa"))
  await userEvent.type(screen.getByLabelText("Fixadas por pessoa"), "0")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.setLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 8, keepOnMax: 0, pinnedPerUser: 0 })
  )
})

it("um limite apagado fica vazio, e não vira zero", async () => {
  renderWithQuery(<LimitsSection />)
  const running = await screen.findByLabelText("Ligadas ao mesmo tempo, por pessoa")
  await userEvent.clear(running)
  expect(running).toHaveValue(null)
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  expect(api.previewLimits).not.toHaveBeenCalled()
  await userEvent.type(running, "2.5")
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.clear(running)
  await userEvent.type(running, "2{Enter}")
  await waitFor(() =>
    expect(api.setLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 8, runningPerUser: 2 })
  )
})

it("diz que outra pessoa salvou os limites enquanto se mudava", async () => {
  const { client } = renderWithQuery(<LimitsSection />)
  await userEvent.type(await screen.findByLabelText("Fixadas por pessoa"), "0")
  api.getLimits.mockResolvedValue({ limits: { ...defaults, sandboxesPerUser: 9 }, defaults, usage })
  await act(() => client.invalidateQueries())
  expect(await screen.findByText(/Outra pessoa salvou/)).toBeInTheDocument()
  expect(screen.getByLabelText("Fixadas por pessoa")).toHaveValue(3)
  expect(screen.getByLabelText("Sandboxes por pessoa")).toHaveValue(9)
  expect(screen.queryByRole("button", { name: "Salvar" })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Entendi" }))
  expect(screen.queryByText(/Outra pessoa salvou/)).toBeNull()
})

it("grava com a revisão que a pessoa viu, e a recusa mostra o que vale agora", async () => {
  api.getLimits.mockResolvedValue({ limits: { ...defaults, sandboxesPerUser: 8 }, defaults, usage, revision: "a" })
  api.setLimits.mockRejectedValueOnce(revisionChanged())
  renderWithQuery(<LimitsSection />)
  await userEvent.type(await screen.findByLabelText("Fixadas por pessoa"), "0")
  api.getLimits.mockResolvedValue({ limits: { ...defaults, sandboxesPerUser: 9 }, defaults, usage, revision: "b" })
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  expect(await screen.findByText(/^Outra pessoa salvou/)).toBeInTheDocument()
  expect(api.setLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 8, pinnedPerUser: 30, revision: "a" })
  expect(screen.getByLabelText("Fixadas por pessoa")).toHaveValue(3)
  expect(screen.getByLabelText("Sandboxes por pessoa")).toHaveValue(9)
  expect(toast.error).toHaveBeenCalledWith("Não foi possível salvar", {
    description: "estas opções mudaram desde que você as leu",
  })

  // De novo, já sobre o que vale agora.
  await userEvent.type(screen.getByLabelText("Fixadas por pessoa"), "0")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.setLimits).toHaveBeenLastCalledWith({
      ...defaults,
      sandboxesPerUser: 9,
      pinnedPerUser: 30,
      revision: "b",
    })
  )
})

it("voltar aos padrões também leva a revisão", async () => {
  api.getLimits.mockResolvedValue({ limits: { ...defaults, sandboxesPerUser: 8 }, defaults, usage, revision: "a" })
  renderWithQuery(<LimitsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Voltar aos padrões" }))
  await waitFor(() => expect(api.resetLimits).toHaveBeenCalledWith("a"))
})

it("a recusa sem conseguir reler mantém o que se digitou", async () => {
  api.setLimits.mockRejectedValue(revisionChanged())
  renderWithQuery(<LimitsSection />)
  await userEvent.type(await screen.findByLabelText("Fixadas por pessoa"), "0")
  api.getLimits.mockRejectedValue(new Error("fora do ar"))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await waitFor(() => expect(screen.getByRole("button", { name: "Salvar" })).toBeEnabled())
  expect(screen.getByLabelText("Fixadas por pessoa")).toHaveValue(30)
})

it("enquanto salva, nenhum limite muda; e a própria gravação não parece de outra pessoa", async () => {
  const saving = held()
  api.setLimits.mockImplementation(saving.write)
  renderWithQuery(<LimitsSection />)
  const pinned = await screen.findByLabelText("Fixadas por pessoa")
  const form = pinned.closest("form")!
  await userEvent.type(pinned, "0")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.setLimits).toHaveBeenCalled())
  expect(unlocked(form)).toEqual([])
  // O servidor pode guardar algo diferente do que se mandou.
  api.getLimits.mockResolvedValue({ limits: { ...defaults, pinnedPerUser: 25 }, defaults, usage })
  await saving.finish()
  await waitFor(() => expect(pinned).toHaveValue(25))
  expect(pinned).toBeEnabled()
  expect(screen.queryByText(/Outra pessoa salvou/)).toBeNull()
})
