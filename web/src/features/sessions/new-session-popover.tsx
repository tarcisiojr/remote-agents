import { useRef, useState, type ReactElement } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverForm, PopoverTrigger } from "@/components/ui/popover"
import { Spinner } from "@/components/ui/spinner"
import { BlockedNote } from "@/features/connections/account-field"
import { BriefField } from "@/features/handoff/brief-field"
import { useSandboxBrief } from "@/features/handoff/use-handoffs"
import { PlaybookPromptField } from "@/features/playbooks/playbook-prompt-field"
import { SavedPromptField } from "@/features/playbooks/saved-prompt-field"
import { usePlaybookPrompt, useSandboxPrompt } from "@/features/playbooks/use-playbooks"
import { useSuggestion } from "@/features/playbooks/use-suggestion"
import { ApiError, api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"
import { NoSessionAgent, SessionAgentField } from "./session-agent-field"
import { ENVIRONMENT_AGENT, useSessionAgents } from "./use-session-agents"

const FAILED = "Não foi possível criar a sessão"

const NAME_PATTERN = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

/** Valida o nome opcional da sessão; devolve a mensagem de erro ou null. */
export function validateSessionName(name: string): string | null {
  if (name === "" || NAME_PATTERN.test(name)) {
    return null
  }
  return "Use letras minúsculas, números e hífens (sem hífen no começo ou no fim)."
}

/**
 * Cria uma sessão numa sandbox. Inline num popover, sem modal: o nome é
 * opcional e Enter confirma. Com mais de um agente homologado, a pessoa
 * escolhe qual abrir.
 */
export function NewSessionPopover({
  sandboxId,
  teamId = "",
  first = false,
  trigger,
  onCreated,
}: {
  sandboxId: string
  /** O time da sandbox: diz quais playbooks valem nela. */
  teamId?: string
  /** A sandbox ainda não tem sessão. */
  first?: boolean
  trigger: ReactElement
  onCreated: (sandboxId: string, name: string) => void
}) {
  const [open, setOpen] = useState(false)
  // Criada a sessão, o foco é do terminal dela: devolvê-lo ao botão levaria as teclas.
  const created = useRef(false)
  const [name, setName] = useState("")
  // Nulo, a pessoa não escolheu.
  const [picked, setPicked] = useState<string | null>(null)
  const queryClient = useQueryClient()
  const { choices, isMissing, missing, initial, none } = useSessionAgents(sandboxId, open)
  const brief = useSandboxBrief(sandboxId, open).data
  const saved = useSandboxPrompt(sandboxId, open).data
  const playbook = usePlaybookPrompt(teamId, open)
  // Vazio, a pessoa não escolheu: só a primeira sessão começa com o que já está pronto.
  const [start, setStart] = useState<"brief" | "saved" | "nothing" | null>(null)
  // Uma sessão começa com uma mensagem só; o playbook escolhido agora vale mais.
  const ready = first ? (brief ? "brief" : "saved") : "nothing"
  const offered = (id?: string) => choices.find((a) => a.id === id && !a.blocked && !isMissing(a.id))?.id
  // O pedido guardado traz o agente que o playbook dele sugeriu.
  const ofSaved = !playbook.chosen && (start ?? ready) === "saved" ? offered(saved?.agent) : undefined
  // A resposta da sandbox pode chegar depois da escolha.
  const agent = (picked && !isMissing(picked) ? picked : undefined) ?? ofSaved ?? initial
  const suggestAgent = useSuggestion(picked ?? ENVIRONMENT_AGENT, ENVIRONMENT_AGENT, (id) =>
    setPicked(id === ENVIRONMENT_AGENT ? null : id)
  )
  const acceptsBrief = choices.find((a) => a.id === agent)?.prompt !== "none"
  const startsWith = acceptsBrief && !playbook.chosen ? (start ?? ready) : "nothing"
  const usesBrief = !!brief && startsWith === "brief"
  const usesSaved = !!saved && startsWith === "saved"
  const validation = validateSessionName(name)

  const create = useMutation({
    mutationFn: () =>
      api.createSession(sandboxId, name || undefined, agent === ENVIRONMENT_AGENT ? undefined : agent, {
        ...(usesBrief && { withBrief: true }),
        ...(usesSaved && { withPrompt: true }),
        ...(acceptsBrief && playbook.request),
      }),
    onSuccess: async (result) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes }),
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxPrompt(sandboxId) }),
      ])
      created.current = true
      setOpen(false)
      setName("")
      setPicked(null)
      setStart(null)
      playbook.reset()
      onCreated(sandboxId, result.name)
    },
    onError: (err: Error) => {
      if (err instanceof ApiError && err.code === "agent_missing") {
        void queryClient.invalidateQueries({ queryKey: queryKeys.sandboxAgents(sandboxId) })
      }
      // Com o popover aberto, o motivo aparece junto do botão.
      if (!open) toastError(FAILED)(err)
    },
  })

  const waiting = acceptsBrief && !playbook.ready
  const submit = (event: { preventDefault(): void }) => {
    event.preventDefault()
    if (!validation && !waiting && !create.isPending) {
      create.mutate()
    }
  }

  const inputId = `new-session-${sandboxId}`
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        created.current = false
        if (next && create.isError) create.reset()
        setOpen(next)
      }}
    >
      <PopoverTrigger render={trigger} />
      <PopoverContent
        aria-label="Nova sessão"
        align="start"
        finalFocus={() => !created.current}
        className={cn(
          "max-w-[calc(100vw-1rem)]",
          !none && "h-[min(var(--available-height),26rem)]",
          playbook.chosen ? "w-[28rem]" : "w-72"
        )}
      >
        {none ? (
          <NoSessionAgent sandboxId={sandboxId} missing={missing} />
        ) : (
          <PopoverForm
            onSubmit={submit}
            footer={
              <>
                {create.isError && (
                  <FieldError className="max-h-[30dvh] overflow-y-auto">
                    {FAILED}: {create.error.message}
                  </FieldError>
                )}
                <BlockedNote>
                  {validation ? "Corrija o nome da sessão." : waiting ? "Falta ler o pedido pronto do playbook." : ""}
                </BlockedNote>
                <Button
                  type="submit"
                  size="sm"
                  className="pointer-coarse:h-11"
                  disabled={!!validation || waiting || create.isPending}
                >
                  {create.isPending && <Spinner data-icon="inline-start" />}
                  Criar sessão
                </Button>
              </>
            }
          >
            <FieldGroup>
              <Field data-invalid={validation ? true : undefined}>
                <FieldLabel htmlFor={inputId}>Nova sessão em {sandboxId}</FieldLabel>
                <Input
                  id={inputId}
                  autoFocus
                  placeholder="ex.: fix-auth"
                  className="font-mono"
                  value={name}
                  onChange={(e) => setName(e.target.value.toLowerCase())}
                  aria-invalid={validation ? true : undefined}
                />
                {validation ? (
                  <FieldError>{validation}</FieldError>
                ) : (
                  <FieldDescription>Opcional. Sem nome, a sandbox escolhe um.</FieldDescription>
                )}
              </Field>
              {choices.length > 1 && (
                <SessionAgentField
                  id={`${inputId}-agent`}
                  agents={choices}
                  isMissing={isMissing}
                  missing={missing}
                  value={agent}
                  onChange={setPicked}
                />
              )}
              {brief && !playbook.chosen && (
                <BriefField
                  brief={brief}
                  accepts={acceptsBrief}
                  checked={usesBrief}
                  onChange={(on) => setStart(on ? "brief" : "nothing")}
                />
              )}
              {saved && !playbook.chosen && (
                <SavedPromptField
                  text={saved.text}
                  accepts={acceptsBrief}
                  checked={usesSaved}
                  onChange={(on) => setStart(on ? "saved" : "nothing")}
                />
              )}
              {acceptsBrief ? (
                <PlaybookPromptField prompt={playbook} onChosen={(p) => suggestAgent(offered(p?.agent))} />
              ) : (
                playbook.list.length > 0 && (
                  <FieldDescription>
                    Este agente não recebe uma mensagem ao abrir, e por isso não usa playbooks.
                  </FieldDescription>
                )
              )}
            </FieldGroup>
          </PopoverForm>
        )}
      </PopoverContent>
    </Popover>
  )
}
