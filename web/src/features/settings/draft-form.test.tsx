import { useState } from "react"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import { DraftForm } from "./draft-form"

function Name({ onSave, pending = false }: { onSave: (name: string) => void; pending?: boolean }) {
  const [name, setName] = useState("Web")
  return (
    <DraftForm
      changed={name !== "Web"}
      invalid={name === ""}
      pending={pending}
      effect={<p>Vale para todos</p>}
      idle={<button type="button">Restaurar padrões</button>}
      onSave={() => onSave(name)}
      onDiscard={() => setName("Web")}
    >
      <input aria-label="Nome" value={name} onChange={(e) => setName(e.target.value)} />
    </DraftForm>
  )
}

const save = () => screen.queryByRole("button", { name: "Salvar" })

it("a barra só aparece quando algo muda, e descartar volta ao que estava salvo", async () => {
  const onSave = vi.fn()
  render(<Name onSave={onSave} />)
  expect(save()).toBeNull()
  expect(screen.getByRole("button", { name: "Restaurar padrões" })).toBeVisible()
  await userEvent.type(screen.getByLabelText("Nome"), " novo")
  expect(save()).toBeEnabled()
  expect(screen.getByText("Vale para todos")).toBeVisible()
  expect(screen.queryByRole("button", { name: "Restaurar padrões" })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Descartar mudanças" }))
  expect(screen.getByLabelText("Nome")).toHaveValue("Web")
  expect(save()).toBeNull()
  expect(onSave).not.toHaveBeenCalled()
})

it("salva pelo botão e com Enter, e nunca o que não vale", async () => {
  const onSave = vi.fn()
  render(<Name onSave={onSave} />)
  const field = screen.getByLabelText("Nome")
  await userEvent.type(field, "{Enter}")
  expect(onSave).not.toHaveBeenCalled()
  await userEvent.clear(field)
  expect(save()).toBeDisabled()
  await userEvent.type(field, "Site{Enter}")
  expect(onSave).toHaveBeenLastCalledWith("Site")
  await userEvent.click(save()!)
  expect(onSave).toHaveBeenCalledTimes(2)
})

it("enquanto salva, não salva de novo nem descarta", async () => {
  const onSave = vi.fn()
  render(<Name onSave={onSave} pending />)
  await userEvent.type(screen.getByLabelText("Nome"), " novo{Enter}")
  expect(screen.getByRole("button", { name: /Salvar$/ })).toBeDisabled()
  expect(screen.getByRole("button", { name: "Descartar mudanças" })).toBeDisabled()
  expect(onSave).not.toHaveBeenCalled()
})
