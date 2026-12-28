import { useRef, useState } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, expect, it, vi } from "vitest"

import { Button } from "@/components/ui/button"
import { asksOnUnload } from "@/test/drafts"
import { renderWithQuery } from "@/test/render"
import { FormGuard, type FormGuardHandle } from "./draft-guard"
import { DraftPopover } from "./draft-popover"

const LONG = "Um texto que levou tempo para escrever e que ninguém quer perder com um clique errado no botão ao lado."
const secret = "segredo-que-ninguem-ve"

afterEach(() => vi.unstubAllGlobals())

function Form({ onClose = () => {} }: { onClose?: () => void }) {
  const guard = useRef<FormGuardHandle>(null)
  const [name, setName] = useState("antes")
  const [text, setText] = useState("")
  const [token, setToken] = useState("")
  return (
    <form aria-label="Item">
      <FormGuard ref={guard} value={[name, text, token]} long={text} />
      <input aria-label="Nome" value={name} onChange={(e) => setName(e.target.value)} />
      <textarea aria-label="Texto" value={text} onChange={(e) => setText(e.target.value)} />
      <input aria-label="Token" type="password" value={token} onChange={(e) => setToken(e.target.value)} />
      <Button onClick={() => guard.current?.release()}>Salvou</Button>
      <Button onClick={() => guard.current?.cancel(onClose)}>Cancelar</Button>
    </form>
  )
}

function InPopover() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <DraftPopover open={open} onOpenChange={setOpen} trigger={<button>Abrir</button>} aria-label="Editar">
        <Form />
      </DraftPopover>
      <button>Fora</button>
    </>
  )
}

const field = (name: string) => screen.getByLabelText(name)
const question = () => screen.findByRole("alertdialog", { name: "Descartar as mudanças?" })
const answer = async (name: string) => {
  await userEvent.click(within(await question()).getByRole("button", { name }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
}

it("só guarda a aba enquanto há mudança de verdade", async () => {
  const { unmount } = renderWithQuery(<Form />)
  expect(asksOnUnload(), "nada mudou").toBe(false)
  await userEvent.type(field("Nome"), "x")
  expect(asksOnUnload()).toBe(true)
  await userEvent.type(field("Nome"), "{Backspace}")
  expect(asksOnUnload(), "voltou ao que era").toBe(false)
  await userEvent.type(field("Nome"), "x")
  await userEvent.click(screen.getByRole("button", { name: "Salvou" }))
  expect(asksOnUnload(), "já salvo").toBe(false)
  await userEvent.type(field("Nome"), "y")
  expect(asksOnUnload(), "mudou depois de salvar").toBe(true)
  unmount()
  expect(asksOnUnload(), "saiu da tela").toBe(false)
})

it("no popover, Esc e o clique fora perguntam, e quem fica volta ao campo com tudo", async () => {
  renderWithQuery(<InPopover />)
  await userEvent.click(screen.getByRole("button", { name: "Abrir" }))
  await userEvent.type(await screen.findByLabelText("Nome"), " e depois")
  await userEvent.keyboard("{Escape}")
  await answer("Cancelar")
  expect(field("Nome")).toHaveValue("antes e depois")
  await waitFor(() => expect(field("Nome")).toHaveFocus())
  await userEvent.click(document.body)
  await answer("Cancelar")
  expect(field("Nome")).toHaveValue("antes e depois")
  await userEvent.keyboard("{Escape}")
  await answer("Descartar")
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Editar" })).toBeNull())
  // Aberto de novo e intocado, fecha sem perguntar.
  await userEvent.click(screen.getByRole("button", { name: "Abrir" }))
  await screen.findByLabelText("Nome")
  await userEvent.keyboard("{Escape}")
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Editar" })).toBeNull())
  expect(screen.queryByRole("alertdialog")).toBeNull()
})

it("num toque, ficar não reabre o teclado", async () => {
  renderWithQuery(<InPopover />)
  await userEvent.click(screen.getByRole("button", { name: "Abrir" }))
  await userEvent.type(await screen.findByLabelText("Nome"), "x")
  vi.stubGlobal("matchMedia", () => ({ matches: true }))
  await userEvent.keyboard("{Escape}")
  await answer("Cancelar")
  expect(field("Nome")).toHaveValue("antesx")
  await new Promise((done) => setTimeout(done, 50)) // a devolução vem um passo depois
  expect(field("Nome")).not.toHaveFocus()
})

it("Cancelar pergunta por um texto longo, e só por ele", async () => {
  const onClose = vi.fn()
  renderWithQuery(<Form onClose={onClose} />)
  await userEvent.type(field("Nome"), "x")
  await userEvent.type(field("Texto"), "curto")
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(onClose).toHaveBeenCalledOnce()
  await userEvent.clear(field("Texto"))
  await userEvent.type(field("Texto"), LONG)
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await answer("Cancelar")
  expect(onClose).toHaveBeenCalledOnce()
  expect(field("Texto")).toHaveValue(LONG)
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await answer("Descartar")
  expect(onClose).toHaveBeenCalledTimes(2)
})

it("um segredo conta como mudança, mas não vai a lugar nenhum", async () => {
  const log = vi.spyOn(console, "log")
  const stored = vi.spyOn(Storage.prototype, "setItem")
  renderWithQuery(<InPopover />)
  await userEvent.click(screen.getByRole("button", { name: "Abrir" }))
  await userEvent.type(await screen.findByLabelText("Token"), secret)
  await userEvent.keyboard("{Escape}")
  expect(await question()).not.toHaveTextContent(secret)
  expect(document.body.textContent).not.toContain(secret)
  expect(window.location.href).not.toContain(secret)
  expect(JSON.stringify([log.mock.calls, stored.mock.calls])).not.toContain(secret)
})
