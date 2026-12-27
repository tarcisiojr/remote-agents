import { useState } from "react"

const sameText = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

/**
 * O rascunho de algo salvo. Ele recomeça quando o salvo muda, para ninguém
 * gravar por cima do que não viu; se foi outra pessoa e isso desfez mudanças,
 * `replaced` manda dizer. `same` compara o que vale, e não como está escrito.
 */
export function useDraft<T>(saved: T, same: (draft: T, saved: T) => boolean = sameText) {
  const fresh = { draft: saved, base: saved, own: false, replaced: false }
  const [state, setState] = useState(fresh)
  let now = state
  if (!sameText(state.base, saved)) {
    const lost = !state.own && !same(state.draft, state.base) && !same(state.draft, saved)
    now = { ...fresh, replaced: lost || (state.replaced && !state.own) }
    setState(now)
  }
  return {
    draft: now.draft,
    set: (to: Partial<T>) => setState((s) => ({ ...s, own: false, draft: { ...s.draft, ...to } })),
    /** A gravação deu certo: a próxima mudança do que está salvo é a da própria pessoa. */
    accepted: () => setState((s) => ({ ...s, own: true, replaced: false })),
    /** Para o DraftForm. */
    form: {
      changed: !same(now.draft, saved),
      replaced: now.replaced,
      onDiscard: () => setState(fresh),
      onSeen: () => setState((s) => ({ ...s, replaced: false })),
    },
  }
}
