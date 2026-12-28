import { act, renderHook } from "@testing-library/react"
import { beforeEach, expect, it, vi } from "vitest"

import { rememberLink, type AppLink } from "@/lib/session-link"
import { OWNER_CAN } from "@/test/render"
import { toSandboxViews, type SessionView } from "./model"
import { useSessionLink } from "./use-session-link"

const toast = vi.hoisted(() => ({ info: vi.fn(), error: vi.fn() }))
vi.mock("sonner", () => ({ toast }))

const onWatch = vi.fn(() => true)
const onReceive = vi.fn(() => true)
const onDivided = vi.fn(() => true)
const onSettings = vi.fn(() => true)
const onHome = vi.fn(() => true)
const others = { onWatch, onReceive, onDivided, onSettings, onHome }
const session = (name: string) => ({ name, lastActivity: "2026-01-01T00:00:00Z", attached: 0 })
const sandboxes = toSandboxViews(
  [
    { id: "sbx-1", can: OWNER_CAN.sandbox, sessions: [session("a"), session("b")] },
    { id: "sbx-2", can: OWNER_CAN.sandbox, sessions: [] },
    { id: "sbx-3", title: "Relatório", ownerName: "Bia", can: ["sandbox:view"], sessions: [] },
  ] as never,
  {},
  new Date()
)

beforeEach(() => {
  sessionStorage.clear()
  window.history.replaceState(null, "", "/")
  vi.clearAllMocks()
})

function open(hash: string) {
  rememberLink(hash)
  const onOpen = vi.fn<(s: SessionView) => boolean>(() => true)
  const props = { sandboxes, focused: null, onOpen, ...others }
  const view = renderHook((p: { ready: boolean }) => useSessionLink({ ...props, ...p }), {
    initialProps: { ready: false },
  })
  expect(onOpen).not.toHaveBeenCalled()
  view.rerender({ ready: true })
  return onOpen
}

it("abre a sessão pedida, ou a primeira da sandbox", () => {
  expect(open("#/sandbox/sbx-1/b").mock.calls[0][0].name).toBe("b")
  expect(open("#/sandbox/sbx-1").mock.calls[0][0].name).toBe("a")
})

it("explica quando não há o que abrir", () => {
  expect(open("#/sandbox/sbx-2")).not.toHaveBeenCalled()
  expect(toast.info).toHaveBeenCalledOnce()
  expect(open("#/sandbox/sbx-9")).not.toHaveBeenCalled()
  expect(toast.error).toHaveBeenCalledOnce()
})

it("diz que só o dono abre a sandbox de outra pessoa", () => {
  expect(open("#/sandbox/sbx-3/a")).not.toHaveBeenCalled()
  expect(toast.info).toHaveBeenCalledWith("Só Bia abre Relatório", expect.anything())
})

it("segue um endereço novo e mostra o da sessão em foco", () => {
  const onOpen = open("")
  act(() => {
    window.history.replaceState(null, "", "#/sandbox/sbx-1/b")
    window.dispatchEvent(new HashChangeEvent("hashchange"))
  })
  expect(onOpen).toHaveBeenCalledOnce()
  const { rerender } = renderHook(
    ({ focused }: { focused: { sandboxId: string; name: string } | null }) =>
      useSessionLink({ ready: true, sandboxes, focused, onOpen, ...others }),
    { initialProps: { focused: { sandboxId: "sbx-1", name: "a" } as { sandboxId: string; name: string } | null } }
  )
  expect(window.location.hash).toBe("#/sandbox/sbx-1/a")
  rerender({ focused: null })
  expect(window.location.hash).toBe("")
})

it("abre a tarefa dividida do endereço", () => {
  expect(open("#/dividida/spl-abc123")).not.toHaveBeenCalled()
  expect(onDivided).toHaveBeenCalledExactlyOnceWith("spl-abc123")
})

it("abre o convite do endereço, mesmo sem nenhuma sandbox", () => {
  expect(open("#/compartilhada/shrabc123")).not.toHaveBeenCalled()
  expect(onWatch).toHaveBeenCalledExactlyOnceWith("shrabc123")
  expect(toast.error).not.toHaveBeenCalled()
})

it("abre o trabalho oferecido do endereço", () => {
  expect(open("#/recebida/hof-abc123")).not.toHaveBeenCalled()
  expect(onReceive).toHaveBeenCalledExactlyOnceWith("hof-abc123")
  expect(toast.error).not.toHaveBeenCalled()
})

it("quem desiste de sair fica com o endereço da tela em que está", async () => {
  const onOpen = vi.fn(() => false)
  const focused = { sandboxId: "sbx-1", name: "a" }
  renderHook(() => useSessionLink({ ready: true, sandboxes, focused, onOpen, ...others }))
  await act(async () => {
    window.history.replaceState(null, "", "#/sandbox/sbx-1/b")
    window.dispatchEvent(new HashChangeEvent("hashchange"))
  })
  expect(onOpen).toHaveBeenCalledOnce()
  expect(window.location.hash).toBe("#/sandbox/sbx-1/a")
})

it("abre a seção do endereço sem esperar as sandboxes", () => {
  rememberLink("#/configuracoes/security")
  renderHook(() => useSessionLink({ ready: false, sandboxes: [], focused: null, onOpen: vi.fn(() => true), ...others }))
  expect(onSettings).toHaveBeenCalledExactlyOnceWith("security")
})

it("só o que passa pelas configurações fica no histórico", () => {
  const push = vi.spyOn(window.history, "pushState")
  const { rerender } = renderHook(
    ({ focused }: { focused: AppLink | null }) =>
      useSessionLink({ ready: true, sandboxes, focused, onOpen: vi.fn(() => true), ...others }),
    { initialProps: { focused: { sandboxId: "sbx-1", name: "a" } as AppLink | null } }
  )
  rerender({ focused: { sandboxId: "sbx-1", name: "b" } })
  expect(push).not.toHaveBeenCalled()
  rerender({ focused: { section: "teams" } })
  rerender({ focused: { section: "security" } })
  rerender({ focused: null })
  expect(push.mock.calls.map((c) => c[2])).toEqual(["#/configuracoes/teams", "#/configuracoes/security", "/"])
  push.mockRestore()
})
