import { useEffect, useRef, type ComponentProps, type ReactNode } from "react"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { cn } from "@/lib/utils"

/** Quem navega por teclado não perde o campo atrás da barra: a tela rola até ele aparecer. */
function uncover(field: Element | null, bar: HTMLElement | null) {
  if (!field || !bar || bar.contains(field) || !bar.parentElement?.contains(field)) return
  if (field.getBoundingClientRect().bottom > bar.getBoundingClientRect().top) field.scrollIntoView({ block: "center" })
}

/**
 * Opções que se salvam juntas. O que muda é um rascunho: a barra com Salvar e
 * Descartar mudanças acompanha a rolagem até a pessoa escolher um dos dois.
 */
export function DraftForm({
  changed,
  pending,
  invalid = false,
  effect,
  idle,
  onSave,
  onDiscard,
  className,
  children,
  ...props
}: Omit<ComponentProps<"form">, "onSubmit"> & {
  changed: boolean
  pending: boolean
  /** O rascunho ainda não pode ser salvo. */
  invalid?: boolean
  /** O que salvar vai causar, acima dos botões. */
  effect?: ReactNode
  /** A ação de quando nada mudou, no lugar da barra. */
  idle?: ReactNode
  onSave: () => void
  onDiscard: () => void
}) {
  const ready = changed && !invalid && !pending
  const bar = useRef<HTMLDivElement>(null)
  // A barra pode surgir em cima do campo que acabou de mudar.
  useEffect(() => {
    if (changed) uncover(document.activeElement, bar.current)
  }, [changed])
  return (
    <form
      onFocus={(e) => uncover(e.target, bar.current)}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) onSave()
      }}
      {...props}
    >
      <div className={cn("flex flex-col gap-3", className)}>{children}</div>
      {changed ? (
        <div
          ref={bar}
          className="sticky bottom-0 z-10 -mx-1 -mt-px flex flex-col gap-3 border-t border-border bg-background px-1 py-3"
        >
          {effect}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready}>
              {pending && <Spinner data-icon="inline-start" />}
              Salvar
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={pending}
              onClick={onDiscard}
            >
              Descartar mudanças
            </Button>
          </div>
        </div>
      ) : (
        idle && <div className="mt-3 flex flex-wrap gap-2">{idle}</div>
      )}
    </form>
  )
}
