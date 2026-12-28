import { useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type Ref } from "react"

import { ConfirmDialog } from "./confirm-delete-button"
import { holdDraft, leaveDrafts } from "./leave-drafts"
import { opensKeyboard } from "./opens-keyboard"

interface Answer {
  leave: () => void
  stay: () => void
}

interface DraftGuardProps {
  changed: boolean
  onDiscard?: () => void
  /** Tira o rascunho da guarda na hora, sem esperar a tela se redesenhar. */
  release?: Ref<() => void>
}

/** Protege um rascunho de sumir em silêncio: quem sai dele, ou fecha a aba, confirma antes. */
export function DraftGuard({ changed, onDiscard, release }: DraftGuardProps) {
  const place = useRef<HTMLSpanElement>(null)
  const [answer, setAnswer] = useState<Answer | null>(null)
  const discard = useRef(onDiscard)
  const drop = useRef(() => {})
  const stayed = useRef(false)
  const back = useLastFocus(place)
  useLayoutEffect(() => {
    discard.current = onDiscard
  })
  useLayoutEffect(() => {
    if (!changed) return
    drop.current = holdDraft({
      place: () => place.current,
      ask: (to) => {
        stayed.current = true
        setAnswer(to)
      },
      discard: () => discard.current?.(),
    })
    return () => drop.current()
  }, [changed])
  useImperativeHandle(release, () => () => drop.current(), [])
  return (
    <>
      <span ref={place} hidden />
      <ConfirmDialog
        open={answer !== null}
        onOpenChange={(open) => {
          if (open) return
          answer?.stay()
          setAnswer(null)
        }}
        title="Descartar as mudanças?"
        description="O que você mudou e não salvou será perdido."
        confirmLabel="Descartar"
        onConfirm={() => {
          stayed.current = false
          setAnswer(null)
          answer?.leave()
        }}
        // Quem fica volta ao campo em que escrevia, e não ao botão por onde ia sair.
        finalFocus={() => (stayed.current ? back() : true)}
      />
    </>
  )
}

/** Para onde o foco volta: o último campo em volta do rascunho, menos onde isso abriria o teclado. */
function useLastFocus(place: { current: HTMLElement | null }) {
  const last = useRef<HTMLElement | null>(null)
  useEffect(() => {
    const around = place.current?.parentElement
    if (around?.contains(document.activeElement)) last.current = document.activeElement as HTMLElement
    const note = (e: FocusEvent) => {
      last.current = e.target as HTMLElement
    }
    around?.addEventListener("focusin", note)
    return () => around?.removeEventListener("focusin", note)
  }, [place])
  return () => {
    const el = last.current
    if (!el?.isConnected || el.matches(":disabled")) return true
    return opensKeyboard(el) ? false : el
  }
}

export interface FormGuardHandle {
  /** O que está escrito já foi salvo, ou vai junto com quem sai: ninguém pergunta mais por ele. */
  release: () => void
  /** O Cancelar do próprio formulário: só pergunta se um texto longo se perderia. */
  cancel: (go: () => void) => void
}

/** Daqui em diante, um texto escrito é trabalho que não se perde com um clique. */
const LONG_TEXT = 80

const textOf = (value: unknown) => JSON.stringify(value)

/**
 * A guarda de um formulário de criar ou editar um item, que recomeça do zero a cada
 * abertura. `value` é só o que a pessoa escreve ou escolhe: o que se preenche sozinho
 * não conta. Fica no topo do formulário, e nada daqui sai da memória da página.
 */
export function FormGuard({ ref, value, long = "" }: { ref?: Ref<FormGuardHandle>; value: unknown; long?: string }) {
  const [first] = useState({ value: textOf(value), long })
  const [saved, setSaved] = useState("")
  const drop = useRef<() => void>(null)
  const now = textOf(value)
  const changed = now !== first.value && now !== saved
  const wrote = long !== first.long && long.trim().length >= LONG_TEXT
  useImperativeHandle(ref, () => {
    const release = () => {
      drop.current?.()
      setSaved(now)
    }
    return {
      release,
      cancel: (go) => {
        if (!wrote) release()
        leaveDrafts(go, { within: place.current?.parentElement })
      },
    }
  }, [now, wrote])
  const place = useRef<HTMLSpanElement>(null)
  return (
    <>
      <span ref={place} hidden />
      <DraftGuard changed={changed} release={drop} />
    </>
  )
}
