import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Limits, type LimitsUsage } from "@/lib/api"
import { CountField } from "./count-field"
import { DraftForm } from "./draft-form"
import { DurationField } from "./duration-field"
import {
  ACCESS_PRESETS,
  DONE_KEEP_PRESETS,
  DONE_SUSPEND_PRESETS,
  durationOptions,
  IDLE_PRESETS,
  KEEP_ON_PRESETS,
  KEEP_SUSPENDED_PRESETS,
  PRINT_PRESETS,
  usageText,
} from "./limits"
import { LimitsEffectNote } from "./limits-effect"
import { LoadError } from "./load-error"
import { SettingsList } from "./settings-list"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { SizeCatalog } from "./size-catalog"
import { useCheckedSave } from "./use-checked-save"
import { useDraft } from "./use-draft"
import { allWhole, WHOLE_NUMBERS } from "./whole-numbers"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Quando a plataforma suspende e apaga sandboxes, e quanto cada pessoa e tarefa pode usar. */
export function LimitsSection() {
  const query = useQuery({ queryKey: queryKeys.limits, queryFn: () => api.getLimits() })
  return (
    <SettingsSection
      id="limits"
      title="Tempos e limites"
      description="Quando suspender e apagar sandboxes, e quanto cada pessoa e tarefa pode usar. Vale para toda a plataforma, em até um minuto; cada time pode encurtar os tempos."
    >
      {query.isPending && <Skeleton className="h-64 w-full" />}
      {query.isError && (
        <LoadError what="os tempos e limites" error={query.error} onRetry={() => void query.refetch()} />
      )}
      {query.data && <LimitsForm {...query.data} />}
    </SettingsSection>
  )
}

function LimitsForm({ limits, defaults, usage }: { limits: Limits; defaults: Limits; usage: LimitsUsage }) {
  const queryClient = useQueryClient()
  const { draft, set, accepted, form } = useDraft(limits)
  const whole = allWhole(draft)
  const checked = useCheckedSave(
    queryKeys.limits,
    () => api.getLimits(),
    (view) => view.limits
  )
  const isDefault = JSON.stringify(limits) === JSON.stringify(defaults)
  const save = useMutation({
    mutationFn: (next: Limits | null) => (next ? checked(limits, next, () => api.setLimits(next)) : api.resetLimits()),
    onSuccess: async () => {
      accepted()
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.limits }),
        queryClient.invalidateQueries({ queryKey: queryKeys.policy }),
      ])
      toast.success("Tempos e limites salvos")
    },
    onError: toastError("Não foi possível salvar"),
  })
  return (
    <DraftForm
      className="gap-8"
      {...form}
      invalid={!whole}
      pending={save.isPending}
      effect={
        whole ? (
          <LimitsEffectNote draft={draft} />
        ) : (
          <p role="status" className="text-sm">
            {WHOLE_NUMBERS}
          </p>
        )
      }
      idle={
        !isDefault && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={save.isPending}
            onClick={() => save.mutate(null)}
          >
            Voltar aos padrões
          </Button>
        )
      }
      onSave={() => save.mutate(draft)}
    >
      <p className="text-sm text-pretty text-muted-foreground">{usageText(usage)}</p>
      <SettingsGroupBlock title="Sandboxes">
        <SettingsList>
          <DurationField
            id="limit-idle"
            label="Suspender quando ficar inativa"
            options={durationOptions(IDLE_PRESETS, limits.idleSuspend, defaults.idleSuspend, "Nunca suspender")}
            disabled={save.isPending}
            value={draft.idleSuspend}
            onChange={(idleSuspend) => set({ idleSuspend })}
          >
            Conta a partir do último terminal aberto e da última atividade do agente. Suspender libera memória e guarda
            os arquivos; ao retomar, a sessão volta com a mesma conversa. Um comando em andamento conta como atividade.
          </DurationField>
          <DurationField
            id="limit-keep-on"
            label="Manter ligada sem uso, no máximo"
            options={durationOptions(KEEP_ON_PRESETS, limits.keepOnMax, defaults.keepOnMax, "Não permitir", "first")}
            disabled={save.isPending}
            value={draft.keepOnMax}
            onChange={(keepOnMax) => set({ keepOnMax })}
          >
            Por quanto tempo o dono pode pedir que a sandbox não seja suspensa, a cada pedido.
          </DurationField>
          <DurationField
            id="limit-keep-suspended"
            label="Apagar a suspensa após"
            options={durationOptions(
              KEEP_SUSPENDED_PRESETS,
              limits.keepSuspended,
              defaults.keepSuspended,
              "Nunca apagar"
            )}
            disabled={save.isPending}
            value={draft.keepSuspended}
            onChange={(keepSuspended) => set({ keepSuspended })}
          >
            Tempo suspensa sem ninguém retomar. O dono é avisado pelo menos 7 dias antes, inclusive nas que já passaram
            do prazo hoje. A que tem trabalho não enviado ao repositório nunca é apagada por esta regra.
          </DurationField>
          <CountField
            id="limit-sandboxes"
            label="Sandboxes por pessoa"
            max={50}
            disabled={save.isPending}
            value={draft.sandboxesPerUser}
            onChange={(sandboxesPerUser) => set({ sandboxesPerUser })}
          >
            Conta também as suspensas e as abertas por automação. Quem já passou do limite não perde nenhuma.
          </CountField>
          <CountField
            id="limit-running"
            label="Ligadas ao mesmo tempo, por pessoa"
            max={50}
            min={0}
            disabled={save.isPending}
            value={draft.runningPerUser}
            onChange={(runningPerUser) => set({ runningPerUser })}
          >
            Com 0, não há limite. Além dele, a pessoa escolhe qual suspender, e a automação espera a vez.
          </CountField>
          <CountField
            id="limit-pinned"
            label="Fixadas por pessoa"
            max={50}
            min={0}
            disabled={save.isPending}
            value={draft.pinnedPerUser}
            onChange={(pinnedPerUser) => set({ pinnedPerUser })}
          >
            A sandbox fixada pelo dono nunca é apagada pela limpeza. Com 0, ninguém fixa, e as já fixadas voltam à
            regra.
          </CountField>
        </SettingsList>
      </SettingsGroupBlock>
      <SizeCatalog sizes={draft.sizes} disabled={save.isPending} onChange={(sizes) => set({ sizes })} />
      <SettingsGroupBlock title="Tarefas concluídas">
        <SettingsList>
          <DurationField
            id="limit-done-suspend"
            label="Suspender a sandbox após"
            options={durationOptions(DONE_SUSPEND_PRESETS, limits.doneSuspend, defaults.doneSuspend)}
            disabled={save.isPending}
            value={draft.doneSuspend}
            onChange={(doneSuspend) => set({ doneSuspend })}
          >
            Tempo sem atividade depois que o MR ou PR é aceito. Um comentário na issue retoma a tarefa.
          </DurationField>
          <DurationField
            id="limit-done-keep"
            label="Apagar a sandbox após"
            options={durationOptions(DONE_KEEP_PRESETS, limits.doneKeep, defaults.doneKeep, "Nunca apagar")}
            disabled={save.isPending}
            value={draft.doneKeep}
            onChange={(doneKeep) => set({ doneKeep })}
          >
            Tempo suspensa sem ninguém retomar. Apaga os arquivos e a conversa; o que foi enviado ao repositório
            continua lá. O dono é avisado 7 dias antes se sobrou trabalho sem enviar, ou se a tarefa foi concluída, ou
            este prazo encurtado, depois de ela parar.
          </DurationField>
        </SettingsList>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Automação">
        <SettingsList>
          <CountField
            id="limit-notes"
            label="Comentários por hora, em cada tarefa"
            max={500}
            disabled={save.isPending}
            value={draft.notesPerHour}
            onChange={(notesPerHour) => set({ notesPerHour })}
          >
            Os que passarem do limite não chegam ao agente. Evita que duas automações conversem sem parar.
          </CountField>
          <CountField
            id="limit-events"
            label="Tarefas por hora, em cada gatilho de ferramenta"
            max={100}
            disabled={save.isPending}
            value={draft.eventsPerHour}
            onChange={(eventsPerHour) => set({ eventsPerHour })}
          >
            Vale para Grafana, Datadog e outras. Evita que uma enxurrada de alertas abra uma sandbox para cada um.
          </CountField>
        </SettingsList>
      </SettingsGroupBlock>
      <SettingsGroupBlock title="Segurança">
        <SettingsList>
          <DurationField
            id="limit-access"
            label="Validade do acesso da sandbox à plataforma"
            options={durationOptions(ACCESS_PRESETS, limits.agentTokenTTL, defaults.agentTokenTTL)}
            disabled={save.isPending}
            value={draft.agentTokenTTL}
            onChange={(agentTokenTTL) => set({ agentTokenTTL })}
          >
            A sandbox renova o acesso sozinha, sem interromper as sessões. Um tempo menor reduz por quanto tempo um
            token copiado serviria a outra pessoa. A mudança vale a partir da próxima renovação.
          </DurationField>
          <DurationField
            id="limit-prints"
            label="Guardar os prints do navegador por"
            options={durationOptions(PRINT_PRESETS, limits.printKeep, defaults.printKeep)}
            disabled={save.isPending}
            value={draft.printKeep}
            onChange={(printKeep) => set({ printKeep })}
          >
            São as imagens que o agente tira no navegador da sandbox. Só o dono as vê, e elas somem também com a
            sandbox.
          </DurationField>
        </SettingsList>
      </SettingsGroupBlock>
    </DraftForm>
  )
}
