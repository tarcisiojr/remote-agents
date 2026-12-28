import { useState } from "react"

const sameText = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

interface State<T> {
  draft: T
  base: T
  /** O que a pessoa acabou de gravar, até a releitura o mostrar salvo. */
  mine: T | null
  /** O que a pessoa tinha mudado, e a gravação de outra desfez. */
  lost: Partial<T> | null
}

/**
 * O rascunho de algo salvo. Ele recomeça quando o salvo muda, para ninguém
 * gravar por cima do que não viu; se foi outra pessoa e isso desfez mudanças,
 * `replaced` manda dizer. `same` compara o que vale, e não como está escrito.
 */
export function useDraft<T>(saved: T, same: (draft: T, saved: T) => boolean = sameText) {
  const fresh: State<T> = { draft: saved, base: saved, mine: null, lost: null }
  const [state, setState] = useState(fresh)
  let now = state
  if (!sameText(state.base, saved)) {
    now = follow(state, fresh, same)
    setState(now)
  }
  return {
    draft: now.draft,
    set: (to: Partial<T>) => setState((s) => ({ ...s, draft: { ...s.draft, ...to } })),
    /** A gravação deu certo: a próxima mudança do que está salvo é a da própria pessoa. */
    accepted: () => setState((s) => ({ ...s, mine: s.draft, lost: null })),
    /** Só os campos mudados e não salvos, até a pessoa responder ao aviso. */
    lost: now.lost,
    /** Para o DraftForm. */
    form: {
      // O que acabou de ser gravado não espera a releitura para deixar de ser um rascunho.
      changed: now.draft !== now.mine && !same(now.draft, saved),
      replaced: now.lost !== null,
      onDiscard: () => setState(fresh),
      onSeen: () => setState((s) => ({ ...s, lost: null })),
    },
  }
}

/** O rascunho depois que o salvo mudou. */
function follow<T>(state: State<T>, fresh: State<T>, same: (draft: T, saved: T) => boolean): State<T> {
  const { draft, base, mine, lost } = state
  const saved = fresh.base
  // Nada foi escrito depois de gravar: o que mudou é a gravação, mesmo que o servidor a tenha ajustado.
  if (draft === mine) return fresh
  // A releitura da gravação chegou tarde, e a pessoa já mudava outra coisa.
  if (mine && same(mine, saved)) return { draft, base: saved, mine: null, lost }
  if (same(draft, base) || same(draft, saved)) return { ...fresh, lost }
  // O que se perdeu antes, e a pessoa ainda não respondeu, só sai para dar lugar a outro texto.
  return { ...fresh, lost: { ...lost, ...changes(draft, base, same) } }
}

/** Os campos que a pessoa mudou, menos os que ela esvaziou: neles não há o que copiar. */
function changes<T>(draft: T, base: T, same: (a: T, b: T) => boolean): Partial<T> {
  const changed: Partial<T> = {}
  for (const key in draft) {
    const value = draft[key]
    const empty = value === "" || (Array.isArray(value) && value.length === 0)
    if (!empty && !same({ ...base, [key]: value }, base)) changed[key] = value
  }
  return changed
}
