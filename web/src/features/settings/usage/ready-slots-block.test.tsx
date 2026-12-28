import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { api } from "@/lib/api"
import { demoUsageReport } from "@/lib/api/demo-usage"
import { ADMIN_CAN, ANA, renderWithQuery } from "@/test/render"
import { UsageSection } from "./usage-section"

const admin = { ...ANA, can: ADMIN_CAN }

beforeEach(() => {
  vi.spyOn(api, "getUsage").mockImplementation(async (query) => demoUsageReport(query, Date.now()))
  vi.spyOn(api, "listTeams").mockResolvedValue([])
  vi.spyOn(api, "getBudgets").mockResolvedValue({ teams: [] })
})
afterEach(() => vi.restoreAllMocks())

it.each([
  [{ wanted: 1, ready: 1 }, "A vaga está pronta."],
  [{ wanted: 3, ready: 3 }, "As 3 vagas estão prontas."],
  [{ wanted: 1, ready: 0 }, "A vaga ainda não está pronta. Até lá, as sandboxes são criadas sem ela."],
  [{ wanted: 2, ready: 0 }, "Nenhuma das 2 vagas está pronta. Até lá, as sandboxes são criadas sem elas."],
  [{ wanted: 2, ready: 1 }, "1 vaga pronta de 2. Falta preparar a outra."],
  [{ wanted: 3, ready: 2 }, "2 vagas prontas de 3. Falta preparar a outra."],
  [{ wanted: 3, ready: 1 }, "1 vaga pronta de 3. As outras são preparadas uma de cada vez."],
])("diz quantas há: %j", async (slots, text) => {
  vi.spyOn(api, "getReadySlots").mockResolvedValue(slots)
  renderWithQuery(<UsageSection />, admin)
  expect(await screen.findByText(text)).toBeVisible()
  expect(screen.getByRole("heading", { name: "Vagas prontas" })).toBeVisible()
})

it("com o recurso desligado, nada aparece", async () => {
  const get = vi.spyOn(api, "getReadySlots").mockResolvedValue({ wanted: 0, ready: 0 })
  renderWithQuery(<UsageSection />, admin)
  expect(await screen.findByText("Preço e orçamentos")).toBeVisible()
  await waitFor(() => expect(get).toHaveBeenCalled())
  expect(screen.queryByText("Vagas prontas")).not.toBeInTheDocument()
})

it("quem só vê o uso não vê as vagas", async () => {
  const get = vi.spyOn(api, "getReadySlots")
  renderWithQuery(<UsageSection />, { ...ANA, can: ["usage:read"] })
  await waitFor(() => expect(api.getUsage).toHaveBeenCalled())
  expect(get).not.toHaveBeenCalled()
})

it("na falha, dá para tentar de novo", async () => {
  const get = vi.spyOn(api, "getReadySlots").mockRejectedValueOnce(new Error("sem rede"))
  get.mockResolvedValue({ wanted: 1, ready: 1 })
  renderWithQuery(<UsageSection />, admin)
  expect(await screen.findByText(/carregar as vagas prontas: sem rede/)).toBeVisible()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByText("A vaga está pronta.")).toBeVisible()
})
