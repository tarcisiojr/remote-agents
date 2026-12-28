import type { SandboxLoss, SandboxStage, SandboxState } from "./api"

/** Rótulos em português para os estados de sandbox. */
export const SANDBOX_STATE_LABEL: Record<SandboxState, string> = {
  provisioning: "criando",
  running: "rodando",
  suspending: "suspendendo",
  suspended: "suspensa",
  resuming: "retomando",
  deleting: "apagando",
  failed: "falhou",
}

/** O que falta para a sandbox ligar. */
const SANDBOX_STAGE_LABEL: Record<SandboxStage, string> = {
  node: "esperando espaço no cluster",
  disks: "conectando os discos",
  image: "baixando a imagem",
  login: "conferindo o login",
  starting: "ligando",
}

/** A etapa em que está uma sandbox que liga; nula se não se sabe. */
export function sandboxStageText(state: SandboxState, stage?: SandboxStage): string | null {
  const starting = state === "provisioning" || state === "resuming"
  return (starting && stage && SANDBOX_STAGE_LABEL[stage]) || null
}

/** Estados em que uma operação está em andamento. */
export function isBusy(state: SandboxState): boolean {
  return state === "provisioning" || state === "suspending" || state === "resuming" || state === "deleting"
}

/** Ações disponíveis em cada estado (espelha a máquina de estados do control plane). */
export function availableActions(state: SandboxState): Array<"suspend" | "resume" | "delete"> {
  switch (state) {
    case "running":
    case "resuming": // suspender cancela a retomada
      return ["suspend", "delete"]
    case "provisioning": // apagar cancela a criação
      return ["delete"]
    case "suspended":
      return ["resume", "delete"]
    case "failed":
      return ["resume", "delete"]
    default:
      return []
  }
}

/** Texto de status de uma sandbox na lista, considerando a conexão do agentd. */
export function sandboxStatusText(state: SandboxState, connected: boolean, loss?: SandboxLoss): string | null {
  if (loss) {
    return loss === "workspace" ? "perdida" : "sem ambiente"
  }
  if (state === "running") {
    return connected ? null : "conectando"
  }
  return SANDBOX_STATE_LABEL[state]
}
