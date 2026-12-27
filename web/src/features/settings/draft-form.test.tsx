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

it("a tela rola quando a barra cobre o campo em foco", async () => {
  const scroll = vi.fn()
  Element.prototype.scrollIntoView = scroll
  const place = vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    return this.tagName === "INPUT" ? new DOMRect(0, 780, 200, 32) : new DOMRect(0, 760, 400, 60)
  })
  render(<Name onSave={vi.fn()} />)
  const field = screen.getByLabelText("Nome")
  await userEvent.click(field)
  expect(scroll).not.toHaveBeenCalled()
  await userEvent.type(field, " novo")
  expect(scroll.mock.contexts).toEqual([field])
  await userEvent.click(save()!)
  expect(scroll.mock.contexts, "o foco na própria barra não rola").toEqual([field])
  place.mockRestore()
})

it("descartar pelo teclado devolve o foco ao campo mudado", async () => {
  render(<Name onSave={vi.fn()} />)
  await userEvent.type(screen.getByLabelText("Nome"), " novo")
  screen.getByRole("button", { name: "Descartar mudanças" }).focus()
  await userEvent.keyboard("{Enter}")
  expect(screen.getByLabelText("Nome")).toHaveFocus()
})

it("fechar a aba com mudança não salva pede confirmação ao navegador", async () => {
  render(<Name onSave={vi.fn()} />)
  const closing = () => {
    const event = new Event("beforeunload", { cancelable: true })
    window.dispatchEvent(event)
    return event.defaultPrevented
  }
  expect(closing()).toBe(false)
  await userEvent.type(screen.getByLabelText("Nome"), " novo")
  expect(closing()).toBe(true)
  await userEvent.click(screen.getByRole("button", { name: "Descartar mudanças" }))
  expect(closing()).toBe(false)
})

it("sem o campo de antes, o foco fica no próprio formulário", async () => {
  function Extra() {
    const [on, setOn] = useState(false)
    const [text, setText] = useState("")
    return (
      <DraftForm
        aria-label="Regras"
        changed={on}
        pending={false}
        onSave={vi.fn()}
        onDiscard={() => {
          setOn(false)
          setText("")
        }}
      >
        <button type="button" onClick={() => setOn(true)}>
          Ligar
        </button>
        {on && <input aria-label="Detalhe" value={text} onChange={(e) => setText(e.target.value)} />}
      </DraftForm>
    )
  }
  render(<Extra />)
  await userEvent.click(screen.getByRole("button", { name: "Ligar" }))
  await userEvent.type(screen.getByLabelText("Detalhe"), "x")
  await userEvent.click(screen.getByRole("button", { name: "Descartar mudanças" }))
  expect(screen.getByRole("form", { name: "Regras" })).toHaveFocus()
})
