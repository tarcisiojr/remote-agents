import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { PlusIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { NewVariableForm, VariableList } from "@/features/variables/variables-editor"
import { api, type Setting, type Team } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "../load-error"
import { TeamGroup } from "./team-group"

const OFF_BY: Record<Setting<boolean>["origin"], string> = {
  installation: "",
  organization: "da organização",
  team: "do time",
}

/** Variáveis do time: quem cuida delas guarda e troca; os membros veem só os nomes. */
export function TeamVariables({ team }: { team: Team }) {
  const queryClient = useQueryClient()
  const manages = allows(team, "team:variables_manage")
  const [adding, setAdding] = useState(false)
  // Fechado o formulário, o foco volta para o botão que o abriu.
  const [closed, setClosed] = useState(false)
  const list = useQuery({
    queryKey: queryKeys.teamVariables(team.id),
    queryFn: () => api.listTeamVariables(team.id),
  })
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.teamVariables(team.id) }),
      queryClient.invalidateQueries({ queryKey: queryKeys.sandboxesVariables }),
    ])
  const save = (v: { name: string; value: string; repo: string }) => api.putTeamVariable(team.id, v).then(refresh)
  const { items = [], enabled, limit = 0 } = list.data ?? {}
  const on = enabled?.value ?? false
  const close = () => {
    setAdding(false)
    setClosed(true)
  }
  return (
    <TeamGroup
      id={`${team.id}-variables`}
      title="Variáveis do time"
      about={
        <>
          {on || !enabled ? (
            <p>
              Chegam às sandboxes deste time, de qualquer membro, e nunca às pessoais. Aqui ninguém vê o valor, mas o
              agente, e quem conduz uma sessão, consegue lê-lo na sandbox: guarde só o que todo o time pode usar.
            </p>
          ) : (
            <p>
              Desligadas nas regras {OFF_BY[enabled.origin]}: nenhuma sandbox recebe as que estão guardadas aqui. Quem
              administra a plataforma pode ligá-las em Segurança.
            </p>
          )}
          {manages && on && (
            <p>
              Quem sai do time deixa de recebê-las, mas pode ter copiado o valor. Nesse caso, troque-o no serviço que o
              criou e salve o novo aqui.
            </p>
          )}
        </>
      }
      action={
        manages &&
        on &&
        !adding && (
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            autoFocus={closed}
            disabled={items.length >= limit}
            onClick={() => setAdding(true)}
          >
            <PlusIcon data-icon="inline-start" />
            Nova variável do time
          </Button>
        )
      }
    >
      {list.isPending && <Skeleton className="h-16 w-full" />}
      {list.isError && <LoadError what="as variáveis do time" error={list.error} onRetry={() => void list.refetch()} />}
      {adding && (
        <div onKeyDown={(e) => e.key === "Escape" && close()}>
          <NewVariableForm
            autoFocus
            blocked={
              !manages
                ? "Você não cuida mais das variáveis deste time."
                : !on
                  ? "As variáveis de time foram desligadas. O que você escreveu fica aqui até alguém as religar."
                  : ""
            }
            onSave={(v) => save(v).then(close)}
            onCancel={close}
          />
        </div>
      )}
      {items.length > 0 && (
        <VariableList
          label="Variáveis do time"
          items={items}
          readOnly={!manages}
          canSave={on}
          onSave={save}
          onRemove={(v) => api.deleteTeamVariable(team.id, v.id).then(refresh)}
        />
      )}
      {on && items.length === 0 && !adding && (
        <p className="text-sm text-muted-foreground">
          {manages ? "Nenhuma variável ainda." : "Nenhuma variável ainda. Um maintainer do time pode guardar uma."}
        </p>
      )}
      {manages && on && items.length >= limit && (
        <p className="text-xs text-muted-foreground">São até {limit}. Remova uma que não se usa.</p>
      )}
    </TeamGroup>
  )
}
