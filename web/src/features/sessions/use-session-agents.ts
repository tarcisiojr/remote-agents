import { useQuery } from "@tanstack/react-query"

import { api, type Agent } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/** Sem escolha: o agente do blueprint, se homologado, ou o padrão da empresa. */
export const ENVIRONMENT_AGENT = "ambiente"

/** Um agente que a sandbox não tem, e o que fazer. */
export interface MissingAgent {
  agent: Agent
  reason: string
}

/**
 * Os agentes que a Nova sessão oferece numa sandbox. Só fica de fora o que ela diz não
 * ter: sem resposta, vale a oferta de sempre, e quem recusa é a abertura da sessão.
 */
export function useSessionAgents(sandboxId: string, enabled: boolean) {
  const agents = useQuery({ queryKey: queryKeys.agents, queryFn: () => api.listAgents(), enabled })
  const presence = useQuery({
    queryKey: queryKeys.sandboxAgents(sandboxId),
    queryFn: () => api.listSandboxAgents(sandboxId),
    enabled,
    retry: false,
  })
  const choices = (agents.data ?? []).filter((a) => a.enabled)
  const reasons = new Map(
    (presence.data?.items ?? []).filter((i) => i.state === "missing").map((i) => [i.id, i.reason ?? ""])
  )
  const isMissing = (id: string) =>
    reasons.has(id === ENVIRONMENT_AGENT ? (presence.data?.default ?? ENVIRONMENT_AGENT) : id)
  // A entrada de login só autentica: não é com ela que se trabalha.
  const working = choices.filter((a) => !a.loginOf)
  const present = working.filter((a) => !isMissing(a.id))
  const firstPresent = (present.find((a) => !a.blocked) ?? present[0])?.id
  return {
    choices,
    isMissing,
    missing: working.filter((a) => isMissing(a.id)).map((agent) => ({ agent, reason: reasons.get(agent.id) ?? "" })),
    /** O escolhido antes de a pessoa escolher: o do ambiente ou, se ele falta, o primeiro que a sandbox tem. */
    initial: isMissing(ENVIRONMENT_AGENT) && firstPresent ? firstPresent : ENVIRONMENT_AGENT,
    /** A sandbox não tem nenhum: não há sessão a abrir. */
    none: working.length > 0 && present.length === 0,
  }
}
