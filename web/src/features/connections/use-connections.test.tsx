import { screen } from "@testing-library/react"
import { expect, it, vi } from "vitest"

import { account, PERSONAL_ACCOUNT, renderWithQuery, TEAM_WEB } from "@/test/render"
import { AccountField } from "./account-field"
import { useAccountChoice, useStoppedAccounts } from "./use-connections"

const { api } = vi.hoisted(() => ({
  api: { listConnections: vi.fn(), listTeamAccounts: vi.fn(), matchConnection: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))

function Stopped() {
  return <p>{useStoppedAccounts().map((c) => c.name)}</p>
}

it("junta às da pessoa as paradas dos times de que ela cuida", async () => {
  const stopped = { teamId: "team-web", auth: "installation", reconnect: "removed" } as const
  api.listConnections.mockResolvedValue([account()])
  api.listTeamAccounts.mockImplementation(async (id: string) => ({
    rules: { enabled: id === "team-web", anyRepo: false },
    items: [account({ id, name: `Robô de ${id}`, ...stopped })],
  }))
  const manages = (id: string) => ({ ...TEAM_WEB, id, can: ["team:view", "team:accounts_manage"] })
  renderWithQuery(<Stopped />, { teams: [manages("team-web"), manages("desligado"), { ...TEAM_WEB, id: "outro" }] })
  // O time com as contas desligadas não espera ninguém, e o de que ela só participa nem é consultado.
  expect(await screen.findByText("Robô de team-web")).toBeInTheDocument()
  expect(api.listTeamAccounts).not.toHaveBeenCalledWith("outro")
})

it("enquanto confere, não mostra o id da conta atual que foi apagada", async () => {
  api.listConnections.mockResolvedValue([account(), PERSONAL_ACCOUNT])
  api.matchConnection.mockReturnValue(new Promise(() => {}))
  function Choice() {
    return <AccountField id="conta" choice={useAccountChoice("https://gitlab.com/g/p", "con-apagada")} />
  }
  renderWithQuery(<Choice />)
  expect(await screen.findByLabelText("Conta de código")).toHaveTextContent("Conferindo…")
})
