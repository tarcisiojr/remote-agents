import { useState } from "react"
import { toast } from "sonner"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Textarea } from "@/components/ui/textarea"
import { api, type WebhookPolicy } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { parseHosts } from "@/lib/webhooks"
import { SettingsGroupBlock } from "../settings-section"
import { helpId, SettingRow, SettingsList, SwitchRow } from "../settings-list"
import { DraftForm } from "../draft-form"

/** Regras dos webhooks de toda a organização, para quem administra. */
export function WebhookPolicyBlock({ policy }: { policy: WebhookPolicy }) {
  const queryClient = useQueryClient()
  const [enabled, setEnabled] = useState(policy.enabled)
  const [text, setText] = useState(policy.hosts.join("\n"))
  const hosts = parseHosts(text)
  const save = useMutation({
    mutationFn: () => api.setWebhookPolicy({ ...policy, enabled, hosts }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.webhooks })
      toast.success("Regras dos webhooks salvas")
    },
    onError: toastError("Não foi possível mudar as regras dos webhooks"),
  })
  return (
    <SettingsGroupBlock title="Regras da organização">
      <DraftForm
        aria-label="Regras da organização"
        changed={enabled !== policy.enabled || hosts.join() !== policy.hosts.join()}
        pending={save.isPending}
        onSave={() => save.mutate()}
        onDiscard={() => {
          setEnabled(policy.enabled)
          setText(policy.hosts.join("\n"))
        }}
      >
        <SettingsList>
          <SwitchRow
            id="webhooks-enabled"
            label="Deixar criar e usar webhooks"
            help="Eles levam para fora da plataforma quais repositórios, tarefas e MRs existem, no alcance de quem os cria. Desligar para todos na hora e descarta o que esperava na fila, menos a auditoria já registrada."
            checked={enabled}
            onChange={setEnabled}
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
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
          </SettingRow>
        </SettingsList>
      </DraftForm>
    </SettingsGroupBlock>
  )
}
