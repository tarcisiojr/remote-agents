import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import { CountField } from "./count-field"
import { SettingRow, SettingsList, SwitchRow } from "./settings-list"

it("o interruptor tem o nome e a ajuda da linha", async () => {
  const onChange = vi.fn()
  render(
    <SettingsList aria-label="Opções">
      <SwitchRow id="avisos" label="Mandar avisos" help="Vale para todos." checked={false} onChange={onChange} />
      <SwitchRow id="sons" label="Tocar sons" checked onChange={onChange} />
    </SettingsList>
  )
  expect(screen.getByRole("switch", { name: "Mandar avisos" })).toHaveAccessibleDescription("Vale para todos.")
  expect(screen.getByRole("switch", { name: "Tocar sons" })).not.toHaveAttribute("aria-describedby")
  await userEvent.click(screen.getByText("Mandar avisos"))
  expect(onChange).toHaveBeenCalledWith(true)
})

it("o campo de número tem o nome e a ajuda da linha", () => {
  render(
    <SettingsList>
      <CountField id="dias" label="Dias" min={1} max={9} value={3} onChange={vi.fn()}>
        De 1 a 9.
      </CountField>
    </SettingsList>
  )
  expect(screen.getByRole("spinbutton", { name: "Dias" })).toHaveAccessibleDescription("De 1 a 9.")
})

it("sem campo para mudar, a linha mostra o valor e de quem ele é", () => {
  render(
    <SettingsList>
      <SettingRow label="Rede" origin="organization" note="Só quem administra muda">
        Fechada
      </SettingRow>
    </SettingsList>
  )
  expect(screen.getByRole("listitem")).toHaveTextContent("RedeFechadaDefinido pela organizaçãoSó quem administra muda")
})
