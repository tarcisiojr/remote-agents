import { useEffect, useRef, useState } from "react"
import { toast } from "sonner"

import { allows } from "@/lib/permissions"
import { pendingSettings, rememberLink, sessionHash, takeLink, type AppLink } from "@/lib/session-link"
import type { SandboxView, SessionView } from "./model"

/** Se a tela mudou: `false` diz que a pessoa preferiu ficar, para não perder um rascunho. */
type Went = boolean | Promise<boolean>

interface Options {
  /** A lista de sandboxes já chegou. */
  ready: boolean
  sandboxes: SandboxView[]
  /** O que está na tela, refletido no endereço. */
  focused: AppLink | null
  onOpen: (session: SessionView) => Went
  /** O endereço é o de um convite. */
  onWatch: (shareId: string) => Went
  /** O endereço é o de um trabalho oferecido. */
  onReceive: (handoffId: string) => Went
  /** O endereço é o de uma tarefa dividida. */
  onDivided: (splitId: string) => Went
  /** O endereço é o de uma seção das configurações. */
  onSettings: (section: string) => Went
  /** A pessoa voltou, no navegador, a antes de qualquer endereço. */
  onHome: () => Went
}

function showHash(hash: string, { keep = false } = {}) {
  if (window.location.hash === hash) return
  const url = hash || window.location.pathname
  if (keep) window.history.pushState(null, "", url)
  else window.history.replaceState(null, "", url)
}

/** Abre o que o endereço pede e mantém nele o que está na tela. */
export function useSessionLink({
  ready,
  sandboxes,
  focused,
  onOpen,
  onWatch,
  onReceive,
  onDivided,
  onSettings,
  onHome,
}: Options) {
  const hash = focused ? sessionHash(focused) : ""
  const settings = focused !== null && "section" in focused
  // A tela vai mudar porque o endereço mudou: ele já está no histórico.
  const following = useRef(false)
  // Muda quando a tela do endereço chega, que pode ser a mesma de antes.
  const [arrivals, setArrivals] = useState(0)
  const settle = async (going: Went) => {
    if (await going) {
      setArrivals((n) => n + 1)
      return
    }
    // Quem fica volta ao endereço da tela numa entrada nova: a que tentou abrir continua atrás dela.
    following.current = false
    showHash(hash, { keep: true })
  }
  const follow = useRef(() => {})
  useEffect(() => {
    follow.current = () => {
      // As configurações não dependem das sandboxes.
      const link = ready || pendingSettings() ? takeLink() : null
      if (!link) return
      following.current = true
      if ("shareId" in link) {
        void settle(onWatch(link.shareId))
        return
      }
      if ("handoffId" in link) {
        void settle(onReceive(link.handoffId))
        return
      }
      if ("splitId" in link) {
        void settle(onDivided(link.splitId))
        return
      }
      if ("section" in link) {
        void settle(onSettings(link.section))
        return
      }
      const sandbox = sandboxes.find((s) => s.id === link.sandboxId)
      const session = sandbox?.sessions.find((s) => s.name === link.name) ?? sandbox?.sessions[0]
      if (session) {
        void settle(onOpen(session))
        return
      }
      following.current = false
      showHash(hash)
      if (sandbox && !allows(sandbox, "sandbox:open"))
        toast.info(`Só ${sandbox.ownerName || "o dono"} abre ${sandbox.label}`, {
          description: "O terminal usa a conta e as variáveis de quem criou a sandbox.",
        })
      else if (sandbox)
        toast.info(`${sandbox.label} não tem sessão aberta`, {
          description: "Se ela estiver suspensa, retome para continuar a conversa.",
        })
      else toast.error("Sessão não encontrada", { description: "A sandbox foi apagada ou é de outra pessoa." })
    }
  })
  useEffect(() => follow.current(), [ready])
  const leave = useRef(() => {})
  useEffect(() => {
    leave.current = () => {
      if (!hash) return
      following.current = true
      void settle(onHome())
    }
  })
  useEffect(() => {
    const onHash = () => {
      if (!window.location.hash) {
        leave.current()
        return
      }
      rememberLink(window.location.hash)
      follow.current()
    }
    window.addEventListener("hashchange", onHash)
    return () => window.removeEventListener("hashchange", onHash)
  }, [])

  // Entrar nas configurações, trocar de seção e sair delas ficam no histórico, para o Voltar do navegador.
  const last = useRef<{ settings: boolean } | null>(null)
  useEffect(() => {
    if (!ready && !settings) return
    const keep = last.current !== null && !following.current && (settings || last.current.settings)
    last.current = { settings }
    following.current = false
    showHash(hash, { keep })
  }, [ready, hash, settings, arrivals])
}
