import { expect, it, vi } from "vitest"

import { holdDraft, leaveDrafts } from "./leave-drafts"

function draft(place: Element | null = null) {
  const held = { ask: vi.fn(), discard: vi.fn() }
  return { ...held, drop: holdDraft({ place: () => place, ...held }) }
}

it("sem rascunho, sai direto", () => {
  const go = vi.fn()
  leaveDrafts(go)
  expect(go).toHaveBeenCalledOnce()
})

it("depois do sim, descarta todos e sai, sem dizer que a pessoa ficou", () => {
  const [a, b] = [draft(), draft()]
  const [go, stay] = [vi.fn(), vi.fn()]
  leaveDrafts(go, { stay })
  expect(a.ask).toHaveBeenCalledOnce()
  expect(b.ask, "uma pergunta só").not.toHaveBeenCalled()
  const answer = a.ask.mock.calls[0][0]
  answer.leave()
  // O diálogo também avisa que fechou.
  answer.stay()
  expect(a.discard).toHaveBeenCalledOnce()
  expect(b.discard).toHaveBeenCalledOnce()
  expect(a.discard.mock.invocationCallOrder[0]).toBeLessThan(go.mock.invocationCallOrder[0])
  expect(go).toHaveBeenCalledOnce()
  expect(stay).not.toHaveBeenCalled()
  a.drop()
  b.drop()
})

it("quem fica não perde nada, e quem chamou fica sabendo", () => {
  const a = draft()
  const [go, stay] = [vi.fn(), vi.fn()]
  leaveDrafts(go, { stay })
  a.ask.mock.calls[0][0].stay()
  expect(stay).toHaveBeenCalledOnce()
  expect(a.discard).not.toHaveBeenCalled()
  expect(go).not.toHaveBeenCalled()
  a.drop()
})

it("`within` só pergunta pelos daquela parte da página", () => {
  const [part, inside] = [document.createElement("div"), document.createElement("span")]
  part.append(inside)
  const out = draft(document.createElement("span"))
  const go = vi.fn()
  leaveDrafts(go, { within: part })
  expect(go).toHaveBeenCalledOnce()
  const mine = draft(inside)
  leaveDrafts(go, { within: part })
  expect(mine.ask).toHaveBeenCalledOnce()
  expect(out.ask).not.toHaveBeenCalled()
  out.drop()
  mine.drop()
})
