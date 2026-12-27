import { useQueryClient } from "@tanstack/react-query"

import { Skeleton } from "@/components/ui/skeleton"
import { useOwnVariables } from "@/features/variables/use-own-variables"
import { NewVariableForm, VariableList } from "@/features/variables/variables-editor"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { Button } from "@/components/ui/button"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { useState } from "react"
import { PlusIcon } from "lucide-react"

/** Variáveis de ambiente da pessoa: as que valem em todos os repositórios e as de um só. */
export function SecretsSection({ initialName = "" }: { initialName?: string }) {
  const queryClient = useQueryClient()
  // Quem chega com o nome de uma variável que o agente pediu já encontra o formulário aberto.
  const [adding, setAdding] = useState(initialName !== "")
  const [asked, setAsked] = useState(initialName)
  // Fechado o formulário, o foco volta para o botão que o abriu.
  const [closed, setClosed] = useState(false)
  const close = () => {
    setAdding(false)
    setClosed(true)
  }
  const list = useOwnVariables()
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.secrets }),
      queryClient.invalidateQueries({ queryKey: queryKeys.sandboxesVariables }),
    ])
  const save = (v: { name: string; value: string; repo: string }) =>
    (v.repo ? api.putVariable(v) : api.putSecret(v.name, v.value)).then(refresh)

  return (
    <SettingsSection
      id="secrets"
      title="Variáveis de ambiente"
      description="Tokens e configurações de que o agente precisa, só nas suas sandboxes. Ao salvar, as sessões novas abrem com elas, e o agente que pediu a variável é avisado. Os valores ficam no cofre e não são mostrados de novo aqui, mas o agente, e quem conduz uma sessão sua, consegue lê-los na sandbox."
    >
      <SettingsGroupBlock
        title="Suas variáveis"
        action={
          !adding && (
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              autoFocus={closed}
              onClick={() => setAdding(true)}
            >
              <PlusIcon data-icon="inline-start" />
              Nova variável
            </Button>
          )
        }
      >
        {adding && (
          <div onKeyDown={(e) => e.key === "Escape" && close()}>
            <NewVariableForm
              autoFocus={!asked}
              initialName={asked}
              onSave={(v) =>
                save(v).then(() => {
                  setAsked("")
                  close()
                })
              }
              onCancel={close}
            />
          </div>
        )}
        {list.isPending && <Skeleton className="h-16 w-full" />}
        {list.isError && <LoadError what="as variáveis" error={list.error} onRetry={() => void list.refetch()} />}
        {list.data?.length === 0 && !adding && <p className="text-sm text-muted-foreground">Nenhuma variável salva.</p>}
        {!!list.data?.length && (
          <VariableList
            label="Suas variáveis"
            items={list.data}
            onSave={save}
            onRemove={(v) => (v.id ? api.deleteVariable(v.id) : api.deleteSecret(v.name)).then(refresh)}
          />
        )}
      </SettingsGroupBlock>
      <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
        Com o mesmo nome, a de um repositório vence a que vale em todos, e a sua vence a do time. Para ver de onde veio
        cada uma, abra Variáveis no menu da sandbox. As tarefas de gatilhos e agendamentos só recebem as que você
        escolher neles, em Automação.
      </p>
    </SettingsSection>
  )
}
