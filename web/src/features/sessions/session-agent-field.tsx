import { useEffect, useId, useRef } from "react"

import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import type { Agent } from "@/lib/api"
import { agentLabel } from "@/lib/agent-label"
import { ENVIRONMENT_AGENT, type MissingAgent } from "./use-session-agents"

/** A escolha do agente. O que a sandbox não tem aparece desabilitado, com o motivo sempre à vista. */
export function SessionAgentField({
  id,
  agents,
  isMissing,
  missing,
  value,
  onChange,
}: {
  id: string
  agents: Agent[]
  isMissing: (id: string) => boolean
  missing: MissingAgent[]
  value: string
  onChange: (agent: string) => void
}) {
  const fallback = agents.find((a) => a.default)?.name
  const blocked = agents.find((a) => a.id === value)?.blocked
  const reasonsId = `${id}-ausentes`
  const options = [
    { value: ENVIRONMENT_AGENT, label: "O do ambiente" },
    ...agents.map((a) => ({ value: a.id, label: isMissing(a.id) ? a.name : agentLabel(a) })),
  ].map((o) => ({ ...o, unavailable: isMissing(o.value) ? "indisponível" : undefined }))
  return (
    <Field>
      <FieldLabel htmlFor={id}>Agente</FieldLabel>
      <OptionSelect
        id={id}
        describedBy={missing.length > 0 ? reasonsId : undefined}
        options={options}
        value={value}
        onChange={onChange}
      />
      {blocked && <FieldDescription>{blocked} Ele só abre nas sandboxes criadas antes disso.</FieldDescription>}
      {value === ENVIRONMENT_AGENT && (
        <FieldDescription>O do blueprint{fallback ? `; sem ele, ${fallback}` : ""}.</FieldDescription>
      )}
      {missing.length > 0 && <MissingAgents id={reasonsId} missing={missing} />}
    </Field>
  )
}

/** Nenhum agente homologado está na sandbox: diz por que e a quem recorrer, no lugar do formulário. */
export function NoSessionAgent({ sandboxId, missing }: { sandboxId: string; missing: MissingAgent[] }) {
  const titleId = useId()
  const reasonsId = useId()
  // O campo que tinha o foco saiu da tela: sem isto, o teclado e o leitor de tela se perdem.
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => box.current?.focus(), [])
  return (
    <div
      ref={box}
      role="group"
      tabIndex={-1}
      aria-labelledby={titleId}
      aria-describedby={reasonsId}
      className="flex flex-col gap-2 outline-none"
    >
      <p id={titleId} className="text-sm font-medium break-words">
        Nenhum agente em {sandboxId}
      </p>
      <MissingAgents id={reasonsId} missing={missing} />
    </div>
  )
}

/** Os agentes que faltam, juntos por motivo. */
function MissingAgents({ id, missing }: { id: string; missing: MissingAgent[] }) {
  const reasons = [...new Set(missing.map((m) => m.reason))]
  return (
    <ul id={id} className="flex flex-col gap-2 text-sm">
      {reasons.map((reason) => (
        <li key={reason} className="text-pretty break-words text-muted-foreground">
          <span className="font-medium text-foreground">
            {missing
              .filter((m) => m.reason === reason)
              .map((m) => m.agent.name)
              .join(", ")}
            :
          </span>{" "}
          {reason}
        </li>
      ))}
    </ul>
  )
}
