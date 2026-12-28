import { useRef, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { ClockIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { api, type Trigger } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { CountInput } from "../count-field"
import { FormGuard, type FormGuardHandle } from "../draft-guard"
import { DraftPopover } from "../draft-popover"
import { DEFAULT_WAIT_DAYS, MAX_WAIT_DAYS, waitSummary } from "./queue"
import { triggerTitle } from "./trigger-title"

/** Mostra por quanto tempo uma tarefa do gatilho espera na fila, e deixa quem edita mudar. */
export function WaitEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const guard = useRef<FormGuardHandle>(null)
  const [days, setDays] = useState(DEFAULT_WAIT_DAYS)
  const save = useMutation({
    mutationFn: () => api.updateTrigger(trigger.id, { waitDays: days }),
    onSuccess: async () => {
      guard.current?.release()
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.triggers }),
        queryClient.invalidateQueries({ queryKey: queryKeys.queue }),
      ])
      setOpen(false)
    },
    onError: toastError("Não foi possível mudar o prazo da fila"),
  })
  const id = `wait-${trigger.id}`
  const saved = trigger.waitDays ?? DEFAULT_WAIT_DAYS
  const summary = waitSummary(saved)
  if (!allows(trigger, "trigger:edit")) {
    return <p className="truncate text-xs text-muted-foreground">{summary}</p>
  }
  return (
    <DraftPopover
      open={open}
      onOpenChange={(next) => {
        if (next) setDays(saved)
        setOpen(next)
      }}
      trigger={
        <Button
          variant="ghost"
          size="sm"
          className="-ml-2 flex max-w-full justify-start px-2 font-sans font-normal text-muted-foreground pointer-coarse:h-11"
          aria-label={`${summary}: prazo de ${triggerTitle(trigger)}`}
        >
          <ClockIcon data-icon="inline-start" />
          <span className="truncate">{summary}</span>
        </Button>
      }
      aria-label="Prazo na fila"
      align="start"
      className="w-[24rem] max-w-[calc(100vw-2rem)]"
    >
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate()
        }}
      >
        <FormGuard ref={guard} value={days} />
        <Field>
          <FieldLabel htmlFor={id}>Dias na fila</FieldLabel>
          <CountInput id={id} value={days} onChange={setDays} max={MAX_WAIT_DAYS} describedBy={`${id}-help`} />
          <FieldDescription id={`${id}-help`}>
            De 1 a {MAX_WAIT_DAYS}. Sem vaga ou sem verba no time, a tarefa espera; no fim do prazo ela sai da fila, e o
            dono recebe um aviso. Vale também para as que já esperam.
          </FieldDescription>
        </Field>
        <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={save.isPending}>
          Salvar
        </Button>
      </form>
    </DraftPopover>
  )
}
