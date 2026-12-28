/** Um rascunho na tela, com mudança que ninguém salvou. */
export interface OpenDraft {
  /** Onde ele está na página. */
  place: () => Element | null
  /** Pergunta se a pessoa quer perdê-lo. */
  ask: (answer: { leave: () => void; stay: () => void }) => void
  discard: () => void
}

const open = new Set<OpenDraft>()

/** O navegador faz a própria pergunta a quem fecha a aba ou volta para outra página. */
const onUnload = (e: BeforeUnloadEvent) => e.preventDefault()

/** Registra um rascunho com mudança; devolve como tirá-lo. */
export function holdDraft(draft: OpenDraft) {
  open.add(draft)
  window.addEventListener("beforeunload", onUnload)
  return () => {
    open.delete(draft)
    if (open.size === 0) window.removeEventListener("beforeunload", onUnload)
  }
}

/** Como `leaveDrafts`, dizendo se a pessoa foi. */
export function goLeavingDrafts(go: () => void) {
  return new Promise<boolean>((went) =>
    leaveDrafts(
      () => {
        go()
        went(true)
      },
      { stay: () => went(false) }
    )
  )
}

/**
 * Faz o que tiraria da tela rascunhos não salvos, perguntando antes se há algum.
 * `within` limita aos de uma parte da página; `stay` diz que a pessoa ficou.
 */
export function leaveDrafts(go: () => void, { within, stay }: { within?: Element | null; stay?: () => void } = {}) {
  const lost = [...open].filter((draft) => !within || within.contains(draft.place()))
  if (lost.length === 0) return go()
  let left = false
  lost[0].ask({
    leave: () => {
      left = true
      lost.forEach((draft) => draft.discard())
      go()
    },
    // O diálogo também avisa que fechou depois do sim.
    stay: () => {
      if (!left) stay?.()
    },
  })
}
