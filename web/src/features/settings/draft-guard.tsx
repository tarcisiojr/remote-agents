import { useEffect, useLayoutEffect, useRef, useState } from "react"

import { ConfirmDialog } from "./confirm-delete-button"
import { holdDraft } from "./leave-drafts"

/** Protege um rascunho de sumir em silêncio: quem sai dele, ou fecha a aba, confirma antes. */
export function DraftGuard({ changed, onDiscard }: { changed: boolean; onDiscard?: () => void }) {
  const place = useRef<HTMLSpanElement>(null)
  const [answer, setAnswer] = useState<{ leave: () => void; stay: () => void } | null>(null)
  const discard = useRef(onDiscard)
  useLayoutEffect(() => {
    discard.current = onDiscard
  })
  useLayoutEffect(() => {
    if (!changed) return
    return holdDraft({ place: () => place.current, ask: setAnswer, discard: () => discard.current?.() })
  }, [changed])
  useEffect(() => {
    if (!changed) return
    const onClose = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener("beforeunload", onClose)
    return () => window.removeEventListener("beforeunload", onClose)
  }, [changed])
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
          setAnswer(null)
          answer?.leave()
        }}
      />
    </>
  )
}
