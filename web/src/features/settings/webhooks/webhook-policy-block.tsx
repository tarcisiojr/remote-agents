import { toast } from "sonner"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Textarea } from "@/components/ui/textarea"
import { api, type Revised, type WebhookPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { parseHosts } from "@/lib/webhooks"
import { SettingsGroupBlock } from "../settings-section"
import { helpId, SettingRow, SettingsList, SwitchRow } from "../settings-list"
import { DraftForm } from "../draft-form"
import { useDraft } from "../use-draft"

const sameHosts = (a: string, b: string) => parseHosts(a).join() === parseHosts(b).join()

/** Regras dos webhooks de toda a organização, para quem administra. */
export function WebhookPolicyBlock({ policy }: { policy: Revised<WebhookPolicy> }) {
  const queryClient = useQueryClient()
  const { draft, set, accepted, lost, form } = useDraft(
    { enabled: policy.enabled, text: policy.hosts.join("\n") },
    (a, b) => a.enabled === b.enabled && sameHosts(a.text, b.text)
  )
  const save = useMutation({
    mutationFn: () =>
      api.setWebhookPolicy({ enabled: draft.enabled, hosts: parseHosts(draft.text), revision: policy.revision }),
    onSuccess: (saved) => {
      accepted()
      // Com a revisão nova na mão, a próxima gravação vale mesmo que a releitura falhe.
      queryClient.setQueryData(queryKeys.webhookPolicy, saved)
      toast.success("Regras dos webhooks salvas")
    },
    // Também na recusa: outra pessoa pode ter mudado agora.
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.webhooks }),
    onError: toastError("Não foi possível mudar as regras dos webhooks"),
  })
  return (
    <SettingsGroupBlock title="Regras da organização">
      <DraftForm
        aria-label="Regras da organização"
        {...form}
        lost={
          lost?.text !== undefined && !sameHosts(lost.text, policy.hosts.join("\n"))
            ? { what: "Destinos aceitos", text: lost.text }
            : null
        }
        pending={save.isPending}
        onSave={() => save.mutate()}
      >
        <SettingsList>
          <SwitchRow
            id="webhooks-enabled"
            label="Deixar criar e usar webhooks"
            help="Eles levam para fora da plataforma quais repositórios, tarefas e MRs existem, no alcance de quem os cria. Desligar para todos na hora e descarta o que esperava na fila, menos a auditoria já registrada."
            disabled={save.isPending}
            checked={draft.enabled}
            onChange={(enabled) => set({ enabled })}
          />
          <SettingRow
            label="Destinos aceitos"
            htmlFor="webhooks-hosts"
            help="Um por linha; com ponto na frente, inclui os subdomínios. Vazio aceita qualquer endereço da internet. Os da rede interna dependem também de quem opera a instalação."
          >
            <Textarea
              id="webhooks-hosts"
              rows={3}
              spellCheck={false}
              autoCapitalize="none"
              placeholder={"ci.example.com\n.example.org"}
              aria-describedby={helpId("webhooks-hosts")}
              className="font-mono"
              disabled={save.isPending}
              value={draft.text}
              onChange={(e) => set({ text: e.target.value })}
            />
          </SettingRow>
        </SettingsList>
      </DraftForm>
    </SettingsGroupBlock>
  )
}
