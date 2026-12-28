import { CopyIcon } from "lucide-react"
import { useEffect, useRef, type ComponentProps, type ReactNode, type RefObject } from "react"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { cn } from "@/lib/utils"
import { copyText } from "./copy-row"
import { DraftGuard } from "./draft-guard"
import { opensKeyboard } from "./opens-keyboard"

/** Quem navega por teclado não perde o campo atrás da barra: a tela rola até ele aparecer. */
function uncover(field: Element | null, bar: HTMLElement | null) {
  if (!field || !bar || bar.contains(field) || !bar.parentElement?.contains(field)) return
  if (field.getBoundingClientRect().bottom > bar.getBoundingClientRect().top) field.scrollIntoView({ block: "center" })
}

/** Sem um campo para onde voltar, quem usa teclado segue do próprio formulário. */
function focusWhole(form: HTMLElement) {
  form.tabIndex = -1
  form.focus({ preventScroll: true })
}

/**
 * Salvar e descartar tiram da tela o botão que tinha o foco, e salvar desabilita
 * os campos por um instante. O foco volta a onde a pessoa estava, ou ao último
 * campo dela, em vez de cair no começo da página.
 */
export function useKeptFocus(
  form: RefObject<HTMLFormElement | null>,
  bar: RefObject<HTMLElement | null>,
  settled: unknown[],
  pending: boolean
) {
  const last = useRef<HTMLElement | null>(null)
  const field = useRef<HTMLElement | null>(null)
  const held = useRef(false)
  useEffect(() => {
    const lost = !document.activeElement || document.activeElement === document.body
    if (pending || !held.current || !lost || !form.current) return
    const back = [last.current, field.current].find(
      (el) => el && form.current?.contains(el) && !el.matches(":disabled") && !opensKeyboard(el)
    )
    if (back) return back.focus()
    focusWhole(form.current)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- o que muda a barra vem de quem a desenha
  }, [pending, ...settled])
  return {
    onFocus: (target: HTMLElement) => {
      // Um diálogo aberto daqui fica fora do formulário, mas o evento dele também sobe.
      if (!form.current?.contains(target) || target === form.current) return
      held.current = true
      last.current = target
      if (!bar.current?.contains(target)) field.current = target
    },
    onBlur: (to: EventTarget | null) => {
      if (to instanceof Element && !form.current?.contains(to) && !to.closest("[role=alertdialog]")) {
        held.current = false
      }
    },
  }
}

/** O texto longo de um rascunho que se perdeu, para quem o escreveu copiar. Nunca um segredo. */
export interface LostText {
  /** O nome do campo. */
  what: string
  text: string
}

/** Outra pessoa salvou no meio: o rascunho recomeçou do que vale agora. */
export function ReplacedNote({ lost, onSeen }: { lost?: LostText | null; onSeen: () => void }) {
  return (
    <div role="status" className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
      <p className="max-w-[65ch] text-pretty">
        Outra pessoa salvou estas opções enquanto você mudava as suas. A tela mostra o que vale agora, e o que você
        tinha mudado não foi salvo.
      </p>
      {lost && (
        <div className="flex w-full min-w-0 flex-col gap-1.5">
          <p>O que você tinha em “{lost.what}”:</p>
          <pre
            tabIndex={0}
            aria-label={`O que você tinha em ${lost.what}`}
            className="max-h-32 overflow-auto rounded-md bg-muted px-2 py-1.5 font-mono text-xs break-words whitespace-pre-wrap outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
          >
            {lost.text || "(vazio)"}
          </pre>
        </div>
      )}
      {lost?.text && (
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="pointer-coarse:h-11"
          aria-label={`Copiar o que você tinha em ${lost.what}`}
          onClick={() => void copyText(lost.text, lost.what)}
        >
          <CopyIcon data-icon="inline-start" />
          Copiar
        </Button>
      )}
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={onSeen}>
        Entendi
      </Button>
    </div>
  )
}

/**
 * Opções que se salvam juntas. O que muda é um rascunho: a barra com Salvar e
 * Descartar mudanças acompanha a rolagem até a pessoa escolher um dos dois, e
 * sair sem escolher pergunta antes.
 */
export function DraftForm({
  changed,
  pending,
  invalid = false,
  replaced = false,
  lost,
  effect,
  idle,
  onSave,
  onDiscard,
  onSeen = () => {},
  className,
  children,
  ...props
}: Omit<ComponentProps<"form">, "onSubmit" | "ref"> & {
  changed: boolean
  pending: boolean
  /** O rascunho ainda não pode ser salvo. */
  invalid?: boolean
  /** O que outra pessoa salvou desfez o rascunho. */
  replaced?: boolean
  /** O texto longo que se perdeu nisso. */
  lost?: LostText | null
  /** O que salvar vai causar, acima dos botões. */
  effect?: ReactNode
  /** A ação de quando nada mudou, no lugar da barra. */
  idle?: ReactNode
  onSave: () => void
  onDiscard: () => void
  /** A pessoa leu que o rascunho recomeçou. */
  onSeen?: () => void
}) {
  const ready = changed && !invalid && !pending
  const bar = useRef<HTMLDivElement>(null)
  const form = useRef<HTMLFormElement>(null)
  const kept = useKeptFocus(form, bar, [changed, replaced], pending)
  // A barra pode surgir em cima do campo que acabou de mudar.
  useEffect(() => {
    if (changed) uncover(document.activeElement, bar.current)
  }, [changed])
  return (
    <form
      {...props}
      ref={form}
      className="outline-none"
      onFocus={(e) => {
        kept.onFocus(e.target)
        if (e.target !== e.currentTarget) uncover(e.target, bar.current)
      }}
      onBlur={(e) => kept.onBlur(e.relatedTarget)}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) onSave()
      }}
    >
      <DraftGuard changed={changed} onDiscard={onDiscard} />
      <div className={cn("flex flex-col gap-3", className)}>{children}</div>
      {(changed || replaced) && (
        <div
          ref={bar}
          className="sticky bottom-0 z-10 -mx-1 -mt-px flex flex-col gap-3 border-t border-border bg-background px-1 py-3"
        >
          {replaced && <ReplacedNote lost={lost} onSeen={onSeen} />}
          {changed && (
            <>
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
            </>
          )}
        </div>
      )}
      {!changed && idle && <div className="mt-3 flex flex-wrap gap-2">{idle}</div>}
    </form>
  )
}
