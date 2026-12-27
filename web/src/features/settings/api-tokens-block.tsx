import { toast } from "sonner"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { Skeleton } from "@/components/ui/skeleton"
import { api, type ApiTokenPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ApiTokenList } from "./api-token-list"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"
import { SettingsList, SwitchRow } from "./settings-list"
import { CountField } from "./count-field"
import { DraftForm } from "./draft-form"
import { useCheckedSave } from "./use-checked-save"
import { useDraft } from "./use-draft"
import { allWhole, WHOLE_NUMBERS } from "./whole-numbers"

const MAX_DAYS = 365

/** Regras dos tokens de API e os de todas as pessoas, para quem administra. */
export function ApiTokensBlock() {
  const queryClient = useQueryClient()
  const policy = useQuery({ queryKey: queryKeys.apiTokenPolicy, queryFn: () => api.getApiTokenPolicy() })
  const all = useQuery({ queryKey: queryKeys.allApiTokens, queryFn: () => api.listAllApiTokens() })
  const failed = [policy, all].find((q) => q.isError && !q.data)
  return (
    <SettingsGroupBlock title="Tokens de API">
      {failed && (
        <LoadError
          what="os tokens de API"
          error={failed.error!}
          onRetry={() => void queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens })}
        />
      )}
      {!failed && !(policy.data && all.data) && <Skeleton className="h-24 w-full" />}
      {!failed && policy.data && all.data && (
        <div className="flex flex-col gap-5">
          <PolicyFields policy={policy.data} />
          {all.data.length > 0 ? (
            <ApiTokenList tokens={all.data} showOwner />
          ) : (
            <p className="text-sm text-muted-foreground">Ninguém criou um token ainda.</p>
          )}
        </div>
      )}
    </SettingsGroupBlock>
  )
}

function PolicyFields({ policy }: { policy: ApiTokenPolicy }) {
  const queryClient = useQueryClient()
  const { draft, set, accepted, form } = useDraft(policy)
  const checked = useCheckedSave(
    queryKeys.apiTokenPolicy,
    () => api.getApiTokenPolicy(),
    (now) => now
  )
  const save = useMutation({
    mutationFn: () => checked(policy, draft, () => api.setApiTokenPolicy(draft)),
    onSuccess: async () => {
      accepted()
      await queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens })
      toast.success("Regras dos tokens salvas")
    },
    onError: toastError("Não foi possível mudar as regras dos tokens"),
  })
  const valid = (days: number, min: number) => Number.isInteger(days) && days >= min && days <= MAX_DAYS
  return (
    <DraftForm
      aria-label="Regras dos tokens"
      {...form}
      invalid={!valid(draft.maxDays, 1) || !valid(draft.loginDays, 0)}
      effect={
        !allWhole(draft) && (
          <p role="status" className="text-sm">
            {WHOLE_NUMBERS}
          </p>
        )
      }
      pending={save.isPending}
      onSave={() => save.mutate()}
    >
      <SettingsList>
        <SwitchRow
          id="tokens-enabled"
          label="Deixar criar e usar tokens"
          help="Um token age como a pessoa, sem navegador. Desligar recusa todos na hora; ao ligar de novo, os que não venceram voltam a valer."
          disabled={save.isPending}
          checked={draft.enabled}
          onChange={(enabled) => set({ enabled })}
        />
        <CountField
          id="tokens-max-days"
          label="Validade máxima, em dias"
          min={1}
          max={MAX_DAYS}
          disabled={save.isPending}
          value={draft.maxDays}
          onChange={(maxDays) => set({ maxDays })}
        >
          {`De 1 a ${MAX_DAYS}, contada da criação. Encurtar vale também para os tokens que já existem.`}
        </CountField>
        <CountField
          id="tokens-login-days"
          label="Exigir login a cada quantos dias"
          min={0}
          max={MAX_DAYS}
          disabled={save.isPending}
          value={draft.loginDays}
          onChange={(loginDays) => set({ loginDays })}
        >
          Vale para os tokens e para a conversa pelo chat, mesmo com os tokens desligados. Para quem entra por SSO ou
          outro provedor: sem entrar nesse prazo, os dois param até a pessoa voltar. Continuar conectado não conta como
          entrar: se o login durar esse prazo ou mais, é preciso sair e entrar de novo. Zero desliga. Sem o SCIM, a
          plataforma não fica sabendo quando alguém sai da empresa; para cortar na hora, bloqueie a pessoa em Pessoas.
        </CountField>
      </SettingsList>
    </DraftForm>
  )
}
