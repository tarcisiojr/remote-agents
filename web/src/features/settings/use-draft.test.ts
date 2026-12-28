import { act, renderHook } from "@testing-library/react"
import { expect, it } from "vitest"

import { useDraft } from "./use-draft"

const open = (saved: { a: number; b: number }) =>
  renderHook(({ saved }) => useDraft(saved), { initialProps: { saved } })

it("a gravação da própria pessoa não parece de outra, mesmo que a releitura chegue depois de outra mudança", () => {
  const { result, rerender } = open({ a: 1, b: 1 })
  act(() => result.current.set({ a: 2 }))
  expect(result.current.form.changed).toBe(true)
  act(() => result.current.accepted())
  expect(result.current.form.changed).toBe(false)

  act(() => result.current.set({ b: 5 }))
  rerender({ saved: { a: 2, b: 1 } })
  expect(result.current.draft).toEqual({ a: 2, b: 5 })
  expect(result.current.form).toMatchObject({ changed: true, replaced: false })
  // Já é o que vale: a próxima mudança é mesmo de outra pessoa.
  rerender({ saved: { a: 3, b: 1 } })
  expect(result.current.draft).toEqual({ a: 3, b: 1 })
  expect(result.current.lost).toEqual({ b: 5 })
  act(() => result.current.form.onSeen())
  expect(result.current.lost).toBeNull()
})

it("o que o servidor ajustou ao gravar não é de outra pessoa", () => {
  const { result, rerender } = open({ a: 1, b: 1 })
  act(() => result.current.set({ a: 200 }))
  act(() => result.current.accepted())
  rerender({ saved: { a: 100, b: 1 } })
  expect(result.current.draft).toEqual({ a: 100, b: 1 })
  expect(result.current.form).toMatchObject({ changed: false, replaced: false })
})

it("uma mudança de outra pessoa só avisa quem perdeu alguma coisa", () => {
  const { result, rerender } = open({ a: 1, b: 1 })
  rerender({ saved: { a: 2, b: 1 } })
  expect(result.current.form.replaced).toBe(false)
  act(() => result.current.set({ a: 9 }))
  rerender({ saved: { a: 9, b: 1 } })
  expect(result.current.form.replaced).toBe(false)
  act(() => result.current.set({ a: 4 }))
  rerender({ saved: { a: 9, b: 2 } })
  expect(result.current.form.replaced).toBe(true)
  // Outra mudança antes do "Entendi" não apaga o aviso.
  rerender({ saved: { a: 9, b: 3 } })
  expect(result.current.lost).toEqual({ a: 4 })
})

it("o segundo conflito mantém o texto perdido no primeiro, até a resposta ou outro texto", () => {
  const { result, rerender } = renderHook(({ saved }) => useDraft(saved), {
    initialProps: { saved: { on: false, text: "a" } },
  })
  act(() => result.current.set({ text: "lista longa" }))
  rerender({ saved: { on: false, text: "b" } })
  expect(result.current.lost).toEqual({ text: "lista longa" })
  act(() => result.current.set({ on: true }))
  rerender({ saved: { on: false, text: "c" } })
  expect(result.current.lost).toEqual({ on: true, text: "lista longa" })
  act(() => result.current.set({ text: "" }))
  rerender({ saved: { on: false, text: "d" } })
  expect(result.current.lost, "esvaziado, não há outro texto a copiar").toEqual({ on: true, text: "lista longa" })
  act(() => result.current.set({ text: "outra lista" }))
  rerender({ saved: { on: false, text: "e" } })
  expect(result.current.lost).toEqual({ on: true, text: "outra lista" })
  act(() => result.current.form.onSeen())
  expect(result.current.lost).toBeNull()
})
