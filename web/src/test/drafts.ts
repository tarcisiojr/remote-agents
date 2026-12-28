import { act, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import type { QueryClient } from "@tanstack/react-query"
import { expect, vi } from "vitest"

import { leaveDrafts } from "@/features/settings/leave-drafts"
import { ApiError } from "@/lib/api/types"

/** Os controles do formulário que ainda aceitam um clique ou texto, pelo nome. */
export const unlocked = (form: HTMLElement) =>
  [...form.querySelectorAll("input:not([type=hidden]), textarea, button")]
    .filter((el) => !el.matches(":disabled") && el.getAttribute("aria-disabled") !== "true")
    .map((el) => el.getAttribute("aria-label") || el.textContent || el.outerHTML)

/** Uma gravação que só termina quando o teste manda. */
export function held() {
  let finish = () => {}
  const write = vi.fn(() => new Promise<void>((resolve) => (finish = resolve)))
  return { write, finish: () => act(async () => finish()) }
}

/** A recusa do servidor a quem grava por cima do que não viu. */
export const revisionChanged = () => new ApiError(409, "revision_changed", "estas opções mudaram desde que você as leu")

/** Relê tudo e espera a tela mostrar o resultado, até o de uma leitura que falha. */
export const reread = (client: QueryClient) =>
  act(async () => {
    await client.invalidateQueries()
    // Quem observa uma consulta só fica sabendo no próximo giro.
    await new Promise((resolve) => setTimeout(resolve))
  })

/** Se fechar a aba agora levaria a pergunta do navegador. */
export const asksOnUnload = () => !window.dispatchEvent(new Event("beforeunload", { cancelable: true }))

/** Quem sai com mudança não salva é perguntado, pode ficar, e só sai depois do sim. */
export async function expectGuarded() {
  const go = vi.fn()
  const answer = async (name: string) => {
    act(() => leaveDrafts(go))
    expect(go).not.toHaveBeenCalled()
    const dialog = await screen.findByRole("alertdialog", { name: "Descartar as mudanças?" })
    await userEvent.click(within(dialog).getByRole("button", { name }))
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  }
  await answer("Cancelar")
  expect(go).not.toHaveBeenCalled()
  await answer("Descartar")
  expect(go).toHaveBeenCalledOnce()
}

/** Diz que sim à pergunta de descartar, e espera ela sair da tela. */
export async function discard() {
  const dialog = await screen.findByRole("alertdialog", { name: "Descartar as mudanças?" })
  await userEvent.click(within(dialog).getByRole("button", { name: "Descartar" }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
}
