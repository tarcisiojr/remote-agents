import { useState } from "react"
import { PlusIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useTeamAccounts } from "@/features/connections/use-connections"
import type { Team } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { NewConnectionForm } from "../connections/connection-form"
import { ConnectionRow } from "../connections/connection-row"
import type { UsageLinks } from "../connections/usage-details"
import { LoadError } from "../load-error"
import { SettingsList } from "../settings-list"
import { TeamGroup } from "./team-group"

/** Contas de código do time: quem cuida delas cadastra e muda; os membros veem com o que podem trabalhar. */
export function TeamAccounts({ team, links }: { team: Team; links: UsageLinks }) {
  const manages = allows(team, "team:accounts_manage")
  const list = useTeamAccounts(team.id)
  const [adding, setAdding] = useState(false)
  // Fechado o formulário, o foco volta para o botão que o abriu.
  const [closed, setClosed] = useState(false)
  // A conta recém-cadastrada cujos repositórios falta escolher.
  const [choosing, setChoosing] = useState("")
  const accounts = list.data?.items ?? []
  const enabled = list.data?.rules.enabled ?? false
  return (
    <TeamGroup
      id={`${team.id}-accounts`}
      title="Contas do time"
      about={
        enabled || !list.data
          ? "Contas de robô com que os agentes trabalham nas sandboxes deste time. Ninguém vê o token, e o que sai com elas diz a pedido de quem foi."
          : team.policy.noTeamAccounts
            ? "Este time não usa contas próprias: cada pessoa trabalha com a dela. Quem administra a plataforma pode mudar isso nas regras do time."
            : "As contas de time estão desligadas: cada pessoa trabalha com a dela. Quem administra a plataforma pode ligá-las nas regras da organização."
      }
      action={
        manages &&
        enabled &&
        !adding && (
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            autoFocus={closed && !choosing}
            onClick={() => setAdding(true)}
          >
            <PlusIcon data-icon="inline-start" />
            Cadastrar conta do time
          </Button>
        )
      }
    >
      {list.isPending && <Skeleton className="h-16 w-full" />}
      {list.isError && <LoadError what="as contas do time" error={list.error} onRetry={() => void list.refetch()} />}
      {adding && (
        <NewConnectionForm
          accounts={accounts}
          team={{ id: team.id, people: team.members, anyRepo: list.data?.rules.anyRepo ?? false }}
          blocked={
            !manages
              ? "Você não cuida mais das contas deste time."
              : !enabled
                ? "As contas de time foram desligadas. O que você escreveu fica aqui até alguém as religar."
                : ""
          }
          onChooseRepos={setChoosing}
          onDone={() => {
            setAdding(false)
            setClosed(true)
          }}
        />
      )}
      {accounts.length > 0 && (
        <SettingsList>
          {accounts.map((c) => (
            <ConnectionRow
              key={c.id}
              connection={c}
              accounts={accounts}
              links={links}
              choosing={c.id === choosing}
              readOnly={!manages}
              people={team.members}
              anyRepo={list.data?.rules.anyRepo}
            />
          ))}
        </SettingsList>
      )}
      {enabled && accounts.length === 0 && !adding && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          {manages
            ? "Nenhuma conta ainda. No GitHub, use o App instalado nos repositórios do time; no GitLab, um token de acesso de projeto ou de grupo. O token de um usuário só do time também serve."
            : "Nenhuma conta ainda. Um maintainer do time pode cadastrar uma."}
        </p>
      )}
    </TeamGroup>
  )
}
