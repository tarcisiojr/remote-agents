import type { ComponentProps, ReactNode } from "react"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { cn } from "@/lib/utils"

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
  return (
    <form
      // Quem navega por teclado não perde o campo atrás da barra.
      className={cn(changed && "[&_button]:scroll-mb-36 [&_input]:scroll-mb-36 [&_textarea]:scroll-mb-36")}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) onSave()
      }}
      {...props}
    >
      <div className={cn("flex flex-col gap-3", className)}>{children}</div>
      {changed ? (
        <div className="sticky bottom-0 z-10 -mx-1 -mt-px flex flex-col gap-3 border-t border-border bg-background px-1 py-3">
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
